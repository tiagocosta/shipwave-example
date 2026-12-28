package routes

import (
	"net/http"
	"slices"

	"github.com/tiagocosta/shipwave-example/internal/framework/http/handlers"
)

// Router is the app's router: an http.ServeMux, with the patterns of Go 1.22+
// such as "GET /sessions/{session_id}" (read the parameter with
// r.PathValue("session_id")), plus groups of routes, the list of its routes,
// and the 404/405 answers in the JSON format of the API.
type Router struct {
	mux    *http.ServeMux
	routes []Route
}

// Route is a registered route: its method and path pattern.
type Route struct {
	Method string
	Path   string
}

// Middleware is a net/http middleware, such as middlewares.AuthMiddleware.Middleware.
type Middleware func(http.Handler) http.Handler

func newRouter() *Router {
	return &Router{mux: http.NewServeMux()}
}

// Group returns a group of routes under prefix, which run behind middlewares.
func (r *Router) Group(prefix string, middlewares ...Middleware) *Group {
	return &Group{router: r, prefix: prefix, middlewares: middlewares}
}

// Routes returns the registered routes, in the order they were registered.
func (r *Router) Routes() []Route {
	return slices.Clone(r.routes)
}

// ServeHTTP serves the route of the request. A request no route matches is
// answered with the API's JSON error: 404, or 405 with the Allow header when
// the path has routes for other methods.
func (r *Router) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if unmatched, pattern := r.mux.Handler(req); pattern == "" {
		// the ServeMux answers by itself, with plain text: run its answer on
		// the side to learn the status, and send it as JSON
		rec := &statusRecorder{header: http.Header{}}
		unmatched.ServeHTTP(rec, req)

		switch rec.status {
		case http.StatusNotFound:
			handlers.RespondError(w, req, handlers.ErrRouteNotFound)
			return
		case http.StatusMethodNotAllowed:
			w.Header().Set("Allow", rec.header.Get("Allow"))
			handlers.RespondError(w, req, handlers.ErrMethodNotAllowed)
			return
		}
		// other answers, such as the redirect of an unclean path ("/a/../b"),
		// are served as they are
	}
	r.mux.ServeHTTP(w, req)
}

// Group is a set of routes with a common path prefix and middlewares.
type Group struct {
	router      *Router
	prefix      string
	middlewares []Middleware
}

// Group returns a subgroup under the group's prefix, which runs the group's
// middlewares and then its own.
func (g *Group) Group(prefix string, middlewares ...Middleware) *Group {
	return &Group{
		router:      g.router,
		prefix:      g.prefix + prefix,
		middlewares: slices.Concat(g.middlewares, middlewares),
	}
}

// Handle registers h for method and the group's prefix plus path. GET also
// answers HEAD.
func (g *Group) Handle(method, path string, h http.HandlerFunc) {
	pattern := g.prefix + path
	var handler http.Handler = h
	for _, mw := range slices.Backward(g.middlewares) {
		handler = mw(handler)
	}

	g.router.mux.Handle(method+" "+pattern, handler)
	g.router.routes = append(g.router.routes, Route{Method: method, Path: pattern})
}

func (g *Group) GET(path string, h http.HandlerFunc)    { g.Handle(http.MethodGet, path, h) }
func (g *Group) POST(path string, h http.HandlerFunc)   { g.Handle(http.MethodPost, path, h) }
func (g *Group) PUT(path string, h http.HandlerFunc)    { g.Handle(http.MethodPut, path, h) }
func (g *Group) PATCH(path string, h http.HandlerFunc)  { g.Handle(http.MethodPatch, path, h) }
func (g *Group) DELETE(path string, h http.HandlerFunc) { g.Handle(http.MethodDelete, path, h) }

// statusRecorder keeps the status and headers of a response, and drops its body.
type statusRecorder struct {
	header http.Header
	status int
}

func (r *statusRecorder) Header() http.Header { return r.header }

func (r *statusRecorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return len(b), nil
}

func (r *statusRecorder) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
}
