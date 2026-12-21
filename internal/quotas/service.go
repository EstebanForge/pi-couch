package quotas

import (
	"context"
	"net"
	"net/http"
	"sync"
	"time"
)

// quotaTTL caps how often providers are contacted: at most one fetch
// round per window regardless of who asks (scheduled, screen open or
// the refresh button), so the phone can never hammer provider APIs.
const quotaTTL = 10 * time.Minute

// ProviderInfo is one supported quota provider as exposed to the
// settings UI.
type ProviderInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type providerFetcher struct {
	idx  int
	id   string
	name string
	fn   func(*http.Client) ProviderQuota
}

// Service coordinates cached fetches across all quota providers.
type Service struct {
	client   *http.Client
	fetchers []providerFetcher
	mu       sync.Mutex
	cached   *QuotasSnapshot
	cachedAt time.Time
	pending  bool          // one background revalidate at a time
	ready    chan struct{} // closed once the first cold fetch lands
}

func defaultFetchers() []providerFetcher {
	return []providerFetcher{
		{0, "claude", "Claude", fetchClaudeQuota},
		{1, "codex", "Codex", fetchCodexQuota},
		{2, "copilot", "GitHub Copilot", fetchCopilotQuota},
		{3, "antigravity", "Antigravity", fetchAntigravityQuota},
		{4, "zai", "Zai GLM", fetchZaiQuota},
		{5, "minimax", "MiniMax", fetchMinimaxQuota},
		{6, "fireworks", "Fireworks Nexus", fetchFireworksQuota},
	}
}

// SupportedProviders lists the providers the quotas service knows how
// to fetch, in display order.
func SupportedProviders() []ProviderInfo {
	fs := defaultFetchers()
	out := make([]ProviderInfo, 0, len(fs))
	for _, f := range fs {
		out = append(out, ProviderInfo{ID: f.id, Name: f.name})
	}
	return out
}

func NewService() *Service {
	// tcp4: the box has no global IPv6 route, and chatgpt.com's CDN
	// serves AAAA records, so letting the dialer prefer v6 produced
	// instant "network is unreachable" failures on the Codex card.
	return &Service{
		client: &http.Client{
			Timeout: 20 * time.Second,
			Transport: &http.Transport{
				DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
					return (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext(ctx, "tcp4", addr)
				},
			},
		},
		fetchers: defaultFetchers(),
	}
}

// Get returns the snapshot. A fresh cache answers as-is; a stale one
// answers instantly with Refreshing set while a single background
// revalidate runs; a cold service fetches once, outside the lock, and
// concurrent cold callers wait on that same fetch instead of pinning
// the mutex through a full provider round.
func (s *Service) Get() QuotasSnapshot {
	s.mu.Lock()
	if s.cached != nil && time.Since(s.cachedAt) < quotaTTL {
		out := *s.cached
		s.mu.Unlock()
		return out
	}
	if s.cached != nil {
		if !s.pending {
			s.pending = true
			go s.revalidate()
		}
		out := *s.cached
		out.Refreshing = true
		s.mu.Unlock()
		return out
	}
	if s.ready == nil {
		s.ready = make(chan struct{})
		s.mu.Unlock()
		snap := s.fetch()
		s.mu.Lock()
		s.cached = &snap
		s.cachedAt = time.Now()
		close(s.ready)
		s.mu.Unlock()
		return snap
	}
	ready := s.ready
	s.mu.Unlock()
	<-ready
	return s.Get()
}

// revalidate swaps in a fresh snapshot off-request; the pending flag
// collapses concurrent stale hits into one provider round.
func (s *Service) revalidate() {
	snap := s.fetch()
	s.mu.Lock()
	s.cached = &snap
	s.cachedAt = time.Now()
	s.pending = false
	s.mu.Unlock()
}

// fetch runs all provider fetchers in parallel. Callers hold no lock:
// provider round trips must never block a Get.
func (s *Service) fetch() QuotasSnapshot {
	var wg sync.WaitGroup
	fetchers := s.fetchers
	if fetchers == nil {
		fetchers = defaultFetchers()
	}
	providers := make([]ProviderQuota, len(fetchers))

	wg.Add(len(fetchers))
	for _, f := range fetchers {
		go func(idx int, fn func(*http.Client) ProviderQuota) {
			defer wg.Done()
			providers[idx] = fn(s.client)
		}(f.idx, f.fn)
	}

	wg.Wait()

	return QuotasSnapshot{
		Providers: providers,
		UpdatedAt: time.Now(),
	}
}
