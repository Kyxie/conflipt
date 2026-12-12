package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"sync"
	"time"
)

const (
	jobSocket = "/run/conflipt-jobs/network.sock"
	jobLink   = "conflipt-job"
)

type jobAddress struct {
	Address netip.Prefix `json:"address,omitzero"`
	Until   time.Time    `json:"until,omitzero"`
}

type jobNetwork interface {
	current(context.Context) (jobAddress, error)
	claim(context.Context, jobAddress) error
	release(context.Context) error
}

type mockJobNetwork struct {
	address jobAddress
}

func (m *mockJobNetwork) current(_ context.Context) (jobAddress, error) {
	if !time.Now().Before(m.address.Until) {
		return jobAddress{}, nil
	}
	return m.address, nil
}

func (m *mockJobNetwork) claim(_ context.Context, address jobAddress) error {
	m.address = address
	return nil
}

func (m *mockJobNetwork) release(_ context.Context) error {
	m.address = jobAddress{}
	return nil
}

type jobLinkState struct {
	PID  int  `json:"pid"`
	Link bool `json:"link"`
	jobAddress
}

type ipvlanJobs struct {
	parent string
	client *http.Client
}

func newIPvlanJobs(parent string) *ipvlanJobs {
	dialer := &net.Dialer{}
	return &ipvlanJobs{parent: parent, client: &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", jobSocket)
		},
	}}}
}

