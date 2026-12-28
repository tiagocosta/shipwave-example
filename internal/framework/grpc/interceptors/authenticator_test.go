package interceptors

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave-example/internal/framework/auth"
	"github.com/tiagocosta/shipwave-example/internal/mocks"
	"github.com/tiagocosta/shipwave-example/internal/usecase"
	"github.com/tiagocosta/shipwave/pkg/logtest"
	"github.com/tiagocosta/shipwave/pkg/logx"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type authenticatorTestSuite struct {
	suite.Suite
	userRepo      *mocks.UserRepositoryMock
	tokenManager  *mocks.TokenManagerMock
	authenticator *Authenticator
}

func TestAuthenticatorTestSuite(t *testing.T) {
	suite.Run(t, new(authenticatorTestSuite))
}

func (suite *authenticatorTestSuite) SetupTest() {
	suite.userRepo = new(mocks.UserRepositoryMock)
	suite.tokenManager = new(mocks.TokenManagerMock)
	suite.authenticator = NewAuthenticator(usecase.NewValidateAccessTokenUsecase(suite.userRepo, suite.tokenManager))
}

func (suite *authenticatorTestSuite) assertStatus(ctx context.Context, err error, code codes.Code, message string) {
	suite.Nil(ctx)
	st, ok := status.FromError(err)
	suite.Require().True(ok, "not a gRPC status: %v", err)
	suite.Equal(code, st.Code())
	suite.Equal(message, st.Message())
}

func (suite *authenticatorTestSuite) Test_GivenAnInvalidToken_WhenAuthenticate_ThenUnauthenticated() {
	suite.tokenManager.On("ValidateAccessToken", mock.Anything, "expired-token").Return(nil, domain.ErrTokenExpired)

	ctx, err := suite.authenticator.Authenticate(context.Background(), "expired-token")

	suite.assertStatus(ctx, err, codes.Unauthenticated, "invalid or expired token")
}

func (suite *authenticatorTestSuite) Test_GivenADeletedUser_WhenAuthenticate_ThenUnauthenticated() {
	suite.tokenManager.On("ValidateAccessToken", mock.Anything, "access-token").Return(&domain.Token{UserID: 1}, nil)
	suite.userRepo.On("FindById", mock.Anything, uint(1)).Return(nil, domain.ErrUserNotFound)

	ctx, err := suite.authenticator.Authenticate(context.Background(), "access-token")

	suite.assertStatus(ctx, err, codes.Unauthenticated, "invalid or expired token")
}

// Unauthenticated tells the client to sign the user out, which a failure of
// the server must not do: the session may well be valid.
func (suite *authenticatorTestSuite) Test_GivenAnUnexpectedFailure_WhenAuthenticate_ThenInternal() {
	suite.tokenManager.On("ValidateAccessToken", mock.Anything, "access-token").Return(nil, errors.New("db down"))

	ctx, err := suite.authenticator.Authenticate(context.Background(), "access-token")

	suite.assertStatus(ctx, err, codes.Internal, "internal server error")
}

// The database down or out of connections: Unavailable, which the client may
// retry, logged at warn level.
func (suite *authenticatorTestSuite) Test_GivenTheDatabaseUnavailable_WhenAuthenticate_ThenUnavailable() {
	log, logs := logtest.New()
	previous := slog.Default()
	slog.SetDefault(log)
	suite.T().Cleanup(func() { slog.SetDefault(previous) })
	unavailable := &pgconn.PgError{Code: "53300", Message: "sorry, too many clients already"}
	suite.tokenManager.On("ValidateAccessToken", mock.Anything, "access-token").Return(nil, unavailable)

	ctx, err := suite.authenticator.Authenticate(context.Background(), "access-token")

	suite.assertStatus(ctx, err, codes.Unavailable, "the service is temporarily unavailable, try again shortly")
	record, ok := logs.Find("grpc call unavailable")
	suite.Require().True(ok)
	suite.Equal(slog.LevelWarn, record.Level)
	suite.ErrorIs(record.Attrs["error"].(error), unavailable)
	suite.Equal(0, logs.Count("grpc call failed"))
}

// The client gets no detail of the failure: the log has its cause, with the
// request id of the call.
func (suite *authenticatorTestSuite) Test_GivenAnUnexpectedFailure_WhenAuthenticate_ThenItsCauseIsLogged() {
	log, logs := logtest.New()
	previous := slog.Default()
	slog.SetDefault(log)
	suite.T().Cleanup(func() { slog.SetDefault(previous) })
	suite.tokenManager.On("ValidateAccessToken", mock.Anything, "access-token").Return(nil, errors.New("db down"))
	ctx := logx.NewScope(context.Background(), slog.String("request_id", "r-1"))

	_, err := suite.authenticator.Authenticate(ctx, "access-token")

	suite.Equal(codes.Internal, status.Code(err))
	record, ok := logs.Find("grpc call failed")
	suite.Require().True(ok)
	suite.Equal(slog.LevelError, record.Level)
	suite.EqualError(record.Attrs["error"].(error), "db down")
	suite.Equal("r-1", record.Attrs["request_id"])
}

