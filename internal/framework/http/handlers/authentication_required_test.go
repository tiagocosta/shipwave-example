package handlers

import (
	"context"
	"encoding/json"
	"github.com/tiagocosta/shipwave-example/internal/framework/auth"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave-example/internal/framework/http/middlewares"
	"github.com/tiagocosta/shipwave/pkg/authcookie"
)

// authenticationRequiredTestSuite checks that a protected handler without the
// authentication in the context (registered without the auth middleware)
// answers 401 UNAUTHORIZED, never a 500. The handlers get no usecase: they
// must stop before calling it.
type authenticationRequiredTestSuite struct {
	suite.Suite
}

func TestAuthenticationRequiredTestSuite(t *testing.T) {
	suite.Run(t, new(authenticationRequiredTestSuite))
}

// serve calls handler with ctx as the request context.
func (suite *authenticationRequiredTestSuite) serve(ctx context.Context, handler http.HandlerFunc, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler(rec, req)
	return rec
}

func (suite *authenticationRequiredTestSuite) assertUnauthorized(rec *httptest.ResponseRecorder) {
	suite.Equal(http.StatusUnauthorized, rec.Code, rec.Body.String())

	var response struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	suite.Require().NoError(json.Unmarshal(rec.Body.Bytes(), &response), rec.Body.String())
	suite.Equal("UNAUTHORIZED", response.Error.Code)
}

// The contexts below have everything the auth middleware sets but one item.
var (
	activeUser    = &domain.User{ID: 1, Active: true}
	someSessionID = uuid.New()

	withoutToken   = auth.WithAuthentication(context.Background(), activeUser, "", &someSessionID)
	withoutUser    = auth.WithAuthentication(context.Background(), nil, "access-token", &someSessionID)
	withoutSession = auth.WithAuthentication(context.Background(), activeUser, "access-token", nil)
)

const changePasswordBody = `{"current_password":"Pass123#","new_password":"NewPass123#"}`

func (suite *authenticationRequiredTestSuite) Test_GivenNoToken_WhenLogout_ThenUnauthorized() {
	logout := NewAuthHandler(AuthUsecases{}, authcookie.RefreshToken{Transport: authcookie.TransportCookie}).Logout

	for name, ctx := range map[string]context.Context{"no authentication": context.Background(), "no token": withoutToken} {
		rec := suite.serve(ctx, logout, "")

		suite.assertUnauthorized(rec)
		suite.Empty(rec.Result().Cookies(), "%s: the cookie is only cleared after the session is revoked", name)
	}
}

func (suite *authenticationRequiredTestSuite) Test_GetAuthenticatedToken() {
	token, err := auth.GetAuthenticatedToken(withoutSession)

	suite.NoError(err)
	suite.Equal("access-token", token)
}

func (suite *authenticationRequiredTestSuite) Test_GivenNoUser_WhenCallProtectedHandler_ThenUnauthorized() {
	for name, handler := range map[string]http.HandlerFunc{
		"me":              NewAccountHandler(AccountUsecases{}, authcookie.RefreshToken{}).Me,
		"update":          NewAccountHandler(AccountUsecases{}, authcookie.RefreshToken{}).Update,
		"change password": NewAccountHandler(AccountUsecases{}, authcookie.RefreshToken{}).ChangePassword,
		"delete account":  NewAccountHandler(AccountUsecases{}, authcookie.RefreshToken{}).Delete,
		"list sessions":   NewSessionsHandler(SessionsUsecases{}).List,
		"revoke session":  NewSessionsHandler(SessionsUsecases{}).Revoke,
		"revoke others":   NewSessionsHandler(SessionsUsecases{}).RevokeOthers,
	} {
		for ctxName, ctx := range map[string]context.Context{"no authentication": context.Background(), "no user": withoutUser} {
			rec := suite.serve(ctx, handler, changePasswordBody)

			suite.Equal(http.StatusUnauthorized, rec.Code, "%s, %s: %s", name, ctxName, rec.Body.String())
			suite.assertUnauthorized(rec)
		}
	}
}

func (suite *authenticationRequiredTestSuite) Test_GivenNoSession_WhenCallSessionHandler_ThenUnauthorized() {
	for name, handler := range map[string]http.HandlerFunc{
		"change password": NewAccountHandler(AccountUsecases{}, authcookie.RefreshToken{}).ChangePassword,
		"list sessions":   NewSessionsHandler(SessionsUsecases{}).List,
		"revoke session":  NewSessionsHandler(SessionsUsecases{}).Revoke,
		"revoke others":   NewSessionsHandler(SessionsUsecases{}).RevokeOthers,
	} {
		rec := suite.serve(withoutSession, handler, changePasswordBody)

		suite.Equal(http.StatusUnauthorized, rec.Code, "%s: %s", name, rec.Body.String())
		suite.assertUnauthorized(rec)
	}
}

func (suite *authenticationRequiredTestSuite) Test_MiddlewareErrorsHaveTheFormatOfRespondError() {
	// an error of the auth middleware (no Authorization header)...
	next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { suite.Fail("the request must stop at the middleware") })
	fromMiddleware := suite.serve(context.Background(), middlewares.NewAuthMiddleware(nil).Middleware(next).ServeHTTP, "")

	// ...and the same error from a handler
	fromHandler := suite.serve(context.Background(), func(w http.ResponseWriter, r *http.Request) {
		RespondError(w, r, domain.ErrUnauthorized)
	}, "")

	suite.Equal(fromHandler.Code, fromMiddleware.Code)
	suite.Equal(fromHandler.Header().Get("Content-Type"), fromMiddleware.Header().Get("Content-Type"))

	var handlerBody, middlewareBody APIResponse[any]
	suite.Require().NoError(json.Unmarshal(fromHandler.Body.Bytes(), &handlerBody))
	suite.Require().NoError(json.Unmarshal(fromMiddleware.Body.Bytes(), &middlewareBody))
	suite.Require().NotNil(middlewareBody.Error, fromMiddleware.Body.String())
	suite.Equal(handlerBody.Error.Code, middlewareBody.Error.Code)
	suite.NotEmpty(middlewareBody.Error.Message)

	var raw map[string]map[string]any
	suite.Require().NoError(json.Unmarshal(fromMiddleware.Body.Bytes(), &raw))
	suite.Len(raw, 1, "only the error key: %s", fromMiddleware.Body.String())
	suite.Len(raw["error"], 2, "only code and message: %s", fromMiddleware.Body.String())
}
