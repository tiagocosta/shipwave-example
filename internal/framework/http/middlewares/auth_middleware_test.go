package middlewares

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave-example/internal/framework/auth"
	"github.com/tiagocosta/shipwave-example/internal/mocks"
	"github.com/tiagocosta/shipwave-example/internal/usecase"
	"github.com/tiagocosta/shipwave/pkg/logtest"
	"github.com/tiagocosta/shipwave/pkg/logx"
)

type authMiddlewareTestSuite struct {
	suite.Suite
	userRepo     *mocks.UserRepositoryMock
	tokenManager *mocks.TokenManagerMock
	router       http.Handler
	// scope is the log scope of the requests, as the request id middleware
	// makes it.
	scope context.Context
	// reached is set by the protected handler, with what the middleware put
	// in the context.
	reached   bool
	user      *domain.User
	token     string
	sessionID uuid.UUID
}

func TestAuthMiddlewareTestSuite(t *testing.T) {
	suite.Run(t, new(authMiddlewareTestSuite))
}

func (suite *authMiddlewareTestSuite) SetupTest() {
	suite.userRepo = new(mocks.UserRepositoryMock)
	suite.tokenManager = new(mocks.TokenManagerMock)
	suite.reached = false
	suite.scope = logx.NewScope(context.Background(), slog.String("request_id", "r-1"))

	middleware := NewAuthMiddleware(usecase.NewValidateAccessTokenUsecase(suite.userRepo, suite.tokenManager))

	suite.router = middleware.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		suite.reached = true
		suite.user, _ = auth.GetAuthenticatedUser(r.Context())
		suite.token, _ = auth.GetAuthenticatedToken(r.Context())
		suite.sessionID, _ = auth.GetAuthenticatedSessionID(r.Context())
		w.WriteHeader(http.StatusOK)
	}))
}

// captureDefaultLog makes a recorder the default logger until the end of t:
// the middleware logs with slog's default, as the handlers do.
func captureDefaultLog(t *testing.T) *logtest.Recorder {
	log, logs := logtest.New()
	previous := slog.Default()
	slog.SetDefault(log)
	t.Cleanup(func() { slog.SetDefault(previous) })
	return logs
}

func (suite *authMiddlewareTestSuite) get(authorization string) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(suite.scope, http.MethodGet, "/protected", nil)
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	rec := httptest.NewRecorder()
	suite.router.ServeHTTP(rec, req)
	return rec
}

// assertError checks the status and that the body has the API error format:
// {"error": {"code": ..., "message": ...}}.
func (suite *authMiddlewareTestSuite) assertError(rec *httptest.ResponseRecorder, status int, code string) {
	suite.Equal(status, rec.Code, rec.Body.String())
	suite.False(suite.reached, "the protected handler must not run")
	suite.Equal("application/json; charset=utf-8", rec.Header().Get("Content-Type"))

	var body map[string]map[string]any
	suite.Require().NoError(json.Unmarshal(rec.Body.Bytes(), &body), rec.Body.String())
	suite.Require().Contains(body, "error", rec.Body.String())
	suite.Equal(code, body["error"]["code"])
	suite.NotEmpty(body["error"]["message"])
	suite.Len(body["error"], 2, "only code and message")
}

func (suite *authMiddlewareTestSuite) Test_GivenNoAuthorizationHeader_WhenCallProtectedRoute_ThenUnauthorized() {
	suite.assertError(suite.get(""), http.StatusUnauthorized, "UNAUTHORIZED")
}

func (suite *authMiddlewareTestSuite) Test_GivenMalformedAuthorizationHeader_WhenCallProtectedRoute_ThenUnauthorized() {
	for _, header := range []string{"Basic dXNlcjpwYXNz", "Bearer", "Bearer    ", "access-token"} {
		suite.SetupTest()
		suite.assertError(suite.get(header), http.StatusUnauthorized, "UNAUTHORIZED")
	}
}

