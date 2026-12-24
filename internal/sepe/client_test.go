package sepe

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestValidateLoopbackBaseURL(t *testing.T) {
	ok := []struct {
		in   string
		want string
	}{
		{"http://127.0.0.1:8080", "http://127.0.0.1:8080"},
		{"http://localhost:9999/", "http://localhost:9999"},
		{"http://LOCALHOST:8080", "http://localhost:8080"},
		{"HTTPS://LocalHost", "https://localhost"},
		{"http://[::1]:8080", "http://[::1]:8080"},
		{"http://[::1]", "http://[::1]"},
		{"  http://127.0.0.1:1  ", "http://127.0.0.1:1"},
	}
	for _, tc := range ok {
		got, err := ValidateLoopbackBaseURL(tc.in)
		if err != nil {
			t.Fatalf("ValidateLoopbackBaseURL(%q) error: %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("ValidateLoopbackBaseURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	bad := []string{
		"",
		"   \t ",
		"https://sede.sepe.gob.es",
		"https://evil.example.com",
		"http://localhost.evil.com:8080",
		"http://127.0.0.2:8080",
		"http://10.0.0.1:8080",
		"http://localhost:8080/path",
		"http://localhost:8080?x=1",
		"http://localhost:8080#frag",
		"http://user:pass@localhost:8080",
		"ftp://localhost:8080",
		"http://localhost:",
		"http://localhost:99999",
		"http://localhost:abc",
		"http://::1:8080",
		"http://[fe80::1%25eth0]:8080",
		"http://localhost\x1b:8080",
		"http://localhost\u202e:8080",
	}
	for _, in := range bad {
		if got, err := ValidateLoopbackBaseURL(in); err == nil {
			t.Fatalf("ValidateLoopbackBaseURL(%q) = %q, want error", in, got)
		}
	}
}

func TestClientDefaultsMatchHardeningContract(t *testing.T) {
	c := NewClient()
	if c.cacheTTL != 30*time.Minute {
		t.Fatalf("cache TTL = %v", c.cacheTTL)
	}
	if c.cacheMaxItems != 6 {
		t.Fatalf("cache max entries = %d", c.cacheMaxItems)
	}
	if c.cacheMaxBytes != 48<<20 {
		t.Fatalf("cache max bytes = %d", c.cacheMaxBytes)
	}
	if maxBodyBytes != 32<<20 {
		t.Fatalf("body cap = %d", maxBodyBytes)
	}
	if userAgent != "sepe-cli/0.1 (+https://github.com/AbrahamCete/sepe-cli)" {
		t.Fatalf("user agent = %q", userAgent)
	}
	if c.IsLoopbackOverride() {
		t.Fatalf("default client must not be a loopback override")
	}
	if c.BaseURL() != DefaultBaseURL {
		t.Fatalf("base url = %q", c.BaseURL())
	}
}

func TestClientHonestUserAgentNoCookiesAndLoopback(t *testing.T) {
	var mu sync.Mutex
	var requests []*http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r.Clone(context.Background()))
		mu.Unlock()
		http.SetCookie(w, &http.Cookie{Name: "JSESSIONID", Value: "secret"})
		w.Header().Set("Content-Type", "text/csv;charset=UTF-8")
		_, _ = w.Write(paroFixture())
	}))
	defer srv.Close()

	c := NewClient(WithBaseURL(srv.URL))
	res, err := c.QueryParo(context.Background(), SearchFilter{Year: 2026})
	if err != nil {
		t.Fatalf("QueryParo: %v", err)
	}
	if len(res.Rows) != 4 {
		t.Fatalf("rows = %d", len(res.Rows))
	}
	if !res.LoopbackOverride || !c.IsLoopbackOverride() {
		t.Fatalf("loopback override not reported")
	}
	wantURL := srv.URL + DatasetPathPrefix + "Paro_por_municipios_2026_csv.csv"
	if res.Source.DatasetURL != wantURL {
		t.Fatalf("dataset_url = %q, want %q", res.Source.DatasetURL, wantURL)
	}
	if res.Source.License != "CC-BY 4.0" || res.Source.LicenseURL == "" || res.Source.Attribution != Attribution {
		t.Fatalf("source attribution = %+v", res.Source)
	}
	// Second query is a cache hit: no additional HTTP request, still no cookie jar.
	if _, err := c.QueryParo(context.Background(), SearchFilter{Year: 2026, Mes: "enero"}); err != nil {
		t.Fatalf("second QueryParo: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(requests) != 1 {
		t.Fatalf("requests = %d, want 1 (cache hit expected)", len(requests))
	}
	r := requests[0]
	if r.Header.Get("User-Agent") != userAgent {
		t.Fatalf("User-Agent = %q", r.Header.Get("User-Agent"))
	}
	if r.Header.Get("Cookie") != "" {
		t.Fatalf("client sent cookies: %q", r.Header.Get("Cookie"))
	}
	if r.Method != http.MethodGet {
		t.Fatalf("method = %s", r.Method)
	}
	if r.URL.EscapedPath() != DatasetPathPrefix+"Paro_por_municipios_2026_csv.csv" {
		t.Fatalf("path = %q", r.URL.EscapedPath())
	}
	if r.URL.RawQuery != "" {
		t.Fatalf("query = %q", r.URL.RawQuery)
	}
}

