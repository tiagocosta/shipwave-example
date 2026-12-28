package handlers

import (
	"encoding/json"
	"github.com/tiagocosta/shipwave-example/internal/framework/auth"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave-example/internal/mocks"
	"github.com/tiagocosta/shipwave-example/internal/usecase"
	"github.com/tiagocosta/shipwave/pkg/authcookie"
)

const (
	testCookieName  = "test_refresh_token"
	testCookiePath  = "/api/v1/auth"
	testAPIHost     = "api.example.com"
	testFrontendURL = "https://app.example.com"
)

// refreshCookieTestSuite checks how login, refresh and logout carry the
// refresh token for each REFRESH_TOKEN_TRANSPORT.
type refreshCookieTestSuite struct {
	suite.Suite
	userRepo     *mocks.UserRepositoryMock
	tokenManager *mocks.TokenManagerMock
	router       *http.ServeMux
}

func TestRefreshCookieTestSuite(t *testing.T) {
	suite.Run(t, new(refreshCookieTestSuite))
}

func (suite *refreshCookieTestSuite) SetupTest() {
	suite.userRepo = new(mocks.UserRepositoryMock)
	suite.tokenManager = new(mocks.TokenManagerMock)
	suite.useTransport(authcookie.TransportCookie)
}

// useTransport builds the router with the handlers configured for transport.
func (suite *refreshCookieTestSuite) useTransport(transport authcookie.Transport) {
	refreshCookie := authcookie.RefreshToken{
		Transport:      transport,
		Name:           testCookieName,
		Path:           testCookiePath,
		Secure:         true,
		Persist:        true,
		MaxAge:         time.Hour,
		SameSite:       http.SameSiteStrictMode,
		AllowedOrigins: []string{testFrontendURL},
	}

	passwordHasher := new(mocks.PasswordHasherMock)
	passwordHasher.On("Compare", mock.Anything, mock.Anything).Return(nil)

	login := usecase.NewLoginUsecase(suite.userRepo, passwordHasher, suite.tokenManager, mocks.AllowingAttempts())
	refresh := usecase.NewRefreshTokenUsecase(suite.userRepo, suite.tokenManager)
	logout := usecase.NewLogoutUsecase(suite.tokenManager)

	logoutHandler := NewAuthHandler(AuthUsecases{Logout: logout}, refreshCookie).Logout

	r := http.NewServeMux()
	r.HandleFunc("POST "+testCookiePath+"/login", NewAuthHandler(AuthUsecases{Login: login}, refreshCookie).Login)
	r.HandleFunc("POST "+testCookiePath+"/refresh", NewAuthHandler(AuthUsecases{Refresh: refresh}, refreshCookie).Refresh)
	r.HandleFunc("POST "+testCookiePath+"/logout", func(w http.ResponseWriter, r *http.Request) {
		// set by the auth middleware
		ctx := auth.WithAuthentication(r.Context(), suite.activeUser(), "access-token", nil)
		logoutHandler(w, r.WithContext(ctx))
	})
	suite.router = r
}

func (suite *refreshCookieTestSuite) activeUser() *domain.User {
	return &domain.User{ID: 1, Email: "test@test.com", Password: "hashed", Active: true}
}

func (suite *refreshCookieTestSuite) expectLogin() {
	suite.userRepo.On("FindByEmail", mock.Anything, "test@test.com").Return(suite.activeUser(), nil)
	suite.tokenManager.On("IssueTokenPair", mock.Anything, uint(1), mock.Anything).
		Return(&domain.TokenPair{AccessToken: "access-token", RefreshToken: "refresh-token", ExpiresIn: 900}, nil)
}

func (suite *refreshCookieTestSuite) expectRefresh(rawRefreshToken string) {
	suite.tokenManager.On("ValidateRefreshToken", mock.Anything, rawRefreshToken).Return(&domain.Token{UserID: 1}, nil)
	suite.userRepo.On("FindById", mock.Anything, uint(1)).Return(suite.activeUser(), nil)
	suite.tokenManager.On("RotateRefreshToken", mock.Anything, rawRefreshToken, mock.Anything).
		Return(&domain.TokenPair{AccessToken: "new-access-token", RefreshToken: "new-refresh-token", ExpiresIn: 900}, nil)
}

// post sends a request to the auth route, with an optional JSON body, refresh
// token cookie and Origin header.
func (suite *refreshCookieTestSuite) post(route, body, cookie, origin string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "https://"+testAPIHost+testCookiePath+route, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: testCookieName, Value: cookie})
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}

	rec := httptest.NewRecorder()
	suite.router.ServeHTTP(rec, req)
	return rec
}

