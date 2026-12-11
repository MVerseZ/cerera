package network

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cerera/config"
)

func TestRateLimiterBurst(t *testing.T) {
	rl := newIPRateLimiterWithTTL(5, 5, time.Minute, time.Minute)
	defer rl.close()

	var allowed, rejected atomic.Int64
	handler := rl.middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		allowed.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))

	const requests = 6 // burst is 5: at most 5 may pass at once
	var wg sync.WaitGroup
	for i := 0; i < requests; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.RemoteAddr = "192.0.2.1:1234"
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code == http.StatusTooManyRequests {
				if rec.Header().Get("Retry-After") == "" {
					t.Error("missing Retry-After header on 429")
				}
				rejected.Add(1)
				return
			}
			if rec.Code != http.StatusNoContent {
				t.Errorf("unexpected status %d", rec.Code)
			}
		}()
	}
	wg.Wait()

	if allowed.Load() > 5 {
		t.Fatalf("more requests passed than the burst size: %d", allowed.Load())
	}
	if rejected.Load() != requests-allowed.Load() {
		t.Fatalf("allowed=%d rejected=%d, want sum %d", allowed.Load(), rejected.Load(), requests)
	}
	if rejected.Load() == 0 {
		t.Fatal("expected at least one 429")
	}
}

func TestRateLimiterGC(t *testing.T) {
	rl := newIPRateLimiterWithTTL(5, 5, 50*time.Millisecond, 20*time.Millisecond)
	defer rl.close()

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "192.0.2.1:1234"
	rl.middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})).ServeHTTP(httptest.NewRecorder(), req)

	rl.mu.Lock()
	if len(rl.limiters) != 1 {
		rl.mu.Unlock()
		t.Fatalf("expected 1 limiter entry, got %d", len(rl.limiters))
	}
	rl.mu.Unlock()

	deadline := time.Now().Add(2 * time.Second)
	for {
		rl.mu.Lock()
		n := len(rl.limiters)
		rl.mu.Unlock()
		if n == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("gc did not remove stale entries, %d left", n)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestRateLimiterMalformedRemoteAddr(t *testing.T) {
	rl := newIPRateLimiterWithTTL(5, 5, time.Minute, time.Minute)
	defer rl.close()

	handler := rl.middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	for _, addr := range []string{"garbage", "", ":1234", "not-an-ip:9999"} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = addr
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req) // must not panic
		if rec.Code != http.StatusNoContent {
			t.Fatalf("addr %q: malformed RemoteAddr should pass through, got %d", addr, rec.Code)
		}
	}
}

func TestRateLimitMiddlewareDisabled(t *testing.T) {
	if rateLimitMiddleware(context.Background(), config.HttpSecConfig{}) != nil {
		t.Fatal("middleware must be nil when RateLimitRPS is 0")
	}
}

func TestClientIPTrustedProxy(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set("X-Forwarded-For", "203.0.113.10, 127.0.0.1")

	if got := clientIP(req, ""); got != "127.0.0.1" {
		t.Fatalf("without trusted proxy must use RemoteAddr, got %s", got)
	}
	if got := clientIP(req, "127.0.0.1"); got != "203.0.113.10" {
		t.Fatalf("trusted proxy must forward client IP, got %s", got)
	}

	req.RemoteAddr = "198.51.100.5:1234"
	if got := clientIP(req, "127.0.0.1"); got != "198.51.100.5" {
		t.Fatalf("untrusted peer must not spoof X-Forwarded-For, got %s", got)
	}
}

func TestClientIPIgnoresSpoofedForwardedFor(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.RemoteAddr = "127.0.0.1:54321"
	// Client supplied "1.1.1.1"; nginx appended the real peer IP via $proxy_add_x_forwarded_for.
	req.Header.Set("X-Forwarded-For", "1.1.1.1, 203.0.113.10")
	if got := clientIP(req, "127.0.0.1"); got != "203.0.113.10" {
		t.Fatalf("spoofed left-most XFF entry must be ignored, got %s", got)
	}

	// Multi-proxy chain: [spoofed, client, untrusted-proxy, trusted-proxy]
	req.Header.Set("X-Forwarded-For", "1.1.1.1, 203.0.113.10, 198.51.100.7")
	if got := clientIP(req, "127.0.0.1"); got != "198.51.100.7" {
		t.Fatalf("expected right-most untrusted proxy IP 198.51.100.7, got %s", got)
	}
}
