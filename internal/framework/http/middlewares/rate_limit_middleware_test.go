package middlewares

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave/pkg/logtest"
	"github.com/tiagocosta/shipwave/pkg/ratelimit"
)

// fakeLimiter answers result, or err, and records what it was asked.
type fakeLimiter struct {
	result ratelimit.Result
	err    error
	keys   []string
	limits []ratelimit.Limit
}

func (l *fakeLimiter) Allow(_ context.Context, key string, limit ratelimit.Limit) (ratelimit.Result, error) {
	l.keys = append(l.keys, key)
	l.limits = append(l.limits, limit)
	return l.result, l.err
}

func (l *fakeLimiter) Reset(context.Context, string) error { return nil }

func (l *fakeLimiter) Ping(context.Context) error { return nil }

type rateLimitMiddlewareTestSuite struct {
	suite.Suite
	limiter *fakeLimiter
	log     *slog.Logger
	logs    *logtest.Recorder
	limit   ratelimit.Limit
	reached bool
}

func TestRateLimitMiddlewareTestSuite(t *testing.T) {
	suite.Run(t, new(rateLimitMiddlewareTestSuite))
}

func (suite *rateLimitMiddlewareTestSuite) SetupTest() {
	suite.limiter = &fakeLimiter{result: ratelimit.Result{Allowed: true, Remaining: 4}}
	suite.log, suite.logs = logtest.New()
	suite.limit = ratelimit.Limit{Requests: 5, Period: time.Minute}
	suite.reached = false
}

func (suite *rateLimitMiddlewareTestSuite) handler(limiter ratelimit.Limiter) http.Handler {
	middleware := NewRateLimitMiddleware(limiter, "auth", suite.limit, suite.log)
	return middleware.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		suite.reached = true
		w.WriteHeader(http.StatusOK)
	}))
}

// post sends a request from the client at remoteAddr, as httpmw.RealIP leaves
// it.
func (suite *rateLimitMiddlewareTestSuite) post(handler http.Handler, remoteAddr string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	req.RemoteAddr = remoteAddr
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func (suite *rateLimitMiddlewareTestSuite) Test_GivenARequestWithinTheLimit_WhenServe_ThenItGoesOn() {
	rec := suite.post(suite.handler(suite.limiter), "203.0.113.7:51234")

	suite.True(suite.reached)
	suite.Equal(http.StatusOK, rec.Code)
	suite.Equal([]string{"auth:203.0.113.7"}, suite.limiter.keys, "counted by the client IP, without the port")
	suite.Equal([]ratelimit.Limit{suite.limit}, suite.limiter.limits)
}

func (suite *rateLimitMiddlewareTestSuite) Test_GivenARequestPastTheLimit_WhenServe_ThenTooManyRequestsWithRetryAfter() {
	suite.limiter.result = ratelimit.Result{Allowed: false, RetryAfter: 11*time.Second + time.Millisecond}

	rec := suite.post(suite.handler(suite.limiter), "203.0.113.7:51234")

	suite.False(suite.reached)
	suite.Equal(http.StatusTooManyRequests, rec.Code)
	suite.Equal("12", rec.Header().Get("Retry-After"), "whole seconds, rounded up")
	suite.Equal("application/json; charset=utf-8", rec.Header().Get("Content-Type"))
	var body errorResponse
	suite.Require().NoError(json.Unmarshal(rec.Body.Bytes(), &body))
	suite.Equal(errorBody{Code: CodeTooManyRequests, Message: MessageTooManyRequests}, body.Error)
}

func (suite *rateLimitMiddlewareTestSuite) Test_GivenAWaitBelowASecond_WhenServe_ThenRetryAfterIsOneSecond() {
	suite.limiter.result = ratelimit.Result{Allowed: false, RetryAfter: 300 * time.Millisecond}

	rec := suite.post(suite.handler(suite.limiter), "203.0.113.7:51234")

	suite.Equal("1", rec.Header().Get("Retry-After"), "0 would tell the client to retry at once")
}

func (suite *rateLimitMiddlewareTestSuite) Test_GivenEachKindOfAddress_WhenServe_ThenCountTheRequestsOfItsClient() {
	cases := map[string]string{
		"203.0.113.7:51234":                        "auth:203.0.113.7",
		"[2001:db8:1:2:aaaa:bbbb:cccc:dddd]:51234": "auth:2001:db8:1:2::/64",
		"[2001:db8:1:2::1]:443":                    "auth:2001:db8:1:2::/64",
		"[::ffff:203.0.113.7]:51234":               "auth:203.0.113.7",
		"[fe80::1%eth0]:51234":                     "auth:fe80::/64",
		"203.0.113.7":                              "auth:203.0.113.7",
		"not an address":                           "auth:not an address",
	}

	for remoteAddr, key := range cases {
		suite.limiter.keys = nil

		suite.post(suite.handler(suite.limiter), remoteAddr)

		suite.Equal([]string{key}, suite.limiter.keys, remoteAddr)
	}
}

func (suite *rateLimitMiddlewareTestSuite) Test_GivenTheLimiterFails_WhenServe_ThenTheRequestGoesOnAndTheFailureIsLogged() {
	suite.limiter.err = errors.New("redis: connection refused")

	rec := suite.post(suite.handler(suite.limiter), "203.0.113.7:51234")

	suite.True(suite.reached, "Redis down does not take the routes down")
	suite.Equal(http.StatusOK, rec.Code)
	suite.Equal([]logtest.Record{{
		Level:   slog.LevelError,
		Message: "rate limiter failed",
		Attrs:   map[string]any{"limit": "auth", "error": suite.limiter.err},
	}}, suite.logs.Records())
}

func (suite *rateLimitMiddlewareTestSuite) Test_GivenTheCircuitOfTheLimiterOpen_WhenServe_ThenTheRequestGoesOnWithoutALog() {
	suite.limiter.err = fmt.Errorf("auth: %w", ratelimit.ErrCircuitOpen)

	rec := suite.post(suite.handler(suite.limiter), "203.0.113.7:51234")

	suite.True(suite.reached)
	suite.Equal(http.StatusOK, rec.Code)
	suite.Empty(suite.logs.Records(), "the breaker logged it once, when it opened")
}

func (suite *rateLimitMiddlewareTestSuite) Test_GivenNoLimiter_WhenServe_ThenEveryRequestGoesOn() {
	rec := suite.post(suite.handler(nil), "203.0.113.7:51234")

	suite.True(suite.reached)
	suite.Equal(http.StatusOK, rec.Code)
}