func (suite *authMiddlewareTestSuite) Test_GivenInvalidToken_WhenCallProtectedRoute_ThenUnauthorized() {
	suite.tokenManager.On("ValidateAccessToken", mock.Anything, "expired-token").Return(nil, domain.ErrTokenExpired)

	suite.assertError(suite.get("Bearer expired-token"), http.StatusUnauthorized, "INVALID_OR_EXPIRED_TOKEN")
	suite.Equal([]slog.Attr{slog.String("request_id", "r-1")}, logx.Attrs(suite.scope), "no user is known")
}

func (suite *authMiddlewareTestSuite) Test_GivenDeletedUser_WhenCallProtectedRoute_ThenUnauthorized() {
	suite.tokenManager.On("ValidateAccessToken", mock.Anything, "access-token").Return(&domain.Token{UserID: 1}, nil)
	suite.userRepo.On("FindById", mock.Anything, uint(1)).Return(nil, domain.ErrUserNotFound)

	suite.assertError(suite.get("Bearer access-token"), http.StatusUnauthorized, "INVALID_OR_EXPIRED_TOKEN")
}

// A 401 tells the front-end to sign the user out, which a failure of the
// server must not do: the session may well be valid.
// The database down or out of connections: 503 with Retry-After, which the
// client may retry, and not a 401 either.
func (suite *authMiddlewareTestSuite) Test_GivenTheDatabaseUnavailable_WhenCallProtectedRoute_ThenServiceUnavailable() {
	unavailable := &pgconn.PgError{Code: "57P01", Message: "terminating connection due to administrator command"}
	for name, setup := range map[string]func(){
		"token lookup": func() {
			suite.tokenManager.On("ValidateAccessToken", mock.Anything, "access-token").Return(nil, unavailable)
		},
		"user lookup": func() {
			suite.tokenManager.On("ValidateAccessToken", mock.Anything, "access-token").Return(&domain.Token{UserID: 1}, nil)
			suite.userRepo.On("FindById", mock.Anything, uint(1)).Return(nil, unavailable)
		},
	} {
		suite.Run(name, func() {
			suite.SetupTest()
			logs := captureDefaultLog(suite.T())
			setup()

			rec := suite.get("Bearer access-token")

			suite.assertError(rec, http.StatusServiceUnavailable, domain.CodeUnavailable)
			suite.Equal("1", rec.Header().Get("Retry-After"))
			suite.NotContains(rec.Body.String(), "administrator", "internal details must not leak")
			logged, ok := logs.Find("http request unavailable")
			suite.Require().True(ok, "the cause of the 503 is logged")
			suite.Equal(slog.LevelWarn, logged.Level)
			suite.ErrorIs(logged.Attrs["error"].(error), unavailable)
			suite.Equal("/protected", logged.Attrs["path"])
			suite.Equal(0, logs.Count("http request failed"))
		})
	}
}

func (suite *authMiddlewareTestSuite) Test_GivenAnUnexpectedFailure_WhenCallProtectedRoute_ThenInternalServerError() {
	for name, setup := range map[string]func(){
		"token lookup": func() {
			suite.tokenManager.On("ValidateAccessToken", mock.Anything, "access-token").Return(nil, errors.New("db down"))
		},
		"user lookup": func() {
			suite.tokenManager.On("ValidateAccessToken", mock.Anything, "access-token").Return(&domain.Token{UserID: 1}, nil)
			suite.userRepo.On("FindById", mock.Anything, uint(1)).Return(nil, errors.New("db down"))
		},
	} {
		suite.Run(name, func() {
			suite.SetupTest()
			logs := captureDefaultLog(suite.T())
			setup()

			rec := suite.get("Bearer access-token")

			suite.assertError(rec, http.StatusInternalServerError, CodeInternalServerError)
			failed, ok := logs.Find("http request failed")
			suite.Require().True(ok, "the cause of the 500 is logged")
			suite.Equal(slog.LevelError, failed.Level)
			suite.ErrorContains(failed.Attrs["error"].(error), "db down")
			suite.Equal("/protected", failed.Attrs["path"])
			suite.Equal("r-1", failed.Attrs["request_id"])
			suite.NotContains(rec.Body.String(), "db down", "internal details must not leak")
		})
	}
}

