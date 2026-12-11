package network

import (
	"context"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/cerera/config"
	"github.com/prometheus/client_golang/prometheus"
	"golang.org/x/time/rate"
)

var rpcRateLimitedTotal = prometheus.NewCounter(prometheus.CounterOpts{
	Name: "rpc_rate_limited_total",
	Help: "Total number of requests rejected by the per-IP rate limiter",
})

func init() {
	prometheus.MustRegister(rpcRateLimitedTotal)
}

const (
	// defaultRateLimitIdleTTL drops per-IP limiter entries idle longer than this.
	defaultRateLimitIdleTTL = 10 * time.Minute
	// defaultRateLimitGCInterval is how often stale limiter entries are collected.
	defaultRateLimitGCInterval = 5 * time.Minute
)

type limiterEntry struct {
	lim      *rate.Limiter
	lastSeen time.Time
}

// ipRateLimiter applies a token-bucket rate limit per client IP. The client IP
// comes from r.RemoteAddr unless the direct peer matches trustedProxy, in which
// case the first valid IP in X-Forwarded-For is used.
type ipRateLimiter struct {
	mu           sync.Mutex
	limiters     map[string]*limiterEntry
	rps          float64
	burst        int
	trustedProxy string
	idleTTL      time.Duration
	gcEvery      time.Duration
	stopGC       chan struct{}
	gcOnce       sync.Once
}

func newIPRateLimiter(rps float64, burst int) *ipRateLimiter {
	return newIPRateLimiterWithTTL(rps, burst, defaultRateLimitIdleTTL, defaultRateLimitGCInterval)
}

// newIPRateLimiterWithTTL is the testable constructor: idleTTL controls how
// long an untouched per-IP entry survives, gcEvery how often garbage
// collection runs.
func newIPRateLimiterWithTTL(rps float64, burst int, idleTTL, gcEvery time.Duration) *ipRateLimiter {
	if burst <= 0 {
		burst = int(rps)
		if burst < 1 {
			burst = 1
		}
	}
	rl := &ipRateLimiter{
		limiters: make(map[string]*limiterEntry),
		rps:      rps,
		burst:    burst,
		idleTTL:  idleTTL,
		gcEvery:  gcEvery,
		stopGC:   make(chan struct{}),
	}
	go rl.gc()
	return rl
}

func (rl *ipRateLimiter) close() {
	rl.gcOnce.Do(func() { close(rl.stopGC) })
}

func (rl *ipRateLimiter) gc() {
	ticker := time.NewTicker(rl.gcEvery)
	defer ticker.Stop()
	for {
		select {
		case <-rl.stopGC:
			return
		case <-ticker.C:
			rl.mu.Lock()
			for ip, e := range rl.limiters {
				if time.Since(e.lastSeen) > rl.idleTTL {
					delete(rl.limiters, ip)
				}
			}
			rl.mu.Unlock()
		}
	}
}

func (rl *ipRateLimiter) getLimiter(ip string) *rate.Limiter {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	e, ok := rl.limiters[ip]
	if !ok {
		e = &limiterEntry{lim: rate.NewLimiter(rate.Limit(rl.rps), rl.burst)}
		rl.limiters[ip] = e
	}
	e.lastSeen = time.Now()
	return e.lim
}

// clientIP extracts the client IP from r.RemoteAddr, honoring X-Forwarded-For
// only when the direct peer is the explicitly configured trusted proxy.
func clientIP(r *http.Request, trustedProxy string) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if net.ParseIP(host) == nil {
		return ""
	}
	if trustedProxy != "" && host == trustedProxy {
		parts := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
		for i := len(parts) - 1; i >= 0; i-- {
			ip := net.ParseIP(strings.TrimSpace(parts[i]))
			if ip == nil {
				continue
			}
			if ip.String() != trustedProxy {
				return ip.String()
			}
		}
	}
	return host
}

func (rl *ipRateLimiter) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := clientIP(r, rl.trustedProxy)
		if ip == "" {
			next.ServeHTTP(w, r)
			return
		}
		if !rl.getLimiter(ip).Allow() {
			rpcRateLimitedTotal.Inc()
			w.Header().Set("Retry-After", "1")
			http.Error(w, "rate limit exceeded", http.StatusTooManyRequests)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// rateLimitMiddleware returns nil when rate limiting is disabled (RPS <= 0),
// otherwise a middleware limiting requests per client IP. The background
// garbage collector stops when ctx is canceled.
func rateLimitMiddleware(ctx context.Context, sec config.HttpSecConfig) func(http.Handler) http.Handler {
	if sec.RateLimitRPS <= 0 {
		return nil
	}
	rl := newIPRateLimiter(sec.RateLimitRPS, sec.RateLimitBurst)
	rl.trustedProxy = sec.TrustedProxy
	go func() {
		<-ctx.Done()
		rl.close()
	}()
	return rl.middleware
}
