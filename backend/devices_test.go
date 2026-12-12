package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPasswordSessionAndDeviceDiscovery(t *testing.T) {
	driver := &mockNetwork{active: netip.MustParsePrefix("192.0.2.10/24")}
	manager := &changeManager{driver: driver, window: time.Minute, stop: context.Background()}
	handler := api(manager, "wlan0", newAdminAuth("123456", ""), &deviceDiscovery{network: driver, mock: true}, &jobManager{})
	request := func(method, path, body string, cookie *http.Cookie, origin string, expected int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != expected {
			t.Fatalf("%s %s returned %d, want %d", method, path, w.Code, expected)
		}
		return w
	}
	request(http.MethodPost, "/api/devices/scan", "", nil, "", http.StatusUnauthorized)
	request(http.MethodPost, "/api/login", `{"password":"wrong"}`, nil, "", http.StatusUnauthorized)
	login := request(http.MethodPost, "/api/login", `{"password":"123456"}`, nil, "", http.StatusNoContent)
	cookies := login.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatal("missing protected session cookie")
	}
	cookie := cookies[0]
	request(http.MethodPost, "/api/devices/scan", "", cookie, "http://other.example", http.StatusForbidden)
	response := request(http.MethodPost, "/api/devices/scan", "", cookie, "", http.StatusOK)
	var discovery discoveryResult
	if err := json.Unmarshal(response.Body.Bytes(), &discovery); err != nil {
		t.Fatal(err)
	}
	if len(discovery.Devices) != 3 || !discovery.Devices[2].Local || len(discovery.Subnets) != 1 {
		t.Fatalf("unexpected discovery result: %+v", discovery)
	}
	request(http.MethodPost, "/api/logout", "", cookie, "", http.StatusNoContent)
	request(http.MethodGet, "/api/session", "", cookie, "", http.StatusUnauthorized)
}

func TestDeviceAliasFollowsMACAcrossIPChangeAndRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "device-aliases.json")
	const token = "test-token"
	newHandler := func(address string) http.Handler {
		driver := &mockNetwork{active: netip.MustParsePrefix(address)}
		discovery := &deviceDiscovery{network: driver, mock: true}
		if err := discovery.aliases.load(path); err != nil {
			t.Fatal(err)
		}
		return api(&changeManager{driver: driver}, "wlan0", newAdminAuth("123456", token), discovery, &jobManager{})
	}
	handler := newHandler("192.0.2.10/24")
	request := func(method, path, body, bearer string, expected int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+bearer)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != expected {
			t.Fatalf("%s %s returned %d, want %d", method, path, w.Code, expected)
		}
		return w
	}
	checkScan := func(ip, alias string) {
		t.Helper()
		response := request(http.MethodPost, "/api/devices/scan", "", token, http.StatusOK)
		var result discoveryResult
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		foundLocal := false
		for _, device := range result.Devices {
			if device.Local {
				foundLocal = true
				if device.IP.String() != ip || device.Alias != alias {
					t.Fatalf("local device = %+v, want IP %s and alias %q", device, ip, alias)
				}
				continue
			}
			if device.Alias != "" {
				t.Fatalf("alias assigned to another MAC: %+v", device)
			}
		}
		if len(result.Devices) != 3 || !foundLocal {
			t.Fatalf("unexpected scan results: %+v", result.Devices)
		}
	}

	aliasPath := "/api/devices/02:00:00:00:00:10/alias"
	request(http.MethodPut, aliasPath, `{"alias":"Office"}`, "", http.StatusUnauthorized)
	request(http.MethodPut, "/api/devices/192.0.2.10/alias", `{"alias":"Office"}`, token, http.StatusBadRequest)
	request(http.MethodPut, "/api/devices/02-00-00-00-00-10/alias", `{"alias":"  办公室  "}`, token, http.StatusOK)
	checkScan("192.0.2.10", "办公室")
	handler = newHandler("192.0.2.1/24")
	checkScan("192.0.2.1", "办公室")
	request(http.MethodPut, aliasPath, `{}`, token, http.StatusBadRequest)
	checkScan("192.0.2.1", "办公室")
	request(http.MethodPut, aliasPath, `{"alias":"Office"}`, token, http.StatusOK)
	checkScan("192.0.2.1", "Office")
	request(http.MethodPut, aliasPath, `{"alias":""}`, token, http.StatusOK)
	handler = newHandler("192.0.2.1/24")
	checkScan("192.0.2.1", "")
}

func TestARPResultsUseOnlyConnectedSubnets(t *testing.T) {
	if _, err := discoverySubnets([]netip.Prefix{netip.MustParsePrefix("192.168.0.1/16")}); !errors.Is(err, errLargeScan) {
		t.Fatalf("oversized subnet returned %v", err)
	}
	subnets, err := discoverySubnets([]netip.Prefix{
		netip.MustParsePrefix("192.0.2.2/24"),
		netip.MustParsePrefix("192.0.2.3/24"),
	})
	if err != nil || len(subnets) != 1 || subnets[0].String() != "192.0.2.0/24" {
		t.Fatalf("unexpected discovery subnets: %v (%v)", subnets, err)
	}
	output := "192.0.2.1\t01:23:45:67:89:ab\tVendor\n" +
		"192.0.2.1\t02:23:45:67:89:ab\t(Unknown)\n" +
		"198.51.100.1\t01:23:45:67:89:ab\tOther subnet\n"
	devices := parseARPResults(output, subnets)
	if len(devices) != 2 || devices[0].Vendor != "Vendor" || devices[1].Vendor != "" {
		t.Fatalf("unexpected devices: %+v", devices)
	}
}
