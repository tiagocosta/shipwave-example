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

type loginTestSuite struct {
	suite.Suite
	ctx            context.Context
	userRepo       *mocks.UserRepositoryMock
	passwordHasher *mocks.PasswordHasherMock
	tokenManager   *mocks.TokenManagerMock
	attempts       *mocks.AttemptLimiterMock
	user           *domain.User
	meta           domain.SessionMetadata
}

func TestLoginTestSuite(t *testing.T) {
	suite.Run(t, new(loginTestSuite))
}

func (suite *loginTestSuite) SetupTest() {
	suite.ctx = context.Background()
	suite.userRepo = new(mocks.UserRepositoryMock)
	suite.passwordHasher = new(mocks.PasswordHasherMock)
	suite.tokenManager = new(mocks.TokenManagerMock)
	suite.attempts = new(mocks.AttemptLimiterMock)
	suite.attempts.On("Attempt", suite.ctx, "test@test.com").Return(nil).Maybe()
	suite.user = &domain.User{ID: 7, Email: "test@test.com", Active: true, Password: "hash"}
	suite.meta = domain.NewSessionMetadata("agent", "10.0.0.1")
}

func (suite *loginTestSuite) login(password string) (*domain.TokenPair, error) {
	uc := NewLoginUsecase(suite.userRepo, suite.passwordHasher, suite.tokenManager, suite.attempts)
	return uc.Execute(suite.ctx, suite.user.Email, password, suite.meta)
}

func (suite *loginTestSuite) expectUser() {
	suite.userRepo.On("FindByEmail", suite.ctx, suite.user.Email).Return(suite.user, nil).Once()
}

// expectUnknownUser expects a login with an e-mail not registered, whose
// password is hashed all the same, with the result compareErr.
func (suite *loginTestSuite) expectUnknownUser(compareErr error) {
	suite.userRepo.On("FindByEmail", suite.ctx, suite.user.Email).Return(nil, domain.ErrUserNotFound).Once()
	suite.passwordHasher.On("CompareUnknown", "Pass123#").Return(compareErr).Once()
}

func (suite *loginTestSuite) assertNoSession() {
	suite.tokenManager.AssertNotCalled(suite.T(), "IssueTokenPair", mock.Anything, mock.Anything, mock.Anything)
	suite.attempts.AssertNotCalled(suite.T(), "Reset", mock.Anything, mock.Anything)
}

func (suite *loginTestSuite) Test_GivenValidCredentials_WhenLogin_ThenIssueATokenPairWithTheSessionMetadata() {
	pair := &domain.TokenPair{AccessToken: "access", RefreshToken: "refresh", ExpiresIn: 900}
	suite.expectUser()
	suite.passwordHasher.On("Compare", "hash", "Pass123#").Return(nil).Once()
	suite.tokenManager.On("IssueTokenPair", suite.ctx, suite.user.ID, suite.meta).Return(pair, nil).Once()
	suite.attempts.On("Reset", suite.ctx, suite.user.Email).Return().Once()

	got, err := suite.login("Pass123#")

	suite.Nil(err)
	suite.Equal(pair, got)
	suite.attempts.AssertExpectations(suite.T())
}

func (suite *loginTestSuite) Test_GivenUnknownEmail_WhenLogin_ThenReturnInvalidCredentials() {
	suite.expectUnknownUser(errors.New("mismatch"))

	_, err := suite.login("Pass123#")

	suite.ErrorIs(err, ErrInvalidCredentials)
	suite.passwordHasher.AssertExpectations(suite.T()) // or the time of the answer tells the e-mail is unknown
	suite.assertNoSession()
}

// The hasher is busy for an unknown e-mail as for a known one: any other
// answer would tell them apart.
func (suite *loginTestSuite) Test_GivenUnknownEmailAndTheHasherBusy_WhenLogin_ThenReturnItNotInvalidCredentials() {
	suite.expectUnknownUser(domain.ErrPasswordHasherBusy)

	_, err := suite.login("Pass123#")

	suite.ErrorIs(err, domain.ErrPasswordHasherBusy)
	suite.NotErrorIs(err, ErrInvalidCredentials)
	suite.assertNoSession()
}

