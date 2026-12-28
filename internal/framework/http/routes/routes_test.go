package routes

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave-example/internal/framework/http/handlers"
	"github.com/tiagocosta/shipwave-example/internal/framework/http/middlewares"
	"github.com/tiagocosta/shipwave-example/internal/mocks"
	"github.com/tiagocosta/shipwave-example/internal/usecase"
	"github.com/tiagocosta/shipwave/pkg/ratelimit"
)

// The path syntax of the router: every parameter starts with paramStart, the
// parameter of the session routes is sessionIDParam, and the id of the admin
// and the entity routes idParam.
const (
	paramStart     = "{"
	sessionIDParam = "{session_id}"
	idParam        = "{id}"
)

// adminPrefix is the path of the admin routes, which act on any user: their
// usecases let only the admins in.
const adminPrefix = APIBasePath + "/admin/"

// publicRoutes are the only routes reachable without authentication.
var publicRoutes = map[string]bool{
	"GET /livez":                                       true,
	"GET /readyz":                                      true,
	"POST " + AuthBasePath + "/login":                  true,
	"POST " + AuthBasePath + "/refresh":                true,
	"POST " + AuthBasePath + "/forgot-password":        true,
	"POST " + AuthBasePath + "/reset-password":         true,
	"POST " + APIBasePath + "/users":                   true,
	"POST " + APIBasePath + "/users/activate":          true,
	"POST " + APIBasePath + "/users/resend-activation": true,
}

// protectedRoutes are the routes behind the auth middleware.
var protectedRoutes = []string{
	"POST " + AuthBasePath + "/logout",
	"GET " + APIBasePath + "/users/me",
	"PUT " + APIBasePath + "/users/me",
	"DELETE " + APIBasePath + "/users/me",
	"PATCH " + APIBasePath + "/users/me/password",
	"GET " + APIBasePath + "/sessions",
	"DELETE " + APIBasePath + "/sessions",
	"DELETE " + APIBasePath + "/sessions/" + sessionIDParam,
	"GET " + APIBasePath + "/admin/users",
	"GET " + APIBasePath + "/admin/users/" + idParam,
	"PUT " + APIBasePath + "/admin/users/" + idParam + "/roles",
	"POST " + APIBasePath + "/admin/users/" + idParam + "/block",
	"POST " + APIBasePath + "/admin/users/" + idParam + "/unblock",
	"DELETE " + APIBasePath + "/admin/users/" + idParam,
	"GET " + APIBasePath + "/admin/actions",
}

// selfServicePrefixes are the paths a protected route may have: each one acts
// only on the authenticated user, never on a user picked by the client.
var selfServicePrefixes = []string{
	APIBasePath + "/users/me",
	APIBasePath + "/sessions",
	AuthBasePath + "/logout",
}

// resourcePrefixes are the paths of the app's own data, such as the routes of
// make entity: any signed-in user reaches them, so who may do what is decided
// in their usecases, checking the user's roles where it matters.
var resourcePrefixes = []string{}

type routesTestSuite struct {
	suite.Suite
	router http.Handler
	routes []Route
}

func TestRoutesTestSuite(t *testing.T) {
	suite.Run(t, new(routesTestSuite))
}

// refusingLimiter refuses every request.
type refusingLimiter struct{}

func (refusingLimiter) Allow(context.Context, string, ratelimit.Limit) (ratelimit.Result, error) {
	return ratelimit.Result{RetryAfter: time.Minute}, nil
}

func (refusingLimiter) Reset(context.Context, string) error { return nil }

func (refusingLimiter) Ping(context.Context) error { return nil }

func (suite *routesTestSuite) SetupTest() {
	// The handlers are never reached: the protected routes are called without
	// a token, and the auth middleware answers before them; the public ones
	// are called past the limit, and the rate limit middleware answers.
	suite.router = NewRouter(&Handlers{Health: handlers.NewHealthHandler()}, &Middlewares{
		AuthMiddleware:      middlewares.NewAuthMiddleware(nil),
		RateLimitMiddleware: middlewares.NewRateLimitMiddleware(refusingLimiter{}, "auth", ratelimit.Limit{Requests: 1, Period: time.Minute}, nil),
	})
	suite.routes = listRoutes(suite.T(), suite.router)
}

