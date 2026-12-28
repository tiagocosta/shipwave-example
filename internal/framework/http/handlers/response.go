package handlers

import (
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"strconv"

	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave-example/internal/framework/http/middlewares"
	"github.com/tiagocosta/shipwave/pkg/authcookie"
	"github.com/tiagocosta/shipwave/pkg/database"
)

// Errors of the request parameters (path and query), answered with 400.
var (
	ErrInvalidID        = errors.New("invalid id: it must be a positive integer")
	ErrInvalidSessionID = errors.New("invalid session id format")
	ErrInvalidPage      = errors.New("invalid page or page_size: they must be positive integers")
)

// Errors of the router, answered with 404 and 405.
var (
	ErrRouteNotFound    = errors.New("route not found")
	ErrMethodNotAllowed = errors.New("method not allowed")
)

// parseID reads a positive integer id from the path parameter name, such as
// {id} in "GET /things/{id}".
func parseID(r *http.Request, name string) (uint, error) {
	id, err := strconv.ParseUint(r.PathValue(name), 10, 64)
	if err != nil || id == 0 {
		return 0, ErrInvalidID
	}
	return uint(id), nil
}

// APIResponse wraps any success or error response of the API.
type APIResponse[T any] struct {
	Data  *T        `json:"data,omitempty"`
	Error *APIError `json:"error,omitempty"`
}

// APIError defines the structured error format for clients (web/mobile).
type APIError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type messageResponse struct {
	Message string `json:"message"`
}

// writeJSON writes v as the JSON body of a response with status.
func writeJSON(w http.ResponseWriter, status int, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		// a value that cannot be encoded is a bug of the handler
		slog.Error("encode response", "error", err)
		status = http.StatusInternalServerError
		body = []byte(`{"error":{"code":"` + middlewares.CodeInternalServerError + `","message":"` + middlewares.MessageInternalServerError + `"}}`)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(append(body, '\n'))
}

// RespondSuccess returns HTTP 200 OK with {"data": payload}.
func RespondSuccess[T any](w http.ResponseWriter, data T) {
	writeJSON(w, http.StatusOK, APIResponse[T]{Data: &data})
}

// RespondCreated returns HTTP 201 Created with {"data": payload}.
func RespondCreated[T any](w http.ResponseWriter, data T) {
	writeJSON(w, http.StatusCreated, APIResponse[T]{Data: &data})
}

// RespondMessage returns HTTP 200 OK for actions without an entity (e.g. "email sent").
func RespondMessage(w http.ResponseWriter, message string) {
	RespondSuccess(w, messageResponse{Message: message})
}

// RespondNoContent returns HTTP 204 No Content, without a body.
func RespondNoContent(w http.ResponseWriter) {
	w.WriteHeader(http.StatusNoContent)
}

// RespondError maps an error to an HTTP status and a standard code. An error
// with a wait (domain.WithRetryAfter) also sets Retry-After.
//
// The database being down, restarting or out of connections
// (database.IsUnavailable) is answered with 503 SERVICE_UNAVAILABLE and
// Retry-After, which the client may retry, logged with its cause at warn
// level ("http request unavailable"), as the other errors of kind
// domain.ErrUnavailable, such as a busy password hasher.
//
// An unexpected error, answered with 500 and no detail, is logged with its
// cause ("http request failed", at error level), with the context of r, so the
// record has the request_id the client gets and the user_id. The errors the
// client can fix (4xx) are not logged: the request log has their status.
func RespondError(w http.ResponseWriter, r *http.Request, err error) {
	cause := err
	if database.IsUnavailable(err) {
		err = domain.ErrServiceUnavailable
	}
	status, code, msg := mapDomainError(err)
	switch status {
	case http.StatusInternalServerError:
		slog.LogAttrs(r.Context(), slog.LevelError, "http request failed",
			slog.String("method", r.Method), slog.String("path", r.URL.Path), slog.Any("error", cause))
	case http.StatusServiceUnavailable:
		slog.LogAttrs(r.Context(), slog.LevelWarn, "http request unavailable",
			slog.String("method", r.Method), slog.String("path", r.URL.Path), slog.Any("error", cause))
	}
	if after, ok := domain.RetryAfter(err); ok {
		// whole seconds, rounded up, at least 1
		w.Header().Set("Retry-After", strconv.Itoa(max(1, int(math.Ceil(after.Seconds())))))
	}
	writeJSON(w, status, APIResponse[any]{
		Error: &APIError{
			Code:    code,
			Message: msg,
		},
	})
}

// RespondValidationError answers an invalid request body (see decodeJSON):
// 400 VALIDATION_ERROR, or 413 when the body is over maxBodyBytes.
func RespondValidationError(w http.ResponseWriter, err error) {
	status, code := http.StatusBadRequest, "VALIDATION_ERROR"
	if errors.Is(err, ErrBodyTooLarge) {
		status, code = http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE"
	}
	writeJSON(w, status, APIResponse[any]{
		Error: &APIError{
			Code:    code,
			Message: err.Error(),
		},
	})
}

// statusByKind answers each category of domain.Error with its HTTP status.
var statusByKind = []struct {
	kind   error
	status int
}{
	{domain.ErrInvalid, http.StatusBadRequest},
	{domain.ErrUnauthorized, http.StatusUnauthorized},
	{domain.ErrForbidden, http.StatusForbidden},
	{domain.ErrNotFound, http.StatusNotFound},
	{domain.ErrConflict, http.StatusConflict},
	{domain.ErrTooManyRequests, http.StatusTooManyRequests},
	{domain.ErrUnavailable, http.StatusServiceUnavailable},
}

// mapDomainError centralizes the mapping of errors to HTTP. The errors of the
// transport (request, router and cookies) are mapped one by one; the business
// ones by their category (see domain.Error), with their own code and message.
// Anything else is answered with 500, without leaking its details.
func mapDomainError(err error) (status int, code string, message string) {
	switch {
	// the request parameters (path and query)
	case errors.Is(err, ErrInvalidID), errors.Is(err, ErrInvalidSessionID), errors.Is(err, ErrInvalidPage):
		return http.StatusBadRequest, domain.CodeInvalidInput, err.Error()

	// the request body (see decodeJSON)
	case errors.Is(err, ErrEmptyBody), errors.Is(err, ErrInvalidBody):
		return http.StatusBadRequest, "VALIDATION_ERROR", err.Error()

	case errors.Is(err, ErrBodyTooLarge):
		return http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE", err.Error()

	// the router
	case errors.Is(err, ErrRouteNotFound):
		return http.StatusNotFound, "ROUTE_NOT_FOUND", err.Error()

	case errors.Is(err, ErrMethodNotAllowed):
		return http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", err.Error()

	// the refresh token cookie
	case errors.Is(err, authcookie.ErrMissingToken):
		return http.StatusUnauthorized, "MISSING_REFRESH_TOKEN", err.Error()

	case errors.Is(err, authcookie.ErrOriginNotAllowed):
		return http.StatusForbidden, "ORIGIN_NOT_ALLOWED", err.Error()
	}

	if e, ok := domain.AsError(err); ok {
		for _, k := range statusByKind {
			if errors.Is(e, k.kind) {
				return k.status, e.Code, e.Message
			}
		}
	}

	return http.StatusInternalServerError, middlewares.CodeInternalServerError, middlewares.MessageInternalServerError
}
