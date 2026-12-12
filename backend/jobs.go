package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

type jobInput struct {
	Address netip.Addr `json:"address"`
	Start   string     `json:"start"`
	End     string     `json:"end"`
	Enabled bool       `json:"enabled"`
}

func (j jobInput) validate(home netip.Prefix) error {
	for _, value := range []string{j.Start, j.End} {
		clock, err := time.Parse("15:04", value)
		if err != nil || clock.Format("15:04") != value {
			return errors.New("start and end must use HH:MM in 24-hour time")
		}
	}
	if j.Start == j.End {
		return errors.New("start and end must be different")
	}
	if err := (ipv4Settings{Mode: "static", Address: netip.PrefixFrom(j.Address, home.Bits())}).validate(); err != nil {
		return err
	}
	if j.Address == home.Addr() {
		return errors.New("target address must be different from the home address")
	}
	if !home.Contains(j.Address) {
		return errors.New("target address must be on the home subnet")
	}
	return nil
}

func (j jobInput) contains(clock string) bool {
	if j.Start < j.End {
		return j.Start <= clock && clock < j.End
	}
	return j.Start <= clock || clock < j.End
}

type job struct {
	ID string `json:"id"`
	jobInput
}

type jobRun struct {
	Applied netip.Prefix `json:"applied"`
}

type jobState struct {
	Jobs []job `json:"jobs"`
}

type jobsStatus struct {
	Jobs        []job        `json:"jobs"`
	Home        netip.Prefix `json:"home"`
	Timezone    string       `json:"timezone"`
	ActiveJobID string       `json:"activeJobId,omitempty"`
	Run         jobRun       `json:"run,omitzero"`
	Error       string       `json:"error,omitempty"`
}

type jobManager struct {
	network  jobNetwork
	stop     context.Context
	path     string
	home     netip.Prefix
	location *time.Location
	wake     chan struct{}

	mu       sync.Mutex
	state    jobState
	runState jobRun
	message  string
}

func openJobs(stop context.Context, network jobNetwork, path string, home netip.Prefix, location *time.Location) (*jobManager, error) {
	state := jobState{Jobs: []job{}}
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return nil, err
	default:
		if err := json.Unmarshal(data, &state); err != nil {
			return nil, err
		}
	}
	return &jobManager{
		stop: stop, network: network, path: path, home: home, location: location,
		wake: make(chan struct{}, 1), state: state,
	}, nil
}