func (suite *loginTestSuite) Test_GivenWrongPassword_WhenLogin_ThenReturnInvalidCredentials() {
	suite.expectUser()
	suite.passwordHasher.On("Compare", "hash", "Wrong123#").Return(errors.New("mismatch")).Once()

	_, err := suite.login("Wrong123#")

	suite.ErrorIs(err, ErrInvalidCredentials)
	suite.assertNoSession()
}

// A busy hasher is not a wrong password: the client gets 503 and may retry.
func (suite *loginTestSuite) Test_GivenTheHasherBusy_WhenLogin_ThenReturnItNotInvalidCredentials() {
	suite.expectUser()
	suite.passwordHasher.On("Compare", "hash", "Pass123#").Return(domain.ErrPasswordHasherBusy).Once()

	_, err := suite.login("Pass123#")

	suite.ErrorIs(err, domain.ErrPasswordHasherBusy)
	suite.NotErrorIs(err, ErrInvalidCredentials)
	suite.assertNoSession()
}

func (suite *loginTestSuite) Test_GivenInactiveAccountAndRightPassword_WhenLogin_ThenReturnUserInactive() {
	suite.user.Active = false
	suite.expectUser()
	suite.passwordHasher.On("Compare", "hash", "Pass123#").Return(nil).Once()

	_, err := suite.login("Pass123#")

	suite.ErrorIs(err, domain.ErrUserInactive)
	suite.assertNoSession()
}

// Without the password, an inactive account must look like any wrong login:
// answering "inactive" would tell anyone that the e-mail is registered.
func (suite *loginTestSuite) Test_GivenInactiveAccountAndWrongPassword_WhenLogin_ThenReturnInvalidCredentials() {
	suite.user.Active = false
	suite.expectUser()
	suite.passwordHasher.On("Compare", "hash", "Wrong123#").Return(errors.New("mismatch")).Once()

	_, err := suite.login("Wrong123#")

	suite.ErrorIs(err, ErrInvalidCredentials)
	suite.assertNoSession()
}

func (suite *loginTestSuite) Test_GivenABlockedAccountAndRightPassword_WhenLogin_ThenReturnUserBlocked() {
	suite.user.Block(time.Now())
	suite.expectUser()
	suite.passwordHasher.On("Compare", "hash", "Pass123#").Return(nil).Once()

	_, err := suite.login("Pass123#")

	suite.ErrorIs(err, domain.ErrUserBlocked)
	suite.assertNoSession()
}

// As an inactive one, a blocked account must look like any wrong login
// without the password.
func (suite *loginTestSuite) Test_GivenABlockedAccountAndWrongPassword_WhenLogin_ThenReturnInvalidCredentials() {
	suite.user.Block(time.Now())
	suite.expectUser()
	suite.passwordHasher.On("Compare", "hash", "Wrong123#").Return(errors.New("mismatch")).Once()

	_, err := suite.login("Wrong123#")

	suite.ErrorIs(err, ErrInvalidCredentials)
	suite.assertNoSession()
}

func (suite *loginTestSuite) Test_GivenDatabaseFailure_WhenLogin_ThenReturnTheErrorInsteadOfInvalidCredentials() {
	dbErr := errors.New("db down")
	suite.userRepo.On("FindByEmail", suite.ctx, suite.user.Email).Return(nil, dbErr).Once()

	_, err := suite.login("Pass123#")

	suite.ErrorIs(err, dbErr)
	suite.NotErrorIs(err, ErrInvalidCredentials)
	suite.assertNoSession()
}

