package handlers

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// The statuses of the app the probes read.
const (
	// StatusAlive is the liveness: the process answers.
	StatusAlive = "alive"
	// StatusReady is the readiness: the app takes traffic.
	StatusReady = "ready"
	// StatusNotReady is the readiness while a service the app cannot serve
	// without, such as the database, is down.
	StatusNotReady = "not_ready"
	// StatusDraining is the readiness after the shutdown signal: the app is
	// leaving the load balancer (see Drain).
	StatusDraining = "draining"
)

// The statuses of each service the readiness checks.
const (
	StatusUp = "up"
	// StatusDown is a required service that does not answer: the app is not
	// ready.
	StatusDown = "down"
	// StatusDegraded is an optional service that does not answer: the app
	// serves without it, slower or unprotected, as the cache and the rate
	// limit fail open.
	StatusDegraded = "degraded"
	// StatusDisabled is a service the app is not configured with.
	StatusDisabled = "disabled"
)

// pingTimeout bounds the check of each service, so a slow one does not hold
// the readiness. The services are checked at once: a probe that waits a
// second (the default of Kubernetes) gets its answer with all of them
// hanging.
const pingTimeout = 500 * time.Millisecond

// Pinger is a service the readiness pings, such as the database
// (database.Database) or the rate limiter (ratelimit.Limiter).
type Pinger interface {
	Ping(ctx context.Context) error
}

// Check is a service the readiness reports, by its Name. Service is nil when
// the app is not configured with it. A Required service that does not answer
// makes the app not ready; any other one leaves it degraded, still ready.
type Check struct {
	Name     string
	Service  Pinger
	Required bool
}

type livenessResponse struct {
	Status string `json:"status"`
}

type readinessResponse struct {
	Status string            `json:"status"`
	Checks map[string]string `json:"checks,omitempty"`
}

// HealthHandler answers the probes of a load balancer or of Kubernetes: the
// liveness (is the process up? if not, restart it) and the readiness (does
// it take traffic? if not, send it elsewhere).
type HealthHandler struct {
	checks   []Check
	draining atomic.Bool
}

// NewHealthHandler creates the probes, with the services the readiness
// checks.
func NewHealthHandler(checks ...Check) *HealthHandler {
	return &HealthHandler{checks: checks}
}

// Liveness answers 200 while the process serves. It checks no service: a
// database that is down would get every instance restarted, which does not
// bring it back.
func (h *HealthHandler) Liveness(w http.ResponseWriter, r *http.Request) {
	RespondSuccess(w, livenessResponse{Status: StatusAlive})
}

// Readiness answers 200 when the app takes traffic, and 503 when a required
// service is down or the app is draining. The body tells the status of each
// service, both ways.
func (h *HealthHandler) Readiness(w http.ResponseWriter, r *http.Request) {
	if h.draining.Load() {
		writeJSON(w, http.StatusServiceUnavailable, APIResponse[readinessResponse]{
			Data: &readinessResponse{Status: StatusDraining},
		})
		return
	}

	statuses := make([]string, len(h.checks))
	var wg sync.WaitGroup
	for i, check := range h.checks {
		wg.Go(func() { statuses[i] = status(r.Context(), check) })
	}
	wg.Wait()

	output := readinessResponse{Status: StatusReady, Checks: make(map[string]string, len(h.checks))}
	code := http.StatusOK
	for i, check := range h.checks {
		output.Checks[check.Name] = statuses[i]
		if statuses[i] == StatusDown {
			output.Status, code = StatusNotReady, http.StatusServiceUnavailable
		}
	}
	writeJSON(w, code, APIResponse[readinessResponse]{Data: &output})
}

// Drain makes the readiness answer 503 from now on, while the routes are
// still served: the load balancer stops sending requests before the server
// stops taking them.
func (h *HealthHandler) Drain() {
	h.draining.Store(true)
}

// status pings the service of check.
func status(ctx context.Context, check Check) string {
	if check.Service == nil {
		return StatusDisabled
	}

	pingCtx, cancel := context.WithTimeout(ctx, pingTimeout)
	defer cancel()

	if err := check.Service.Ping(pingCtx); err != nil {
		if check.Required {
			return StatusDown
		}
		return StatusDegraded
	}
	return StatusUp
}
