package main

import (
	"encoding/json"
	"errors"
	"maps"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

type deviceAliases struct {
	path  string
	mu    sync.RWMutex
	names map[string]string
}

func (a *deviceAliases) load(path string) error {
	a.path = path
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(data, &a.names)
}

func (a *deviceAliases) apply(devices []lanDevice) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	for i := range devices {
		devices[i].Alias = a.names[devices[i].MAC]
	}
}

func (a *deviceAliases) set(mac, alias string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.names[mac] == alias {
		return nil
	}
	names := make(map[string]string, len(a.names)+1)
	maps.Copy(names, a.names)
	if alias == "" {
		delete(names, mac)
	} else {
		names[mac] = alias
	}
	if err := writeStateFile(a.path, names); err != nil {
		return err
	}
	a.names = names
	return nil
}

func (d *deviceDiscovery) updateAlias(w http.ResponseWriter, r *http.Request) {
	mac, err := net.ParseMAC(r.PathValue("mac"))
	if err != nil || len(mac) != 6 {
		writeError(w, http.StatusBadRequest, "invalid MAC address")
		return
	}
	var input struct {
		Alias *string `json:"alias"`
	}
	if status := decodeJSON(w, r, &input); status != 0 {
		writeError(w, status, "invalid device alias")
		return
	}
	if input.Alias == nil {
		writeError(w, http.StatusBadRequest, "alias is required")
		return
	}
	alias := strings.TrimSpace(*input.Alias)
	if utf8.RuneCountInString(alias) > 64 || strings.ContainsFunc(alias, unicode.IsControl) {
		writeError(w, http.StatusBadRequest, "alias must contain at most 64 characters and no control characters")
		return
	}
	if err := d.aliases.set(mac.String(), alias); err != nil {
		writeError(w, http.StatusServiceUnavailable, "could not save device alias")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"alias": alias})
}
