package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"
	"time"
)

const (
	preparing   = "preparing"
	awaiting    = "awaiting_confirmation"
	confirming  = "confirming"
	cancelling  = "cancelling"
	confirmed   = "confirmed"
	cancelled   = "cancelled"
	expired     = "expired"
	failed      = "failed"
	hostTimeout = 120 * time.Second
	finishLimit = 20 * time.Second
)

var (
	errBusy     = errors.New("a network change is already in progress")
	errMissing  = errors.New("network change was not found")
	errNotReady = errors.New("network change is not accepting a decision")
)

type changeStatus struct {
	ID       string       `json:"id"`
	State    string       `json:"state"`
	Settings ipv4Settings `json:"settings"`
	Deadline time.Time    `json:"deadline,omitzero"`
	Error    string       `json:"error,omitempty"`
}

type changeManager struct {
	driver networkDriver
	window time.Duration
	stop   context.Context

	mu       sync.Mutex
	latest   changeStatus
	decision chan struct{}
	work     sync.WaitGroup
}

func (m *changeManager) status() changeStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.latest
}

func (m *changeManager) prepare(settings ipv4Settings) (changeStatus, func(), error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.decision != nil || m.stop.Err() != nil {
		return changeStatus{}, nil, errBusy
	}
	id := make([]byte, 16)
	rand.Read(id)
	m.latest = changeStatus{ID: hex.EncodeToString(id), State: preparing, Settings: settings}
	decision := make(chan struct{})
	m.decision = decision
	m.work.Add(1)
	return m.latest, func() { go m.run(settings, decision) }, nil
}

func (m *changeManager) decide(id, decision string) (changeStatus, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if id != m.latest.ID {
		return changeStatus{}, errMissing
	}
	if m.latest.State != awaiting || !time.Now().Before(m.latest.Deadline) {
		return changeStatus{}, errNotReady
	}
	m.latest.State = decision
	close(m.decision)
	return m.latest, nil
}

func (m *changeManager) run(settings ipv4Settings, decision <-chan struct{}) {
	defer m.work.Done()
	deadline := time.Now().Add(m.window)
	ctx, cancel := context.WithTimeout(context.Background(), hostTimeout+10*time.Second)
	trial, err := m.driver.try(ctx, settings, hostTimeout)
	cancel()
	if err != nil {
		message := "could not start the network trial"
		if errors.Is(err, errWifiDefinition) {
			message = errWifiDefinition.Error()
		}
		m.complete(failed, message)
		return
	}

	m.mu.Lock()
	m.latest.State = awaiting
	m.latest.Deadline = deadline
	m.mu.Unlock()
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	select {
	case <-decision:
	case <-timer.C:
	case <-m.stop.Done():
	}

	m.mu.Lock()
	state := m.latest.State
	if state == awaiting || !time.Now().Before(deadline) {
		m.latest.State = cancelling
		state = expired
	}
	m.mu.Unlock()

	ctx, cancel = context.WithTimeout(context.Background(), finishLimit)
	defer cancel()
	if state == confirming {
		if err := trial.confirm(ctx); err != nil {
			m.complete(failed, "could not confirm the network change; check the current address")
			return
		}
		m.complete(confirmed, "")
		return
	}
	if err := trial.cancel(ctx); err != nil {
		m.complete(failed, "could not verify rollback; check the current address")
		return
	}
	if state == expired {
		m.complete(expired, "")
		return
	}
	m.complete(cancelled, "")
}

func (m *changeManager) complete(state, message string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.latest.State = state
	m.latest.Error = message
	m.decision = nil
}
