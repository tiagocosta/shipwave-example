package usecase

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave-example/internal/mocks"
)

const (
	typedEmail      = "  John.Doe@Example.COM "
	normalizedEmail = "john.doe@example.com"
)

// Accounts are stored with domain.NormalizeEmail, and databases such as
// PostgreSQL compare strings case-sensitively. Every lookup by e-mail must
// therefore normalize first, or "John@Example.com" would not find the account
// created as "john@example.com".
type emailLookupTestSuite struct {
	suite.Suite
	ctx context.Context
}

func TestEmailLookupTestSuite(t *testing.T) {
	suite.Run(t, new(emailLookupTestSuite))
}

func (suite *emailLookupTestSuite) SetupTest() {
	suite.ctx = context.Background()
}

// userRepoExpectingNormalizedEmail answers "not found" for the normalized
// address, so each use case stops right after the lookup. A lookup with any
// other value fails the test, because the mock has no expectation for it.
func (suite *emailLookupTestSuite) userRepoExpectingNormalizedEmail() *mocks.UserRepositoryMock {
	userRepo := new(mocks.UserRepositoryMock)
	userRepo.On("FindByEmail", mock.Anything, normalizedEmail).Return(nil, domain.ErrUserNotFound).Once()
	return userRepo
}

func (suite *emailLookupTestSuite) Test_GivenMixedCaseEmail_WhenLogin_ThenLookUpNormalizedEmail() {
	userRepo := suite.userRepoExpectingNormalizedEmail()
	passwordHasher := new(mocks.PasswordHasherMock)
	passwordHasher.On("CompareUnknown", "Pass123#").Return(errors.New("mismatch")).Once()
	uc := NewLoginUsecase(userRepo, passwordHasher, new(mocks.TokenManagerMock), mocks.AllowingAttempts())

	_, err := uc.Execute(suite.ctx, typedEmail, "Pass123#", domain.SessionMetadata{})

	suite.ErrorIs(err, ErrInvalidCredentials)
	userRepo.AssertExpectations(suite.T())
}

func (suite *emailLookupTestSuite) Test_GivenMixedCaseEmail_WhenForgotPassword_ThenLookUpNormalizedEmail() {
	userRepo := suite.userRepoExpectingNormalizedEmail()
	tokenRepo := new(mocks.TokenRepositoryMock)
	uc := NewForgotPasswordUsecase(new(mocks.TransactorMock), userRepo, tokenRepo, new(mocks.TokenGeneratorMock), time.Hour, new(mocks.MailerMock), mocks.AllowingAttempts())

	err := uc.Execute(suite.ctx, typedEmail)

	suite.Nil(err)
	userRepo.AssertExpectations(suite.T())
	tokenRepo.AssertNotCalled(suite.T(), "Create", mock.Anything, mock.Anything)
}

func (suite *emailLookupTestSuite) Test_GivenMixedCaseEmail_WhenResendActivation_ThenLookUpNormalizedEmail() {
	userRepo := suite.userRepoExpectingNormalizedEmail()
	tokenRepo := new(mocks.TokenRepositoryMock)
	uc := NewResendActivationUserUsecase(new(mocks.TransactorMock), userRepo, tokenRepo, new(mocks.TokenGeneratorMock), time.Hour, new(mocks.MailerMock), mocks.AllowingAttempts())

	err := uc.Execute(suite.ctx, typedEmail)

	suite.Nil(err)
	userRepo.AssertExpectations(suite.T())
	tokenRepo.AssertNotCalled(suite.T(), "Create", mock.Anything, mock.Anything)
}

func (suite *emailLookupTestSuite) Test_GivenMixedCaseEmail_WhenGetUserByEmail_ThenLookUpNormalizedEmail() {
	userRepo := suite.userRepoExpectingNormalizedEmail()
	uc := NewGetUserByEmailUsecase(userRepo)

	user, err := uc.Execute(suite.ctx, typedEmail)

	suite.Nil(user)
	suite.ErrorIs(err, domain.ErrNotFound)
	userRepo.AssertExpectations(suite.T())
}

func (suite *emailLookupTestSuite) Test_GivenMixedCaseEmail_WhenCreateUser_ThenLookUpNormalizedEmail() {
	userRepo := new(mocks.UserRepositoryMock)
	userRepo.On("FindByEmail", mock.Anything, normalizedEmail).Return(&domain.User{ID: 1, Email: normalizedEmail}, nil).Once()

	passwordHasher := new(mocks.PasswordHasherMock)
	passwordHasher.On("Hash", mock.Anything).Return("hash", nil)

	transactor := new(mocks.TransactorMock)
	transactor.On("WithinTransaction", mock.Anything).Return(nil)

	uc := NewCreateUserUsecase(transactor, userRepo, new(mocks.TokenRepositoryMock), passwordHasher, new(mocks.TokenGeneratorMock), time.Hour, new(mocks.MailerMock))
	input := &domain.User{FirstName: "John", LastName: "Doe", Email: typedEmail}

	_, err := uc.Execute(suite.ctx, input, "Pass123#")

	suite.ErrorIs(err, domain.ErrEmailAlreadyInUse)
	userRepo.AssertExpectations(suite.T())
}
