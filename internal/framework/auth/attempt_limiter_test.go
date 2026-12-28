package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave/pkg/logtest"
	"github.com/tiagocosta/shipwave/pkg/ratelimit"
)

// fakeLimiter answers result, or err, and records what it was asked.
type fakeLimiter struct {
	result   ratelimit.Result
	err      error
	keys     []string
	limits   []ratelimit.Limit
	resetErr error
	resets   []string
}

func (l *fakeLimiter) Allow(_ context.Context, key string, limit ratelimit.Limit) (ratelimit.Result, error) {
	l.keys = append(l.keys, key)
	l.limits = append(l.limits, limit)
	return l.result, l.err
}

func (l *fakeLimiter) Reset(_ context.Context, key string) error {
	l.resets = append(l.resets, key)
	return l.resetErr
}

func (l *fakeLimiter) Ping(context.Context) error { return nil }

type attemptLimiterTestSuite struct {
	suite.Suite
	ctx      context.Context
	limiter  *fakeLimiter
	limit    ratelimit.Limit
	log      *slog.Logger
	logs     *logtest.Recorder
	attempts domain.AttemptLimiter
}

func TestAttemptLimiterTestSuite(t *testing.T) {
	suite.Run(t, new(attemptLimiterTestSuite))
}

func (suite *attemptLimiterTestSuite) SetupTest() {
	suite.ctx = context.Background()
	suite.limiter = &fakeLimiter{result: ratelimit.Result{Allowed: true}}
	suite.limit = ratelimit.Limit{Requests: 5, Period: 15 * time.Minute}
	suite.log, suite.logs = logtest.New()
	suite.attempts = NewAttemptLimiter(suite.limiter, "login", suite.limit, suite.log)
}

// hashed is the key of the limiter for email.
func hashed(name, email string) string {
	sum := sha256.Sum256([]byte(email))
	return name + ":" + hex.EncodeToString(sum[:])
}

func (suite *attemptLimiterTestSuite) Test_GivenAnAttemptWithinTheLimit_WhenAttempt_ThenItGoesOn() {
	suite.NoError(suite.attempts.Attempt(suite.ctx, "john@example.com"))

	suite.Equal([]string{hashed("login", "john@example.com")}, suite.limiter.keys, "counted under the name, by the hash of the key")
	suite.NotContains(suite.limiter.keys[0], "john", "no e-mail in Redis")
	suite.Equal([]ratelimit.Limit{suite.limit}, suite.limiter.limits)
}

func (suite *attemptLimiterTestSuite) Test_GivenAnAttemptPastTheLimit_WhenAttempt_ThenErrTooManyAttemptsWithTheWait() {
	suite.limiter.result = ratelimit.Result{Allowed: false, RetryAfter: 3 * time.Minute}

	err := suite.attempts.Attempt(suite.ctx, "john@example.com")

	suite.ErrorIs(err, domain.ErrTooManyAttempts)
	suite.ErrorIs(err, domain.ErrTooManyRequests)
	after, ok := domain.RetryAfter(err)
	suite.True(ok)
	suite.Equal(3*time.Minute, after)
}

func (suite *attemptLimiterTestSuite) Test_GivenTheLimiterFails_WhenAttempt_ThenTheAttemptGoesOnAndTheFailureIsLogged() {
	suite.limiter.err = errors.New("redis: connection refused")

	suite.NoError(suite.attempts.Attempt(suite.ctx, "john@example.com"), "Redis down does not stop the logins")

	suite.failureLogged()
}

func (suite *attemptLimiterTestSuite) Test_GivenTheCircuitOfTheLimiterOpen_WhenAttemptAndReset_ThenTheyGoOnWithoutALog() {
	suite.limiter.err = ratelimit.ErrCircuitOpen
	suite.limiter.resetErr = ratelimit.ErrCircuitOpen

	suite.NoError(suite.attempts.Attempt(suite.ctx, "john@example.com"))
	suite.attempts.Reset(suite.ctx, "john@example.com")

	suite.Empty(suite.logs.Records(), "the breaker logged it once, when it opened")
}

// failureLogged checks the one record of the failure of the limiter.
func (suite *attemptLimiterTestSuite) failureLogged() {
	suite.Equal([]logtest.Record{{
		Level:   slog.LevelError,
		Message: "attempt limiter failed",
		Attrs:   map[string]any{"limit": "login", "error": suite.limiterErr()},
	}}, suite.logs.Records())
}

// limiterErr is the error the limiter failed with.
func (suite *attemptLimiterTestSuite) limiterErr() error {
	if suite.limiter.err != nil {
		return suite.limiter.err
	}
	return suite.limiter.resetErr
}

func (suite *attemptLimiterTestSuite) Test_GivenAKey_WhenReset_ThenItsCountIsForgotten() {
	suite.attempts.Reset(suite.ctx, "john@example.com")

	suite.Equal([]string{hashed("login", "john@example.com")}, suite.limiter.resets)
}

func (suite *attemptLimiterTestSuite) Test_GivenTheLimiterFails_WhenReset_ThenTheFailureIsLogged() {
	suite.limiter.resetErr = errors.New("redis: connection refused")

	suite.attempts.Reset(suite.ctx, "john@example.com")

	suite.failureLogged()
}

func (suite *attemptLimiterTestSuite) Test_GivenTwoNames_WhenAttempt_ThenEachHasItsOwnKeys() {
	emails := NewAttemptLimiter(suite.limiter, "emails", suite.limit, suite.log)

	suite.Require().NoError(suite.attempts.Attempt(suite.ctx, "john@example.com"))
	suite.Require().NoError(emails.Attempt(suite.ctx, "john@example.com"))

	suite.Equal([]string{hashed("login", "john@example.com"), hashed("emails", "john@example.com")}, suite.limiter.keys)
}

func (suite *attemptLimiterTestSuite) Test_GivenNoLimiter_WhenAttempt_ThenEveryAttemptGoesOn() {
	attempts := NewAttemptLimiter(nil, "login", suite.limit, suite.log)

	for range 100 {
		suite.NoError(attempts.Attempt(suite.ctx, "john@example.com"))
	}
	attempts.Reset(suite.ctx, "john@example.com")
}
