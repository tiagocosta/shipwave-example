package middlewares

// The answer to unexpected failures, shared by the middlewares and
// handlers.RespondError: it does not leak their details. The other error codes
// come from the domain (see domain.Error).
const (
	CodeInternalServerError    = "INTERNAL_SERVER_ERROR"
	MessageInternalServerError = "an unexpected error occurred"
)