func TestClientSingleflightSharesOutcome(t *testing.T) {
	var hits atomic.Int32
	gate := make(chan struct{})
	var arrived atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if arrived.Add(1) == 1 {
			<-gate
		}
		_, _ = w.Write(paroFixture())
	}))
	defer srv.Close()

	c := NewClient(WithBaseURL(srv.URL))
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, errs[idx] = c.QueryParo(context.Background(), SearchFilter{Year: 2026})
		}(i)
	}
	// Let both callers reach acquireOrWait, then release the single shared fetch.
	time.Sleep(50 * time.Millisecond)
	close(gate)
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("caller %d error: %v", i, err)
		}
	}
	if hits.Load() != 1 {
		t.Fatalf("HTTP hits = %d, want 1 (singleflight)", hits.Load())
	}
}

func TestClientErrorsAreNotCached(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		_, _ = w.Write(paroFixture())
	}))
	defer srv.Close()

	c := NewClient(WithBaseURL(srv.URL), WithRetryDelay(0))
	if _, err := c.QueryParo(context.Background(), SearchFilter{Year: 2026}); err == nil {
		t.Fatalf("expected first call to fail")
	}
	if _, err := c.QueryParo(context.Background(), SearchFilter{Year: 2026}); err != nil {
		t.Fatalf("second call should succeed, got %v", err)
	}
	if hits.Load() != 2 {
		t.Fatalf("hits = %d, want 2", hits.Load())
	}
}

func TestClientCanceledOwnerIsNotCached(t *testing.T) {
	var hits atomic.Int32
	started := make(chan struct{}, 4)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		_, _ = w.Write(paroFixture())
	}))
	defer srv.Close()
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()

	c := NewClient(WithBaseURL(srv.URL), WithRetryDelay(0))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := c.QueryParo(ctx, SearchFilter{Year: 2026})
		done <- err
	}()
	<-started
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled caller error = %v, want context.Canceled", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("hits after cancel = %d", hits.Load())
	}
	unblock()
	// A fresh request must not reuse the canceled fetch, and must succeed.
	if _, err := c.QueryParo(context.Background(), SearchFilter{Year: 2026}); err != nil {
		t.Fatalf("follow-up query error: %v", err)
	}
	if hits.Load() != 2 {
		t.Fatalf("hits after follow-up = %d, want 2", hits.Load())
	}
}