// probes are the routes of the load balancer or of Kubernetes.
var probes = map[string]bool{"/livez": true, "/readyz": true}

// Every public route but the probes takes a password, an e-mail or a token
// anyone may try to guess or flood: each client IP has a limit there.
func (suite *routesTestSuite) Test_GivenTheRouter_WhenCallAPublicRoutePastTheLimit_ThenTooManyRequests() {
	for route := range publicRoutes {
		method, path, _ := strings.Cut(route, " ")
		if probes[path] {
			continue // not limited, see the test below
		}
		rec := httptest.NewRecorder()
		suite.router.ServeHTTP(rec, httptest.NewRequest(method, path, nil))

		suite.Equal(http.StatusTooManyRequests, rec.Code, "%s must be behind the rate limit middleware", route)
	}
}

// The probes are called every few seconds, from the same addresses: a limit
// would take a healthy app out of the load balancer.
func (suite *routesTestSuite) Test_GivenTheRouter_WhenCallAProbePastTheLimit_ThenItIsServed() {
	for path := range probes {
		for range 3 {
			rec := httptest.NewRecorder()
			suite.router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))

			suite.Equal(http.StatusOK, rec.Code, path)
		}
	}
}

func (suite *routesTestSuite) registeredProtectedRoutes() []Route {
	var protected []Route
	for _, route := range suite.routes {
		if !publicRoutes[route.Method+" "+route.Path] {
			protected = append(protected, route)
		}
	}
	return protected
}

// The API surface is pinned: adding, removing or moving a route fails here,
// so the change is made on purpose, and checked by the tests below.
func (suite *routesTestSuite) Test_GivenTheRouter_WhenListRoutes_ThenTheyAreTheExpectedOnes() {
	expected := append([]string{}, protectedRoutes...)
	for route := range publicRoutes {
		expected = append(expected, route)
	}

	var registered []string
	for _, route := range suite.routes {
		registered = append(registered, route.Method+" "+route.Path)
	}

	suite.ElementsMatch(expected, registered)
}

func (suite *routesTestSuite) Test_GivenTheRouter_WhenCallAProtectedRouteWithoutToken_ThenUnauthorized() {
	protected := suite.registeredProtectedRoutes()
	suite.NotEmpty(protected)

	for _, route := range protected {
		path := concretePath(route.Path)
		rec := httptest.NewRecorder()
		suite.router.ServeHTTP(rec, httptest.NewRequest(route.Method, path, nil))

		// the message of the auth middleware: a handler that refuses a request
		// without a user in the context would also answer 401, but only the
		// middleware proves that the route is in the protected group
		suite.Equal(http.StatusUnauthorized, rec.Code, "%s %s must require authentication", route.Method, route.Path)
		suite.Contains(rec.Body.String(), "authorization header is required", "%s %s must be behind the auth middleware", route.Method, route.Path)
	}
}

// concretePath is path with values for its parameters.
func concretePath(path string) string {
	path = strings.ReplaceAll(path, sessionIDParam, "00000000-0000-0000-0000-000000000000")
	return strings.ReplaceAll(path, idParam, "7")
}

func isAdminRoute(route Route) bool {
	return route.Path == strings.TrimSuffix(adminPrefix, "/") || strings.HasPrefix(route.Path, adminPrefix)
}

// Being authenticated is not being authorized. A protected route such as
// GET /users/:id would let any signed-in user read, or delete, someone else's
// account. A route like that needs its own authorization check, as the admin
// routes have (see the test below); once it has one, add it to this test as
// an exception, with the check that guards it.
func (suite *routesTestSuite) Test_GivenTheRouter_WhenListProtectedRoutes_ThenEachActsOnlyOnTheAuthenticatedUser() {
	for _, route := range suite.registeredProtectedRoutes() {
		if isAdminRoute(route) {
			continue // admins only, see the test below
		}
		selfService := false
		for _, prefix := range append(selfServicePrefixes, resourcePrefixes...) {
			if route.Path == prefix || strings.HasPrefix(route.Path, prefix+"/") {
				selfService = true
			}
		}

		suite.True(selfService, "%s %s acts on data chosen by the client, not on the authenticated user", route.Method, route.Path)
	}
}

