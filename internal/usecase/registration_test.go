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

const createRawPassword = "Pass123#"

type createUserTestSuite struct {
	suite.Suite
	ctx            context.Context
	transactor     *mocks.TransactorMock
	userRepo       *mocks.UserRepositoryMock
	tokenRepo      *mocks.TokenRepositoryMock
	passwordHasher *mocks.PasswordHasherMock
	tokenGenerator *mocks.TokenGeneratorMock
	mailer         *mocks.MailerMock
	existingUser   *domain.User
}

func TestCreateUserTestSuite(t *testing.T) {
	suite.Run(t, new(createUserTestSuite))
}

func (suite *createUserTestSuite) SetupTest() {
	suite.ctx = context.Background()

	suite.transactor = new(mocks.TransactorMock)
	suite.transactor.On("WithinTransaction", mock.Anything).Return(nil)
	suite.userRepo = new(mocks.UserRepositoryMock)
	suite.tokenRepo = new(mocks.TokenRepositoryMock)
	suite.mailer = new(mocks.MailerMock)

	suite.passwordHasher = new(mocks.PasswordHasherMock)
	suite.passwordHasher.On("Hash", mock.Anything).Return("hashed_password", nil)

	suite.tokenGenerator = new(mocks.TokenGeneratorMock)
	suite.tokenGenerator.On("Generate").Return("raw_token", "hashed_token", nil)

	suite.existingUser = &domain.User{
		ID:        1,
		FirstName: "First",
		LastName:  "Last",
		Email:     "test@test.com",
		Active:    true,
		Password:  "hashed_password",
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
}

func (suite *createUserTestSuite) execute(email, rawPassword string) (uint, error) {
	uc := NewCreateUserUsecase(
		suite.transactor,
		suite.userRepo,
		suite.tokenRepo,
		suite.passwordHasher,
		suite.tokenGenerator,
		5*time.Minute,
		suite.mailer,
	)
	return uc.Execute(suite.ctx, &domain.User{FirstName: "Test", LastName: "Test", Email: email}, rawPassword)
}

// expectNewAccount sets up a sign-up that saves the user (with id 2) and the
// token inside the transaction.
func (suite *createUserTestSuite) expectNewAccount(email string) {
	suite.userRepo.On("FindByEmail", mocks.InTransactionCtx, email).Return(nil, domain.ErrUserNotFound).Once()
	suite.userRepo.On("Create", mocks.InTransactionCtx, mock.MatchedBy(func(u *domain.User) bool {
		return u.Email == email && u.Password == "hashed_password" && !u.Active
	})).Return(2, nil).Once()
	suite.tokenRepo.On("Create", mocks.InTransactionCtx, mock.MatchedBy(func(t *domain.Token) bool {
		return t.UserID == 2 && t.Purpose == domain.TokenPurposeActivation && t.TokenHash == "hashed_token"
	})).Return(nil).Once()
}

func (suite *createUserTestSuite) assertNothingCreated() {
	suite.userRepo.AssertNotCalled(suite.T(), "Create", mock.Anything, mock.Anything)
	suite.tokenRepo.AssertNotCalled(suite.T(), "Create", mock.Anything, mock.Anything)
	suite.mailer.AssertNotCalled(suite.T(), "SendActivationEmail", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
}

func (suite *createUserTestSuite) Test_GivenValidParams_WhenCallCreateUserUC_ThenSaveUserAndTokenInOneTransactionAndSendTheEmail() {
	suite.expectNewAccount("newuser@test.com")
	suite.mailer.On("SendActivationEmail", suite.ctx, "newuser@test.com", "Test", "raw_token").Return(nil).Once()

	id, err := suite.execute("newuser@test.com", createRawPassword)

	suite.Nil(err)
	suite.Equal(uint(2), id)
	suite.userRepo.AssertExpectations(suite.T())
	suite.tokenRepo.AssertExpectations(suite.T())
	suite.mailer.AssertExpectations(suite.T())
	suite.transactor.AssertNumberOfCalls(suite.T(), "WithinTransaction", 1)
}

// A busy hasher fails the sign-up with 503: the client may retry it.
func (suite *createUserTestSuite) Test_GivenTheHasherBusy_WhenCallCreateUserUC_ThenReturnItAndCreateNothing() {
	suite.passwordHasher = new(mocks.PasswordHasherMock)
	suite.passwordHasher.On("Hash", createRawPassword).Return("", domain.ErrPasswordHasherBusy).Once()
	suite.userRepo.On("FindByEmail", mock.Anything, "newuser@test.com").Return(nil, domain.ErrUserNotFound).Maybe()

	_, err := suite.execute("newuser@test.com", createRawPassword)

	suite.ErrorIs(err, domain.ErrPasswordHasherBusy)
	suite.ErrorIs(err, domain.ErrUnavailable)
	suite.assertNothingCreated()
}

func (suite *createUserTestSuite) Test_GivenMixedCaseEmail_WhenCallCreateUserUC_ThenLookUpAndStoreNormalizedEmail() {
	suite.expectNewAccount("new.user@test.com")
	suite.mailer.On("SendActivationEmail", suite.ctx, "new.user@test.com", "Test", "raw_token").Return(nil).Once()

	id, err := suite.execute("  New.User@Test.COM ", createRawPassword)

	suite.Nil(err)
	suite.Equal(uint(2), id)
	suite.userRepo.AssertExpectations(suite.T())
}

func (suite *createUserTestSuite) Test_GivenAlreadyExistingUserEmail_WhenCallCreateUserUC_ThenReturnError() {
	suite.userRepo.On("FindByEmail", mocks.InTransactionCtx, suite.existingUser.Email).Return(suite.existingUser, nil).Once()

	id, err := suite.execute(suite.existingUser.Email, createRawPassword)

	suite.ErrorIs(err, domain.ErrEmailAlreadyInUse)
	suite.Equal(uint(0), id)
	suite.assertNothingCreated()
}

func (suite *createUserTestSuite) Test_GivenExistingEmailInAnotherCase_WhenCallCreateUserUC_ThenReturnEmailAlreadyInUse() {
	suite.userRepo.On("FindByEmail", mocks.InTransactionCtx, suite.existingUser.Email).Return(suite.existingUser, nil).Once()

	id, err := suite.execute("TEST@Test.com", createRawPassword)

	suite.ErrorIs(err, domain.ErrEmailAlreadyInUse)
	suite.Equal(uint(0), id)
	suite.assertNothingCreated()
}

func (suite *createUserTestSuite) Test_GivenWeakPassword_WhenCallCreateUserUC_ThenReturnErrorWithoutTouchingTheRepositories() {
	id, err := suite.execute("new@test.com", "short")

	suite.ErrorIs(err, domain.ErrPasswordTooShort)
	suite.Equal(uint(0), id)
	suite.userRepo.AssertNotCalled(suite.T(), "FindByEmail", mock.Anything, mock.Anything)
	suite.assertNothingCreated()
}

func (suite *createUserTestSuite) Test_GivenInvalidEmail_WhenCallCreateUserUC_ThenReturnErrEmailInvalid() {
	id, err := suite.execute("not-an-email", createRawPassword)

	suite.ErrorIs(err, domain.ErrEmailInvalid)
	suite.Equal(uint(0), id)
	suite.userRepo.AssertNotCalled(suite.T(), "FindByEmail", mock.Anything, mock.Anything)
	suite.assertNothingCreated()
}

// A database failure must not be taken for "e-mail not registered".
func (suite *createUserTestSuite) Test_GivenDatabaseFailure_WhenLookUpEmail_ThenReturnTheErrorWithoutCreating() {
	dbErr := errors.New("db down")
	suite.userRepo.On("FindByEmail", mocks.InTransactionCtx, "new@test.com").Return(nil, dbErr).Once()

	id, err := suite.execute("new@test.com", createRawPassword)

	suite.ErrorIs(err, dbErr)
	suite.Equal(uint(0), id)
	suite.assertNothingCreated()
}

// The error is returned from inside the transaction, so the user saved before
// it is rolled back and the sign-up can be retried with the same e-mail.
func (suite *createUserTestSuite) Test_GivenTokenFailure_WhenCallCreateUserUC_ThenReturnTheErrorFromTheTransactionAndSendNoEmail() {
	tokenErr := errors.New("db down")
	suite.userRepo.On("FindByEmail", mocks.InTransactionCtx, "new@test.com").Return(nil, domain.ErrUserNotFound).Once()
	suite.userRepo.On("Create", mocks.InTransactionCtx, mock.Anything).Return(2, nil).Once()
	suite.tokenRepo.On("Create", mocks.InTransactionCtx, mock.Anything).Return(tokenErr).Once()

	id, err := suite.execute("new@test.com", createRawPassword)

	suite.ErrorIs(err, tokenErr)
	suite.Equal(uint(0), id)
	suite.mailer.AssertNotCalled(suite.T(), "SendActivationEmail", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
}

// Once committed, the account exists: a failed e-mail does not undo the
// sign-up, since the user can ask for a new link with "resend activation".
func (suite *createUserTestSuite) Test_GivenEmailFailure_WhenCallCreateUserUC_ThenTheSignUpStillSucceeds() {
	suite.expectNewAccount("new@test.com")
	suite.mailer.On("SendActivationEmail", suite.ctx, "new@test.com", "Test", "raw_token").Return(errors.New("smtp down")).Once()

	id, err := suite.execute("new@test.com", createRawPassword)

	suite.Nil(err)
	suite.Equal(uint(2), id)
	suite.mailer.AssertExpectations(suite.T())
}

func (suite *createUserTestSuite) Test_GivenTransactionFailure_WhenCallCreateUserUC_ThenReturnTheErrorAndSendNoEmail() {
	txErr := errors.New("cannot begin transaction")
	suite.transactor = new(mocks.TransactorMock)
	suite.transactor.On("WithinTransaction", mock.Anything).Return(txErr)

	id, err := suite.execute("new@test.com", createRawPassword)

	suite.ErrorIs(err, txErr)
	suite.Equal(uint(0), id)
	suite.assertNothingCreated()
}

type activateUserTestSuite struct {
	suite.Suite
	ctx             context.Context
	transactor      *mocks.TransactorMock
	userRepo        *mocks.UserRepositoryMock
	tokenRepo       *mocks.TokenRepositoryMock
	tokenGenerator  *mocks.TokenGeneratorMock
	events          *mocks.EventPublisherMock
	user            *domain.User
	activationToken *domain.Token
}

func TestActivateUserTestSuite(t *testing.T) {
	suite.Run(t, new(activateUserTestSuite))
}

func (suite *activateUserTestSuite) SetupTest() {
	suite.ctx = context.Background()
	suite.transactor = new(mocks.TransactorMock)
	suite.transactor.On("WithinTransaction", mock.Anything).Return(nil)
	suite.userRepo = new(mocks.UserRepositoryMock)
	suite.tokenRepo = new(mocks.TokenRepositoryMock)
	suite.tokenGenerator = new(mocks.TokenGeneratorMock)
	suite.tokenGenerator.On("Hash", "raw").Return("hash")
	suite.events = new(mocks.EventPublisherMock)
	suite.user = &domain.User{ID: 7, Email: "test@test.com", Active: false}
	suite.activationToken = domain.NewActivationToken(suite.user.ID, "hash", time.Hour)
}

func (suite *activateUserTestSuite) activate() error {
	uc := NewActivateUserUsecase(suite.transactor, suite.userRepo, suite.tokenRepo, suite.tokenGenerator, suite.events)
	return uc.Execute(suite.ctx, "raw")
}

func (suite *activateUserTestSuite) expectToken(token *domain.Token, err error) {
	suite.tokenRepo.On("FindByHashAndPurpose", suite.ctx, "hash", domain.TokenPurposeActivation).Return(token, err).Once()
}

func (suite *activateUserTestSuite) assertNothingChanged() {
	suite.userRepo.AssertNotCalled(suite.T(), "Update", mock.Anything, mock.Anything)
	suite.tokenRepo.AssertNotCalled(suite.T(), "Update", mock.Anything, mock.Anything)
	suite.events.AssertNotCalled(suite.T(), "Publish", mock.Anything, mock.Anything)
}

// userActivated matches the events of a single UserActivated of the user.
func (suite *activateUserTestSuite) userActivated() any {
	return mock.MatchedBy(func(events []domain.Event) bool {
		if len(events) != 1 {
			return false
		}
		e, ok := events[0].(domain.UserActivated)
		return ok && e.UserID == suite.user.ID && time.Since(e.ActivatedAt) < time.Minute
	})
}

func (suite *activateUserTestSuite) Test_GivenValidToken_WhenActivate_ThenActivateTheUserAndUseUpTheTokenInOneTransaction() {
	suite.expectToken(suite.activationToken, nil)
	suite.userRepo.On("FindById", suite.ctx, suite.user.ID).Return(suite.user, nil).Once()
	suite.userRepo.On("Update", mocks.InTransactionCtx, mock.MatchedBy(func(u *domain.User) bool { return u.Active })).Return(nil).Once()
	suite.tokenRepo.On("Update", mocks.InTransactionCtx, mock.MatchedBy(func(t *domain.Token) bool { return t.RevokedAt != nil })).Return(nil).Once()
	// in the transaction: published only if the activation is saved
	suite.events.On("Publish", mocks.InTransactionCtx, suite.userActivated()).Return(nil).Once()

	err := suite.activate()

	suite.Nil(err)
	suite.userRepo.AssertExpectations(suite.T())
	suite.tokenRepo.AssertExpectations(suite.T())
	suite.events.AssertExpectations(suite.T())
}

func (suite *activateUserTestSuite) Test_GivenTheEventCannotBeStored_WhenActivate_ThenTheActivationIsRolledBack() {
	outboxErr := errors.New("db down")
	suite.expectToken(suite.activationToken, nil)
	suite.userRepo.On("FindById", suite.ctx, suite.user.ID).Return(suite.user, nil).Once()
	suite.userRepo.On("Update", mocks.InTransactionCtx, mock.Anything).Return(nil).Once()
	suite.tokenRepo.On("Update", mocks.InTransactionCtx, mock.Anything).Return(nil).Once()
	suite.events.On("Publish", mocks.InTransactionCtx, mock.Anything).Return(outboxErr).Once()

	// returned from inside the transaction, so the activation is rolled back
	suite.ErrorIs(suite.activate(), outboxErr)
}

func (suite *activateUserTestSuite) Test_GivenUnknownToken_WhenActivate_ThenReturnTokenNotFound() {
	suite.expectToken(nil, domain.ErrTokenNotFound)

	suite.ErrorIs(suite.activate(), domain.ErrTokenNotFound)
	suite.assertNothingChanged()
}

func (suite *activateUserTestSuite) Test_GivenDatabaseFailure_WhenFindToken_ThenReturnTheError() {
	dbErr := errors.New("db down")
	suite.expectToken(nil, dbErr)

	err := suite.activate()

	suite.ErrorIs(err, dbErr)
	suite.NotErrorIs(err, domain.ErrTokenNotFound)
	suite.assertNothingChanged()
}

func (suite *activateUserTestSuite) Test_GivenExpiredToken_WhenActivate_ThenReturnTokenExpired() {
	suite.activationToken.ExpiresAt = time.Now().Add(-time.Minute)
	suite.expectToken(suite.activationToken, nil)

	suite.ErrorIs(suite.activate(), domain.ErrTokenExpired)
	suite.assertNothingChanged()
}

func (suite *activateUserTestSuite) Test_GivenActiveUser_WhenActivate_ThenReturnUserAlreadyActive() {
	suite.user.Active = true
	suite.expectToken(suite.activationToken, nil)
	suite.userRepo.On("FindById", suite.ctx, suite.user.ID).Return(suite.user, nil).Once()

	suite.ErrorIs(suite.activate(), domain.ErrUserAlreadyActive)
	suite.assertNothingChanged()
}

func (suite *activateUserTestSuite) Test_GivenTokenUpdateFailure_WhenActivate_ThenReturnTheErrorFromTheTransaction() {
	updateErr := errors.New("db down")
	suite.expectToken(suite.activationToken, nil)
	suite.userRepo.On("FindById", suite.ctx, suite.user.ID).Return(suite.user, nil).Once()
	suite.userRepo.On("Update", mocks.InTransactionCtx, mock.Anything).Return(nil).Once()
	suite.tokenRepo.On("Update", mocks.InTransactionCtx, mock.Anything).Return(updateErr).Once()

	// returned from inside the transaction, so the activation is rolled back
	suite.ErrorIs(suite.activate(), updateErr)
	suite.events.AssertNotCalled(suite.T(), "Publish", mock.Anything, mock.Anything)
}

type resendActivationTestSuite struct {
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

func TestResendActivationTestSuite(t *testing.T) {
	suite.Run(t, new(resendActivationTestSuite))
}

func (suite *resendActivationTestSuite) SetupTest() {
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
	suite.user = &domain.User{ID: 7, FirstName: "John", Email: "test@test.com", Active: false}
}

func (suite *resendActivationTestSuite) resend() error {
	uc := NewResendActivationUserUsecase(suite.transactor, suite.userRepo, suite.tokenRepo, suite.tokenGenerator, time.Hour, suite.mailer, suite.emails)
	return uc.Execute(suite.ctx, suite.user.Email)
}

func (suite *resendActivationTestSuite) expectUser(user *domain.User, err error) {
	suite.userRepo.On("FindByEmail", suite.ctx, suite.user.Email).Return(user, err).Once()
}

func (suite *resendActivationTestSuite) assertNothingDone() {
	suite.tokenRepo.AssertNotCalled(suite.T(), "RevokeAllByUserIDAndPurpose", mock.Anything, mock.Anything, mock.Anything)
	suite.tokenRepo.AssertNotCalled(suite.T(), "Create", mock.Anything, mock.Anything)
	suite.mailer.AssertNotCalled(suite.T(), "SendActivationEmail", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
}

// Activating again must not let a blocked user in: it gets no link.
func (suite *resendActivationTestSuite) Test_GivenABlockedInactiveUser_WhenResend_ThenSucceedSilently() {
	suite.user.Block(time.Now())
	suite.expectUser(suite.user, nil)

	suite.Nil(suite.resend())
	suite.assertNothingDone()
}

func (suite *resendActivationTestSuite) Test_GivenInactiveUser_WhenResend_ThenReplaceTheTokenInOneTransactionAndSendTheEmail() {
	suite.expectUser(suite.user, nil)
	suite.tokenRepo.On("RevokeAllByUserIDAndPurpose", mocks.InTransactionCtx, suite.user.ID, domain.TokenPurposeActivation).Return(nil).Once()
	suite.tokenRepo.On("Create", mocks.InTransactionCtx, mock.MatchedBy(func(t *domain.Token) bool {
		return t.UserID == suite.user.ID && t.Purpose == domain.TokenPurposeActivation && t.TokenHash == "hash"
	})).Return(nil).Once()
	suite.mailer.On("SendActivationEmail", suite.ctx, suite.user.Email, "John", "raw").Return(nil).Once()

	suite.Nil(suite.resend())
	suite.tokenRepo.AssertExpectations(suite.T())
	suite.mailer.AssertExpectations(suite.T())
}

func (suite *resendActivationTestSuite) Test_GivenUnknownEmail_WhenResend_ThenSucceedSilently() {
	suite.expectUser(nil, domain.ErrUserNotFound)

	suite.Nil(suite.resend())
	suite.assertNothingDone()
}

func (suite *resendActivationTestSuite) Test_GivenActiveUser_WhenResend_ThenSucceedSilently() {
	suite.user.Active = true
	suite.expectUser(suite.user, nil)

	suite.Nil(suite.resend())
	suite.assertNothingDone()
}

func (suite *resendActivationTestSuite) Test_GivenDatabaseFailure_WhenResend_ThenReturnTheError() {
	dbErr := errors.New("db down")
	suite.expectUser(nil, dbErr)

	suite.ErrorIs(suite.resend(), dbErr)
	suite.assertNothingDone()
}

func (suite *resendActivationTestSuite) Test_GivenRevokeFailure_WhenResend_ThenReturnTheErrorAndSendNoEmail() {
	revokeErr := errors.New("db down")
	suite.expectUser(suite.user, nil)
	suite.tokenRepo.On("RevokeAllByUserIDAndPurpose", mocks.InTransactionCtx, suite.user.ID, domain.TokenPurposeActivation).Return(revokeErr).Once()

	suite.ErrorIs(suite.resend(), revokeErr)
	suite.tokenRepo.AssertNotCalled(suite.T(), "Create", mock.Anything, mock.Anything)
	suite.mailer.AssertNotCalled(suite.T(), "SendActivationEmail", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
}

func (suite *resendActivationTestSuite) Test_GivenTooManyEmails_WhenResend_ThenRefuseAndSendNoEmail() {
	suite.emails = new(mocks.AttemptLimiterMock)
	suite.emails.On("Attempt", suite.ctx, suite.user.Email).Return(domain.WithRetryAfter(domain.ErrTooManyAttempts, time.Minute)).Once()

	err := suite.resend()

	suite.ErrorIs(err, domain.ErrTooManyAttempts)
	suite.userRepo.AssertNotCalled(suite.T(), "FindByEmail", mock.Anything, mock.Anything)
	suite.assertNothingDone()
}

func (suite *resendActivationTestSuite) Test_GivenUnknownEmail_WhenResend_ThenCountTheEmailAnyway() {
	suite.expectUser(nil, domain.ErrUserNotFound)

	err := suite.resend()

	suite.Nil(err)
	suite.emails.AssertCalled(suite.T(), "Attempt", suite.ctx, suite.user.Email)
}