func (suite *authMiddlewareTestSuite) Test_GivenInactiveUser_WhenCallProtectedRoute_ThenForbidden() {
	suite.tokenManager.On("ValidateAccessToken", mock.Anything, "access-token").Return(&domain.Token{UserID: 1}, nil)
	suite.userRepo.On("FindById", mock.Anything, uint(1)).Return(&domain.User{ID: 1, Active: false}, nil)

	suite.assertError(suite.get("Bearer access-token"), http.StatusForbidden, "ACCOUNT_INACTIVE")
}

func (suite *authMiddlewareTestSuite) Test_GivenABlockedUser_WhenCallProtectedRoute_ThenForbiddenEvenWhenActive() {
	blockedAt := time.Now()
	suite.tokenManager.On("ValidateAccessToken", mock.Anything, "access-token").Return(&domain.Token{UserID: 1}, nil)
	suite.userRepo.On("FindById", mock.Anything, uint(1)).Return(&domain.User{ID: 1, Active: true, BlockedAt: &blockedAt}, nil)

	suite.assertError(suite.get("Bearer access-token"), http.StatusForbidden, "ACCOUNT_BLOCKED")
	suite.False(suite.reached)
	suite.Equal([]slog.Attr{slog.String("request_id", "r-1"), slog.Any("user_id", uint(1))}, logx.Attrs(suite.scope),
		"the refusal is logged with the user, a token without a session with none")
}

func (suite *authMiddlewareTestSuite) Test_GivenValidToken_WhenCallProtectedRoute_ThenTheContextHasTheAuthentication() {
	sessionID := uuid.New()
	suite.tokenManager.On("ValidateAccessToken", mock.Anything, "access-token").
		Return(&domain.Token{UserID: 1, SessionID: &sessionID}, nil)
	suite.userRepo.On("FindById", mock.Anything, uint(1)).Return(&domain.User{ID: 1, Active: true}, nil)

	rec := suite.get("bearer access-token")

	suite.Equal(http.StatusOK, rec.Code, rec.Body.String())
	suite.True(suite.reached)
	suite.Require().NotNil(suite.user)
	suite.Equal(uint(1), suite.user.ID)
	suite.Equal("access-token", suite.token)
	suite.Equal(sessionID, suite.sessionID)
	suite.Equal([]slog.Attr{slog.String("request_id", "r-1"), slog.Any("user_id", uint(1)), slog.String("session_id", sessionID.String())},
		logx.Attrs(suite.scope), "the logs of the request say who, by ids")
}

func (suite *authMiddlewareTestSuite) Test_GivenAUserWithRoles_WhenCallProtectedRoute_ThenTheHandlerSeesTheRoles() {
	suite.tokenManager.On("ValidateAccessToken", mock.Anything, "access-token").Return(&domain.Token{UserID: 1}, nil)
	suite.userRepo.On("FindById", mock.Anything, uint(1)).
		Return(&domain.User{ID: 1, Active: true, Roles: []domain.Role{domain.RoleAdmin}}, nil)

	rec := suite.get("Bearer access-token")

	suite.Equal(http.StatusOK, rec.Code, rec.Body.String())
	suite.Require().NotNil(suite.user)
	suite.True(suite.user.HasRole(domain.RoleAdmin), "the roles as the database has them, at each request")
}

// A token without a session (such as one issued before sessions existed)
// authenticates the user, with no session in the context.
func (suite *authMiddlewareTestSuite) Test_GivenTokenWithoutSession_WhenCallProtectedRoute_ThenTheContextHasNoSession() {
	suite.tokenManager.On("ValidateAccessToken", mock.Anything, "access-token").Return(&domain.Token{UserID: 1}, nil)
	suite.userRepo.On("FindById", mock.Anything, uint(1)).Return(&domain.User{ID: 1, Active: true}, nil)

	rec := suite.get("Bearer access-token")

	suite.Equal(http.StatusOK, rec.Code)
	suite.Require().NotNil(suite.user)
	suite.Equal(uuid.Nil, suite.sessionID)
}