func (n *ipvlanJobs) request(ctx context.Context, method string, address jobAddress) (jobLinkState, error) {
	var body io.Reader
	if method == http.MethodPut {
		payload, err := json.Marshal(address)
		if err != nil {
			return jobLinkState{}, err
		}
		body = bytes.NewReader(payload)
	}
	request, err := http.NewRequestWithContext(ctx, method, "http://job-network/", body)
	if err != nil {
		return jobLinkState{}, err
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := n.client.Do(request)
	if err != nil {
		return jobLinkState{}, errors.New("job network container is unavailable")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return jobLinkState{}, errors.New("job network container could not update its address")
	}
	var state jobLinkState
	if err := json.NewDecoder(response.Body).Decode(&state); err != nil {
		return jobLinkState{}, errors.New("job network container returned an invalid status")
	}
	return state, nil
}

func (n *ipvlanJobs) current(ctx context.Context) (jobAddress, error) {
	state, err := n.request(ctx, http.MethodGet, jobAddress{})
	return state.jobAddress, err
}

func (n *ipvlanJobs) claim(ctx context.Context, address jobAddress) error {
	state, err := n.request(ctx, http.MethodGet, jobAddress{})
	if err != nil {
		return err
	}
	if state.Address != address.Address {
		if err := n.probe(ctx, address.Address.Addr()); err != nil {
			return err
		}
	}
	if !state.Link {
		pid := strconv.Itoa(state.PID)
		current, currentErr := os.Stat("/proc/self/ns/net")
		target, targetErr := os.Stat("/proc/" + pid + "/ns/net")
		if currentErr != nil || targetErr != nil || os.SameFile(current, target) {
			return errors.New("could not verify the isolated job network namespace")
		}
		args := []string{"link", "add", "link", n.parent, "name", jobLink, "netns", pid, "type", "ipvlan", "mode", "l2"}
		if err := exec.CommandContext(ctx, "/sbin/ip", args...).Run(); err != nil {
			return errors.New("could not attach the IPvlan interface to the job container")
		}
	}
	_, err = n.request(ctx, http.MethodPut, address)
	return err
}

func (n *ipvlanJobs) release(ctx context.Context) error {
	_, err := n.request(ctx, http.MethodDelete, jobAddress{})
	return err
}

func (n *ipvlanJobs) probe(ctx context.Context, address netip.Addr) error {
	addresses, err := interfaceAddresses(n.parent)
	if err != nil {
		return errors.New("Wi-Fi interface is unavailable")
	}
	onSubnet := false
	for _, local := range addresses {
		if local.Addr() == address {
			return errors.New("target address is already assigned to the host")
		}
		onSubnet = onSubnet || (usableIPv4(local.Addr()) && local.Contains(address))
	}
	if !onSubnet {
		return errors.New("target address is outside the current Wi-Fi subnet")
	}
	output, err := exec.CommandContext(ctx, "arp-scan",
		"--interface="+n.parent, "--plain", "--quiet", "--arpspa=0.0.0.0",
		"--retry=3", "--timeout=600", address.String()).Output()
	if err != nil {
		return errors.New("could not check the target address for conflicts")
	}
	if len(bytes.TrimSpace(output)) > 0 {
		return errors.New("target address is already in use")
	}
	return nil
}

// The helper only configures its own IPvlan link. The address lifetime is
// enforced by the kernel even if the scheduler is stopped.
type jobNetworkHelper struct {
	mu      sync.Mutex
	address jobAddress
}

func (h *jobNetworkHelper) status() jobLinkState {
	state := jobLinkState{PID: os.Getpid()}
	addresses, err := interfaceAddresses(jobLink)
	if err == nil {
		state.Link = true
		if slices.Contains(addresses, h.address.Address) {
			state.jobAddress = h.address
		}
	}
	return state
}

func (h *jobNetworkHelper) serve(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if r.Method == http.MethodPut {
		var address jobAddress
		if code := decodeJSON(w, r, &address); code != 0 {
			writeError(w, code, "invalid job address")
			return
		}
		if err := h.claim(r.Context(), address); err != nil {
			writeError(w, http.StatusServiceUnavailable, "could not assign the job address")
			return
		}
	}
	if r.Method == http.MethodDelete && h.status().Link {
		if err := exec.CommandContext(r.Context(), "/sbin/ip", "link", "delete", "dev", jobLink).Run(); err != nil {
			writeError(w, http.StatusServiceUnavailable, "could not release the job address")
			return
		}
		h.address = jobAddress{}
	}
	writeJSON(w, http.StatusOK, h.status())
}

func (h *jobNetworkHelper) claim(ctx context.Context, address jobAddress) error {
	if err := (ipv4Settings{Mode: "static", Address: address.Address}).validate(); err != nil {
		return err
	}
	if h.status().jobAddress.Address.IsValid() && h.address.Address != address.Address {
		return errors.New("release the existing job address first")
	}
	if err := exec.CommandContext(ctx, "/sbin/ip", "link", "set", "dev", jobLink, "up").Run(); err != nil {
		return err
	}
	seconds := int(time.Until(address.Until) / time.Second)
	if seconds < 1 || seconds > 25*60*60 {
		return errors.New("invalid job address lifetime")
	}
	lifetime := strconv.Itoa(seconds)
	if err := exec.CommandContext(ctx, "/sbin/ip", "-4", "address", "replace", address.Address.String(),
		"dev", jobLink, "valid_lft", lifetime, "preferred_lft", lifetime).Run(); err != nil {
		return err
	}
	h.address = address
	return nil
}

func serveJobNetwork() {
	if err := os.Remove(jobSocket); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Fatal("could not clear job network socket")
	}
	listener, err := net.Listen("unix", jobSocket)
	if err != nil {
		log.Fatal("could not open job network socket")
	}
	defer listener.Close()
	if err := os.Chmod(jobSocket, 0600); err != nil {
		log.Fatal("could not protect job network socket")
	}
	helper := &jobNetworkHelper{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", helper.serve)
	mux.HandleFunc("PUT /{$}", helper.serve)
	mux.HandleFunc("DELETE /{$}", helper.serve)
	server := &http.Server{Handler: mux, ReadTimeout: 8 * time.Second, WriteTimeout: 8 * time.Second}
	if err := server.Serve(listener); err != nil {
		log.Fatal("job network container stopped serving")
	}
}
