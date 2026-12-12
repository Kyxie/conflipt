package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata"
	"unicode/utf8"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "job-network" {
		serveJobNetwork()
		return
	}
	interfaceName := envOr("WIFI_INTERFACE", "wlan0")
	wifiID := envOr("NETPLAN_WIFI_ID", interfaceName)
	identifier := regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.:-]*$`)
	if !identifier.MatchString(interfaceName) || !identifier.MatchString(wifiID) {
		log.Fatal("WIFI_INTERFACE or NETPLAN_WIFI_ID is invalid")
	}

	token := os.Getenv("ADMIN_TOKEN")
	if token != "" && (len(token) < 32 || strings.ContainsAny(token, " \r\n\t")) {
		log.Fatal("ADMIN_TOKEN must contain at least 32 characters without whitespace")
	}
	password := envOr("ADMIN_PASSWORD", token)
	if utf8.RuneCountInString(password) < 6 {
		log.Fatal("ADMIN_PASSWORD must contain at least six characters")
	}

	home, err := netip.ParsePrefix(envOr("JOBS_HOME_ADDRESS", "192.168.5.66/24"))
	if err != nil || (ipv4Settings{Mode: "static", Address: home}).validate() != nil {
		log.Fatal("JOBS_HOME_ADDRESS must be a usable IPv4 address with a CIDR prefix")
	}
	location, err := time.LoadLocation(envOr("JOBS_TIMEZONE", "America/Toronto"))
	if err != nil {
		log.Fatal("JOBS_TIMEZONE must be a valid time zone")
	}

	var driver networkDriver
	var jobDriver jobNetwork
	backend := envOr("NETWORK_BACKEND", "netplan")
	switch backend {
	case "netplan":
		driver = netplanNetwork{interfaceName: interfaceName, wifiID: wifiID}
		jobDriver = newIPvlanJobs(interfaceName)
	case "mock":
		driver = &mockNetwork{active: home}
		jobDriver = &mockJobNetwork{}
	default:
		log.Fatal("NETWORK_BACKEND must be netplan or mock")
	}

	stop, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	manager := &changeManager{driver: driver, window: 90 * time.Second, stop: stop}
	discovery := &deviceDiscovery{interfaceName: interfaceName, network: driver, mock: backend == "mock"}
	if err := discovery.aliases.load(envOr("DEVICE_ALIASES_FILE", "/var/lib/conflipt/device-aliases.json")); err != nil {
		log.Fatal("could not load device aliases: ", err)
	}
	jobs, err := openJobs(stop, jobDriver, discovery.addressForMAC, envOr("JOBS_FILE", "/var/lib/conflipt/jobs.json"), home, location)
	if err != nil {
		log.Fatal("could not load jobs: ", err)
	}
	jobsDone := make(chan struct{})
	go func() {
		defer close(jobsDone)
		jobs.run()
	}()
	server := &http.Server{
		Addr:              ":3000",
		Handler:           api(manager, interfaceName, newAdminAuth(password, token), discovery, jobs),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      35 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	go func() {
		log.Print("listening on port 3000")
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()
	<-stop.Done()
	shutdown, finish := context.WithTimeout(context.Background(), 10*time.Second)
	defer finish()
	if err := server.Shutdown(shutdown); err != nil {
		_ = server.Close()
	}
	manager.work.Wait()
	<-jobsDone
}

func api(manager *changeManager, interfaceName string, auth *adminAuth, discovery *deviceDiscovery, jobs *jobManager) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /api/login", auth.login)
	mux.HandleFunc("POST /api/logout", auth.logout)
	mux.HandleFunc("GET /api/session", auth.protect(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	jobs.register(mux, auth)
	mux.HandleFunc("POST /api/devices/scan", auth.protect(func(w http.ResponseWriter, r *http.Request) {
		result, err := discovery.scan(r.Context())
		switch {
		case errors.Is(err, errScanBusy):
			writeError(w, http.StatusConflict, err.Error())
		case err != nil:
			writeError(w, http.StatusServiceUnavailable, err.Error())
		default:
			writeJSON(w, http.StatusOK, result)
		}
	}))
	mux.HandleFunc("PUT /api/devices/{mac}/alias", auth.protect(discovery.updateAlias))
	mux.HandleFunc("GET /api/network", auth.protect(func(w http.ResponseWriter, _ *http.Request) {
		addresses, err := manager.driver.addresses()
		if err != nil {
			writeError(w, http.StatusServiceUnavailable, "Wi-Fi interface is unavailable")
			return
		}
		change := manager.status()
		var lastChange *changeStatus
		if change.ID != "" {
			lastChange = &change
		}
		writeJSON(w, http.StatusOK, struct {
			Interface string         `json:"interface"`
			IPv4      []netip.Prefix `json:"ipv4"`
			Change    *changeStatus  `json:"change"`
		}{interfaceName, addresses, lastChange})
	}))
	mux.HandleFunc("POST /api/changes", auth.protect(func(w http.ResponseWriter, r *http.Request) {
		var settings ipv4Settings
		if status := decodeJSON(w, r, &settings); status != 0 {
			writeError(w, status, "invalid network settings")
			return
		}
		if err := settings.validate(); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		change, start, err := manager.prepare(settings)
		if err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		defer start()
		writeJSON(w, http.StatusAccepted, change)
		_ = http.NewResponseController(w).Flush()
	}))
	decisionHandler := func(state string) http.HandlerFunc {
		return auth.protect(func(w http.ResponseWriter, r *http.Request) {
			change, err := manager.decide(r.PathValue("id"), state)
			switch err {
			case errMissing:
				writeError(w, http.StatusNotFound, err.Error())
			case errNotReady:
				writeError(w, http.StatusConflict, err.Error())
			default:
				writeJSON(w, http.StatusAccepted, change)
			}
		})
	}
	mux.HandleFunc("POST /api/changes/{id}/confirm", decisionHandler(confirming))
	mux.HandleFunc("DELETE /api/changes/{id}", decisionHandler(cancelling))
	mountFrontend(mux)
	return http.NewCrossOriginProtection().Handler(mux)
}

func decodeJSON(w http.ResponseWriter, r *http.Request, destination any) int {
	contentType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if contentType != "application/json" {
		return http.StatusUnsupportedMediaType
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil || decoder.Decode(new(any)) != io.EOF {
		return http.StatusBadRequest
	}
	return 0
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func envOr(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
