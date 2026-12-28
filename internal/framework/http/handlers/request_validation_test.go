package handlers

import (
	"encoding/json"
	"github.com/tiagocosta/shipwave-example/internal/framework/auth"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave/pkg/authcookie"
)

// requestValidationTestSuite checks that an invalid request body is answered
// with 400 VALIDATION_ERROR, never with a 500. The handlers get no usecase: an
// invalid body must be refused before the usecase runs.
type requestValidationTestSuite struct {
	suite.Suite
	router *http.ServeMux
}

func TestRequestValidationTestSuite(t *testing.T) {
	suite.Run(t, new(requestValidationTestSuite))
}

// authenticated runs h with what the auth middleware puts in the context.
func authenticated(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sessionID := uuid.New()
		ctx := auth.WithAuthentication(r.Context(), &domain.User{ID: 1, Active: true}, "access-token", &sessionID)
		h(w, r.WithContext(ctx))
	}
}

func (suite *requestValidationTestSuite) SetupTest() {
	r := http.NewServeMux()
	r.HandleFunc("POST /auth/login", NewAuthHandler(AuthUsecases{}, authcookie.RefreshToken{}).Login)
	r.HandleFunc("POST /auth/forgot-password", NewAuthHandler(AuthUsecases{}, authcookie.RefreshToken{}).ForgotPassword)
	r.HandleFunc("POST /auth/reset-password", NewAuthHandler(AuthUsecases{}, authcookie.RefreshToken{}).ResetPassword)
	r.HandleFunc("POST /users", NewRegistrationHandler(RegistrationUsecases{}).SignUp)
	r.HandleFunc("POST /users/activate", NewRegistrationHandler(RegistrationUsecases{}).Activate)
	r.HandleFunc("POST /users/resend-activation", NewRegistrationHandler(RegistrationUsecases{}).ResendActivation)
	r.HandleFunc("PUT /users/me", authenticated(NewAccountHandler(AccountUsecases{}, authcookie.RefreshToken{}).Update))
	r.HandleFunc("PATCH /users/me/password", authenticated(NewAccountHandler(AccountUsecases{}, authcookie.RefreshToken{}).ChangePassword))
	r.HandleFunc("DELETE /users/me", authenticated(NewAccountHandler(AccountUsecases{}, authcookie.RefreshToken{}).Delete))
	suite.router = r
}

func (suite *requestValidationTestSuite) send(method, route, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, route, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	suite.router.ServeHTTP(rec, req)
	return rec
}

// assertValidationError checks the 400 VALIDATION_ERROR and returns its message.
func (suite *requestValidationTestSuite) assertValidationError(method, route, body string) string {
	rec := suite.send(method, route, body)

	suite.Equal(http.StatusBadRequest, rec.Code, "%s %s %s: %s", method, route, body, rec.Body.String())

	var response struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	suite.Require().NoError(json.Unmarshal(rec.Body.Bytes(), &response), rec.Body.String())
	suite.Equal("VALIDATION_ERROR", response.Error.Code, "%s %s %s", method, route, body)
	return response.Error.Message
}

func (suite *requestValidationTestSuite) Test_GivenMalformedJSON_WhenCallHandler_ThenValidationError() {
	routes := []struct{ method, route string }{
		{http.MethodPost, "/auth/login"},
		{http.MethodPost, "/auth/forgot-password"},
		{http.MethodPost, "/auth/reset-password"},
		{http.MethodPost, "/users"},
		{http.MethodPost, "/users/activate"},
		{http.MethodPost, "/users/resend-activation"},
		{http.MethodPut, "/users/me"},
		{http.MethodPatch, "/users/me/password"},
		{http.MethodDelete, "/users/me"},
	}

	for _, tc := range routes {
		suite.Equal("invalid JSON body: malformed JSON", suite.assertValidationError(tc.method, tc.route, `{"email":`))
		suite.Equal("request body is required", suite.assertValidationError(tc.method, tc.route, ""))
	}
}

func (suite *requestValidationTestSuite) Test_GivenWrongFieldType_WhenCallHandler_ThenValidationError() {
	suite.assertValidationError(http.MethodPost, "/users", `{"email": 42}`)
	suite.assertValidationError(http.MethodPut, "/users/me", `{"first_name": true}`)
}

func (suite *requestValidationTestSuite) Test_GivenMissingRequiredFields_WhenCallHandler_ThenValidationError() {
	cases := []struct {
		method, route, body, message string
	}{
		{http.MethodPost, "/auth/login", `{"email":"test@test.com"}`, "password is required"},
		{http.MethodPost, "/auth/login", `{"email":"not-an-email","password":"Pass123#"}`, "email must be a valid email"},
		{http.MethodPost, "/auth/forgot-password", `{}`, "email is required"},
		{http.MethodPost, "/auth/reset-password", `{"token":"raw-token"}`, "new_password is required"},
		{http.MethodPost, "/users/activate", `{}`, "token is required"},
		{http.MethodPost, "/users/resend-activation", `{"email":"not-an-email"}`, "email must be a valid email"},
		{http.MethodPatch, "/users/me/password", `{"current_password":"Pass123#"}`, "new_password is required"},
		{http.MethodDelete, "/users/me", `{}`, "current_password is required"},
	}

	for _, tc := range cases {
		suite.Equal(tc.message, suite.assertValidationError(tc.method, tc.route, tc.body), "%s %s", tc.method, tc.route)
	}
}
