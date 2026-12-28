package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"

	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave/pkg/ratelimit"
)

// attemptLimiter is the domain.AttemptLimiter on a ratelimit.Limiter: the
// counts are in Redis, shared by every instance of the app.
type attemptLimiter struct {
	limiter ratelimit.Limiter
	name    string
	limit   ratelimit.Limit
	log     *slog.Logger
}

// NewAttemptLimiter returns the AttemptLimiter that allows limit attempts to
// each key, counted under name, such as "login": each name has its own
// counts. A nil limiter (RATE_LIMIT_ENABLED=false) limits nothing.
func NewAttemptLimiter(limiter ratelimit.Limiter, name string, limit ratelimit.Limit, log *slog.Logger) domain.AttemptLimiter {
	if limiter == nil {
		return noAttemptLimit{}
	}
	return &attemptLimiter{limiter: limiter, name: name, limit: limit, log: log}
}

// key is the key of the limiter: the key of the attempt, such as an e-mail,
// goes to Redis as its hash.
func (l *attemptLimiter) key(key string) string {
	sum := sha256.Sum256([]byte(key))
	return l.name + ":" + hex.EncodeToString(sum[:])
}

func (l *attemptLimiter) Attempt(ctx context.Context, key string) error {
	result, err := l.limiter.Allow(ctx, l.key(key), l.limit)
	if err != nil {
		// Redis being down must not stop the logins: the attempt goes on,
		// unlimited, and the failure is logged
		l.failed(ctx, err)
		return nil
	}
	if !result.Allowed {
		return domain.WithRetryAfter(domain.ErrTooManyAttempts, result.RetryAfter)
	}
	return nil
}

func (l *attemptLimiter) Reset(ctx context.Context, key string) {
	if err := l.limiter.Reset(ctx, l.key(key)); err != nil {
		l.failed(ctx, err)
	}
}

// failed logs a failure of the limiter, which the attempts go on without,
// unless its circuit is open, which it logged once.
func (l *attemptLimiter) failed(ctx context.Context, err error) {
	if errors.Is(err, ratelimit.ErrCircuitOpen) {
		return
	}
	l.log.LogAttrs(ctx, slog.LevelError, "attempt limiter failed",
		slog.String("limit", l.name), slog.Any("error", err))
}

// noAttemptLimit is the AttemptLimiter of an app without rate limit.
type noAttemptLimit struct{}

func (noAttemptLimit) Attempt(context.Context, string) error { return nil }

func (noAttemptLimit) Reset(context.Context, string) {}