func TestClientCacheTTLAndEntryLimits(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = w.Write(paroFixture())
	}))
	defer srv.Close()

	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	var clockMu sync.Mutex
	current := now
	nowFn := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return current
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		current = current.Add(d)
		clockMu.Unlock()
	}

	c := NewClient(WithBaseURL(srv.URL), WithNowFunc(nowFn), WithRetryDelay(0))
	q := func() {
		t.Helper()
		if _, err := c.QueryParo(context.Background(), SearchFilter{Year: 2026}); err != nil {
			t.Fatalf("query: %v", err)
		}
	}
	q()
	q()
	if hits.Load() != 1 {
		t.Fatalf("hits = %d, want 1 within TTL", hits.Load())
	}
	advance(29 * time.Minute)
	q()
	if hits.Load() != 1 {
		t.Fatalf("hits = %d, want 1 at 29 minutes", hits.Load())
	}
	advance(2 * time.Minute)
	q()
	if hits.Load() != 2 {
		t.Fatalf("hits = %d, want 2 after TTL expiry", hits.Load())
	}

	// Entry count cap evicts the least recently used dataset/year.
	c2 := NewClient(WithCacheLimits(1, 48<<20), WithNowFunc(nowFn))
	body := paroFixture()
	keyA := "A"
	keyB := "B"
	c2.cache.mu.Lock()
	if !c2.cache.putLocked(keyA, body, now) || !c2.cache.putLocked(keyB, body, now) {
		c2.cache.mu.Unlock()
		t.Fatalf("putLocked failed")
	}
	if len(c2.cache.entries) != 1 {
		c2.cache.mu.Unlock()
		t.Fatalf("entries = %d, want 1 after eviction", len(c2.cache.entries))
	}
	if _, ok := c2.cache.entries[keyB]; !ok {
		c2.cache.mu.Unlock()
		t.Fatalf("newest entry was evicted")
	}
	c2.cache.mu.Unlock()

	// Entries larger than the byte cap are never cached.
	var hits3 atomic.Int32
	srv3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits3.Add(1)
		_, _ = w.Write(paroFixture())
	}))
	defer srv3.Close()
	c3 := NewClient(WithBaseURL(srv3.URL), WithCacheLimits(6, 10), WithRetryDelay(0))
	for i := 0; i < 2; i++ {
		if _, err := c3.QueryParo(context.Background(), SearchFilter{Year: 2026}); err != nil {
			t.Fatalf("query %d: %v", i, err)
		}
	}
	if hits3.Load() != 2 {
		t.Fatalf("oversized cache entries were cached: hits=%d", hits3.Load())
	}
}