// cookie returns the refresh token cookie set by the response, or nil.
func (suite *refreshCookieTestSuite) cookie(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == testCookieName {
			return c
		}
	}
	return nil
}

// data decodes the "data" object of the response.
func (suite *refreshCookieTestSuite) data(rec *httptest.ResponseRecorder) map[string]any {
	var body struct {
		Data map[string]any `json:"data"`
	}
	suite.Require().NoError(json.Unmarshal(rec.Body.Bytes(), &body), rec.Body.String())
	return body.Data
}

// errorCode decodes the "error.code" of the response.
func (suite *refreshCookieTestSuite) errorCode(rec *httptest.ResponseRecorder) string {
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	suite.Require().NoError(json.Unmarshal(rec.Body.Bytes(), &body), rec.Body.String())
	return body.Error.Code
}

const loginBody = `{"email":"test@test.com","password":"Pass123#"}`

func (suite *refreshCookieTestSuite) Test_GivenCookieTransport_WhenLogin_ThenRefreshTokenIsOnlyInTheCookie() {
	suite.expectLogin()

	rec := suite.post("/login", loginBody, "", "")

	suite.Require().Equal(http.StatusOK, rec.Code, rec.Body.String())
	cookie := suite.cookie(rec)
	suite.Require().NotNil(cookie)
	suite.Equal("refresh-token", cookie.Value)
	suite.True(cookie.HttpOnly)
	suite.True(cookie.Secure)
	suite.Equal(testCookiePath, cookie.Path)
	suite.Equal(http.SameSiteStrictMode, cookie.SameSite)

	data := suite.data(rec)
	suite.Equal("access-token", data["access_token"])
	suite.NotContains(data, "refresh_token", "the JavaScript of the page must not see the refresh token")
}

func (suite *refreshCookieTestSuite) Test_GivenBodyTransport_WhenLogin_ThenRefreshTokenIsOnlyInTheBody() {
	suite.useTransport(authcookie.TransportBody)
	suite.expectLogin()

	rec := suite.post("/login", loginBody, "", "")

	suite.Require().Equal(http.StatusOK, rec.Code, rec.Body.String())
	suite.Nil(suite.cookie(rec))
	suite.Equal("refresh-token", suite.data(rec)["refresh_token"])
}

func (suite *refreshCookieTestSuite) Test_GivenBothTransport_WhenLogin_ThenRefreshTokenIsInTheCookieAndTheBody() {
	suite.useTransport(authcookie.TransportBoth)
	suite.expectLogin()

	rec := suite.post("/login", loginBody, "", "")

	suite.Require().Equal(http.StatusOK, rec.Code, rec.Body.String())
	suite.Require().NotNil(suite.cookie(rec))
	suite.Equal("refresh-token", suite.data(rec)["refresh_token"])
}

func (suite *refreshCookieTestSuite) Test_GivenCookieTransport_WhenRefreshWithTheCookie_ThenTheCookieIsRotated() {
	suite.expectRefresh("refresh-token")

	rec := suite.post("/refresh", "", "refresh-token", testFrontendURL)

	suite.Require().Equal(http.StatusOK, rec.Code, rec.Body.String())
	cookie := suite.cookie(rec)
	suite.Require().NotNil(cookie)
	suite.Equal("new-refresh-token", cookie.Value)

	data := suite.data(rec)
	suite.Equal("new-access-token", data["access_token"])
	suite.NotContains(data, "refresh_token")
	suite.tokenManager.AssertExpectations(suite.T())
}

func (suite *refreshCookieTestSuite) Test_GivenCookieTransport_WhenRefreshWithoutTheCookie_ThenUnauthorized() {
	rec := suite.post("/refresh", `{"refresh_token":"refresh-token"}`, "", "")

	suite.Equal(http.StatusUnauthorized, rec.Code)
	suite.Equal("MISSING_REFRESH_TOKEN", suite.errorCode(rec))
	suite.tokenManager.AssertNotCalled(suite.T(), "ValidateRefreshToken", mock.Anything, mock.Anything)
}

func (suite *refreshCookieTestSuite) Test_GivenCookieTransport_WhenRefreshFromAnotherOrigin_ThenForbidden() {
	rec := suite.post("/refresh", "", "refresh-token", "https://evil.example.com")

	suite.Equal(http.StatusForbidden, rec.Code)
	suite.Equal("ORIGIN_NOT_ALLOWED", suite.errorCode(rec))
	suite.Nil(suite.cookie(rec), "a forged request must not touch the cookie")
	suite.tokenManager.AssertNotCalled(suite.T(), "ValidateRefreshToken", mock.Anything, mock.Anything)
}

