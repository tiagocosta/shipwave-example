package servers

import (
	"context"
	"errors"
	"log/slog"

	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave/pkg/database"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/protoadapt"
	"google.golang.org/protobuf/types/known/durationpb"
)

// errorDomain names the app in the details of the errors (ErrorInfo.Domain).
const errorDomain = "github.com/tiagocosta/shipwave-example"

// codeByKind answers each category of domain.Error with its gRPC code, as
// handlers.RespondError does with an HTTP status.
var codeByKind = []struct {
	kind error
	code codes.Code
}{
	{domain.ErrInvalid, codes.InvalidArgument},
	{domain.ErrUnauthorized, codes.Unauthenticated},
	{domain.ErrForbidden, codes.PermissionDenied},
	{domain.ErrNotFound, codes.NotFound},
	{domain.ErrConflict, codes.AlreadyExists},
	{domain.ErrTooManyRequests, codes.ResourceExhausted},
	{domain.ErrUnavailable, codes.Unavailable},
}

// statusError turns an error of a usecase into the error of a gRPC method. A
// domain.Error is answered with the code of its category and its message,
// and its own code (such as EMAIL_ALREADY_IN_USE) goes in an ErrorInfo
// detail, as its Reason; the wait of an error with one (domain.WithRetryAfter)
// goes in a RetryInfo detail. A status error is returned as is. The database
// being down, restarting or out of connections (database.IsUnavailable) is
// logged at warn level and answered with Unavailable, as
// domain.ErrServiceUnavailable, which the client may retry. Anything else is
// an unexpected failure: it is logged and answered with Internal, without
// leaking its details.
func statusError(ctx context.Context, err error) error {
	if _, ok := status.FromError(err); ok {
		return err
	}
	if database.IsUnavailable(err) {
		slog.WarnContext(ctx, "grpc call unavailable", "error", err)
		err = domain.ErrServiceUnavailable
	}

	if e, ok := domain.AsError(err); ok {
		for _, k := range codeByKind {
			if errors.Is(e, k.kind) {
				details := []protoadapt.MessageV1{&errdetails.ErrorInfo{
					Reason: e.Code,
					Domain: errorDomain,
				}}
				if after, ok := domain.RetryAfter(err); ok {
					details = append(details, &errdetails.RetryInfo{RetryDelay: durationpb.New(after)})
				}
				st, detailErr := status.New(k.code, e.Message).WithDetails(details...)
				if detailErr != nil {
					return status.Error(k.code, e.Message)
				}
				return st.Err()
			}
		}
	}

	slog.ErrorContext(ctx, "grpc call failed", "error", err)
	return status.Error(codes.Internal, "internal server error")
}