// The scope of the call is shared by its records, the "grpc request" of the
// logger interceptor, outside the authentication, included.
func (suite *authenticatorTestSuite) Test_GivenAValidToken_WhenAuthenticate_ThenTheLogScopeHasTheUserAndTheSession() {
	sessionID := uuid.New()
	suite.tokenManager.On("ValidateAccessToken", mock.Anything, "access-token").
		Return(&domain.Token{UserID: 1, SessionID: &sessionID}, nil)
	suite.userRepo.On("FindById", mock.Anything, uint(1)).Return(&domain.User{ID: 1, Active: true}, nil)
	scope := logx.NewScope(context.Background(), slog.String("request_id", "r-1"))

	_, err := suite.authenticator.Authenticate(scope, "access-token")

	suite.Require().NoError(err)
	suite.Equal([]slog.Attr{
		slog.String("request_id", "r-1"), slog.Any("user_id", uint(1)), slog.String("session_id", sessionID.String()),
	}, logx.Attrs(scope))
}

// A denied call says who was denied.
func (suite *authenticatorTestSuite) Test_GivenABlockedUser_WhenAuthenticate_ThenTheLogScopeHasTheUser() {
	blockedAt := time.Now()
	suite.tokenManager.On("ValidateAccessToken", mock.Anything, "access-token").Return(&domain.Token{UserID: 7}, nil)
	suite.userRepo.On("FindById", mock.Anything, uint(7)).Return(&domain.User{ID: 7, Active: true, BlockedAt: &blockedAt}, nil)
	scope := logx.NewScope(context.Background())

	_, err := suite.authenticator.Authenticate(scope, "access-token")

	suite.Equal(codes.PermissionDenied, status.Code(err))
	suite.Equal([]slog.Attr{slog.Any("user_id", uint(7))}, logx.Attrs(scope))
}

func (suite *authenticatorTestSuite) Test_GivenAnInactiveUser_WhenAuthenticate_ThenPermissionDenied() {
	suite.tokenManager.On("ValidateAccessToken", mock.Anything, "access-token").Return(&domain.Token{UserID: 1}, nil)
	suite.userRepo.On("FindById", mock.Anything, uint(1)).Return(&domain.User{ID: 1, Active: false}, nil)

	ctx, err := suite.authenticator.Authenticate(context.Background(), "access-token")

	suite.assertStatus(ctx, err, codes.PermissionDenied, "please activate your account before continuing")
}

func (suite *authenticatorTestSuite) Test_GivenABlockedUser_WhenAuthenticate_ThenPermissionDeniedEvenWhenActive() {
	blockedAt := time.Now()
	suite.tokenManager.On("ValidateAccessToken", mock.Anything, "access-token").Return(&domain.Token{UserID: 1}, nil)
	suite.userRepo.On("FindById", mock.Anything, uint(1)).Return(&domain.User{ID: 1, Active: true, BlockedAt: &blockedAt}, nil)

	ctx, err := suite.authenticator.Authenticate(context.Background(), "access-token")

	suite.assertStatus(ctx, err, codes.PermissionDenied, "your account is blocked")
}

func (suite *authenticatorTestSuite) Test_GivenAUserWithRoles_WhenAuthenticate_ThenTheContextHasTheRoles() {
	suite.tokenManager.On("ValidateAccessToken", mock.Anything, "access-token").Return(&domain.Token{UserID: 1}, nil)
	suite.userRepo.On("FindById", mock.Anything, uint(1)).
		Return(&domain.User{ID: 1, Active: true, Roles: []domain.Role{domain.RoleAdmin}}, nil)

	ctx, err := suite.authenticator.Authenticate(context.Background(), "access-token")
	suite.Require().NoError(err)

	user, err := auth.GetAuthenticatedUser(ctx)
	suite.Require().NoError(err)
	suite.True(user.HasRole(domain.RoleAdmin))
}

func (suite *authenticatorTestSuite) Test_GivenAValidToken_WhenAuthenticate_ThenTheContextHasTheAuthentication() {
	sessionID := uuid.New()
	suite.tokenManager.On("ValidateAccessToken", mock.Anything, "access-token").
		Return(&domain.Token{UserID: 1, SessionID: &sessionID}, nil)
	suite.userRepo.On("FindById", mock.Anything, uint(1)).Return(&domain.User{ID: 1, Active: true}, nil)

	ctx, err := suite.authenticator.Authenticate(context.Background(), "access-token")
	suite.Require().NoError(err)

	user, err := auth.GetAuthenticatedUser(ctx)
	suite.Require().NoError(err)
	suite.Equal(uint(1), user.ID)
	token, err := auth.GetAuthenticatedToken(ctx)
	suite.Require().NoError(err)
	suite.Equal("access-token", token)
	gotSession, err := auth.GetAuthenticatedSessionID(ctx)
	suite.Require().NoError(err)
	suite.Equal(sessionID, gotSession)
}
