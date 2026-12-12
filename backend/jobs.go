package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	jobScanInterval     = 15 * time.Second
	jobAddressFreshness = 45 * time.Second
)

type jobInput struct {
	Mode    string     `json:"mode,omitempty"`
	Address netip.Addr `json:"address,omitzero"`
	MAC     string     `json:"mac,omitempty"`
	Start   string     `json:"start"`
	End     string     `json:"end"`
	Enabled bool       `json:"enabled"`
}

func (j *jobInput) validate(home netip.Prefix) error {
	for _, value := range []string{j.Start, j.End} {
		clock, err := time.Parse("15:04", value)
		if err != nil || clock.Format("15:04") != value {
			return errors.New("start and end must use HH:MM in 24-hour time")
		}
	}
	if j.Start == j.End {
		return errors.New("start and end must be different")
	}
	switch j.Mode {
	case "", "fixed":
		if j.MAC != "" {
			return errors.New("fixed jobs require an IPv4 address only")
		}
		j.Mode = "fixed"
		return validateJobAddress(j.Address, home)
	case "follow":
		if j.Address.IsValid() {
			return errors.New("follow jobs require a MAC address only")
		}
		mac, err := net.ParseMAC(strings.TrimSpace(j.MAC))
		if err != nil || len(mac) != 6 || mac[0]&1 != 0 || mac.String() == "00:00:00:00:00:00" {
			return errors.New("enter a valid device MAC address")
		}
		j.MAC = mac.String()
		return nil
	default:
		return errors.New("job mode must be fixed or follow")
	}
}

func validateJobAddress(address netip.Addr, home netip.Prefix) error {
	if err := (ipv4Settings{Mode: "static", Address: netip.PrefixFrom(address, home.Bits())}).validate(); err != nil {
		return err
	}
	if address == home.Addr() {
		return errors.New("target address must be different from the home address")
	}
	if !home.Contains(address) {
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
	JobID   string       `json:"jobId,omitempty"`
}

type jobLookup func(context.Context, string) (netip.Addr, error)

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
	lookup   jobLookup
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

func openJobs(stop context.Context, network jobNetwork, lookup jobLookup, path string, home netip.Prefix, location *time.Location) (*jobManager, error) {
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
		stop: stop, network: network, lookup: lookup, path: path, home: home, location: location,
		wake: make(chan struct{}, 1), state: state,
	}, nil
}

func (m *jobManager) save(state jobState) error {
	if err := writeStateFile(m.path, state); err != nil {
		return err
	}
	m.state = state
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
	var follow jobFollow
	defer follow.reset()
	for {
		select {
		case <-m.stop.Done():
			return
		case <-m.wake:
		case <-delay.C:
		case result := <-follow.results:
			follow.finish(result)
		}
		if m.stop.Err() != nil {
			return
		}
		run, err := m.reconcile(&follow)
		now := time.Now()
		interval := time.Until(now.Truncate(time.Second).Add(time.Second))
		m.mu.Lock()
		m.runState = run
		m.message = ""
		if err != nil {
			m.message = err.Error()
			if follow.job.ID == "" {
				interval = min(15*time.Second, time.Until(now.Truncate(time.Minute).Add(time.Minute)))
			}
		}
		m.mu.Unlock()
		delay.Reset(interval)
	}
}

type jobLookupResult struct {
	address netip.Addr
	err     error
}

// Lookups run separately so the scheduler can release an address during a scan.
type jobFollow struct {
	job        job
	windowEnd  time.Time
	results    <-chan jobLookupResult
	cancel     context.CancelFunc
	nextScan   time.Time
	freshUntil time.Time
	result     jobLookupResult
}

func (f *jobFollow) reset() {
	if f.cancel != nil {
		f.cancel()
	}
	*f = jobFollow{}
}

func (f *jobFollow) finish(result jobLookupResult) {
	f.cancel()
	f.cancel = nil
	f.results = nil
	now := time.Now()
	if errors.Is(result.err, errScanBusy) {
		f.nextScan = now.Add(3 * time.Second)
		if !f.result.address.IsValid() || !now.Before(f.freshUntil) {
			f.result = result
		}
		return
	}
	f.nextScan = now.Add(jobScanInterval)
	f.result = result
	f.freshUntil = now.Add(jobAddressFreshness)
}

func (m *jobManager) followAddress(f *jobFollow, active job, now, end time.Time) (netip.Addr, time.Time, error) {
	if f.job != active || !f.windowEnd.Equal(end) {
		f.reset()
		f.job, f.windowEnd = active, end
	}
	if m.lookup == nil {
		return netip.Addr{}, end, errors.New("device discovery is unavailable")
	}
	if f.results == nil && !now.Before(f.nextScan) {
		ctx, cancel := context.WithDeadline(m.stop, end)
		results := make(chan jobLookupResult, 1)
		f.results, f.cancel = results, cancel
		go func() {
			address, err := m.lookup(ctx, active.MAC)
			results <- jobLookupResult{address, err}
		}()
	}
	if f.result.err != nil || !now.Before(f.freshUntil) {
		return netip.Addr{}, end, f.result.err
	}
	until := end
	if f.freshUntil.Before(until) {
		until = f.freshUntil
	}
	return f.result.address, until, f.result.err
}

// Check the wall-clock window at each minute so DST transitions follow the schedule.
func (j jobInput) endOfWindow(now time.Time, location *time.Location) time.Time {
	end := now.Truncate(time.Minute).Add(time.Minute)
	for j.contains(end.In(location).Format("15:04")) {
		end = end.Add(time.Minute)
	}
	return end
}

func (m *jobManager) reconcile(follow *jobFollow) (jobRun, error) {
	now := time.Now()
	m.mu.Lock()
	active := m.active(now)
	m.mu.Unlock()

	var target netip.Addr
	var until time.Time
	var targetErr error
	if active.ID != "" {
		targetErr = active.validate(m.home)
		if targetErr == nil {
			until = active.endOfWindow(now, m.location)
			target = active.Address
			if active.Mode == "follow" {
				target, until, targetErr = m.followAddress(follow, active, now, until)
				if targetErr == nil && target.IsValid() {
					targetErr = validateJobAddress(target, m.home)
				}
			}
		}
	}
	if active.Mode != "follow" || active != follow.job {
		follow.reset()
	}
	var expected netip.Prefix
	if targetErr == nil {
		expected = netip.PrefixFrom(target, m.home.Bits())
	}

	ctx, cancel := context.WithTimeout(m.stop, 8*time.Second)
	defer cancel()
	current, err := m.network.current(ctx)
	if err != nil {
		return jobRun{}, err
	}
	if current.Address.IsValid() && current.Address != expected {
		if err := m.network.release(ctx); err != nil {
			return jobRun{Applied: current.Address}, err
		}
		current = jobAddress{}
	}
	if !expected.IsValid() {
		return jobRun{}, targetErr
	}

	run := jobRun{Applied: expected, JobID: active.ID}
	if current.Address == expected && current.Until.Equal(until) {
		return run, nil
	}
	if time.Until(until) < time.Second {
		return jobRun{Applied: current.Address}, nil
	}
	if err := m.network.claim(ctx, jobAddress{Address: expected, Until: until}); err != nil {
		return jobRun{Applied: current.Address}, err
	}
	return run, nil
}
