package servers

import (
	"context"

	"github.com/tiagocosta/shipwave-example/internal/framework/auth"
	"github.com/tiagocosta/shipwave-example/internal/framework/grpc/usersv1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var _ usersv1.AccountServer = (*AccountServer)(nil)

// AccountServer serves the users.v1.Account service, for the signed-in user.
// The engine registers it as grpcauth.Required: the auth policy of the gRPC
// server authenticates every call, as the auth middleware does the protected
// routes.
type AccountServer struct {
	usersv1.UnimplementedAccountServer
}

func NewAccountServer() *AccountServer {
	return &AccountServer{}
}

// GetMe returns the authenticated user, as the /users/me route does.
func (s *AccountServer) GetMe(ctx context.Context, _ *usersv1.GetMeRequest) (*usersv1.GetUserResponse, error) {
	user, err := auth.GetAuthenticatedUser(ctx)
	if err != nil {
		return nil, status.Error(codes.Unauthenticated, "authentication required")
	}
	return userResponse(user), nil
}