func (suite *loginTestSuite) Test_GivenIssueFailure_WhenLogin_ThenReturnTheError() {
	issueErr := errors.New("db down")
	suite.expectUser()
	suite.passwordHasher.On("Compare", "hash", "Pass123#").Return(nil).Once()
	suite.tokenManager.On("IssueTokenPair", suite.ctx, suite.user.ID, suite.meta).Return(nil, issueErr).Once()

	got, err := suite.login("Pass123#")

	suite.Nil(got)
	suite.ErrorIs(err, issueErr)
}

func (suite *loginTestSuite) Test_GivenTooManyAttempts_WhenLogin_ThenRefuseBeforeCheckingTheCredentials() {
	refused := domain.WithRetryAfter(domain.ErrTooManyAttempts, time.Minute)
	suite.attempts = new(mocks.AttemptLimiterMock)
	suite.attempts.On("Attempt", suite.ctx, suite.user.Email).Return(refused).Once()

	_, err := suite.login("Pass123#")

	suite.ErrorIs(err, domain.ErrTooManyAttempts)
	after, ok := domain.RetryAfter(err)
	suite.True(ok)
	suite.Equal(time.Minute, after)
	suite.userRepo.AssertNotCalled(suite.T(), "FindByEmail", mock.Anything, mock.Anything)
	suite.passwordHasher.AssertNotCalled(suite.T(), "Compare", mock.Anything, mock.Anything)
	suite.assertNoSession()
}

func (suite *loginTestSuite) Test_GivenMixedCaseEmail_WhenLogin_ThenCountTheAttemptOnTheNormalizedEmail() {
	suite.attempts = new(mocks.AttemptLimiterMock)
	suite.attempts.On("Attempt", suite.ctx, suite.user.Email).Return(nil).Once()
	suite.expectUnknownUser(errors.New("mismatch"))
	uc := NewLoginUsecase(suite.userRepo, suite.passwordHasher, suite.tokenManager, suite.attempts)

	_, err := uc.Execute(suite.ctx, "  Test@TEST.com ", "Pass123#", suite.meta)

	suite.ErrorIs(err, ErrInvalidCredentials)
	suite.attempts.AssertExpectations(suite.T())
}

func (suite *loginTestSuite) Test_GivenUnknownEmail_WhenLogin_ThenCountTheAttemptAnyway() {
	suite.expectUnknownUser(errors.New("mismatch"))

	_, _ = suite.login("Pass123#")

	suite.attempts.AssertCalled(suite.T(), "Attempt", suite.ctx, suite.user.Email)
}

func (suite *loginTestSuite) Test_GivenWrongPassword_WhenLogin_ThenCountTheAttemptAndKeepTheCount() {
	suite.expectUser()
	suite.passwordHasher.On("Compare", "hash", "Wrong123#").Return(errors.New("mismatch")).Once()

	_, _ = suite.login("Wrong123#")

	suite.attempts.AssertCalled(suite.T(), "Attempt", suite.ctx, suite.user.Email)
	suite.attempts.AssertNotCalled(suite.T(), "Reset", mock.Anything, mock.Anything)
}

type refreshTokenTestSuite struct {
	suite.Suite
	ctx          context.Context
	userRepo     *mocks.UserRepositoryMock
	tokenManager *mocks.TokenManagerMock
	meta         domain.SessionMetadata
}

func TestRefreshTokenTestSuite(t *testing.T) {
	suite.Run(t, new(refreshTokenTestSuite))
}

func (suite *refreshTokenTestSuite) SetupTest() {
	suite.ctx = context.Background()
	suite.userRepo = new(mocks.UserRepositoryMock)
	suite.tokenManager = new(mocks.TokenManagerMock)
	suite.meta = domain.NewSessionMetadata("agent", "10.0.0.1")
}

func (suite *refreshTokenTestSuite) refresh() (*domain.TokenPair, error) {
	return NewRefreshTokenUsecase(suite.userRepo, suite.tokenManager).Execute(suite.ctx, "refresh", suite.meta)
}

func (suite *refreshTokenTestSuite) expectValidRefreshToken() {
	suite.tokenManager.On("ValidateRefreshToken", suite.ctx, "refresh").Return(&domain.Token{UserID: 7}, nil).Once()
}

