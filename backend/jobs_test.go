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
	"testing/synctest"
	"time"
)

func TestDailyJobsClaimAndReleaseContainerIP(t *testing.T) {
	path := filepath.Join(t.TempDir(), "jobs.json")
	synctest.Test(t, func(t *testing.T) {
		home := netip.MustParsePrefix("192.168.5.66/24")
		target := netip.MustParsePrefix("192.168.5.80/24")
		host := &mockNetwork{active: home}
		container := &mockJobNetwork{}
		stop, cancel := context.WithCancel(t.Context())
		defer cancel()
		changes := &changeManager{driver: host, window: time.Second, stop: stop}
		deviceIP := netip.MustParseAddr("192.168.5.2")
		var lookupErr error
		var blockLookup, lookupCancelled bool
		lookup := func(ctx context.Context, mac string) (netip.Addr, error) {
			if mac != "02:00:00:00:ab:cd" {
				t.Errorf("lookup MAC = %q, want normalized device MAC", mac)
			}
			if blockLookup {
				<-ctx.Done()
				lookupCancelled = true
			}
			return deviceIP, lookupErr
		}
		jobs, err := openJobs(stop, container, lookup, path, home, time.UTC)
		if err != nil {
			t.Fatal(err)
		}
		go jobs.run()
		handler := api(changes, "wlan0", newAdminAuth("test-password", "test-token"), nil, jobs)
		request := func(method, path, body string, authorized bool, status int) jobsStatus {
			t.Helper()
			r := httptest.NewRequest(method, path, strings.NewReader(body))
			r.Header.Set("Content-Type", "application/json")
			if authorized {
				r.Header.Set("Authorization", "Bearer test-token")
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != status {
				t.Fatalf("%s %s returned %d, want %d. Body %s", method, path, w.Code, status, w.Body)
			}
			var result jobsStatus
			if status == http.StatusCreated || status == http.StatusOK {
				if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
					t.Fatal(err)
				}
			}
			return result
		}
		checkAddresses := func(want netip.Prefix) {
			t.Helper()
			address, err := container.current(t.Context())
			if err != nil || address.Address != want {
				t.Fatalf("container address = %s, err = %v, want %s", address.Address, err, want)
			}
			addresses, err := host.addresses()
			if err != nil || len(addresses) != 1 || addresses[0] != home {
				t.Fatalf("host addresses = %v, err = %v, want %s", addresses, err, home)
			}
		}
		at := func(hour, minute int) {
			t.Helper()
			year, month, day := time.Now().UTC().Date()
			time.Sleep(time.Until(time.Date(year, month, day, hour, minute, 0, 0, time.UTC)))
			synctest.Wait()
		}

		const schedule = `{"address":"192.168.5.80","start":"04:00","end":"07:00","enabled":true}`
		synctest.Wait()
		checkAddresses(netip.Prefix{})
		request(http.MethodPost, "/api/jobs", schedule, false, http.StatusUnauthorized)
		created := request(http.MethodPost, "/api/jobs", schedule, true, http.StatusCreated)
		if len(created.Jobs) != 1 || created.Home != home || created.Timezone != "UTC" {
			t.Fatalf("unexpected jobs: %+v", created)
		}
		request(http.MethodPost, "/api/jobs", schedule, true, http.StatusConflict)
		request(http.MethodPost, "/api/jobs", `{"address":"192.168.5.66","start":"00:00","end":"01:00","enabled":true}`, true, http.StatusBadRequest)
		request(http.MethodPost, "/api/jobs", `{"address":"192.168.6.80","start":"00:00","end":"01:00","enabled":true}`, true, http.StatusBadRequest)

		at(4, 0)
		checkAddresses(target)
		active := request(http.MethodGet, "/api/jobs", "", true, http.StatusOK)
		if active.ActiveJobID != created.Jobs[0].ID || active.Run.Applied != target {
			t.Fatalf("job did not report the container address: %+v", active)
		}
		request(http.MethodPost, "/api/changes", `{"mode":"static","address":"192.168.5.66/24"}`, true, http.StatusAccepted)
		synctest.Wait()
		checkAddresses(target)
		at(7, 0)
		checkAddresses(netip.Prefix{})
		released := request(http.MethodGet, "/api/jobs", "", true, http.StatusOK)
		if released.Run.Applied.IsValid() || released.ActiveJobID != "" {
			t.Fatalf("job remained active: %+v", released)
		}

		const overnight = `{"address":"192.168.5.80","start":"23:00","end":"05:00","enabled":true}`
		request(http.MethodPost, "/api/jobs", overnight, true, http.StatusConflict)
		jobPath := "/api/jobs/" + created.Jobs[0].ID
		const now = `{"address":"192.168.5.80","start":"07:00","end":"08:00","enabled":true}`
		request(http.MethodPut, jobPath, now, true, http.StatusOK)
		synctest.Wait()
		checkAddresses(target)
		request(http.MethodDelete, jobPath, "", true, http.StatusOK)
		synctest.Wait()
		checkAddresses(netip.Prefix{})

		const follow = `{"mode":"follow","mac":"02-00-00-00-AB-CD","start":"07:00","end":"07:02","enabled":true}`
		request(http.MethodPost, "/api/jobs", strings.Replace(follow, "02-00-00-00-AB-CD", "bad-mac", 1), true, http.StatusBadRequest)
		request(http.MethodPost, "/api/jobs", strings.Replace(follow, `"mode":"follow"`, `"mode":"follow","address":"192.168.5.80"`, 1), true, http.StatusBadRequest)
		created = request(http.MethodPost, "/api/jobs", follow, true, http.StatusCreated)
		if created.Jobs[0].MAC != "02:00:00:00:ab:cd" || created.Jobs[0].Address.IsValid() {
			t.Fatalf("unexpected follow job: %+v", created.Jobs[0])
		}
		synctest.Wait()
		checkAddresses(netip.PrefixFrom(deviceIP, home.Bits()))
		active = request(http.MethodGet, "/api/jobs", "", true, http.StatusOK)
		if active.Run.JobID != created.Jobs[0].ID || active.Run.Applied.Addr() != deviceIP {
			t.Fatalf("job did not report the followed address: %+v", active)
		}
		deviceIP = netip.MustParseAddr("192.168.5.3")
		time.Sleep(jobScanInterval)
		synctest.Wait()
		checkAddresses(netip.PrefixFrom(deviceIP, home.Bits()))

		lookupErr = errScanBusy
		time.Sleep(jobScanInterval)
		synctest.Wait()
		checkAddresses(netip.PrefixFrom(deviceIP, home.Bits()))
		lookupErr = errors.New("target is offline")
		time.Sleep(3 * time.Second)
		synctest.Wait()
		checkAddresses(netip.Prefix{})
		active = request(http.MethodGet, "/api/jobs", "", true, http.StatusOK)
		if active.Error != lookupErr.Error() {
			t.Fatalf("lookup error = %q, want %q", active.Error, lookupErr)
		}
		lookupErr = nil
		time.Sleep(jobScanInterval)
		synctest.Wait()
		checkAddresses(netip.PrefixFrom(deviceIP, home.Bits()))

		blockLookup = true
		time.Sleep(jobScanInterval)
		synctest.Wait()
		jobPath = "/api/jobs/" + created.Jobs[0].ID
		request(http.MethodPut, jobPath, strings.Replace(follow, "true", "false", 1), true, http.StatusOK)
		synctest.Wait()
		checkAddresses(netip.Prefix{})
		if !lookupCancelled {
			t.Fatal("pausing the job did not cancel the lookup")
		}

		blockLookup = false
		request(http.MethodPut, jobPath, follow, true, http.StatusOK)
		synctest.Wait()
		checkAddresses(netip.PrefixFrom(deviceIP, home.Bits()))
		at(7, 2)
		checkAddresses(netip.Prefix{})
		active = request(http.MethodGet, "/api/jobs", "", true, http.StatusOK)
		if active.ActiveJobID != "" || active.Run.Applied.IsValid() {
			t.Fatalf("follow job remained active after its window: %+v", active)
		}
	})
}

