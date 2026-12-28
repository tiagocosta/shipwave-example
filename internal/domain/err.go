package domain

import (
	"errors"
	"time"
)

// The kinds of error. Each protocol answers a kind with its own status: the
// HTTP handlers (response.go) and, with gRPC, the gRPC servers. Every error
// the usecases return to a client is of one kind: an Error made with
// NewError, or an error that wraps a kind, such as
// fmt.Errorf("car %w", ErrNotFound). Any other error is a failure of the
// server, answered without its details.
var (
	// ErrInvalid: the input breaks a rule (HTTP 400, gRPC InvalidArgument).
	ErrInvalid = errors.New("invalid input")
	// ErrUnauthorized: the call carries no valid authentication (HTTP 401,
	// gRPC Unauthenticated).
	ErrUnauthorized = errors.New("authentication required")
	// ErrForbidden: the user is authenticated but may not do the action (HTTP
	// 403, gRPC PermissionDenied).
	ErrForbidden = errors.New("you do not have permission to perform this action")
	// ErrNotFound: what the call refers to does not exist (HTTP 404, gRPC
	// NotFound).
	ErrNotFound = errors.New("not found")
	// ErrConflict: the call conflicts with what exists, such as an e-mail
	// already in use (HTTP 409, gRPC AlreadyExists).
	ErrConflict = errors.New("conflict")
	// ErrTooManyRequests: the client made too many calls, or attempts, in a
	// while, and must wait (HTTP 429, gRPC ResourceExhausted). Give the wait
	// with WithRetryAfter.
	ErrTooManyRequests = errors.New("too many requests")
	// ErrUnavailable: the app cannot serve the call for a while, as when its
	// database is down or out of connections, or the server is busy; the
	// client may retry it (HTTP 503, gRPC Unavailable). Give the wait with
	// WithRetryAfter.
	ErrUnavailable = errors.New("service unavailable")
)

// The codes of the errors that wrap a kind without being an Error: the
// clients get one of these, with the message of the error.
const (
	CodeInvalidInput = "INVALID_INPUT"
	CodeUnauthorized = "UNAUTHORIZED"
	CodeForbidden    = "FORBIDDEN"
	CodeNotFound     = "NOT_FOUND"
	CodeConflict     = "CONFLICT"
	// CodeTooManyRequests is also the code of the 429 of the rate limit
	// middleware.
	CodeTooManyRequests = "TOO_MANY_REQUESTS"
	CodeUnavailable     = "SERVICE_UNAVAILABLE"
)

// ErrServiceUnavailable is what the clients get when a dependency of the app,
// such as the database, cannot answer for a while: the HTTP handlers and the
// gRPC servers answer it in place of the error, which they log. The client
// may retry after a second.
var ErrServiceUnavailable = WithRetryAfter(
	NewError(ErrUnavailable, CodeUnavailable, "the service is temporarily unavailable, try again shortly"),
	time.Second,
)

// kinds are the kinds with their codes, in the order AsError looks for them.
var kinds = []struct {
	kind error
	code string
}{
	{ErrInvalid, CodeInvalidInput},
	{ErrUnauthorized, CodeUnauthorized},
	{ErrForbidden, CodeForbidden},
	{ErrNotFound, CodeNotFound},
	{ErrConflict, CodeConflict},
	{ErrTooManyRequests, CodeTooManyRequests},
	{ErrUnavailable, CodeUnavailable},
}

// Error is an error reported to the clients: Code identifies it, such as
// "EMAIL_ALREADY_IN_USE", for the clients to tell the errors apart, and
// Message is safe to show. It wraps its kind: errors.Is(err, ErrConflict)
// holds for an Error of kind ErrConflict.
type Error struct {
	Code    string
	Message string
	kind    error
}

// NewError returns an error of kind (one of ErrInvalid, ErrUnauthorized,
// ErrForbidden, ErrNotFound, ErrConflict, ErrTooManyRequests and
// ErrUnavailable), declared
// once as a package variable:
//
//	var ErrEmailAlreadyInUse = domain.NewError(domain.ErrConflict, "EMAIL_ALREADY_IN_USE", "email already in use")
func NewError(kind error, code, message string) *Error {
	return &Error{Code: code, Message: message, kind: kind}
}

func (e *Error) Error() string { return e.Message }

// Unwrap returns the kind of the error.
func (e *Error) Unwrap() error { return e.kind }

// AsError returns what the clients get of err: the Error in its chain, or,
// for an error that only wraps a kind, an Error with the code of the kind
// and the message of err. It returns false for any other error, a failure of
// the server whose details must not reach the clients.
func AsError(err error) (*Error, bool) {
	if e, ok := errors.AsType[*Error](err); ok {
		return e, true
	}
	for _, k := range kinds {
		if errors.Is(err, k.kind) {
			return NewError(k.kind, k.code, err.Error()), true
		}
	}
	return nil, false
}

// retryAfterError is an error the client may retry after a wait.
type retryAfterError struct {
	err   error
	after time.Duration
}

func (e *retryAfterError) Error() string { return e.err.Error() }

func (e *retryAfterError) Unwrap() error { return e.err }

// WithRetryAfter returns err with the wait before the client may retry it,
// such as the one of an ErrTooManyRequests or an ErrUnavailable: HTTP
// answers it with the Retry-After header, gRPC with a RetryInfo detail. err
// keeps its kind and code.
func WithRetryAfter(err error, after time.Duration) error {
	return &retryAfterError{err: err, after: after}
}

// RetryAfter returns the wait WithRetryAfter gave err, or false when it has
// none.
func RetryAfter(err error) (time.Duration, bool) {
	if e, ok := errors.AsType[*retryAfterError](err); ok {
		return e.after, true
	}
	return 0, false
}
