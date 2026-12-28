package servers

import (
	"context"

	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave-example/internal/framework/grpc/usersv1"
	"github.com/tiagocosta/shipwave-example/internal/usecase"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var _ usersv1.UserDirectoryServer = (*UserDirectoryServer)(nil)

// UserDirectoryServer serves the users.v1.UserDirectory service: the gRPC
// adapter of the usecases, as the handlers are the HTTP one. Its errors are
// answered with statusError.
type UserDirectoryServer struct {
	usersv1.UnimplementedUserDirectoryServer
	getUserByID *usecase.GetUserByIDUsecase
}

func NewUserDirectoryServer(getUserByID *usecase.GetUserByIDUsecase) *UserDirectoryServer {
	return &UserDirectoryServer{getUserByID: getUserByID}
}

func (s *UserDirectoryServer) GetUser(ctx context.Context, req *usersv1.GetUserRequest) (*usersv1.GetUserResponse, error) {
	if req.GetId() == 0 {
		return nil, status.Error(codes.InvalidArgument, "id is required")
	}

	user, err := s.getUserByID.Execute(ctx, uint(req.GetId()))
	if err != nil {
		// domain.ErrUserNotFound is NotFound; a failure, Internal, with the
		// cause in the log only
		return nil, statusError(ctx, err)
	}

	return userResponse(user), nil
}

func userResponse(user *domain.User) *usersv1.GetUserResponse {
	return &usersv1.GetUserResponse{
		Id:        uint64(user.ID),
		FirstName: user.FirstName,
		LastName:  user.LastName,
		Email:     user.Email,
		Active:    user.Active,
	}
}