func TestContainerIPExpiresWithSchedulerStopped(t *testing.T) {
	path := filepath.Join(t.TempDir(), "jobs.json")
	synctest.Test(t, func(t *testing.T) {
		home := netip.MustParsePrefix("192.168.5.66/24")
		target := netip.MustParsePrefix("192.168.5.80/24")
		container := &mockJobNetwork{}
		stop, cancel := context.WithCancel(t.Context())
		defer cancel()
		jobs, err := openJobs(stop, container, nil, path, home, time.UTC)
		if err != nil {
			t.Fatal(err)
		}
		state := jobState{Jobs: []job{{ID: "overnight", jobInput: jobInput{
			Address: target.Addr(), Start: "23:30", End: "00:01", Enabled: true,
		}}}}
		if err := jobs.save(state); err != nil {
			t.Fatal(err)
		}
		go jobs.run()
		synctest.Wait()
		address, _ := container.current(t.Context())
		if address.Address != target || address.Until.Sub(time.Now()) != time.Minute {
			t.Fatalf("midnight assignment = %+v, want %s until 00:01", address, target)
		}
		cancel()
		synctest.Wait()
		time.Sleep(time.Minute)
		address, _ = container.current(t.Context())
		if address.Address.IsValid() {
			t.Fatalf("address still held with scheduler stopped: %+v", address)
		}

		reopened, err := openJobs(t.Context(), container, nil, path, home, time.UTC)
		if err != nil {
			t.Fatal(err)
		}
		actual, err := reopened.reconcile(&jobFollow{})
		if len(reopened.state.Jobs) != 1 || err != nil || actual.Applied.IsValid() {
			t.Fatalf("status after restart: address = %s, state = %+v, error = %v", actual, reopened.state, err)
		}
	})
}
