package middlewares

import (
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave-example/internal/framework/auth"
	"github.com/tiagocosta/shipwave-example/internal/usecase"
	"github.com/tiagocosta/shipwave/pkg/database"
	"github.com/tiagocosta/shipwave/pkg/logx"
)

type AuthMiddleware struct {
	uc *usecase.ValidateAccessTokenUsecase
}

func NewAuthMiddleware(uc *usecase.ValidateAccessTokenUsecase) *AuthMiddleware {
	return &AuthMiddleware{
		uc: uc,
	}
}

// errorResponse has the shape of handlers.APIResponse with an error, which
// this package cannot import (handlers imports middlewares).
type errorResponse struct {
	Error errorBody `json:"error"`
}

type errorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	body, _ := json.Marshal(errorResponse{Error: errorBody{Code: code, Message: message}})
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(append(body, '\n'))
}

// writeUnavailable answers domain.ErrServiceUnavailable: 503
// SERVICE_UNAVAILABLE with its Retry-After, as handlers.RespondError does.
func writeUnavailable(w http.ResponseWriter) {
	e, _ := domain.AsError(domain.ErrServiceUnavailable)
	if after, ok := domain.RetryAfter(domain.ErrServiceUnavailable); ok {
		w.Header().Set("Retry-After", strconv.Itoa(max(1, int(math.Ceil(after.Seconds())))))
	}
	writeError(w, http.StatusServiceUnavailable, e.Code, e.Message)
}

// Middleware lets through only the requests with a valid access token of an
// active user that is not blocked, which it puts in the request context for the handlers
// (auth.GetAuthenticatedUser, auth.GetAuthenticatedToken,
// auth.GetAuthenticatedSessionID). The records of the request carry the
// user_id, and the session_id of the token, from the moment the token is
// known to be valid, the request log and those of a refused user included.
func (m *AuthMiddleware) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeader := r.Header.Get("Authorization")
		if authHeader == "" {
			writeError(w, http.StatusUnauthorized, domain.CodeUnauthorized, "authorization header is required")
			return
		}

		parts := strings.SplitN(authHeader, " ", 2)
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || strings.TrimSpace(parts[1]) == "" {
			writeError(w, http.StatusUnauthorized, domain.CodeUnauthorized, "invalid authorization header format")
			return
		}

		rawToken := strings.TrimSpace(parts[1])

		user, token, err := m.uc.Execute(r.Context(), rawToken)
		if auth.IsInvalidAuthentication(err) {
			writeError(w, http.StatusUnauthorized, domain.ErrTokenExpired.Code, "invalid or expired token")
			return
		}
		if err != nil && (database.IsUnavailable(err) || errors.Is(err, domain.ErrUnavailable)) {
			// the database down or out of connections: the client may retry
			slog.LogAttrs(r.Context(), slog.LevelWarn, "http request unavailable",
				slog.String("method", r.Method), slog.String("path", r.URL.Path), slog.Any("error", err))
			writeUnavailable(w)
			return
		}
		if err != nil {
			// a failure such as a bug is not the client's fault: answering
			// 401 would make the front-end sign the user out
			slog.LogAttrs(r.Context(), slog.LevelError, "http request failed",
				slog.String("method", r.Method), slog.String("path", r.URL.Path), slog.Any("error", err))
			writeError(w, http.StatusInternalServerError, CodeInternalServerError, MessageInternalServerError)
			return
		}

		logx.Add(r.Context(), auth.LogAttrs(user, token.SessionID)...)

		// checked on every request, so blocking a user takes effect at once
		if err := user.CheckAccess(); err != nil {
			// ErrUserBlocked or ErrUserInactive, both of kind ErrForbidden
			denied, _ := domain.AsError(err)
			writeError(w, http.StatusForbidden, denied.Code, denied.Message)
			return
		}

		ctx := auth.WithAuthentication(r.Context(), user, rawToken, token.SessionID)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