func (m *jobManager) save(state jobState) error {
	dir, err := os.Open(filepath.Dir(m.path))
	if err != nil {
		return err
	}
	defer dir.Close()
	file, err := os.CreateTemp(dir.Name(), ".jobs-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	err = json.NewEncoder(file).Encode(state)
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := os.Rename(file.Name(), m.path); err != nil {
		return err
	}
	m.state = state
	if err := dir.Sync(); err != nil {
		log.Print("could not sync jobs directory")
	}
	return nil
}

func (m *jobManager) active(now time.Time) job {
	clock := now.In(m.location).Format("15:04")
	for _, j := range m.state.Jobs {
		if j.Enabled && j.contains(clock) {
			return j
		}
	}
	return job{}
}

func (m *jobManager) snapshot() jobsStatus {
	return jobsStatus{
		Jobs: m.state.Jobs, Home: m.home, Timezone: m.location.String(),
		ActiveJobID: m.active(time.Now()).ID, Run: m.runState, Error: m.message,
	}
}

func (m *jobManager) register(mux *http.ServeMux, auth *adminAuth) {
	mux.HandleFunc("GET /api/jobs", auth.protect(func(w http.ResponseWriter, _ *http.Request) {
		m.mu.Lock()
		status := m.snapshot()
		m.mu.Unlock()
		writeJSON(w, http.StatusOK, status)
	}))
	mux.HandleFunc("POST /api/jobs", auth.protect(m.update))
	mux.HandleFunc("PUT /api/jobs/{id}", auth.protect(m.update))
	mux.HandleFunc("DELETE /api/jobs/{id}", auth.protect(m.update))
}

func (m *jobManager) update(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var input jobInput
	if r.Method != http.MethodDelete {
		if status := decodeJSON(w, r, &input); status != 0 {
			writeError(w, status, "invalid job")
			return
		}
		if err := input.validate(m.home); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	state := m.state
	state.Jobs = slices.Clone(state.Jobs)
	index := slices.IndexFunc(state.Jobs, func(j job) bool { return j.ID == id })
	if id != "" && index < 0 {
		writeError(w, http.StatusNotFound, "job was not found")
		return
	}
	for _, j := range state.Jobs {
		if id != j.ID && input.Enabled && j.Enabled &&
			(input.contains(j.Start) || j.contains(input.Start)) {
			writeError(w, http.StatusConflict, "enabled jobs must have separate time windows")
			return
		}
	}

	status := http.StatusOK
	switch r.Method {
	case http.MethodPost:
		var random [16]byte
		rand.Read(random[:])
		state.Jobs = append(state.Jobs, job{hex.EncodeToString(random[:]), input})
		status = http.StatusCreated
	case http.MethodPut:
		state.Jobs[index].jobInput = input
	case http.MethodDelete:
		state.Jobs = slices.Delete(state.Jobs, index, index+1)
	}
	if err := m.save(state); err != nil {
		writeError(w, http.StatusServiceUnavailable, "could not save jobs")
		return
	}
	writeJSON(w, status, m.snapshot())
	_ = http.NewResponseController(w).Flush()
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *jobManager) run() {
	delay := time.NewTimer(0)
	defer delay.Stop()
	for {
		select {
		case <-m.stop.Done():
			return
		case <-m.wake:
		case <-delay.C:
		}
		if m.stop.Err() != nil {
			return
		}
		address, err := m.reconcile()
		now := time.Now()
		interval := time.Until(now.Truncate(time.Second).Add(time.Second))
		m.mu.Lock()
		m.runState = jobRun{Applied: address}
		m.message = ""
		if err != nil {
			m.message = err.Error()
			interval = min(15*time.Second, time.Until(now.Truncate(time.Minute).Add(time.Minute)))
		}
		m.mu.Unlock()
		delay.Reset(interval)
	}
}

// Check the wall-clock window at each minute so DST transitions follow the schedule.
func (j jobInput) endOfWindow(now time.Time, location *time.Location) time.Time {
	end := now.Truncate(time.Minute).Add(time.Minute)
	for j.contains(end.In(location).Format("15:04")) {
		end = end.Add(time.Minute)
	}
	return end
}

func (m *jobManager) reconcile() (netip.Prefix, error) {
	now := time.Now()
	m.mu.Lock()
	active := m.active(now)
	m.mu.Unlock()

	ctx, cancel := context.WithTimeout(m.stop, 8*time.Second)
	defer cancel()
	current, err := m.network.current(ctx)
	if err != nil {
		return netip.Prefix{}, err
	}
	var expected netip.Prefix
	if active.ID != "" {
		expected = netip.PrefixFrom(active.Address, m.home.Bits())
	}
	if current.Address.IsValid() && current.Address != expected {
		if err := m.network.release(ctx); err != nil {
			return current.Address, err
		}
		current = jobAddress{}
	}
	if !expected.IsValid() {
		return netip.Prefix{}, nil
	}
	if err := active.validate(m.home); err != nil {
		return current.Address, err
	}

	until := active.endOfWindow(now, m.location)
	if current.Address == expected && current.Until.Equal(until) {
		return current.Address, nil
	}
	if time.Until(until) < time.Second {
		return current.Address, nil
	}
	if err := m.network.claim(ctx, jobAddress{Address: expected, Until: until}); err != nil {
		return current.Address, err
	}
	return expected, nil
}