func (suite *refreshCookieTestSuite) Test_GivenCookieTransport_WhenRefreshWithAnExpiredToken_ThenTheCookieIsCleared() {
	suite.tokenManager.On("ValidateRefreshToken", mock.Anything, "old-token").Return(nil, domain.ErrTokenExpired)

	rec := suite.post("/refresh", "", "old-token", "")

	suite.Equal(http.StatusBadRequest, rec.Code)
	cookie := suite.cookie(rec)
	suite.Require().NotNil(cookie)
	suite.Empty(cookie.Value)
	suite.Negative(cookie.MaxAge)
}

func (suite *refreshCookieTestSuite) Test_GivenBodyTransport_WhenRefreshWithTheBody_ThenTheTokenIsInTheBody() {
	suite.useTransport(authcookie.TransportBody)
	suite.expectRefresh("refresh-token")

	rec := suite.post("/refresh", `{"refresh_token":"refresh-token"}`, "", "")

	suite.Require().Equal(http.StatusOK, rec.Code, rec.Body.String())
	suite.Nil(suite.cookie(rec))
	suite.Equal("new-refresh-token", suite.data(rec)["refresh_token"])
}

func (suite *refreshCookieTestSuite) Test_GivenBodyTransport_WhenRefreshWithoutToken_ThenUnauthorized() {
	suite.useTransport(authcookie.TransportBody)

	rec := suite.post("/refresh", "", "refresh-token", "")

	suite.Equal(http.StatusUnauthorized, rec.Code)
	suite.Equal("MISSING_REFRESH_TOKEN", suite.errorCode(rec))
}

func (suite *refreshCookieTestSuite) Test_GivenInvalidJSON_WhenRefresh_ThenValidationError() {
	rec := suite.post("/refresh", `{"refresh_token":`, "refresh-token", "")

	suite.Equal(http.StatusBadRequest, rec.Code)
	suite.Equal("VALIDATION_ERROR", suite.errorCode(rec))
}

func (suite *refreshCookieTestSuite) Test_GivenCookieTransport_WhenLogout_ThenTheCookieIsCleared() {
	suite.tokenManager.On("RevokeSession", mock.Anything, "access-token").Return(nil)

	rec := suite.post("/logout", "", "refresh-token", "")

	suite.Equal(http.StatusNoContent, rec.Code)
	cookie := suite.cookie(rec)
	suite.Require().NotNil(cookie)
	suite.Empty(cookie.Value)
	suite.Equal(testCookiePath, cookie.Path)
	suite.Negative(cookie.MaxAge)
	suite.tokenManager.AssertExpectations(suite.T())
}

// The session keeps the client's user agent and IP: the IP is the one shipwave
// resolved into RemoteAddr (HTTP_SERVER_TRUSTED_PROXIES), read with httpx.ClientIP.
func (suite *refreshCookieTestSuite) Test_GivenAClient_WhenLoginAndRefresh_ThenTheSessionHasItsUserAgentAndIP() {
	want := domain.NewSessionMetadata("test-agent/1.0", "203.0.113.7")
	suite.userRepo.On("FindByEmail", mock.Anything, "test@test.com").Return(suite.activeUser(), nil)
	suite.tokenManager.On("IssueTokenPair", mock.Anything, uint(1), want).
		Return(&domain.TokenPair{AccessToken: "access-token", RefreshToken: "refresh-token", ExpiresIn: 900}, nil)
	suite.tokenManager.On("ValidateRefreshToken", mock.Anything, "refresh-token").Return(&domain.Token{UserID: 1}, nil)
	suite.userRepo.On("FindById", mock.Anything, uint(1)).Return(suite.activeUser(), nil)
	suite.tokenManager.On("RotateRefreshToken", mock.Anything, "refresh-token", want).
		Return(&domain.TokenPair{AccessToken: "new-access-token", RefreshToken: "new-refresh-token", ExpiresIn: 900}, nil)

	for route, body := range map[string]string{"/login": loginBody, "/refresh": ""} {
		req := httptest.NewRequest(http.MethodPost, "https://"+testAPIHost+testCookiePath+route, strings.NewReader(body))
		req.RemoteAddr = "203.0.113.7:0"
		req.Header.Set("User-Agent", "test-agent/1.0")
		req.AddCookie(&http.Cookie{Name: testCookieName, Value: "refresh-token"})
		rec := httptest.NewRecorder()
		suite.router.ServeHTTP(rec, req)

		suite.Equal(http.StatusOK, rec.Code, "%s: %s", route, rec.Body.String())
	}
	suite.tokenManager.AssertExpectations(suite.T())
}
