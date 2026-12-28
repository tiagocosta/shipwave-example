package routes

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
)

// listRoutes returns the routes of the app's router, as NewRouter returns it.
func listRoutes(t *testing.T, h http.Handler) []Route {
	t.Helper()
	router, ok := h.(*Router)
	require.True(t, ok, "the app's router must be a *Router, got %T", h)
	return router.Routes()
}

type routerTestSuite struct {
	suite.Suite
	router *Router
	calls  []string
}

func TestRouterTestSuite(t *testing.T) {
	suite.Run(t, new(routerTestSuite))
}

func (suite *routerTestSuite) SetupTest() {
	suite.router = newRouter()
	suite.calls = nil
}

// track is a middleware that records its name and calls the next handler.
func (suite *routerTestSuite) track(name string) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			suite.calls = append(suite.calls, name)
			next.ServeHTTP(w, r)
		})
	}
}

func (suite *routerTestSuite) handler(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		suite.calls = append(suite.calls, name)
		w.WriteHeader(http.StatusOK)
	}
}

func (suite *routerTestSuite) serve(method, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	suite.router.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	return rec
}

func (suite *routerTestSuite) errorCode(rec *httptest.ResponseRecorder) string {
	var body struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	suite.Require().NoError(json.Unmarshal(rec.Body.Bytes(), &body), rec.Body.String())
	suite.NotEmpty(body.Error.Message)
	return body.Error.Code
}

func (suite *routerTestSuite) Test_GivenGroups_WhenServe_ThenPrefixesAndMiddlewaresAreCombinedInOrder() {
	api := suite.router.Group("/api", suite.track("api"))
	admin := api.Group("/admin", suite.track("admin"))
	admin.GET("/stats", suite.handler("stats"))
	api.GET("/ping", suite.handler("ping"))

	suite.Equal(http.StatusOK, suite.serve(http.MethodGet, "/api/admin/stats").Code)
	suite.Equal([]string{"api", "admin", "stats"}, suite.calls)

	suite.calls = nil
	suite.Equal(http.StatusOK, suite.serve(http.MethodGet, "/api/ping").Code)
	suite.Equal([]string{"api", "ping"}, suite.calls, "a subgroup's middleware does not run on its parent's routes")
}

func (suite *routerTestSuite) Test_GivenAMiddlewareThatStops_WhenServe_ThenTheHandlerDoesNotRun() {
	deny := func(http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusForbidden) })
	}
	suite.router.Group("", deny).GET("/secret", suite.handler("secret"))

	suite.Equal(http.StatusForbidden, suite.serve(http.MethodGet, "/secret").Code)
	suite.Empty(suite.calls)
}

func (suite *routerTestSuite) Test_GivenAllMethods_WhenServe_ThenEachGoesToItsHandler() {
	g := suite.router.Group("/items")
	g.GET("", suite.handler("GET"))
	g.POST("", suite.handler("POST"))
	g.PUT("", suite.handler("PUT"))
	g.PATCH("", suite.handler("PATCH"))
	g.DELETE("", suite.handler("DELETE"))

	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		suite.calls = nil
		suite.Equal(http.StatusOK, suite.serve(method, "/items").Code, method)
		suite.Equal([]string{method}, suite.calls)
	}
}

func (suite *routerTestSuite) Test_GivenAPathParameter_WhenServe_ThenTheHandlerReadsIt() {
	var id string
	suite.router.Group("/things").GET("/{id}", func(w http.ResponseWriter, r *http.Request) {
		id = r.PathValue("id")
	})

	suite.serve(http.MethodGet, "/things/42")

	suite.Equal("42", id)
}

func (suite *routerTestSuite) Test_GivenAGetRoute_WhenHead_ThenItIsServed() {
	suite.router.Group("").GET("/health", suite.handler("health"))

	suite.Equal(http.StatusOK, suite.serve(http.MethodHead, "/health").Code)
}

func (suite *routerTestSuite) Test_GivenNoRoute_WhenServe_ThenNotFoundInJSON() {
	suite.router.Group("").GET("/health", suite.handler("health"))

	rec := suite.serve(http.MethodGet, "/nope")

	suite.Equal(http.StatusNotFound, rec.Code)
	suite.Equal("application/json; charset=utf-8", rec.Header().Get("Content-Type"))
	suite.Equal("ROUTE_NOT_FOUND", suite.errorCode(rec))
}

func (suite *routerTestSuite) Test_GivenAnotherMethod_WhenServe_ThenMethodNotAllowedInJSON() {
	g := suite.router.Group("/items")
	g.GET("", suite.handler("GET"))
	g.DELETE("", suite.handler("DELETE"))

	rec := suite.serve(http.MethodPost, "/items")

	suite.Equal(http.StatusMethodNotAllowed, rec.Code)
	suite.Equal("METHOD_NOT_ALLOWED", suite.errorCode(rec))
	allow := rec.Header().Get("Allow")
	for _, method := range []string{"GET", "HEAD", "DELETE"} {
		suite.Contains(allow, method)
	}
	suite.Empty(suite.calls)
}

// The ServeMux redirects a path that is not clean, such as "/a/../health",
// to the clean one: that answer is kept.
func (suite *routerTestSuite) Test_GivenAnUncleanPath_WhenServe_ThenRedirectToTheCleanOne() {
	suite.router.Group("").GET("/health", suite.handler("health"))

	for _, path := range []string{"/a/../health", "/a/../nope"} {
		rec := suite.serve(http.MethodGet, path)

		suite.Equal(http.StatusTemporaryRedirect, rec.Code, path)
		suite.True(strings.HasPrefix(rec.Header().Get("Location"), "/"), path)
	}
}

func (suite *routerTestSuite) Test_GivenRoutes_WhenList_ThenTheyAreInOrderWithTheirFullPath() {
	api := suite.router.Group("/api")
	api.POST("/users", suite.handler("create"))
	api.Group("/users").DELETE("/{id}", suite.handler("delete"))

	routes := suite.router.Routes()
	want := []Route{
		{Method: "POST", Path: "/api/users"},
		{Method: "DELETE", Path: "/api/users/{id}"},
	}
	suite.Equal(want, routes)

	routes[0].Path = "/changed"
	suite.Equal("/api/users", suite.router.Routes()[0].Path, "the list is a copy")
}
