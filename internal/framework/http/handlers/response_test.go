package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave/pkg/logtest"
	"github.com/tiagocosta/shipwave/pkg/logx"
)

// responseTestSuite checks what RespondError logs: the cause of an unexpected
// error, which the client never sees, and nothing for an error the client can
// fix.
type responseTestSuite struct {
	suite.Suite
	logs *logtest.Recorder
}

func TestResponseTestSuite(t *testing.T) {
	suite.Run(t, new(responseTestSuite))
}

// SetupTest makes a recorder the default logger until the end of the test:
// RespondError logs with slog's default, as the use cases do.
func (suite *responseTestSuite) SetupTest() {
	log, logs := logtest.New()
	previous := slog.Default()
	slog.SetDefault(log)
	suite.T().Cleanup(func() { slog.SetDefault(previous) })
	suite.logs = logs
}

func (suite *responseTestSuite) Test_GivenAnUnexpectedError_WhenRespondError_ThenItsCauseIsLoggedWithTheRequestIds() {
	cause := fmt.Errorf("find thing 7: %w", errors.New("pq: connection refused at 10.0.0.5"))
	req := httptest.NewRequest(http.MethodGet, "/api/v1/things/7?token=secret", nil)
	req = req.WithContext(logx.NewScope(req.Context(), slog.String("request_id", "r-1"), slog.Int("user_id", 7)))
	rec := httptest.NewRecorder()

	RespondError(rec, req, cause)

	suite.Equal(http.StatusInternalServerError, rec.Code)
	var body APIResponse[any]
	suite.Require().NoError(json.Unmarshal(rec.Body.Bytes(), &body))
	suite.Require().NotNil(body.Error)
	suite.NotContains(body.Error.Message, "10.0.0.5", "the client gets no detail")
	suite.Equal([]logtest.Record{{
		Level:   slog.LevelError,
		Message: "http request failed",
		Attrs: map[string]any{
			"method": "GET", "path": "/api/v1/things/7", "error": cause,
			"request_id": "r-1", "user_id": int64(7),
		},
	}}, suite.logs.Records(), "the cause, without the query string")
}

func (suite *responseTestSuite) Test_GivenAnErrorTheClientCanFix_WhenRespondError_ThenNothingIsLogged() {
	for _, err := range []error{
		domain.ErrInvalid, domain.ErrUnauthorized, domain.ErrForbidden, domain.ErrNotFound, domain.ErrConflict,
		domain.WithRetryAfter(domain.ErrTooManyRequests, time.Second),
		ErrInvalidID, ErrBodyTooLarge, ErrRouteNotFound, ErrMethodNotAllowed,
	} {
		rec := httptest.NewRecorder()
		RespondError(rec, httptest.NewRequest(http.MethodGet, "/", nil), err)
		suite.Less(rec.Code, http.StatusInternalServerError, err.Error())
	}

	suite.Empty(suite.logs.Records())
}

// The database down or out of connections is not a bug: the client gets 503
// with Retry-After and may retry, and the cause is logged at warn level.
func (suite *responseTestSuite) Test_GivenTheDatabaseUnavailable_WhenRespondError_ThenServiceUnavailableWithRetryAfterAndTheCauseAtWarn() {
	for _, cause := range []error{
		fmt.Errorf("find user: %w", &pgconn.PgError{Code: "53300", Message: "sorry, too many clients already"}),
		fmt.Errorf("find user: %w", &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}),
	} {
		suite.logs.Reset()
		rec := httptest.NewRecorder()

		RespondError(rec, httptest.NewRequest(http.MethodGet, "/api/v1/users/me", nil), cause)

		suite.Equal(http.StatusServiceUnavailable, rec.Code, "%v", cause)
		suite.Equal("1", rec.Header().Get("Retry-After"))
		suite.JSONEq(`{"error":{"code":"SERVICE_UNAVAILABLE","message":"the service is temporarily unavailable, try again shortly"}}`, rec.Body.String())
		suite.Equal([]logtest.Record{{
			Level:   slog.LevelWarn,
			Message: "http request unavailable",
			Attrs:   map[string]any{"method": "GET", "path": "/api/v1/users/me", "error": cause},
		}}, suite.logs.Records())
	}
}

// An error of kind ErrUnavailable, such as the one of a busy password hasher:
// 503 with its own code and its wait, logged at warn level.
func (suite *responseTestSuite) Test_GivenAnUnavailableError_WhenRespondError_ThenServiceUnavailableWithItsCode() {
	busy := domain.WithRetryAfter(domain.NewError(domain.ErrUnavailable, "SERVER_BUSY", "the server is busy, try again shortly"), time.Second)
	cause := fmt.Errorf("login: %w", busy)
	rec := httptest.NewRecorder()

	RespondError(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil), cause)

	suite.Equal(http.StatusServiceUnavailable, rec.Code)
	suite.Equal("1", rec.Header().Get("Retry-After"))
	suite.JSONEq(`{"error":{"code":"SERVER_BUSY","message":"the server is busy, try again shortly"}}`, rec.Body.String())
	suite.Equal([]logtest.Record{{
		Level:   slog.LevelWarn,
		Message: "http request unavailable",
		Attrs:   map[string]any{"method": "POST", "path": "/api/v1/auth/login", "error": cause},
	}}, suite.logs.Records())
}
