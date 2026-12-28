// Package interceptors has the app's gRPC interceptors and what they use, as
// the middlewares package has the HTTP ones.
package interceptors

import (
	"context"
	"errors"
	"log/slog"

	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave-example/internal/framework/auth"
	"github.com/tiagocosta/shipwave-example/internal/usecase"
	"github.com/tiagocosta/shipwave/pkg/database"
	"github.com/tiagocosta/shipwave/pkg/logx"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Authenticator validates the access tokens of the gRPC calls whose method
// the auth policy protects (server.GRPC.Auth), as the HTTP auth middleware
// does those of the protected routes.
type Authenticator struct {
	uc *usecase.ValidateAccessTokenUsecase
}

func NewAuthenticator(uc *usecase.ValidateAccessTokenUsecase) *Authenticator {
	return &Authenticator{uc: uc}
}

// Authenticate accepts only a valid access token of an active user that is
// not blocked, adds the ids of the user and the session to the log scope of
// the call (auth.LogAttrs), and returns ctx with the authentication, so the
// gRPC services read it with auth.GetAuthenticatedUser, as the handlers do.
// It is a grpcauth.Authenticator.
func (a *Authenticator) Authenticate(ctx context.Context, rawToken string) (context.Context, error) {
	user, token, err := a.uc.Execute(ctx, rawToken)
	if auth.IsInvalidAuthentication(err) {
		return nil, status.Error(codes.Unauthenticated, "invalid or expired token")
	}
	if err != nil && (database.IsUnavailable(err) || errors.Is(err, domain.ErrUnavailable)) {
		// the database down or out of connections: the client may retry
		slog.WarnContext(ctx, "grpc call unavailable", slog.Any("error", err))
		e, _ := domain.AsError(domain.ErrServiceUnavailable)
		return nil, status.Error(codes.Unavailable, e.Message)
	}
	if err != nil {
		// a failure such as a bug is not the client's fault:
		// Unauthenticated would make it sign the user out
		slog.ErrorContext(ctx, "grpc call failed", slog.Any("error", err))
		return nil, status.Error(codes.Internal, "internal server error")
	}

	// the records of the call, its "grpc request" included, say who made it
	logx.Add(ctx, auth.LogAttrs(user, token.SessionID)...)

	// checked on every call, so blocking a user takes effect at once
	if err := user.CheckAccess(); err != nil {
		// ErrUserBlocked or ErrUserInactive, both of kind ErrForbidden
		denied, _ := domain.AsError(err)
		return nil, status.Error(codes.PermissionDenied, denied.Message)
	}

	return auth.WithAuthentication(ctx, user, rawToken, token.SessionID), nil
}
