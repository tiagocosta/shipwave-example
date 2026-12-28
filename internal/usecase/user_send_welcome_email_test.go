package usecase

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave-example/internal/mocks"
)

type sendWelcomeEmailTestSuite struct {
	suite.Suite
	ctx      context.Context
	userRepo *mocks.UserRepositoryMock
	mailer   *mocks.MailerMock
	usecase  *SendWelcomeEmailUsecase
}

func TestSendWelcomeEmailTestSuite(t *testing.T) {
	suite.Run(t, new(sendWelcomeEmailTestSuite))
}

func (suite *sendWelcomeEmailTestSuite) SetupTest() {
	suite.ctx = context.Background()
	suite.userRepo = new(mocks.UserRepositoryMock)
	suite.mailer = new(mocks.MailerMock)
	suite.usecase = NewSendWelcomeEmailUsecase(suite.userRepo, suite.mailer)
}

func (suite *sendWelcomeEmailTestSuite) Test_GivenAnActiveUser_WhenSendWelcomeEmail_ThenItIsSentToItsCurrentEmail() {
	suite.userRepo.On("FindById", suite.ctx, uint(7)).Return(&domain.User{ID: 7, Email: "ana@example.com", FirstName: "Ana", Active: true}, nil).Once()
	suite.mailer.On("SendWelcomeEmail", suite.ctx, "ana@example.com", "Ana").Return(nil).Once()

	suite.NoError(suite.usecase.Execute(suite.ctx, 7))

	suite.mailer.AssertExpectations(suite.T())
}

func (suite *sendWelcomeEmailTestSuite) Test_GivenADeletedUser_WhenSendWelcomeEmail_ThenNothingIsSent() {
	suite.userRepo.On("FindById", suite.ctx, uint(7)).Return(nil, domain.ErrUserNotFound).Once()

	suite.NoError(suite.usecase.Execute(suite.ctx, 7), "not a failure to retry")

	suite.mailer.AssertNotCalled(suite.T(), "SendWelcomeEmail", mock.Anything, mock.Anything, mock.Anything)
}

func (suite *sendWelcomeEmailTestSuite) Test_GivenADatabaseFailure_WhenSendWelcomeEmail_ThenReturnsItToBeRetried() {
	dbErr := errors.New("db down")
	suite.userRepo.On("FindById", suite.ctx, uint(7)).Return(nil, dbErr).Once()

	suite.ErrorIs(suite.usecase.Execute(suite.ctx, 7), dbErr)
	suite.mailer.AssertNotCalled(suite.T(), "SendWelcomeEmail", mock.Anything, mock.Anything, mock.Anything)
}

func (suite *sendWelcomeEmailTestSuite) Test_GivenTheMailerFails_WhenSendWelcomeEmail_ThenReturnsItToBeRetried() {
	smtpErr := errors.New("smtp down")
	suite.userRepo.On("FindById", suite.ctx, uint(7)).Return(&domain.User{ID: 7, Email: "ana@example.com", FirstName: "Ana"}, nil).Once()
	suite.mailer.On("SendWelcomeEmail", suite.ctx, "ana@example.com", "Ana").Return(smtpErr).Once()

	suite.ErrorIs(suite.usecase.Execute(suite.ctx, 7), smtpErr)
}
