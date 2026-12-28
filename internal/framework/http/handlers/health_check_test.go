package handlers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
)

type healthTestSuite struct {
	suite.Suite
}

func TestHealthTestSuite(t *testing.T) {
	suite.Run(t, new(healthTestSuite))
}

// pinger answers the pings with err; hang makes it wait for the end of the
// context. It counts the pings.
type pinger struct {
	err   error
	hang  bool
	pings *atomic.Int32
}

func (p pinger) Ping(ctx context.Context) error {
	if p.pings != nil {
		p.pings.Add(1)
	}
	if p.hang {
		<-ctx.Done()
		return ctx.Err()
	}
	return p.err
}

var errDown = errors.New("connection refused")

// ready calls the readiness of h.
func (suite *healthTestSuite) ready(h *HealthHandler) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.Readiness(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	return rec
}

// live calls the liveness of h.
func (suite *healthTestSuite) live(h *HealthHandler) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.Liveness(rec, httptest.NewRequest(http.MethodGet, "/livez", nil))
	return rec
}

// The liveness checks no service: with the database down, a restart would not
// bring it back.
func (suite *healthTestSuite) Test_GivenServicesDown_WhenLiveness_ThenItIsAliveWithoutPingingThem() {
	var pings atomic.Int32
	h := NewHealthHandler(
		Check{Name: "database", Service: pinger{err: errDown, pings: &pings}, Required: true},
		Check{Name: "cache", Service: pinger{err: errDown, pings: &pings}},
	)

	rec := suite.live(h)

	suite.Equal(http.StatusOK, rec.Code)
	suite.JSONEq(`{"data":{"status":"alive"}}`, rec.Body.String())
	suite.Zero(pings.Load())
}

func (suite *healthTestSuite) Test_GivenDraining_WhenLiveness_ThenItIsStillAlive() {
	h := NewHealthHandler()
	h.Drain()

	suite.Equal(http.StatusOK, suite.live(h).Code, "a draining app is not restarted")
}

func (suite *healthTestSuite) Test_GivenNoChecks_WhenReadiness_ThenItIsReady() {
	rec := suite.ready(NewHealthHandler())

	suite.Equal(http.StatusOK, rec.Code)
	suite.JSONEq(`{"data":{"status":"ready"}}`, rec.Body.String())
}

func (suite *healthTestSuite) Test_GivenTheServicesUp_WhenReadiness_ThenItIsReady() {
	h := NewHealthHandler(
		Check{Name: "database", Service: pinger{}, Required: true},
		Check{Name: "cache", Service: pinger{}},
	)

	rec := suite.ready(h)

	suite.Equal(http.StatusOK, rec.Code)
	suite.Equal("application/json; charset=utf-8", rec.Header().Get("Content-Type"))
	suite.JSONEq(`{"data":{"status":"ready","checks":{"database":"up","cache":"up"}}}`, rec.Body.String())
}

func (suite *healthTestSuite) Test_GivenARequiredServiceDown_WhenReadiness_ThenItIsNotReady() {
	h := NewHealthHandler(
		Check{Name: "database", Service: pinger{err: errDown}, Required: true},
		Check{Name: "cache", Service: pinger{}},
	)

	rec := suite.ready(h)

	suite.Equal(http.StatusServiceUnavailable, rec.Code)
	suite.JSONEq(`{"data":{"status":"not_ready","checks":{"database":"down","cache":"up"}}}`, rec.Body.String(),
		"the body tells which one")
}

// The cache and the rate limit fail open: the app serves without them.
func (suite *healthTestSuite) Test_GivenAnOptionalServiceDown_WhenReadiness_ThenItIsReadyAndDegraded() {
	h := NewHealthHandler(
		Check{Name: "database", Service: pinger{}, Required: true},
		Check{Name: "cache", Service: pinger{err: errDown}},
	)

	rec := suite.ready(h)

	suite.Equal(http.StatusOK, rec.Code)
	suite.JSONEq(`{"data":{"status":"ready","checks":{"database":"up","cache":"degraded"}}}`, rec.Body.String())
}

// With DATABASE_TYPE empty the app has no database: it is ready without it.
func (suite *healthTestSuite) Test_GivenARequiredServiceNotConfigured_WhenReadiness_ThenItIsReadyAndDisabled() {
	h := NewHealthHandler(
		Check{Name: "database", Required: true},
		Check{Name: "cache"},
	)

	rec := suite.ready(h)

	suite.Equal(http.StatusOK, rec.Code)
	suite.JSONEq(`{"data":{"status":"ready","checks":{"database":"disabled","cache":"disabled"}}}`, rec.Body.String())
}

// After the shutdown signal the load balancer must stop sending requests:
// the readiness answers 503 without pinging, and the other routes are still
// served (see engine.Drain).
func (suite *healthTestSuite) Test_GivenDraining_WhenReadiness_ThenItIsDrainingWithoutPinging() {
	var pings atomic.Int32
	h := NewHealthHandler(Check{Name: "database", Service: pinger{pings: &pings}, Required: true})
	suite.Equal(http.StatusOK, suite.ready(h).Code)

	h.Drain()
	rec := suite.ready(h)

	suite.Equal(http.StatusServiceUnavailable, rec.Code)
	suite.JSONEq(`{"data":{"status":"draining"}}`, rec.Body.String())
	suite.Equal(int32(1), pings.Load(), "only the readiness before Drain pinged")
}

// A probe gives up after its own timeout (a second by default in
// Kubernetes): the services are checked at once, each one for pingTimeout.
func (suite *healthTestSuite) Test_GivenServicesThatHang_WhenReadiness_ThenTheyAreCheckedAtOnceWithinTheTimeout() {
	h := NewHealthHandler(
		Check{Name: "database", Service: pinger{hang: true}, Required: true},
		Check{Name: "cache", Service: pinger{hang: true}},
		Check{Name: "rate_limit", Service: pinger{hang: true}},
	)
	start := time.Now()

	rec := suite.ready(h)

	suite.Equal(http.StatusServiceUnavailable, rec.Code)
	suite.JSONEq(`{"data":{"status":"not_ready","checks":{"database":"down","cache":"degraded","rate_limit":"degraded"}}}`, rec.Body.String())
	suite.GreaterOrEqual(time.Since(start), pingTimeout)
	suite.Less(time.Since(start), pingTimeout+pingTimeout/2, "at once, not one after the other")
}

func (suite *healthTestSuite) Test_GivenACanceledRequest_WhenReadiness_ThenTheServicesAreNotWaitedFor() {
	h := NewHealthHandler(Check{Name: "database", Service: pinger{hang: true}, Required: true})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	rec := httptest.NewRecorder()
	start := time.Now()

	h.Readiness(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil).WithContext(ctx))

	suite.Equal(http.StatusServiceUnavailable, rec.Code)
	suite.Less(time.Since(start), pingTimeout/2, "the pings run in the context of the request")
}