func (suite *refreshTokenTestSuite) assertNotRotated() {
	suite.tokenManager.AssertNotCalled(suite.T(), "RotateRefreshToken", mock.Anything, mock.Anything, mock.Anything)
}

func (suite *refreshTokenTestSuite) Test_GivenValidTokenAndActiveUser_WhenRefresh_ThenRotate() {
	pair := &domain.TokenPair{AccessToken: "access2", RefreshToken: "refresh2"}
	suite.expectValidRefreshToken()
	suite.userRepo.On("FindById", suite.ctx, uint(7)).Return(&domain.User{ID: 7, Active: true}, nil).Once()
	suite.tokenManager.On("RotateRefreshToken", suite.ctx, "refresh", suite.meta).Return(pair, nil).Once()

	got, err := suite.refresh()

	suite.Nil(err)
	suite.Equal(pair, got)
}

func (suite *refreshTokenTestSuite) Test_GivenInvalidToken_WhenRefresh_ThenReturnTheError() {
	suite.tokenManager.On("ValidateRefreshToken", suite.ctx, "refresh").Return(nil, domain.ErrTokenRevoked).Once()

	_, err := suite.refresh()

	suite.ErrorIs(err, domain.ErrTokenRevoked)
	suite.userRepo.AssertNotCalled(suite.T(), "FindById", mock.Anything, mock.Anything)
	suite.assertNotRotated()
}

func (suite *refreshTokenTestSuite) Test_GivenDeletedUser_WhenRefresh_ThenReturnTokenNotFound() {
	suite.expectValidRefreshToken()
	suite.userRepo.On("FindById", suite.ctx, uint(7)).Return(nil, domain.ErrUserNotFound).Once()

	_, err := suite.refresh()

	suite.ErrorIs(err, domain.ErrTokenNotFound)
	suite.assertNotRotated()
}

func (suite *refreshTokenTestSuite) Test_GivenDatabaseFailure_WhenFindUser_ThenReturnTheErrorInsteadOfTokenNotFound() {
	dbErr := errors.New("db down")
	suite.expectValidRefreshToken()
	suite.userRepo.On("FindById", suite.ctx, uint(7)).Return(nil, dbErr).Once()

	_, err := suite.refresh()

	suite.ErrorIs(err, dbErr)
	suite.NotErrorIs(err, domain.ErrTokenNotFound)
	suite.assertNotRotated()
}

func (suite *refreshTokenTestSuite) Test_GivenInactiveUser_WhenRefresh_ThenReturnUserInactive() {
	suite.expectValidRefreshToken()
	suite.userRepo.On("FindById", suite.ctx, uint(7)).Return(&domain.User{ID: 7, Active: false}, nil).Once()

	_, err := suite.refresh()

	suite.ErrorIs(err, domain.ErrUserInactive)
	suite.assertNotRotated()
}

func (suite *refreshTokenTestSuite) Test_GivenABlockedUser_WhenRefresh_ThenReturnUserBlocked() {
	blockedAt := time.Now()
	suite.expectValidRefreshToken()
	suite.userRepo.On("FindById", suite.ctx, uint(7)).Return(&domain.User{ID: 7, Active: true, BlockedAt: &blockedAt}, nil).Once()

	_, err := suite.refresh()

	suite.ErrorIs(err, domain.ErrUserBlocked)
	suite.assertNotRotated()
}

type forgotPasswordTestSuite struct {
	suite.Suite
	ctx            context.Context
	transactor     *mocks.TransactorMock
	userRepo       *mocks.UserRepositoryMock
	tokenRepo      *mocks.TokenRepositoryMock
	tokenGenerator *mocks.TokenGeneratorMock
	mailer         *mocks.MailerMock
	emails         *mocks.AttemptLimiterMock
	user           *domain.User
}

func TestForgotPasswordTestSuite(t *testing.T) {
	suite.Run(t, new(forgotPasswordTestSuite))
}