func TestClientRetryPolicy(t *testing.T) {
	type retryCase struct {
		name         string
		handler      http.HandlerFunc
		wantAttempts int32
		wantErr      string
		wantSleep    []time.Duration
	}

	cases := []retryCase{
		{
			name: "403 never retried",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusForbidden)
			},
			wantAttempts: 1, wantErr: "HTTP 403",
		},
		{
			name: "429 never retried and flagged blocked",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Retry-After", "3")
				w.WriteHeader(http.StatusTooManyRequests)
			},
			wantAttempts: 1, wantErr: "HTTP 429",
		},
		{
			name: "404 never retried",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusNotFound)
			},
			wantAttempts: 1, wantErr: "not found",
		},
		{
			name: "500 never retried",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusInternalServerError)
			},
			wantAttempts: 1, wantErr: "HTTP 500",
		},
		{
			name: "502 never retried",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusBadGateway)
			},
			wantAttempts: 1, wantErr: "HTTP 502",
		},
		{
			name: "504 never retried",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusGatewayTimeout)
			},
			wantAttempts: 1, wantErr: "HTTP 504",
		},
		{
			name: "503 without Retry-After retried once",
			handler: func(w http.ResponseWriter, r *http.Request) {
				// handler swapped below
			},
			wantAttempts: 2, wantErr: "HTTP 503",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var attempts atomic.Int32
			var sleeps []time.Duration
			handler := tc.handler
			if tc.name == "503 without Retry-After retried once" {
				handler = func(w http.ResponseWriter, r *http.Request) {
					attempts.Add(1)
					w.WriteHeader(http.StatusServiceUnavailable)
				}
			} else {
				inner := handler
				handler = func(w http.ResponseWriter, r *http.Request) {
					attempts.Add(1)
					inner(w, r)
				}
			}
			srv := httptest.NewServer(handler)
			defer srv.Close()
			c := NewClient(WithBaseURL(srv.URL), WithSleepFunc(func(ctx context.Context, d time.Duration) error {
				sleeps = append(sleeps, d)
				return nil
			}))
			_, err := c.QueryParo(context.Background(), SearchFilter{Year: 2026})
			if err == nil {
				t.Fatalf("expected error")
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %q, want contains %q", err.Error(), tc.wantErr)
			}
			if attempts.Load() != tc.wantAttempts {
				t.Fatalf("attempts = %d, want %d", attempts.Load(), tc.wantAttempts)
			}
			if tc.name == "403 never retried" {
				var ue *UpstreamError
				if !errors.As(err, &ue) || ue.StatusCode != 403 {
					t.Fatalf("expected 403 UpstreamError, got %v", err)
				}
			}
			if tc.name == "429 never retried and flagged blocked" {
				var ue *UpstreamError
				if !errors.As(err, &ue) || !ue.Blocked || ue.StatusCode != 429 || ue.RetryAfter != "3" {
					t.Fatalf("expected blocked 429 UpstreamError with Retry-After, got %+v", ue)
				}
			}
			if tc.name == "404 never retried" {
				var nf *NotFoundError
				if !errors.As(err, &nf) {
					t.Fatalf("expected NotFoundError, got %T", err)
				}
				if c.IsLoopbackOverride() != true {
					t.Fatalf("expected loopback client")
				}
			}
			if tc.name == "503 without Retry-After retried once" {
				if len(sleeps) != 1 {
					t.Fatalf("sleeps = %v, want one bounded retry delay", sleeps)
				}
			}
		})
	}
}

func TestClient503RetryAfterStrictParsing(t *testing.T) {
	cases := []struct {
		name         string
		headers      []string
		wantAttempts int32
		wantErr      bool
		wantSleep    time.Duration
	}{
		{"absent header retries with default delay", nil, 2, false, defaultRetryDelay},
		{"numeric 2s retries after 2s", []string{"2"}, 2, false, 2 * time.Second},
		{"numeric 0s retries immediately", []string{"0"}, 2, false, 0},
		{"numeric 5s retries at the limit", []string{"5"}, 2, false, 5 * time.Second},
		{"6s fails closed", []string{"6"}, 1, true, 0},
		{"blank fails closed", []string{"  "}, 1, true, 0},
		{"overflow int64 fails closed", []string{"9223372036854775807"}, 1, true, 0},
		{"parse overflow fails closed", []string{"99999999999999999999999999"}, 1, true, 0},
		{"negative fails closed", []string{"-1"}, 1, true, 0},
		{"conflicting headers fail closed", []string{"1", "2"}, 1, true, 0},
		{"http date in future fails closed above 5s", []string{time.Now().UTC().Add(30 * time.Second).Format(http.TimeFormat)}, 1, true, 0},
		{"garbage fails closed", []string{"soon"}, 1, true, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var attempts atomic.Int32
			var sleeps []time.Duration
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := attempts.Add(1)
				if n == 1 {
					for _, h := range tc.headers {
						w.Header().Add("Retry-After", h)
					}
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				_, _ = w.Write(paroFixture())
			}))
			defer srv.Close()
			c := NewClient(WithBaseURL(srv.URL), WithSleepFunc(func(ctx context.Context, d time.Duration) error {
				sleeps = append(sleeps, d)
				return nil
			}))
			_, err := c.QueryParo(context.Background(), SearchFilter{Year: 2026})
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error")
				}
			} else if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if attempts.Load() != tc.wantAttempts {
				t.Fatalf("attempts = %d, want %d", attempts.Load(), tc.wantAttempts)
			}
			if tc.wantSleep > 0 {
				if len(sleeps) != 1 || sleeps[0] != tc.wantSleep {
					t.Fatalf("sleeps = %v, want [%v]", sleeps, tc.wantSleep)
				}
			}
		})
	}
}

