package quotas

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

// offlineRT fails every provider request instantly, so tests exercise
// cache semantics without touching real provider endpoints.
type offlineRT struct{}

func (offlineRT) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("offline")
}

func newTestService() *Service {
	svc := NewService()
	svc.client = &http.Client{Transport: offlineRT{}}
	// The Antigravity and Fireworks fetchers shell out to local CLIs,
	// which work on this box — stub them so tests stay offline and instant.
	stub := svc.fetchers
	for i := range stub {
		switch stub[i].idx {
		case 3:
			stub[i].fn = func(*http.Client) ProviderQuota {
				return ProviderQuota{ID: "antigravity", Name: "Antigravity"}
			}
		case 6:
			stub[i].fn = func(*http.Client) ProviderQuota {
				return ProviderQuota{ID: "fireworks", Name: "Fireworks Nexus"}
			}
		}
	}
	svc.fetchers = stub
	return svc
}

func TestQuotaTTLIsTenMinutes(t *testing.T) {
	if quotaTTL != 10*time.Minute {
		t.Fatalf("quotaTTL = %s, want 10m (provider-request cap)", quotaTTL)
	}
}

func TestServiceServesFreshCacheRegardlessOfForce(t *testing.T) {
	svc := newTestService()
	snap1 := svc.Get()
	snap2 := svc.Get()
	if snap1.UpdatedAt != snap2.UpdatedAt {
		t.Fatal("fresh cache was refetched inside the TTL")
	}
}

func TestServiceStaleServesSnapshotAndRevalidates(t *testing.T) {
	svc := newTestService()
	snap1 := svc.Get()

	svc.mu.Lock()
	svc.cachedAt = time.Now().Add(-11 * time.Minute)
	svc.mu.Unlock()

	stale := svc.Get()
	if stale.UpdatedAt != snap1.UpdatedAt {
		t.Fatal("stale serve should return the cached snapshot instantly")
	}
	if !stale.Refreshing {
		t.Fatal("stale serve must set Refreshing so the client can hint")
	}

	// The background revalidate completes fast on the offline
	// transport; a follow-up Get must see fresh data without it.
	deadline := time.Now().Add(3 * time.Second)
	for {
		next := svc.Get()
		if !next.Refreshing && next.UpdatedAt != snap1.UpdatedAt {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("background revalidate never landed a fresh snapshot")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestServiceStaleSingleFlight(t *testing.T) {
	svc := newTestService()
	svc.Get()

	svc.mu.Lock()
	svc.cachedAt = time.Now().Add(-11 * time.Minute)
	svc.mu.Unlock()

	svc.Get()
	svc.Get()
	if svc.pending == false {
		t.Fatal("pending flag should hold across concurrent stale hits")
	}
	svc.mu.Lock()
	svc.pending = false // let the test exit without waiting on the goroutine
	svc.mu.Unlock()
}

// Concurrent cold callers share the first fetch: the provider round
// runs once, everyone gets the same snapshot, and nothing deadlocks.
func TestServiceColdSingleFlight(t *testing.T) {
	svc := newTestService()
	var rounds atomic.Int32
	stub := svc.fetchers
	for i := range stub {
		fn := stub[i].fn
		stub[i].fn = func(c *http.Client) ProviderQuota {
			rounds.Add(1)
			time.Sleep(50 * time.Millisecond)
			return fn(c)
		}
	}
	svc.fetchers = stub

	const n = 8
	start := make(chan struct{})
	results := make(chan QuotasSnapshot, n)
	for i := 0; i < n; i++ {
		go func() {
			<-start
			results <- svc.Get()
		}()
	}
	close(start)

	var first QuotasSnapshot
	for i := 0; i < n; i++ {
		select {
		case snap := <-results:
			if i == 0 {
				first = snap
			} else if snap.UpdatedAt != first.UpdatedAt {
				t.Fatal("cold callers got different snapshots")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("cold Get deadlocked")
		}
	}
	if got := rounds.Load(); got != int32(len(stub)) {
		t.Fatalf("provider fns ran %d times, want %d (one round)", got, len(stub))
	}
}

// chatgpt.com's usage endpoint measured ~6.8s cold from this box
// (2026-11-28) and flaked past the old 10s client timeout on the
// phone's Codex card; 20s keeps the worst case covered while the
// snapshot still serves stale data instantly.
func TestClientTimeoutCoversSlowCodex(t *testing.T) {
	s := NewService()
	if s.client.Timeout != 20*time.Second {
		t.Fatalf("client timeout = %s, want 20s", s.client.Timeout)
	}
}

// The service transport forces tcp4 (no global v6 route on the host;
// CDNs with AAAA records otherwise win the address sort and fail
// instantly). A v6-only listener is reachable for a default dialer
// but must be unreachable through the service transport.
func TestServiceTransportForcesTCP4(t *testing.T) {
	ln, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skipf("no v6 loopback: %v", err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()

	tr := NewService().client.Transport.(*http.Transport)
	defaultDial := &net.Dialer{Timeout: 2 * time.Second}
	if _, err := defaultDial.Dial("tcp", ln.Addr().String()); err != nil {
		t.Fatalf("control: default dialer should reach the v6 listener: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := tr.DialContext(ctx, "tcp", ln.Addr().String()); err == nil {
		t.Fatal("service transport dialed v6; want tcp4 forcing")
	}
}