func (suite *forgotPasswordTestSuite) SetupTest() {
	suite.ctx = context.Background()
	suite.transactor = new(mocks.TransactorMock)
	suite.transactor.On("WithinTransaction", mock.Anything).Return(nil)
	suite.userRepo = new(mocks.UserRepositoryMock)
	suite.tokenRepo = new(mocks.TokenRepositoryMock)
	suite.tokenGenerator = new(mocks.TokenGeneratorMock)
	suite.tokenGenerator.On("Generate").Return("raw", "hash", nil)
	suite.mailer = new(mocks.MailerMock)
	suite.emails = new(mocks.AttemptLimiterMock)
	suite.emails.On("Attempt", suite.ctx, "test@test.com").Return(nil).Maybe()
	suite.user = &domain.User{ID: 7, FirstName: "John", Email: "test@test.com", Active: true}
}

func (suite *forgotPasswordTestSuite) forgot() error {
	uc := NewForgotPasswordUsecase(suite.transactor, suite.userRepo, suite.tokenRepo, suite.tokenGenerator, time.Hour, suite.mailer, suite.emails)
	return uc.Execute(suite.ctx, suite.user.Email)
}

func (suite *forgotPasswordTestSuite) expectUser(user *domain.User, err error) {
	suite.userRepo.On("FindByEmail", suite.ctx, suite.user.Email).Return(user, err).Once()
}

func (suite *forgotPasswordTestSuite) expectNewToken() {
	suite.tokenRepo.On("RevokeAllByUserIDAndPurpose", mocks.InTransactionCtx, suite.user.ID, domain.TokenPurposePasswordReset).Return(nil).Once()
	suite.tokenRepo.On("Create", mocks.InTransactionCtx, mock.MatchedBy(func(t *domain.Token) bool {
		return t.UserID == suite.user.ID && t.Purpose == domain.TokenPurposePasswordReset && t.TokenHash == "hash"
	})).Return(nil).Once()
}

