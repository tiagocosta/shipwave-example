package usecase

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave-example/internal/mocks"
)

type updateUserTestSuite struct {
	suite.Suite
	ctx          context.Context
	existingUser *domain.User
}

func TestUpdateUserTestSuite(t *testing.T) {
	suite.Run(t, new(updateUserTestSuite))
}

func (suite *updateUserTestSuite) SetupSuite() {
	suite.ctx = context.Background()
	suite.existingUser = &domain.User{
		ID:        1,
		FirstName: "First",
		LastName:  "Last",
		Email:     "test@test.com",
		Active:    true,
		Password:  "Pass123#",
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
}

func (suite *updateUserTestSuite) Test_GivenValidParams_WhenCallUpdateUserUC_ThenReturnUpdatedUser() {
	expectedFirstName := "User"
	expectedLastName := "Updated"

	userRepo := new(mocks.UserRepositoryMock)
	userRepo.On("FindById", suite.ctx, suite.existingUser.ID).Return(suite.existingUser, nil).Once()
	userRepo.On("Update", suite.ctx, mock.Anything).Return(nil).Once()

	uc := NewUpdateUserUsecase(userRepo)
	actualUser, err := uc.Execute(suite.ctx, suite.existingUser.ID, expectedFirstName, expectedLastName)
	suite.Nil(err)
	suite.NotNil(actualUser)
	suite.Equal(suite.existingUser.ID, actualUser.ID)
	suite.Equal(expectedFirstName, actualUser.FirstName)
	suite.Equal(expectedLastName, actualUser.LastName)
}

func (suite *updateUserTestSuite) Test_GivenEmptyFirstName_WhenCallUpdateUserUC_ThenReturnError() {
	expectedError := domain.ErrFirstNameEmpty

	userRepo := new(mocks.UserRepositoryMock)
	userRepo.On("FindById", suite.ctx, suite.existingUser.ID).Return(suite.existingUser, nil).Once()
	userRepo.On("Update", suite.ctx, mock.Anything).Return(nil).Once()

	uc := NewUpdateUserUsecase(userRepo)
	actualUser, err := uc.Execute(suite.ctx, suite.existingUser.ID, "   ", "Last Name")
	suite.Nil(actualUser)
	suite.NotNil(err)
	suite.Equal(expectedError, err)
}

func (suite *updateUserTestSuite) Test_GivenEmptyLastName_WhenCallUpdateUserUC_ThenReturnError() {
	expectedError := domain.ErrLastNameEmpty

	userRepo := new(mocks.UserRepositoryMock)
	userRepo.On("FindById", suite.ctx, suite.existingUser.ID).Return(suite.existingUser, nil).Once()
	userRepo.On("Update", suite.ctx, mock.Anything).Return(nil).Once()

	uc := NewUpdateUserUsecase(userRepo)
	actualUser, err := uc.Execute(suite.ctx, suite.existingUser.ID, "First Name", " ")
	suite.Nil(actualUser)
	suite.NotNil(err)
	suite.Equal(expectedError, err)
}

const (
	changeCurrentPassword = "OldPass123#"
	changeNewPassword     = "NewPass123#"
)

type changePasswordTestSuite struct {
	suite.Suite
	ctx              context.Context
	transactor       *mocks.TransactorMock
	userRepo         *mocks.UserRepositoryMock
	passwordHasher   *mocks.PasswordHasherMock
	tokenManager     *mocks.TokenManagerMock
	user             *domain.User
	currentSessionID uuid.UUID
}

func TestChangePasswordTestSuite(t *testing.T) {
	suite.Run(t, new(changePasswordTestSuite))
}

func (suite *changePasswordTestSuite) SetupTest() {
	suite.ctx = context.Background()
	suite.transactor = new(mocks.TransactorMock)
	suite.transactor.On("WithinTransaction", mock.Anything).Return(nil)
	suite.userRepo = new(mocks.UserRepositoryMock)
	suite.passwordHasher = new(mocks.PasswordHasherMock)
	suite.tokenManager = new(mocks.TokenManagerMock)
	suite.user = &domain.User{ID: 7, Email: "test@test.com", Active: true, Password: "old_hash"}
	suite.currentSessionID = uuid.New()
}

func (suite *changePasswordTestSuite) execute(currentPassword, newPassword string) error {
	uc := NewChangePasswordUsecase(suite.transactor, suite.userRepo, suite.passwordHasher, suite.tokenManager)
	return uc.Execute(
		suite.ctx,
		suite.user.ID,
		suite.currentSessionID,
		currentPassword,
		newPassword,
	)
}

func (suite *changePasswordTestSuite) assertNothingChanged() {
	suite.userRepo.AssertNotCalled(suite.T(), "Update", mock.Anything, mock.Anything)
	suite.tokenManager.AssertNotCalled(suite.T(), "RevokeOtherSessions", mock.Anything, mock.Anything, mock.Anything)
}

func (suite *changePasswordTestSuite) Test_GivenValidPasswords_WhenChangePassword_ThenUpdateAndRevokeOnlyTheOtherSessions() {
	suite.userRepo.On("FindById", suite.ctx, suite.user.ID).Return(suite.user, nil).Once()
	suite.passwordHasher.On("Compare", "old_hash", changeCurrentPassword).Return(nil).Once()
	suite.passwordHasher.On("Hash", changeNewPassword).Return("new_hash", nil).Once()
	suite.userRepo.On("Update", mocks.InTransactionCtx, mock.MatchedBy(func(u *domain.User) bool {
		return u.Password == "new_hash"
	})).Return(nil).Once()
	suite.tokenManager.On("RevokeOtherSessions", mocks.InTransactionCtx, suite.user.ID, suite.currentSessionID).Return(nil).Once()

	err := suite.execute(changeCurrentPassword, changeNewPassword)

	suite.Nil(err)
	suite.userRepo.AssertExpectations(suite.T())
	suite.tokenManager.AssertExpectations(suite.T())
	suite.tokenManager.AssertNotCalled(suite.T(), "RevokeSession", mock.Anything, mock.Anything)
}

func (suite *changePasswordTestSuite) Test_GivenSamePassword_WhenChangePassword_ThenReturnErrSamePassword() {
	err := suite.execute(changeCurrentPassword, changeCurrentPassword)

	suite.ErrorIs(err, ErrSamePassword)
	suite.userRepo.AssertNotCalled(suite.T(), "FindById", mock.Anything, mock.Anything)
	suite.assertNothingChanged()
}

func (suite *changePasswordTestSuite) Test_GivenWrongCurrentPassword_WhenChangePassword_ThenReturnErrWrongCurrentPassword() {
	suite.userRepo.On("FindById", suite.ctx, suite.user.ID).Return(suite.user, nil).Once()
	suite.passwordHasher.On("Compare", "old_hash", "Wrong123#").Return(errors.New("mismatch")).Once()

	err := suite.execute("Wrong123#", changeNewPassword)

	suite.ErrorIs(err, ErrWrongCurrentPassword)
	suite.Equal("old_hash", suite.user.Password)
	suite.assertNothingChanged()
}

func (suite *changePasswordTestSuite) Test_GivenTheHasherBusy_WhenChangePassword_ThenReturnItNotErrWrongCurrentPassword() {
	suite.userRepo.On("FindById", suite.ctx, suite.user.ID).Return(suite.user, nil).Once()
	suite.passwordHasher.On("Compare", "old_hash", changeCurrentPassword).Return(domain.ErrPasswordHasherBusy).Once()

	err := suite.execute(changeCurrentPassword, changeNewPassword)

	suite.ErrorIs(err, domain.ErrPasswordHasherBusy)
	suite.NotErrorIs(err, ErrWrongCurrentPassword)
	suite.Equal("old_hash", suite.user.Password)
	suite.assertNothingChanged()
}

func (suite *changePasswordTestSuite) Test_GivenWeakNewPassword_WhenChangePassword_ThenReturnValidationError() {
	suite.userRepo.On("FindById", suite.ctx, suite.user.ID).Return(suite.user, nil).Once()
	suite.passwordHasher.On("Compare", "old_hash", changeCurrentPassword).Return(nil).Once()

	err := suite.execute(changeCurrentPassword, "NoNumber#")

	suite.ErrorIs(err, domain.ErrPasswordNoNumber)
	suite.Equal("old_hash", suite.user.Password)
	suite.assertNothingChanged()
}

func (suite *changePasswordTestSuite) Test_GivenUnknownUser_WhenChangePassword_ThenReturnNotFound() {
	suite.userRepo.On("FindById", suite.ctx, suite.user.ID).Return(nil, domain.ErrUserNotFound).Once()

	err := suite.execute(changeCurrentPassword, changeNewPassword)

	suite.ErrorIs(err, domain.ErrNotFound)
	suite.assertNothingChanged()
}

func (suite *changePasswordTestSuite) Test_GivenUpdateFailure_WhenChangePassword_ThenDoNotRevokeTheOtherSessions() {
	updateErr := errors.New("db down")

	suite.userRepo.On("FindById", suite.ctx, suite.user.ID).Return(suite.user, nil).Once()
	suite.passwordHasher.On("Compare", "old_hash", changeCurrentPassword).Return(nil).Once()
	suite.passwordHasher.On("Hash", changeNewPassword).Return("new_hash", nil).Once()
	suite.userRepo.On("Update", mocks.InTransactionCtx, mock.Anything).Return(updateErr).Once()

	err := suite.execute(changeCurrentPassword, changeNewPassword)

	suite.ErrorIs(err, updateErr)
	suite.tokenManager.AssertNotCalled(suite.T(), "RevokeOtherSessions", mock.Anything, mock.Anything, mock.Anything)
}

func (suite *changePasswordTestSuite) Test_GivenRevokeFailure_WhenChangePassword_ThenReturnTheError() {
	revokeErr := errors.New("db down")

	suite.userRepo.On("FindById", suite.ctx, suite.user.ID).Return(suite.user, nil).Once()
	suite.passwordHasher.On("Compare", "old_hash", changeCurrentPassword).Return(nil).Once()
	suite.passwordHasher.On("Hash", changeNewPassword).Return("new_hash", nil).Once()
	suite.userRepo.On("Update", mocks.InTransactionCtx, mock.Anything).Return(nil).Once()
	suite.tokenManager.On("RevokeOtherSessions", mocks.InTransactionCtx, suite.user.ID, suite.currentSessionID).Return(revokeErr).Once()

	err := suite.execute(changeCurrentPassword, changeNewPassword)

	suite.ErrorIs(err, revokeErr)
}

func (suite *changePasswordTestSuite) Test_GivenTransactionFailure_WhenChangePassword_ThenReturnTheErrorWithoutWriting() {
	txErr := errors.New("cannot begin transaction")
	suite.transactor = new(mocks.TransactorMock)
	suite.transactor.On("WithinTransaction", mock.Anything).Return(txErr)

	suite.userRepo.On("FindById", suite.ctx, suite.user.ID).Return(suite.user, nil).Once()
	suite.passwordHasher.On("Compare", "old_hash", changeCurrentPassword).Return(nil).Once()
	suite.passwordHasher.On("Hash", changeNewPassword).Return("new_hash", nil).Once()

	err := suite.execute(changeCurrentPassword, changeNewPassword)

	suite.ErrorIs(err, txErr)
	suite.assertNothingChanged()
}

var allTokenPurposes = []domain.TokenPurpose{
	domain.TokenPurposeAuth,
	domain.TokenPurposeRefresh,
	domain.TokenPurposeActivation,
	domain.TokenPurposePasswordReset,
}

type deleteAccountTestSuite struct {
	suite.Suite
	ctx            context.Context
	transactor     *mocks.TransactorMock
	userRepo       *mocks.UserRepositoryMock
	tokenRepo      *mocks.TokenRepositoryMock
	passwordHasher *mocks.PasswordHasherMock
	events         *mocks.EventsRecorder
	user           *domain.User
}

func TestDeleteAccountTestSuite(t *testing.T) {
	suite.Run(t, new(deleteAccountTestSuite))
}

func (suite *deleteAccountTestSuite) SetupTest() {
	suite.ctx = context.Background()
	suite.transactor = new(mocks.TransactorMock)
	suite.transactor.On("WithinTransaction", mock.Anything).Return(nil)
	suite.userRepo = new(mocks.UserRepositoryMock)
	suite.tokenRepo = new(mocks.TokenRepositoryMock)
	suite.passwordHasher = new(mocks.PasswordHasherMock)
	suite.events = new(mocks.EventsRecorder)
	suite.user = &domain.User{ID: 7, Email: "test@test.com", Active: true, Password: "hash"}
}

func (suite *deleteAccountTestSuite) execute(password string) error {
	uc := NewDeleteAccountUsecase(suite.transactor, suite.userRepo, suite.tokenRepo, suite.passwordHasher, suite.events)
	return uc.Execute(suite.ctx, suite.user.ID, password)
}

func (suite *deleteAccountTestSuite) expectRightPassword() {
	suite.userRepo.On("FindById", suite.ctx, suite.user.ID).Return(suite.user, nil).Once()
	suite.passwordHasher.On("Compare", "hash", "Pass123#").Return(nil).Once()
}

func (suite *deleteAccountTestSuite) assertNothingChanged() {
	suite.tokenRepo.AssertNotCalled(suite.T(), "RevokeAllByUserIDAndPurpose", mock.Anything, mock.Anything, mock.Anything)
	suite.userRepo.AssertNotCalled(suite.T(), "Delete", mock.Anything, mock.Anything)
}

func (suite *deleteAccountTestSuite) Test_GivenRightPassword_WhenDeleteAccount_ThenRevokeEveryTokenAndDeleteTheUserInOneTransaction() {
	suite.expectRightPassword()
	for _, purpose := range allTokenPurposes {
		suite.tokenRepo.On("RevokeAllByUserIDAndPurpose", mocks.InTransactionCtx, suite.user.ID, purpose).Return(nil).Once()
	}
	suite.userRepo.On("Delete", mocks.InTransactionCtx, suite.user.ID).Return(nil).Once()

	err := suite.execute("Pass123#")

	suite.Nil(err)
	suite.tokenRepo.AssertExpectations(suite.T())
	suite.userRepo.AssertExpectations(suite.T())
	suite.transactor.AssertNumberOfCalls(suite.T(), "WithinTransaction", 1)
}

func (suite *deleteAccountTestSuite) expectDeleted(err error) {
	suite.expectRightPassword()
	suite.tokenRepo.On("RevokeAllByUserIDAndPurpose", mocks.InTransactionCtx, suite.user.ID, mock.Anything).Return(nil)
	suite.userRepo.On("Delete", mocks.InTransactionCtx, suite.user.ID).Return(err).Once()
}

// The other services learn that the account is gone, deleted by the user
// itself: the actor is the user.
func (suite *deleteAccountTestSuite) Test_GivenRightPassword_WhenDeleteAccount_ThenUserDeletedByItselfIsPublishedInTheTransaction() {
	suite.expectDeleted(nil)
	before := time.Now()

	suite.Require().Nil(suite.execute("Pass123#"))

	events := suite.events.Events()
	suite.Require().Len(events, 1)
	deleted, ok := events[0].(domain.UserDeleted)
	suite.Require().True(ok, "%T", events[0])
	suite.Equal(uint(7), deleted.UserID)
	suite.Equal(uint(7), deleted.ActorID)
	suite.False(deleted.At.Before(before))
	suite.True(suite.events.AllInTransaction())
}

func (suite *deleteAccountTestSuite) Test_GivenTheDeleteFails_WhenDeleteAccount_ThenNoEvent() {
	failure := errors.New("connection refused")
	suite.expectDeleted(failure)

	suite.ErrorIs(suite.execute("Pass123#"), failure)
	suite.Empty(suite.events.Events())
}

// An event that cannot be stored rolls the deletion back.
func (suite *deleteAccountTestSuite) Test_GivenThePublishFails_WhenDeleteAccount_ThenTheError() {
	failure := errors.New("no message for the event")
	suite.events.Err = failure
	suite.expectDeleted(nil)

	suite.ErrorIs(suite.execute("Pass123#"), failure)
}

func (suite *deleteAccountTestSuite) Test_GivenWrongPassword_WhenDeleteAccount_ThenReturnErrWrongCurrentPassword() {
	suite.userRepo.On("FindById", suite.ctx, suite.user.ID).Return(suite.user, nil).Once()
	suite.passwordHasher.On("Compare", "hash", "Wrong123#").Return(errors.New("mismatch")).Once()

	err := suite.execute("Wrong123#")

	suite.ErrorIs(err, ErrWrongCurrentPassword)
	suite.assertNothingChanged()
}

func (suite *deleteAccountTestSuite) Test_GivenTheHasherBusy_WhenDeleteAccount_ThenReturnItNotErrWrongCurrentPassword() {
	suite.userRepo.On("FindById", suite.ctx, suite.user.ID).Return(suite.user, nil).Once()
	suite.passwordHasher.On("Compare", "hash", "Pass123#").Return(domain.ErrPasswordHasherBusy).Once()

	err := suite.execute("Pass123#")

	suite.ErrorIs(err, domain.ErrPasswordHasherBusy)
	suite.NotErrorIs(err, ErrWrongCurrentPassword)
	suite.assertNothingChanged()
}

func (suite *deleteAccountTestSuite) Test_GivenUnknownUser_WhenDeleteAccount_ThenReturnNotFound() {
	suite.userRepo.On("FindById", suite.ctx, suite.user.ID).Return(nil, domain.ErrUserNotFound).Once()

	err := suite.execute("Pass123#")

	suite.ErrorIs(err, domain.ErrNotFound)
	suite.passwordHasher.AssertNotCalled(suite.T(), "Compare", mock.Anything, mock.Anything)
	suite.assertNothingChanged()
}

func (suite *deleteAccountTestSuite) Test_GivenRevokeFailure_WhenDeleteAccount_ThenReturnTheErrorWithoutDeleting() {
	revokeErr := errors.New("db down")
	suite.expectRightPassword()
	suite.tokenRepo.On("RevokeAllByUserIDAndPurpose", mocks.InTransactionCtx, suite.user.ID, domain.TokenPurposeAuth).Return(revokeErr).Once()

	err := suite.execute("Pass123#")

	suite.ErrorIs(err, revokeErr)
	suite.userRepo.AssertNotCalled(suite.T(), "Delete", mock.Anything, mock.Anything)
}

func (suite *deleteAccountTestSuite) Test_GivenDeleteFailure_WhenDeleteAccount_ThenReturnTheErrorFromTheTransaction() {
	deleteErr := errors.New("db down")
	suite.expectRightPassword()
	suite.tokenRepo.On("RevokeAllByUserIDAndPurpose", mocks.InTransactionCtx, suite.user.ID, mock.Anything).Return(nil)
	suite.userRepo.On("Delete", mocks.InTransactionCtx, suite.user.ID).Return(deleteErr).Once()

	// returned from inside the transaction, so the revoked tokens are rolled back
	suite.ErrorIs(suite.execute("Pass123#"), deleteErr)
}

func (suite *deleteAccountTestSuite) Test_GivenTransactionFailure_WhenDeleteAccount_ThenReturnTheErrorWithoutWriting() {
	txErr := errors.New("cannot begin transaction")
	suite.transactor = new(mocks.TransactorMock)
	suite.transactor.On("WithinTransaction", mock.Anything).Return(txErr)
	suite.expectRightPassword()

	suite.ErrorIs(suite.execute("Pass123#"), txErr)
	suite.assertNothingChanged()
}