func (suite *routesTestSuite) Test_GivenTheRouter_WhenListRoutes_ThenNoRouteReadsOrDeletesAnotherUser() {
	for _, route := range suite.routes {
		if isAdminRoute(route) {
			continue // admins only, see the test below
		}
		suite.NotContains(route.Path, "/users/"+paramStart, "%s %s", route.Method, route.Path)
		suite.False(route.Method == http.MethodGet && route.Path == APIBasePath+"/users",
			"listing every user must not be open to any signed-in user")
	}
}

// GET /users/{id} was the classic hole of an API: any signed-in user reading
// anyone. The check above relies on the path syntax of the router: written in
// another syntax, a parameter would not be one.
func (suite *routesTestSuite) Test_GivenTheRouter_WhenAPathHasAParameter_ThenItUsesTheRouterSyntax() {
	for _, route := range suite.routes {
		suite.NotContains(route.Path, ":", "%s %s", route.Method, route.Path)
	}
}

// The admin routes act on any user: each one must refuse a signed-in user who
// is not an admin, before reading or changing anything. The repositories of
// the admin usecases have no expectation: a call to them fails the test.
func (suite *routesTestSuite) Test_GivenAUserWhoIsNotAnAdmin_WhenCallAnAdminRoute_ThenForbiddenBeforeAnyRead() {
	tokenManager := new(mocks.TokenManagerMock)
	tokenManager.On("ValidateAccessToken", mock.Anything, "access-token").Return(&domain.Token{UserID: 2}, nil)
	authRepo := new(mocks.UserRepositoryMock)
	authRepo.On("FindById", mock.Anything, uint(2)).Return(&domain.User{ID: 2, Active: true, Roles: []domain.Role{"support"}}, nil)
	adminRepo := new(mocks.UserRepositoryMock)
	tokenRepo := new(mocks.TokenRepositoryMock)
	actions := new(mocks.AdminActionRepositoryMock)
	transactor := new(mocks.TransactorMock)
	router := NewRouter(&Handlers{AuthHandlers: AuthHandlers{
		AdminUsers: handlers.NewAdminUsersHandler(handlers.AdminUsersUsecases{
			List:     usecase.NewAdminListUsersUsecase(adminRepo),
			Get:      usecase.NewAdminGetUserUsecase(adminRepo),
			SetRoles: usecase.NewAdminSetRolesUsecase(transactor, adminRepo, actions, domain.NoEvents),
			Block:    usecase.NewAdminBlockUserUsecase(transactor, adminRepo, tokenRepo, actions, domain.NoEvents),
			Unblock:  usecase.NewAdminUnblockUserUsecase(transactor, adminRepo, actions, domain.NoEvents),
			Delete:   usecase.NewAdminDeleteUserUsecase(transactor, adminRepo, tokenRepo, actions, domain.NoEvents),
		}),
		AdminActions: handlers.NewAdminActionsHandler(usecase.NewAdminListActionsUsecase(actions)),
	}}, &Middlewares{
		AuthMiddleware:      middlewares.NewAuthMiddleware(usecase.NewValidateAccessTokenUsecase(authRepo, tokenManager)),
		RateLimitMiddleware: middlewares.NewRateLimitMiddleware(nil, "auth", ratelimit.Limit{}, nil),
	})

	var admin []Route
	for _, route := range suite.routes {
		if isAdminRoute(route) {
			admin = append(admin, route)
		}
	}
	suite.Len(admin, 7)

	for _, route := range admin {
		req := httptest.NewRequest(route.Method, concretePath(route.Path), strings.NewReader(`{"roles":["admin"]}`))
		req.Header.Set("Authorization", "Bearer access-token")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		var response struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		suite.Equal(http.StatusForbidden, rec.Code, "%s %s must be for the admins only: %s", route.Method, route.Path, rec.Body.String())
		suite.NoError(json.Unmarshal(rec.Body.Bytes(), &response))
		suite.Equal(domain.ErrAdminOnly.Code, response.Error.Code, "%s %s", route.Method, route.Path)
	}
	suite.Empty(adminRepo.Calls)
	suite.Empty(tokenRepo.Calls)
	suite.Empty(actions.Calls)
	transactor.AssertNotCalled(suite.T(), "WithinTransaction", mock.Anything)
}