func (suite *forgotPasswordTestSuite) assertNothingDone() {
	suite.tokenRepo.AssertNotCalled(suite.T(), "RevokeAllByUserIDAndPurpose", mock.Anything, mock.Anything, mock.Anything)
	suite.tokenRepo.AssertNotCalled(suite.T(), "Create", mock.Anything, mock.Anything)
	suite.mailer.AssertNotCalled(suite.T(), "SendPasswordResetEmail", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
}

func (suite *forgotPasswordTestSuite) Test_GivenActiveUser_WhenForgotPassword_ThenReplaceTheTokenInOneTransactionAndSendTheEmail() {
	suite.expectUser(suite.user, nil)
	suite.expectNewToken()
	suite.mailer.On("SendPasswordResetEmail", suite.ctx, suite.user.Email, "John", "raw").Return(nil).Once()

	suite.Nil(suite.forgot())
	suite.tokenRepo.AssertExpectations(suite.T())
	suite.mailer.AssertExpectations(suite.T())
}

func (suite *forgotPasswordTestSuite) Test_GivenUnknownEmail_WhenForgotPassword_ThenSucceedSilently() {
	suite.expectUser(nil, domain.ErrUserNotFound)

	suite.Nil(suite.forgot())
	suite.assertNothingDone()
}

func (suite *forgotPasswordTestSuite) Test_GivenInactiveUser_WhenForgotPassword_ThenSucceedSilently() {
	suite.user.Active = false
	suite.expectUser(suite.user, nil)

	suite.Nil(suite.forgot())
	suite.assertNothingDone()
}

func (suite *forgotPasswordTestSuite) Test_GivenABlockedUser_WhenForgotPassword_ThenSucceedSilently() {
	suite.user.Active = true
	suite.user.Block(time.Now())
	suite.expectUser(suite.user, nil)

	suite.Nil(suite.forgot())
	suite.assertNothingDone()
}

// Failing silently on a database error would tell the user an e-mail was sent.
func (suite *forgotPasswordTestSuite) Test_GivenDatabaseFailure_WhenForgotPassword_ThenReturnTheError() {
	dbErr := errors.New("db down")
	suite.expectUser(nil, dbErr)

	suite.ErrorIs(suite.forgot(), dbErr)
	suite.assertNothingDone()
}

func (suite *forgotPasswordTestSuite) Test_GivenTokenFailure_WhenForgotPassword_ThenReturnTheErrorAndSendNoEmail() {
	createErr := errors.New("db down")
	suite.expectUser(suite.user, nil)
	suite.tokenRepo.On("RevokeAllByUserIDAndPurpose", mocks.InTransactionCtx, suite.user.ID, domain.TokenPurposePasswordReset).Return(nil).Once()
	suite.tokenRepo.On("Create", mocks.InTransactionCtx, mock.Anything).Return(createErr).Once()

	suite.ErrorIs(suite.forgot(), createErr)
	suite.mailer.AssertNotCalled(suite.T(), "SendPasswordResetEmail", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
}

func (suite *forgotPasswordTestSuite) Test_GivenEmailFailure_WhenForgotPassword_ThenReturnTheError() {
	mailErr := errors.New("smtp down")
	suite.expectUser(suite.user, nil)
	suite.expectNewToken()
	suite.mailer.On("SendPasswordResetEmail", suite.ctx, suite.user.Email, "John", "raw").Return(mailErr).Once()

	suite.ErrorIs(suite.forgot(), mailErr)
}

func (suite *forgotPasswordTestSuite) Test_GivenTooManyEmails_WhenForgot_ThenRefuseAndSendNoEmail() {
	suite.emails = new(mocks.AttemptLimiterMock)
	suite.emails.On("Attempt", suite.ctx, suite.user.Email).Return(domain.WithRetryAfter(domain.ErrTooManyAttempts, time.Minute)).Once()

	err := suite.forgot()

	suite.ErrorIs(err, domain.ErrTooManyAttempts)
	suite.userRepo.AssertNotCalled(suite.T(), "FindByEmail", mock.Anything, mock.Anything)
	suite.assertNothingDone()
}

func (suite *forgotPasswordTestSuite) Test_GivenUnknownEmail_WhenForgot_ThenCountTheEmailAnyway() {
	suite.expectUser(nil, domain.ErrUserNotFound)

	err := suite.forgot()

	suite.Nil(err)
	suite.emails.AssertCalled(suite.T(), "Attempt", suite.ctx, suite.user.Email)
}

const (
	resetRawToken    = "raw_reset_token"
	resetTokenHash   = "hashed_reset_token"
	resetNewPassword = "NewPass123#"
)

type resetPasswordTestSuite struct {
	suite.Suite
	ctx            context.Context
	transactor     *mocks.TransactorMock
	userRepo       *mocks.UserRepositoryMock
	tokenRepo      *mocks.TokenRepositoryMock
	passwordHasher *mocks.PasswordHasherMock
	tokenGenerator *mocks.TokenGeneratorMock
	user           *domain.User
	resetToken     *domain.Token
}

func TestResetPasswordTestSuite(t *testing.T) {
	suite.Run(t, new(resetPasswordTestSuite))
}

func (suite *resetPasswordTestSuite) SetupTest() {
	suite.ctx = context.Background()

	suite.transactor = new(mocks.TransactorMock)
	suite.transactor.On("WithinTransaction", mock.Anything).Return(nil)
	suite.userRepo = new(mocks.UserRepositoryMock)
	suite.tokenRepo = new(mocks.TokenRepositoryMock)

	suite.passwordHasher = new(mocks.PasswordHasherMock)
	suite.passwordHasher.On("Hash", resetNewPassword).Return("new_hash", nil)

	suite.tokenGenerator = new(mocks.TokenGeneratorMock)
	suite.tokenGenerator.On("Hash", resetRawToken).Return(resetTokenHash)

	suite.user = &domain.User{ID: 7, Email: "test@test.com", Active: true, Password: "old_hash"}
	suite.resetToken = domain.NewPasswordResetToken(suite.user.ID, resetTokenHash, time.Hour)
}

func (suite *resetPasswordTestSuite) usecase() *ResetPasswordUsecase {
	return NewResetPasswordUsecase(
		suite.transactor,
		suite.userRepo,
		suite.tokenRepo,
		suite.passwordHasher,
		suite.tokenGenerator,
	)
}

func (suite *resetPasswordTestSuite) expectToken(token *domain.Token, err error) {
	suite.tokenRepo.On("FindByHashAndPurpose", suite.ctx, resetTokenHash, domain.TokenPurposePasswordReset).
		Return(token, err).Once()
}

func (suite *resetPasswordTestSuite) expectUser() {
	suite.userRepo.On("FindById", suite.ctx, suite.user.ID).Return(suite.user, nil).Once()
}

func (suite *resetPasswordTestSuite) assertNothingChanged() {
	suite.userRepo.AssertNotCalled(suite.T(), "Update", mock.Anything, mock.Anything)
	suite.tokenRepo.AssertNotCalled(suite.T(), "Update", mock.Anything, mock.Anything)
	suite.tokenRepo.AssertNotCalled(suite.T(), "RevokeAllByUserIDAndPurpose", mock.Anything, mock.Anything, mock.Anything)
}

func (suite *resetPasswordTestSuite) Test_GivenValidToken_WhenResetPassword_ThenUpdatePasswordAndRevokeTheTokenAndEverySessionInOneTransaction() {
	suite.expectToken(suite.resetToken, nil)
	suite.expectUser()
	suite.userRepo.On("Update", mocks.InTransactionCtx, mock.MatchedBy(func(u *domain.User) bool {
		return u.Password == "new_hash"
	})).Return(nil).Once()
	suite.tokenRepo.On("Update", mocks.InTransactionCtx, mock.MatchedBy(func(t *domain.Token) bool {
		return t.Purpose == domain.TokenPurposePasswordReset && t.RevokedAt != nil
	})).Return(nil).Once()
	suite.tokenRepo.On("RevokeAllByUserIDAndPurpose", mocks.InTransactionCtx, suite.user.ID, domain.TokenPurposeAuth).Return(nil).Once()
	suite.tokenRepo.On("RevokeAllByUserIDAndPurpose", mocks.InTransactionCtx, suite.user.ID, domain.TokenPurposeRefresh).Return(nil).Once()

	err := suite.usecase().Execute(suite.ctx, resetRawToken, resetNewPassword)

	suite.Nil(err)
	suite.userRepo.AssertExpectations(suite.T())
	suite.tokenRepo.AssertExpectations(suite.T())
	suite.transactor.AssertNumberOfCalls(suite.T(), "WithinTransaction", 1)
}

// A refresh token survives a logout of the access token, so a reset that only
// revoked the "auth" tokens would let a stolen refresh token keep the attacker
// signed in after the victim changed the password.
func (suite *resetPasswordTestSuite) Test_GivenValidToken_WhenResetPassword_ThenRefreshTokensAreRevokedToo() {
	suite.expectToken(suite.resetToken, nil)
	suite.expectUser()
	suite.userRepo.On("Update", mock.Anything, mock.Anything).Return(nil).Once()
	suite.tokenRepo.On("Update", mock.Anything, mock.Anything).Return(nil).Once()
	suite.tokenRepo.On("RevokeAllByUserIDAndPurpose", mock.Anything, suite.user.ID, mock.Anything).Return(nil)

	suite.Require().Nil(suite.usecase().Execute(suite.ctx, resetRawToken, resetNewPassword))

	suite.tokenRepo.AssertCalled(suite.T(), "RevokeAllByUserIDAndPurpose", mocks.InTransactionCtx, suite.user.ID, domain.TokenPurposeRefresh)
}

func (suite *resetPasswordTestSuite) Test_GivenRevokeFailure_WhenResetPassword_ThenReturnTheError() {
	revokeErr := errors.New("db down")

	suite.expectToken(suite.resetToken, nil)
	suite.expectUser()
	suite.userRepo.On("Update", mock.Anything, mock.Anything).Return(nil).Once()
	suite.tokenRepo.On("Update", mock.Anything, mock.Anything).Return(nil).Once()
	suite.tokenRepo.On("RevokeAllByUserIDAndPurpose", mock.Anything, suite.user.ID, domain.TokenPurposeAuth).Return(nil).Once()
	suite.tokenRepo.On("RevokeAllByUserIDAndPurpose", mock.Anything, suite.user.ID, domain.TokenPurposeRefresh).Return(revokeErr).Once()

	err := suite.usecase().Execute(suite.ctx, resetRawToken, resetNewPassword)

	// returned from inside the transaction, so it is rolled back
	suite.ErrorIs(err, revokeErr)
}

func (suite *resetPasswordTestSuite) Test_GivenTransactionFailure_WhenResetPassword_ThenReturnTheErrorWithoutWriting() {
	txErr := errors.New("cannot begin transaction")
	suite.transactor = new(mocks.TransactorMock)
	suite.transactor.On("WithinTransaction", mock.Anything).Return(txErr)
	suite.expectToken(suite.resetToken, nil)
	suite.expectUser()

	err := suite.usecase().Execute(suite.ctx, resetRawToken, resetNewPassword)

	suite.ErrorIs(err, txErr)
	suite.assertNothingChanged()
}

func (suite *resetPasswordTestSuite) Test_GivenUnknownToken_WhenResetPassword_ThenReturnTokenNotFound() {
	suite.expectToken(nil, domain.ErrTokenNotFound)

	err := suite.usecase().Execute(suite.ctx, resetRawToken, resetNewPassword)

	suite.ErrorIs(err, domain.ErrTokenNotFound)
	suite.userRepo.AssertNotCalled(suite.T(), "FindById", mock.Anything, mock.Anything)
	suite.assertNothingChanged()
}

func (suite *resetPasswordTestSuite) Test_GivenDatabaseFailure_WhenFindToken_ThenReturnTheErrorInsteadOfTokenNotFound() {
	dbErr := errors.New("db down")
	suite.expectToken(nil, dbErr)

	err := suite.usecase().Execute(suite.ctx, resetRawToken, resetNewPassword)

	suite.ErrorIs(err, dbErr)
	suite.NotErrorIs(err, domain.ErrTokenNotFound)
	suite.assertNothingChanged()
}

func (suite *resetPasswordTestSuite) Test_GivenExpiredToken_WhenResetPassword_ThenReturnTokenExpired() {
	suite.resetToken.ExpiresAt = time.Now().Add(-time.Minute)
	suite.expectToken(suite.resetToken, nil)

	err := suite.usecase().Execute(suite.ctx, resetRawToken, resetNewPassword)

	suite.ErrorIs(err, domain.ErrTokenExpired)
	suite.assertNothingChanged()
}

func (suite *resetPasswordTestSuite) Test_GivenAlreadyUsedToken_WhenResetPassword_ThenReturnTokenRevoked() {
	suite.resetToken.Revoke()
	suite.expectToken(suite.resetToken, nil)

	err := suite.usecase().Execute(suite.ctx, resetRawToken, resetNewPassword)

	suite.ErrorIs(err, domain.ErrTokenRevoked)
	suite.assertNothingChanged()
}

func (suite *resetPasswordTestSuite) Test_GivenWeakPassword_WhenResetPassword_ThenReturnErrorAndKeepTheTokenUsable() {
	suite.expectToken(suite.resetToken, nil)
	suite.expectUser()

	err := suite.usecase().Execute(suite.ctx, resetRawToken, "weakpass")

	suite.ErrorIs(err, domain.ErrPasswordNoUpper)
	suite.Equal("old_hash", suite.user.Password)
	suite.Nil(suite.resetToken.RevokedAt)
	suite.assertNothingChanged()
}
