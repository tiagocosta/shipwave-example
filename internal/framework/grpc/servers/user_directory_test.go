package servers

import (
	"context"
	"errors"
	"net"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave-example/internal/framework/grpc/usersv1"
	"github.com/tiagocosta/shipwave-example/internal/mocks"
	"github.com/tiagocosta/shipwave-example/internal/usecase"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

// userDirectoryTestSuite drives the users.v1.UserDirectory service through
// the real use case, with the repository mocked.
type userDirectoryTestSuite struct {
	suite.Suite
	userRepo *mocks.UserRepositoryMock
	server   *UserDirectoryServer
}

func TestUserDirectoryTestSuite(t *testing.T) {
	suite.Run(t, new(userDirectoryTestSuite))
}

func (suite *userDirectoryTestSuite) SetupTest() {
	suite.userRepo = new(mocks.UserRepositoryMock)
	suite.server = NewUserDirectoryServer(usecase.NewGetUserByIDUsecase(suite.userRepo))
}

func ada() *domain.User {
	return &domain.User{ID: 7, FirstName: "Ada", LastName: "Lovelace", Email: "ada@example.com", Active: true, Password: "hash"}
}

func (suite *userDirectoryTestSuite) Test_GivenExistingUser_WhenGetUser_ThenReturnIt() {
	suite.userRepo.On("FindById", mock.Anything, uint(7)).Return(ada(), nil)

	res, err := suite.server.GetUser(context.Background(), &usersv1.GetUserRequest{Id: 7})

	suite.Require().NoError(err)
	suite.Equal(uint64(7), res.GetId())
	suite.Equal("Ada", res.GetFirstName())
	suite.Equal("Lovelace", res.GetLastName())
	suite.Equal("ada@example.com", res.GetEmail())
	suite.True(res.GetActive())
	suite.userRepo.AssertExpectations(suite.T())
}

func (suite *userDirectoryTestSuite) Test_GivenUnknownUser_WhenGetUser_ThenNotFound() {
	suite.userRepo.On("FindById", mock.Anything, uint(8)).Return(nil, domain.ErrUserNotFound)

	_, err := suite.server.GetUser(context.Background(), &usersv1.GetUserRequest{Id: 8})

	suite.Equal(codes.NotFound, status.Code(err))
	suite.Equal("user not found", status.Convert(err).Message())
	info := status.Convert(err).Details()
	suite.Require().Len(info, 1)
	suite.Equal(domain.CodeNotFound, info[0].(*errdetails.ErrorInfo).GetReason(), "the code of the domain error")
}

func (suite *userDirectoryTestSuite) Test_GivenRepositoryFailure_WhenGetUser_ThenInternalWithoutTheCause() {
	suite.userRepo.On("FindById", mock.Anything, uint(7)).Return(nil, errors.New("connection refused"))

	_, err := suite.server.GetUser(context.Background(), &usersv1.GetUserRequest{Id: 7})

	suite.Equal(codes.Internal, status.Code(err))
	suite.Equal("internal server error", status.Convert(err).Message(), "the cause goes to the log only")
}

func (suite *userDirectoryTestSuite) Test_GivenNoID_WhenGetUser_ThenInvalidArgument() {
	_, err := suite.server.GetUser(context.Background(), &usersv1.GetUserRequest{})

	suite.Equal(codes.InvalidArgument, status.Code(err))
	suite.Equal("id is required", status.Convert(err).Message())
	suite.userRepo.AssertNotCalled(suite.T(), "FindById", mock.Anything, mock.Anything)
}

// The service, registered on a gRPC server, answers the generated client
// with the same fields and codes.
func (suite *userDirectoryTestSuite) Test_GivenRegisteredService_WhenCalledByTheClient_ThenAnswer() {
	suite.userRepo.On("FindById", mock.Anything, uint(7)).Return(ada(), nil)
	suite.userRepo.On("FindById", mock.Anything, uint(8)).Return(nil, domain.ErrUserNotFound)
	client := suite.dial()

	res, err := client.GetUser(context.Background(), &usersv1.GetUserRequest{Id: 7})
	suite.Require().NoError(err)
	suite.Equal("ada@example.com", res.GetEmail())

	_, err = client.GetUser(context.Background(), &usersv1.GetUserRequest{Id: 8})
	suite.Equal(codes.NotFound, status.Code(err))
}

// dial serves suite.server in memory and returns a client of it.
func (suite *userDirectoryTestSuite) dial() usersv1.UserDirectoryClient {
	lis := bufconn.Listen(1 << 20)
	server := grpc.NewServer()
	usersv1.RegisterUserDirectoryServer(server, suite.server)
	go func() { _ = server.Serve(lis) }()
	suite.T().Cleanup(server.Stop)

	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	suite.Require().NoError(err)
	suite.T().Cleanup(func() { _ = conn.Close() })
	return usersv1.NewUserDirectoryClient(conn)
}
