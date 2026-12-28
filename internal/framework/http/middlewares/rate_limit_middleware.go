package middlewares

import (
	"errors"
	"log/slog"
	"math"
	"net/http"
	"net/netip"
	"strconv"

	"github.com/tiagocosta/shipwave/pkg/httpx"
	"github.com/tiagocosta/shipwave/pkg/ratelimit"
)

// The answer to a client past its limit.
const (
	CodeTooManyRequests    = "TOO_MANY_REQUESTS"
	MessageTooManyRequests = "too many requests, try again later"
)

// RateLimitMiddleware limits the requests of each client IP to the routes it
// guards: past the limit, a client gets 429 Too Many Requests, with
// Retry-After, the seconds until it may try again. The counts are in Redis,
// shared by every instance of the app.
//
// The IP is the one of httpx.ClientIP, which the client cannot fake when the
// proxies in front of the app are in HTTP_SERVER_TRUSTED_PROXIES. Behind a
// proxy left out of it, every client has the IP of the proxy, and shares
// one limit.
type RateLimitMiddleware struct {
	limiter ratelimit.Limiter
	name    string
	limit   ratelimit.Limit
	log     *slog.Logger
}

// NewRateLimitMiddleware returns the middleware that allows limit requests
// to each client IP, counted under name, such as "auth": each name has its
// own counts. A nil limiter (RATE_LIMIT_ENABLED=false) limits nothing.
func NewRateLimitMiddleware(limiter ratelimit.Limiter, name string, limit ratelimit.Limit, log *slog.Logger) *RateLimitMiddleware {
	return &RateLimitMiddleware{limiter: limiter, name: name, limit: limit, log: log}
}

func (m *RateLimitMiddleware) Middleware(next http.Handler) http.Handler {
	if m.limiter == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		result, err := m.limiter.Allow(r.Context(), m.name+":"+clientKey(r), m.limit)
		if err != nil {
			// Redis being down must not take the routes down with it: the
			// request goes on, unlimited, and the failure is logged, unless
			// the circuit of the limiter is open, which it logged once
			if !errors.Is(err, ratelimit.ErrCircuitOpen) {
				m.log.LogAttrs(r.Context(), slog.LevelError, "rate limiter failed",
					slog.String("limit", m.name), slog.Any("error", err))
			}
			next.ServeHTTP(w, r)
			return
		}
		if !result.Allowed {
			w.Header().Set("Retry-After", strconv.Itoa(retryAfterSeconds(result)))
			writeError(w, http.StatusTooManyRequests, CodeTooManyRequests, MessageTooManyRequests)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// clientKey is what the limit counts the requests of: the client IP, or, for
// IPv6, its /64, as one host usually gets a whole /64 and could change its
// address at each request.
func clientKey(r *http.Request) string {
	ip := httpx.ClientIP(r)
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	addr = addr.Unmap()
	if addr.Is6() {
		prefix, _ := addr.Prefix(64) // without the zone, such as %eth0
		return prefix.String()
	}
	return addr.String()
}

// retryAfterSeconds is the Retry-After of result: whole seconds, rounded up,
// at least 1.
func retryAfterSeconds(result ratelimit.Result) int {
	return max(1, int(math.Ceil(result.RetryAfter.Seconds())))
}