func TestClientTransientNetworkErrorRetriedOnce(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		hj, ok := w.(http.Hijacker)
		if !ok {
			t.Fatalf("hijack not supported")
		}
		conn, _, err := hj.Hijack()
		if err == nil {
			_ = conn.Close()
		}
	}))
	defer srv.Close()

	c := NewClient(WithBaseURL(srv.URL), WithRetryDelay(0))
	_, err := c.QueryParo(context.Background(), SearchFilter{Year: 2026})
	if err == nil {
		t.Fatalf("expected network error")
	}
	if attempts.Load() != 2 {
		t.Fatalf("attempts = %d, want 2 (single bounded retry)", attempts.Load())
	}
	if !strings.Contains(err.Error(), "network error") {
		t.Fatalf("error = %q", err.Error())
	}
}

func TestClientPermanentTLSErrorNotRetried(t *testing.T) {
	var newConns atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(paroFixture())
	}))
	srv.Config.ConnState = func(c net.Conn, st http.ConnState) {
		if st == http.StateNew {
			newConns.Add(1)
		}
	}
	srv.StartTLS()
	defer srv.Close()

	c := NewClient(WithBaseURL(srv.URL))
	_, err := c.QueryParo(context.Background(), SearchFilter{Year: 2026})
	if err == nil {
		t.Fatalf("expected TLS error")
	}
	if !strings.Contains(err.Error(), "TLS verification failed") {
		t.Fatalf("error = %q", err.Error())
	}
	if newConns.Load() != 1 {
		t.Fatalf("TLS connections = %d, want 1 (no retry)", newConns.Load())
	}
}

func TestClientDecompressionErrorNotRetried(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Set("Content-Type", "text/csv")
		_, _ = w.Write([]byte("this is not gzip"))
	}))
	defer srv.Close()

	c := NewClient(WithBaseURL(srv.URL), WithRetryDelay(0))
	_, err := c.QueryParo(context.Background(), SearchFilter{Year: 2026})
	if err == nil {
		t.Fatalf("expected decompression error")
	}
	if !strings.Contains(err.Error(), "decompression failed") {
		t.Fatalf("error = %q", err.Error())
	}
	if attempts.Load() != 1 {
		t.Fatalf("attempts = %d, want 1 (no retry on decompression error)", attempts.Load())
	}
}

func TestClientBodyCap(t *testing.T) {
	big := bytes.Repeat([]byte("A"), maxBodyBytes+1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(big)
	}))
	defer srv.Close()
	c := NewClient(WithBaseURL(srv.URL), WithRetryDelay(0))
	_, err := c.QueryParo(context.Background(), SearchFilter{Year: 2026})
	if err == nil || !strings.Contains(err.Error(), "response cap") {
		t.Fatalf("expected body cap error, got %v", err)
	}

	// Unit-level boundary behavior.
	if _, err := readBoundedBody(strings.NewReader("12345"), 4); !errors.Is(err, errBodyTooLarge) {
		t.Fatalf("readBoundedBody over limit error = %v", err)
	}
	if got, err := readBoundedBody(strings.NewReader("1234"), 4); err != nil || string(got) != "1234" {
		t.Fatalf("readBoundedBody at limit = %q, %v", got, err)
	}
}

func TestClientEmptyBodyRejected(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	c := NewClient(WithBaseURL(srv.URL))
	_, err := c.QueryParo(context.Background(), SearchFilter{Year: 2026})
	if err == nil || !strings.Contains(err.Error(), "empty CSV body") {
		t.Fatalf("expected empty body error, got %v", err)
	}
}

