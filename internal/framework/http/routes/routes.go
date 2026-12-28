package routes

import (
	"net/http"

	"github.com/tiagocosta/shipwave-example/internal/framework/http/handlers"
	"github.com/tiagocosta/shipwave-example/internal/framework/http/middlewares"
)

// APIBasePath prefixes the routes of the API version.
const APIBasePath = "/api/v1"

// AuthBasePath prefixes the auth routes: the browser sends the refresh token
// cookie only to them.
const AuthBasePath = APIBasePath + "/auth"

// AuthHandlers serve the routes of the auth, one handler per area.
type AuthHandlers struct {
	Auth         *handlers.AuthHandler
	Registration *handlers.RegistrationHandler
	Account      *handlers.AccountHandler
	Sessions     *handlers.SessionsHandler
	AdminUsers   *handlers.AdminUsersHandler
	AdminActions *handlers.AdminActionsHandler
}

type Handlers struct {
	// Health answers the probes, /livez and /readyz.
	Health *handlers.HealthHandler

	AuthHandlers
}

type Middlewares struct {
	AuthMiddleware *middlewares.AuthMiddleware
	// RateLimitMiddleware limits the requests of each client IP to the
	// public routes (RATE_LIMIT_AUTH_PER_IP).
	RateLimitMiddleware *middlewares.RateLimitMiddleware
}

// NewRouter creates the app's router with its routes. The HTTP server serves
// it inside the middlewares of server.Middlewares: panic recovery, client IP,
// request log and CORS are already done when a request gets here.
func NewRouter(handlers *Handlers, middlewares *Middlewares) http.Handler {
	r := newRouter()
	RegisterRoutes(r, handlers, middlewares)
	return r
}

func RegisterRoutes(r *Router, handlers *Handlers, middlewares *Middlewares) {
	// The probes of a load balancer or of Kubernetes, out of the API version
	// and of the rate limit: the liveness (is the process up?) and the
	// readiness (does it take traffic?)
	probes := r.Group("")
	probes.GET("/livez", handlers.Health.Liveness)
	probes.GET("/readyz", handlers.Health.Readiness)

	// API version prefix (ex: /api/v1)
	v1 := r.Group(APIBasePath)

	// ==========================================
	// 1. PUBLIC ROUTES (no authentication)
	// ==========================================
	// Each client IP has a limit of requests to them: they take a password,
	// an e-mail or a token anyone may try to guess or flood.
	public := v1.Group("", middlewares.RateLimitMiddleware.Middleware)
	{

		// Authentication and password recovery
		public.POST("/auth/login", handlers.Auth.Login)
		public.POST("/auth/refresh", handlers.Auth.Refresh)
		public.POST("/auth/forgot-password", handlers.Auth.ForgotPassword)
		public.POST("/auth/reset-password", handlers.Auth.ResetPassword)

		// Account creation and activation
		public.POST("/users", handlers.Registration.SignUp)
		public.POST("/users/activate", handlers.Registration.Activate)
		public.POST("/users/resend-activation", handlers.Registration.ResendActivation)

	}

	// ==========================================
	// 2. PROTECTED ROUTES (require valid Bearer Token)
	// ==========================================
	// Being authenticated is not being authorized: every route below acts only
	// on the authenticated user (its account, its sessions), but the admin
	// ones, whose usecases let only the admins in (domain.RequireAdmin,
	// answering 403 ADMIN_ONLY). Another route that reads or changes another
	// user's data needs its own authorization check, returning
	// domain.ErrForbidden (403).
	protected := v1.Group("", middlewares.AuthMiddleware.Middleware)
	{
		// User logged session and password
		protected.POST("/auth/logout", handlers.Auth.Logout)
		protected.PATCH("/users/me/password", handlers.Account.ChangePassword)

		// The user's own account
		protected.GET("/users/me", handlers.Account.Me)
		protected.PUT("/users/me", handlers.Account.Update)
		protected.DELETE("/users/me", handlers.Account.Delete)

		// Sessions
		sessions := protected.Group("/sessions")
		{
			sessions.GET("", handlers.Sessions.List)
			sessions.DELETE("/{session_id}", handlers.Sessions.Revoke)
			sessions.DELETE("", handlers.Sessions.RevokeOthers)
		}

		// Admin: the users of the app and the audit trail of the admins, for the
		// admins only
		admin := protected.Group("/admin/users")
		{
			admin.GET("", handlers.AdminUsers.ListUsers)
			admin.GET("/{id}", handlers.AdminUsers.GetUser)
			admin.PUT("/{id}/roles", handlers.AdminUsers.SetRoles)
			admin.POST("/{id}/block", handlers.AdminUsers.BlockUser)
			admin.POST("/{id}/unblock", handlers.AdminUsers.UnblockUser)
			admin.DELETE("/{id}", handlers.AdminUsers.DeleteUser)
		}
		protected.GET("/admin/actions", handlers.AdminActions.ListActions)
	}

}
