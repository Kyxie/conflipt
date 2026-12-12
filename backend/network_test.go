package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"go.yaml.in/yaml/v3"
)

func TestWiFiPatchPreservesIPv6AndNonDefaultRoutes(t *testing.T) {
	config := `
network:
  wifis:
    wlan0:
      dhcp4: true
      dhcp6: true
      addresses:
        - 192.168.1.20/24
        - "fd00::20/64": {lifetime: 0}
      gateway4: 192.168.1.1
      nameservers:
        addresses: [192.168.1.1, "fd00::1"]
        search: [example.test]
      routes:
        - {to: default, via: 192.168.1.1}
        - {to: default, via: "fd00::1"}
        - {to: 10.0.0.0/8, via: 192.168.1.2}
      access-points:
        Example: {}
`
	reset, update, err := wifiPatches(config, "wlan0", ipv4Settings{
		Mode:    "static",
		Address: netip.MustParsePrefix("192.168.1.30/24"),
		Gateway: netip.MustParseAddr("192.168.1.254"),
		DNS:     []netip.Addr{netip.MustParseAddr("192.168.1.254")},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"addresses", "routes", "gateway4"} {
		if value, ok := reset[key]; !ok || value != nil {
			t.Errorf("reset[%q] = %v, want explicit null", key, value)
		}
	}
	encoded, err := yaml.Marshal(update)
	if err != nil {
		t.Fatal(err)
	}
	patch := string(encoded)
	for _, value := range []string{"fd00::20/64", "lifetime: 0", "192.168.1.30/24", "fd00::1", "10.0.0.0/8", "192.168.1.254"} {
		if !strings.Contains(patch, value) {
			t.Errorf("update must contain %q", value)
		}
	}
	for _, value := range []string{"192.168.1.20/24", "192.168.1.1", "access-points", "dhcp6", "search"} {
		if strings.Contains(patch, value) {
			t.Errorf("update must omit %q", value)
		}
	}
}

func TestNetworkChangeAPI(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		stop, cancel := context.WithCancel(t.Context())
		defer cancel()
		initial := netip.MustParsePrefix("192.0.2.10/24")
		driver := &mockNetwork{active: initial}
		manager := &changeManager{driver: driver, window: 10 * time.Second, stop: stop}
		handler := api(manager, "wlan0", newAdminAuth("test-password", "test-token"), &deviceDiscovery{network: driver, mock: true}, &jobManager{})
		request := func(method, path, body string, authorized bool, want int) *httptest.ResponseRecorder {
			t.Helper()
			r := httptest.NewRequest(method, path, strings.NewReader(body))
			r.Header.Set("Content-Type", "application/json")
			if authorized {
				r.Header.Set("Authorization", "Bearer test-token")
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != want {
				t.Fatalf("%s %s returned %d, want %d. Body %s", method, path, w.Code, want, w.Body)
			}
			return w
		}
		start := func(body string) string {
			t.Helper()
			w := request(http.MethodPost, "/api/changes", body, true, http.StatusAccepted)
			var change changeStatus
			if err := json.Unmarshal(w.Body.Bytes(), &change); err != nil || change.State != preparing || change.ID == "" {
				t.Fatalf("invalid initial change response: %s", w.Body)
			}
			synctest.Wait()
			return "/api/changes/" + change.ID
		}
		verify := func(state string, address netip.Prefix) {
			t.Helper()
			w := request(http.MethodGet, "/api/network", "", true, http.StatusOK)
			var snapshot struct {
				IPv4   []netip.Prefix
				Change changeStatus
			}
			if err := json.Unmarshal(w.Body.Bytes(), &snapshot); err != nil || len(snapshot.IPv4) != 1 ||
				snapshot.IPv4[0] != address || snapshot.Change.State != state {
				t.Fatalf("expected state %s and IP %s, got %s", state, address, w.Body)
			}
		}

		const static = `{"mode":"static","address":"192.0.2.30/24","gateway":"192.0.2.1"}`
		const dhcp = `{"mode":"dhcp"}`
		changed := netip.MustParsePrefix("192.0.2.30/24")
		request(http.MethodPost, "/api/changes", static, false, http.StatusUnauthorized)
		request(http.MethodPost, "/api/changes", `{"mode":"static","address":"192.0.2.255/24"}`, true, http.StatusBadRequest)
		path := start(static)
		verify(awaiting, changed)
		request(http.MethodPost, "/api/changes", dhcp, true, http.StatusConflict)
		request(http.MethodDelete, path, "", true, http.StatusAccepted)
		synctest.Wait()
		verify(cancelled, initial)

		path = start(static)
		request(http.MethodPost, path+"/confirm", "", true, http.StatusAccepted)
		synctest.Wait()
		verify(confirmed, changed)

		path = start(dhcp)
		verify(awaiting, netip.MustParsePrefix("192.0.2.20/24"))
		time.Sleep(11 * time.Second)
		synctest.Wait()
		verify(expired, changed)
		request(http.MethodPost, path+"/confirm", "", true, http.StatusConflict)
	})
}
