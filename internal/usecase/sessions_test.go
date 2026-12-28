package usecase

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave-example/internal/mocks"
)

type revokeSessionByIDTestSuite struct {
	suite.Suite
	ctx          context.Context
	tokenManager *mocks.TokenManagerMock
	current      uuid.UUID
}

func TestRevokeSessionByIDTestSuite(t *testing.T) {
	suite.Run(t, new(revokeSessionByIDTestSuite))
}

func (suite *revokeSessionByIDTestSuite) SetupTest() {
	suite.ctx = context.Background()
	suite.tokenManager = new(mocks.TokenManagerMock)
	suite.current = uuid.New()
}

func (suite *revokeSessionByIDTestSuite) Test_GivenAnotherSession_WhenRevoke_ThenRevokeItForThatUser() {
	target := uuid.New()
	suite.tokenManager.On("RevokeSessionByID", suite.ctx, uint(7), target).Return(nil).Once()

	err := NewRevokeSessionByIDUsecase(suite.tokenManager).Execute(suite.ctx, 7, suite.current, target)

	suite.Nil(err)
	suite.tokenManager.AssertExpectations(suite.T())
}

func (suite *revokeSessionByIDTestSuite) Test_GivenTheCurrentSession_WhenRevoke_ThenReturnErrCannotRevokeCurrentSession() {
	err := NewRevokeSessionByIDUsecase(suite.tokenManager).Execute(suite.ctx, 7, suite.current, suite.current)

	suite.ErrorIs(err, ErrCannotRevokeCurrentSession)
	suite.tokenManager.AssertNotCalled(suite.T(), "RevokeSessionByID", mock.Anything, mock.Anything, mock.Anything)
}