func TestClientRedirectGuard(t *testing.T) {
	var otherHits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		otherHits.Add(1)
		_, _ = w.Write(paroFixture())
	}))
	defer other.Close()

	var redirects atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case DatasetPathPrefix + "Paro_por_municipios_2026_csv.csv":
			redirects.Add(1)
			http.Redirect(w, r, other.URL+r.URL.Path, http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := NewClient(WithBaseURL(srv.URL), WithRetryDelay(0))
	_, err := c.QueryParo(context.Background(), SearchFilter{Year: 2026})
	if err == nil || !strings.Contains(err.Error(), "cross-origin redirect") {
		t.Fatalf("expected cross-origin redirect block, got %v", err)
	}
	if otherHits.Load() != 0 {
		t.Fatalf("cross-origin target was contacted")
	}

	// Different path on the same origin is blocked.
	var samePathHits atomic.Int32
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == DatasetPathPrefix+"Paro_por_municipios_2026_csv.csv" {
			http.Redirect(w, r, DatasetPathPrefix+"evil.csv", http.StatusFound)
			return
		}
		samePathHits.Add(1)
		_, _ = w.Write(paroFixture())
	}))
	defer srv2.Close()
	c2 := NewClient(WithBaseURL(srv2.URL), WithRetryDelay(0))
	_, err = c2.QueryParo(context.Background(), SearchFilter{Year: 2026})
	if err == nil || !strings.Contains(err.Error(), "outside permitted dataset path") {
		t.Fatalf("expected path redirect block, got %v", err)
	}
	if samePathHits.Load() != 0 {
		t.Fatalf("off-path redirect target was contacted")
	}

	// Query alteration is blocked.
	srv3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery == "" {
			http.Redirect(w, r, DatasetPathPrefix+"Paro_por_municipios_2026_csv.csv?x=1", http.StatusFound)
			return
		}
		_, _ = w.Write(paroFixture())
	}))
	defer srv3.Close()
	c3 := NewClient(WithBaseURL(srv3.URL), WithRetryDelay(0))
	_, err = c3.QueryParo(context.Background(), SearchFilter{Year: 2026})
	if err == nil || !strings.Contains(err.Error(), "altered query") {
		t.Fatalf("expected query redirect block, got %v", err)
	}

	// Redirect loop exceeds the bounded limit.
	srv4 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, r.URL.Path, http.StatusFound)
	}))
	defer srv4.Close()
	c4 := NewClient(WithBaseURL(srv4.URL), WithRetryDelay(0))
	_, err = c4.QueryParo(context.Background(), SearchFilter{Year: 2026})
	if err == nil || !strings.Contains(err.Error(), "redirect") {
		t.Fatalf("expected redirect error, got %v", err)
	}
}

func TestParseRetryAfterStrictlyUnit(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if d, ok, _ := parseRetryAfterStrictly(nil, now, time.Second); !ok || d != time.Second {
		t.Fatalf("absent header = %v %v", d, ok)
	}
	if d, ok, _ := parseRetryAfterStrictly([]string{" 3 "}, now, time.Second); !ok || d != 3*time.Second {
		t.Fatalf("3s = %v %v", d, ok)
	}
	if _, ok, _ := parseRetryAfterStrictly([]string{"9223372036854775807"}, now, time.Second); ok {
		t.Fatalf("overflow must fail closed")
	}
	if _, ok, _ := parseRetryAfterStrictly([]string{"1", "1"}, now, time.Second); ok {
		t.Fatalf("duplicate headers must fail closed")
	}
	past := now.Add(-5 * time.Second).Format(http.TimeFormat)
	if d, ok, _ := parseRetryAfterStrictly([]string{past}, now, time.Second); !ok || d != 0 {
		t.Fatalf("past HTTP date = %v %v, want 0 retryable", d, ok)
	}
}

func TestReadBoundedBodyShortReads(t *testing.T) {
	r := io.LimitReader(strings.NewReader(strings.Repeat("x", 100)), 100)
	got, err := readBoundedBody(r, 100)
	if err != nil || len(got) != 100 {
		t.Fatalf("readBoundedBody = %d bytes, %v", len(got), err)
	}
}
