package usecase

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave-example/internal/mocks"
)

type adminUsersTestSuite struct {
	suite.Suite
	ctx        context.Context
	transactor *mocks.TransactorMock
	userRepo   *mocks.UserRepositoryMock
	tokenRepo  *mocks.TokenRepositoryMock
	actions    *mocks.AdminActionRepositoryMock
	events     *mocks.EventsRecorder
	admin      *domain.User
	target     *domain.User
}

func TestAdminUsersTestSuite(t *testing.T) {
	suite.Run(t, new(adminUsersTestSuite))
}

func (suite *adminUsersTestSuite) SetupTest() {
	suite.ctx = context.Background()
	suite.transactor = new(mocks.TransactorMock)
	suite.userRepo = new(mocks.UserRepositoryMock)
	suite.tokenRepo = new(mocks.TokenRepositoryMock)
	suite.actions = new(mocks.AdminActionRepositoryMock)
	suite.events = new(mocks.EventsRecorder)
	suite.admin = &domain.User{ID: 1, Email: "admin@example.com", Active: true, Roles: []domain.Role{domain.RoleAdmin}}
	suite.target = &domain.User{ID: 7, Email: "john@example.com", Active: true}
}

func (suite *adminUsersTestSuite) setRolesUC() *AdminSetRolesUsecase {
	return NewAdminSetRolesUsecase(suite.transactor, suite.userRepo, suite.actions, suite.events)
}

func (suite *adminUsersTestSuite) blockUC() *AdminBlockUserUsecase {
	return NewAdminBlockUserUsecase(suite.transactor, suite.userRepo, suite.tokenRepo, suite.actions, suite.events)
}

func (suite *adminUsersTestSuite) unblockUC() *AdminUnblockUserUsecase {
	return NewAdminUnblockUserUsecase(suite.transactor, suite.userRepo, suite.actions, suite.events)
}

func (suite *adminUsersTestSuite) deleteUC() *AdminDeleteUserUsecase {
	return NewAdminDeleteUserUsecase(suite.transactor, suite.userRepo, suite.tokenRepo, suite.actions, suite.events)
}

// The actions that change a user, each run by actor on the user 7.
func (suite *adminUsersTestSuite) changes() map[string]func(actor *domain.User) error {
	return map[string]func(actor *domain.User) error{
		"set roles": func(actor *domain.User) error {
			_, err := suite.setRolesUC().Execute(suite.ctx, actor, 7, []string{"admin"})
			return err
		},
		"block": func(actor *domain.User) error {
			_, err := suite.blockUC().Execute(suite.ctx, actor, 7)
			return err
		},
		"unblock": func(actor *domain.User) error {
			_, err := suite.unblockUC().Execute(suite.ctx, actor, 7)
			return err
		},
		"delete": func(actor *domain.User) error {
			return suite.deleteUC().Execute(suite.ctx, actor, 7)
		},
	}
}

// Every admin action, the reading ones and the changes.
func (suite *adminUsersTestSuite) actionsByName() map[string]func(actor *domain.User) error {
	all := suite.changes()
	all["list"] = func(actor *domain.User) error {
		_, err := NewAdminListUsersUsecase(suite.userRepo).Execute(suite.ctx, actor, domain.PaginationParams{}, "")
		return err
	}
	all["find by email"] = func(actor *domain.User) error {
		_, err := NewAdminListUsersUsecase(suite.userRepo).Execute(suite.ctx, actor, domain.PaginationParams{}, "john@example.com")
		return err
	}
	all["get"] = func(actor *domain.User) error {
		_, err := NewAdminGetUserUsecase(suite.userRepo).Execute(suite.ctx, actor, 7)
		return err
	}
	all["list actions"] = func(actor *domain.User) error {
		_, err := NewAdminListActionsUsecase(suite.actions).Execute(suite.ctx, actor, domain.AdminActionFilter{}, domain.PaginationParams{})
		return err
	}
	return all
}

// expectAdminTransaction expects the transaction of a change on targetID:
// the actor and the target locked, then the actor read again as current.
func (suite *adminUsersTestSuite) expectAdminTransaction(targetID uint, current *domain.User) {
	suite.transactor.On("WithinTransaction", suite.ctx).Return(nil).Once()
	suite.userRepo.On("LockUsers", mocks.InTransactionCtx, []uint{suite.admin.ID, targetID}).Return(nil).Once()
	suite.userRepo.On("FindById", mocks.InTransactionCtx, suite.admin.ID).Return(current, nil).Once()
}

func (suite *adminUsersTestSuite) expectRecorded(action domain.AdminActionType, details map[string]any) {
	suite.actions.On("Create", mocks.InTransactionCtx, mock.MatchedBy(func(a *domain.AdminAction) bool {
		return a.ActorID == suite.admin.ID && a.Action == action && a.TargetID == 7 && reflect.DeepEqual(details, a.Details)
	})).Return(nil).Once()
}

func (suite *adminUsersTestSuite) assertNothingRecorded() {
	suite.actions.AssertNotCalled(suite.T(), "Create", mock.Anything, mock.Anything)
	suite.Empty(suite.events.Events())
}

// The mocks have no expectation: a call to any of them fails the test.
func (suite *adminUsersTestSuite) Test_GivenAUserWhoIsNotAnAdmin_WhenAnyAdminAction_ThenErrAdminOnlyBeforeTouchingAnything() {
	for name, action := range suite.actionsByName() {
		for actorName, actor := range map[string]*domain.User{
			"no user":    nil,
			"no roles":   {ID: 2, Active: true},
			"other role": {ID: 2, Active: true, Roles: []domain.Role{"support"}},
		} {
			suite.ErrorIs(action(actor), domain.ErrAdminOnly, "%s by %s", name, actorName)
		}
	}
	suite.transactor.AssertNotCalled(suite.T(), "WithinTransaction", mock.Anything)
	suite.Empty(suite.userRepo.Calls)
	suite.Empty(suite.tokenRepo.Calls)
	suite.Empty(suite.actions.Calls)
}

func (suite *adminUsersTestSuite) Test_GivenAnAdmin_WhenBlockOrDeleteItsOwnAccount_ThenErrCannotChangeOwnAccount() {
	_, blockErr := suite.blockUC().Execute(suite.ctx, suite.admin, suite.admin.ID)
	deleteErr := suite.deleteUC().Execute(suite.ctx, suite.admin, suite.admin.ID)

	suite.ErrorIs(blockErr, ErrCannotChangeOwnAccount)
	suite.ErrorIs(deleteErr, ErrCannotChangeOwnAccount)
	suite.ErrorIs(ErrCannotChangeOwnAccount, domain.ErrInvalid, "answered with 400")
	suite.Empty(suite.userRepo.Calls)
	suite.Empty(suite.tokenRepo.Calls)
}

// --- the actor checked again inside the transaction ---

// The admin read by the auth middleware may have been demoted, blocked or
// deleted since, by another admin acting at the same time: the lock makes
// them take turns, and the actor read again tells.
func (suite *adminUsersTestSuite) Test_GivenTheActorChangedMeanwhile_WhenAChange_ThenRefusedWithoutWriting() {
	blockedAt := time.Now()
	for state, setup := range map[string]struct {
		current *domain.User
		err     error
		want    error
	}{
		"demoted": {current: &domain.User{ID: 1, Active: true}, want: domain.ErrAdminOnly},
		"blocked": {current: &domain.User{ID: 1, Active: true, Roles: []domain.Role{domain.RoleAdmin}, BlockedAt: &blockedAt}, want: domain.ErrUserBlocked},
		"deleted": {err: domain.ErrUserNotFound, want: domain.ErrAdminOnly},
	} {
		for name, change := range suite.changes() {
			suite.Run(state+"/"+name, func() {
				suite.SetupTest()
				suite.transactor.On("WithinTransaction", suite.ctx).Return(nil).Once()
				suite.userRepo.On("LockUsers", mocks.InTransactionCtx, []uint{1, 7}).Return(nil).Once()
				suite.userRepo.On("FindById", mocks.InTransactionCtx, uint(1)).Return(setup.current, setup.err).Once()

				suite.ErrorIs(change(suite.admin), setup.want)
				suite.userRepo.AssertNotCalled(suite.T(), "FindById", mock.Anything, uint(7))
				suite.Empty(suite.tokenRepo.Calls)
				suite.assertNothingRecorded()
			})
		}
	}
}

func (suite *adminUsersTestSuite) Test_GivenTheLockOrTheReadFails_WhenAChange_ThenTheError() {
	failure := errors.New("connection refused")
	for name, change := range suite.changes() {
		suite.Run("lock/"+name, func() {
			suite.SetupTest()
			suite.transactor.On("WithinTransaction", suite.ctx).Return(nil).Once()
			suite.userRepo.On("LockUsers", mocks.InTransactionCtx, []uint{1, 7}).Return(failure).Once()

			suite.ErrorIs(change(suite.admin), failure)
			suite.userRepo.AssertNotCalled(suite.T(), "FindById", mock.Anything, mock.Anything)
		})
		suite.Run("read/"+name, func() {
			suite.SetupTest()
			suite.transactor.On("WithinTransaction", suite.ctx).Return(nil).Once()
			suite.userRepo.On("LockUsers", mocks.InTransactionCtx, []uint{1, 7}).Return(nil).Once()
			suite.userRepo.On("FindById", mocks.InTransactionCtx, uint(1)).Return(nil, failure).Once()

			err := change(suite.admin)
			suite.ErrorIs(err, failure)
			suite.NotErrorIs(err, domain.ErrAdminOnly, "a failure is not a refusal")
		})
	}
}

// --- list ---

func (suite *adminUsersTestSuite) Test_GivenPaginationParams_WhenList_ThenThePageWithinTheLimits() {
	page := &domain.PaginatedResult[domain.User]{Items: []domain.User{*suite.target}}
	suite.userRepo.On("FindAll", suite.ctx, domain.PaginationParams{Page: 1, PageSize: maxPageSize}).Return(page, nil).Once()

	got, err := NewAdminListUsersUsecase(suite.userRepo).Execute(suite.ctx, suite.admin, domain.PaginationParams{Page: -1, PageSize: 1000}, "")

	suite.Nil(err)
	suite.Same(page, got)
	suite.userRepo.AssertExpectations(suite.T())
}

func (suite *adminUsersTestSuite) Test_GivenAnEmail_WhenList_ThenAPageWithTheUserOfTheNormalizedEmail() {
	suite.userRepo.On("FindByEmail", suite.ctx, "john@example.com").Return(suite.target, nil).Once()

	page, err := NewAdminListUsersUsecase(suite.userRepo).Execute(suite.ctx, suite.admin, domain.PaginationParams{Page: 3, PageSize: 20}, " John@Example.com ")

	suite.Nil(err)
	suite.Equal(&domain.PaginatedResult[domain.User]{
		Items: []domain.User{*suite.target}, TotalItems: 1, Page: 1, PageSize: 20, TotalPages: 1,
	}, page)
	suite.userRepo.AssertNotCalled(suite.T(), "FindAll", mock.Anything, mock.Anything)
}

func (suite *adminUsersTestSuite) Test_GivenAnUnknownEmail_WhenList_ThenAnEmptyPage() {
	suite.userRepo.On("FindByEmail", suite.ctx, "nobody@example.com").Return(nil, domain.ErrUserNotFound).Once()

	page, err := NewAdminListUsersUsecase(suite.userRepo).Execute(suite.ctx, suite.admin, domain.PaginationParams{}, "nobody@example.com")

	suite.Nil(err)
	suite.Equal(&domain.PaginatedResult[domain.User]{Items: []domain.User{}, Page: 1, PageSize: defaultPageSize}, page)
}

func (suite *adminUsersTestSuite) Test_GivenTheLookupFails_WhenListByEmail_ThenTheError() {
	failure := errors.New("connection refused")
	suite.userRepo.On("FindByEmail", suite.ctx, "john@example.com").Return(nil, failure).Once()

	page, err := NewAdminListUsersUsecase(suite.userRepo).Execute(suite.ctx, suite.admin, domain.PaginationParams{}, "john@example.com")

	suite.ErrorIs(err, failure)
	suite.Nil(page)
}

// --- get ---

func (suite *adminUsersTestSuite) Test_GivenAnAdmin_WhenGet_ThenTheUser() {
	suite.userRepo.On("FindById", suite.ctx, uint(7)).Return(suite.target, nil).Once()

	user, err := NewAdminGetUserUsecase(suite.userRepo).Execute(suite.ctx, suite.admin, 7)

	suite.Nil(err)
	suite.Same(suite.target, user)
}

func (suite *adminUsersTestSuite) Test_GivenNoSuchUser_WhenGet_ThenErrUserNotFound() {
	suite.userRepo.On("FindById", suite.ctx, uint(9)).Return(nil, domain.ErrUserNotFound).Once()

	_, err := NewAdminGetUserUsecase(suite.userRepo).Execute(suite.ctx, suite.admin, 9)

	suite.ErrorIs(err, domain.ErrUserNotFound)
}

// --- set roles ---

func (suite *adminUsersTestSuite) setRoles(userID uint, roles ...string) (*domain.User, error) {
	return suite.setRolesUC().Execute(suite.ctx, suite.admin, userID, roles)
}

func (suite *adminUsersTestSuite) assertNoRoleChange() {
	suite.userRepo.AssertNotCalled(suite.T(), "GrantRole", mock.Anything, mock.Anything, mock.Anything)
	suite.userRepo.AssertNotCalled(suite.T(), "RevokeRole", mock.Anything, mock.Anything, mock.Anything)
}

func (suite *adminUsersTestSuite) Test_GivenNewRoles_WhenSetRoles_ThenTheDifferenceTheRecordAndTheEventInOneTransaction() {
	suite.target.Roles = []domain.Role{"support", "legacy"}
	reread := &domain.User{ID: 7, Roles: []domain.Role{domain.RoleAdmin}}
	suite.expectAdminTransaction(7, suite.admin)
	suite.userRepo.On("FindById", mocks.InTransactionCtx, uint(7)).Return(suite.target, nil).Once()
	suite.userRepo.On("RevokeRole", mocks.InTransactionCtx, uint(7), domain.Role("support")).Return(nil).Once()
	suite.userRepo.On("RevokeRole", mocks.InTransactionCtx, uint(7), domain.Role("legacy")).Return(nil).Once()
	suite.userRepo.On("GrantRole", mocks.InTransactionCtx, uint(7), domain.RoleAdmin).Return(nil).Once()
	suite.expectRecorded(domain.AdminActionSetRoles, map[string]any{
		"before": []string{"legacy", "support"},
		"after":  []string{"admin"},
	})
	suite.userRepo.On("FindById", suite.ctx, uint(7)).Return(reread, nil).Once()
	before := time.Now()

	user, err := suite.setRoles(7, " Admin ", "admin")

	suite.Nil(err)
	suite.Same(reread, user, "the user as stored after the commit")
	suite.userRepo.AssertExpectations(suite.T())
	suite.actions.AssertExpectations(suite.T())
	suite.userRepo.AssertNumberOfCalls(suite.T(), "GrantRole", 1)
	events := suite.events.Events()
	suite.Require().Len(events, 1)
	changed, ok := events[0].(domain.UserRolesChanged)
	suite.Require().True(ok, "%T", events[0])
	suite.Equal(uint(7), changed.UserID)
	suite.Equal(uint(1), changed.ActorID)
	suite.Equal([]domain.Role{domain.RoleAdmin}, changed.Roles)
	suite.False(changed.At.Before(before))
	suite.True(suite.events.AllInTransaction())
}

func (suite *adminUsersTestSuite) Test_GivenAUserWithoutRoles_WhenSetRoles_ThenTheGrantIsRecordedAndPublished() {
	suite.expectAdminTransaction(7, suite.admin)
	suite.userRepo.On("FindById", mock.Anything, uint(7)).Return(suite.target, nil).Twice()
	suite.userRepo.On("GrantRole", mocks.InTransactionCtx, uint(7), domain.RoleAdmin).Return(nil).Once()
	suite.expectRecorded(domain.AdminActionSetRoles, map[string]any{"before": []string{}, "after": []string{"admin"}})

	_, err := suite.setRoles(7, "admin")

	suite.Nil(err)
	suite.actions.AssertExpectations(suite.T())
	suite.Len(suite.events.Events(), 1)
}

// With more known roles, the event lists them in the order of their names,
// whatever the order of the request.
func (suite *adminUsersTestSuite) Test_GivenRolesInAnyOrder_WhenSetRoles_ThenTheEventHasThemSorted() {
	known := domain.KnownRoles
	domain.KnownRoles = append([]domain.Role{"support", "billing"}, known...)
	suite.T().Cleanup(func() { domain.KnownRoles = known })
	suite.expectAdminTransaction(7, suite.admin)
	suite.userRepo.On("FindById", mock.Anything, uint(7)).Return(suite.target, nil).Twice()
	suite.userRepo.On("GrantRole", mocks.InTransactionCtx, uint(7), mock.Anything).Return(nil).Times(3)
	suite.actions.On("Create", mocks.InTransactionCtx, mock.Anything).Return(nil).Once()

	_, err := suite.setRoles(7, "support", "admin", "billing")

	suite.Nil(err)
	suite.Require().Len(suite.events.Events(), 1)
	suite.Equal([]domain.Role{domain.RoleAdmin, "billing", "support"}, suite.events.Events()[0].(domain.UserRolesChanged).Roles)
}

func (suite *adminUsersTestSuite) Test_GivenTheRolesTheUserHas_WhenSetRoles_ThenNothingChangesNorIsRecorded() {
	suite.target.Roles = []domain.Role{domain.RoleAdmin}
	suite.expectAdminTransaction(7, suite.admin)
	suite.userRepo.On("FindById", mock.Anything, uint(7)).Return(suite.target, nil).Twice()

	_, err := suite.setRoles(7, "admin")

	suite.Nil(err)
	suite.assertNoRoleChange()
	suite.assertNothingRecorded()
}

func (suite *adminUsersTestSuite) Test_GivenNoRoles_WhenSetRoles_ThenEveryRoleIsRevoked() {
	suite.target.Roles = []domain.Role{domain.RoleAdmin}
	suite.expectAdminTransaction(7, suite.admin)
	suite.userRepo.On("FindById", mock.Anything, uint(7)).Return(suite.target, nil).Twice()
	suite.userRepo.On("RevokeRole", mocks.InTransactionCtx, uint(7), domain.RoleAdmin).Return(nil).Once()
	suite.expectRecorded(domain.AdminActionSetRoles, map[string]any{"before": []string{"admin"}, "after": []string{}})

	_, err := suite.setRoles(7)

	suite.Nil(err)
	suite.userRepo.AssertExpectations(suite.T())
	suite.userRepo.AssertNotCalled(suite.T(), "GrantRole", mock.Anything, mock.Anything, mock.Anything)
	suite.Require().Len(suite.events.Events(), 1)
	suite.Empty(suite.events.Events()[0].(domain.UserRolesChanged).Roles)
}

func (suite *adminUsersTestSuite) Test_GivenAnUnknownRole_WhenSetRoles_ThenErrInvalidRoleBeforeAnyChange() {
	_, err := suite.setRoles(7, "admin", "root")

	suite.ErrorIs(err, domain.ErrInvalidRole)
	suite.transactor.AssertNotCalled(suite.T(), "WithinTransaction", mock.Anything)
	suite.Empty(suite.userRepo.Calls)
}

func (suite *adminUsersTestSuite) Test_GivenAnAdmin_WhenSetItsOwnRolesWithoutAdmin_ThenErrCannotChangeOwnAccount() {
	_, err := suite.setRoles(suite.admin.ID)

	suite.ErrorIs(err, ErrCannotChangeOwnAccount)
	suite.transactor.AssertNotCalled(suite.T(), "WithinTransaction", mock.Anything)
	suite.Empty(suite.userRepo.Calls)
}

func (suite *adminUsersTestSuite) Test_GivenAnAdmin_WhenSetItsOwnRolesKeepingAdmin_ThenTheyChange() {
	suite.transactor.On("WithinTransaction", suite.ctx).Return(nil).Once()
	suite.userRepo.On("LockUsers", mocks.InTransactionCtx, []uint{1, 1}).Return(nil).Once()
	suite.userRepo.On("FindById", mock.Anything, suite.admin.ID).Return(suite.admin, nil).Times(3)

	_, err := suite.setRoles(suite.admin.ID, "admin")

	suite.Nil(err)
	suite.userRepo.AssertExpectations(suite.T())
}

func (suite *adminUsersTestSuite) Test_GivenNoSuchUser_WhenSetRoles_ThenErrUserNotFound() {
	suite.expectAdminTransaction(9, suite.admin)
	suite.userRepo.On("FindById", mocks.InTransactionCtx, uint(9)).Return(nil, domain.ErrUserNotFound).Once()

	_, err := suite.setRoles(9, "admin")

	suite.ErrorIs(err, domain.ErrUserNotFound)
	suite.assertNoRoleChange()
	suite.assertNothingRecorded()
}

func (suite *adminUsersTestSuite) Test_GivenAStepFails_WhenSetRoles_ThenTheErrorRollsBackTheTransaction() {
	failure := errors.New("connection refused")
	for name, setup := range map[string]func(){
		"revoke": func() {
			suite.userRepo.On("RevokeRole", mock.Anything, uint(7), domain.Role("support")).Return(failure).Once()
		},
		"grant": func() {
			suite.userRepo.On("RevokeRole", mock.Anything, uint(7), domain.Role("support")).Return(nil).Once()
			suite.userRepo.On("GrantRole", mock.Anything, uint(7), domain.RoleAdmin).Return(failure).Once()
		},
		"record": func() {
			suite.userRepo.On("RevokeRole", mock.Anything, uint(7), mock.Anything).Return(nil).Once()
			suite.userRepo.On("GrantRole", mock.Anything, uint(7), mock.Anything).Return(nil).Once()
			suite.actions.On("Create", mock.Anything, mock.Anything).Return(failure).Once()
		},
		"publish": func() {
			suite.userRepo.On("RevokeRole", mock.Anything, uint(7), mock.Anything).Return(nil).Once()
			suite.userRepo.On("GrantRole", mock.Anything, uint(7), mock.Anything).Return(nil).Once()
			suite.actions.On("Create", mock.Anything, mock.Anything).Return(nil).Once()
			suite.events.Err = failure
		},
	} {
		suite.Run(name, func() {
			suite.SetupTest()
			suite.target.Roles = []domain.Role{"support"}
			suite.expectAdminTransaction(7, suite.admin)
			suite.userRepo.On("FindById", mocks.InTransactionCtx, uint(7)).Return(suite.target, nil).Once()
			setup()

			user, err := suite.setRoles(7, "admin")

			suite.ErrorIs(err, failure)
			suite.Nil(user)
			suite.userRepo.AssertNotCalled(suite.T(), "FindById", suite.ctx, uint(7))
		})
	}
}

// --- block and unblock ---

func (suite *adminUsersTestSuite) block() (*domain.User, error) {
	return suite.blockUC().Execute(suite.ctx, suite.admin, 7)
}

func (suite *adminUsersTestSuite) unblock() (*domain.User, error) {
	return suite.unblockUC().Execute(suite.ctx, suite.admin, 7)
}

func (suite *adminUsersTestSuite) expectEveryTokenRevoked(err error) {
	for _, purpose := range []domain.TokenPurpose{
		domain.TokenPurposeAuth,
		domain.TokenPurposeRefresh,
		domain.TokenPurposeActivation,
		domain.TokenPurposePasswordReset,
	} {
		suite.tokenRepo.On("RevokeAllByUserIDAndPurpose", mocks.InTransactionCtx, uint(7), purpose).Return(err).Maybe()
	}
}

func (suite *adminUsersTestSuite) Test_GivenAUser_WhenBlock_ThenBlockedTokensRevokedRecordedAndPublishedInOneTransaction() {
	before := time.Now()
	suite.expectAdminTransaction(7, suite.admin)
	suite.userRepo.On("FindById", mocks.InTransactionCtx, uint(7)).Return(suite.target, nil).Once()
	suite.userRepo.On("Update", mocks.InTransactionCtx, mock.MatchedBy(func(u *domain.User) bool {
		return u.ID == 7 && u.IsBlocked() && !u.BlockedAt.Before(before)
	})).Return(nil).Once()
	suite.expectEveryTokenRevoked(nil)
	suite.expectRecorded(domain.AdminActionBlockUser, nil)

	user, err := suite.block()

	suite.Nil(err)
	suite.True(user.IsBlocked())
	suite.True(user.Active, "blocking does not deactivate")
	suite.userRepo.AssertExpectations(suite.T())
	suite.actions.AssertExpectations(suite.T())
	suite.tokenRepo.AssertNumberOfCalls(suite.T(), "RevokeAllByUserIDAndPurpose", 4)
	suite.Equal([]domain.Event{domain.UserBlocked{UserID: 7, ActorID: 1, At: *user.BlockedAt}}, suite.events.Events())
	suite.True(suite.events.AllInTransaction())
}

func (suite *adminUsersTestSuite) Test_GivenABlockedUser_WhenBlock_ThenNothingChangesNorIsRecorded() {
	blockedAt := time.Now().Add(-time.Hour)
	suite.target.BlockedAt = &blockedAt
	suite.expectAdminTransaction(7, suite.admin)
	suite.userRepo.On("FindById", mocks.InTransactionCtx, uint(7)).Return(suite.target, nil).Once()

	user, err := suite.block()

	suite.Nil(err)
	suite.Equal(blockedAt, *user.BlockedAt, "blocked since the first time")
	suite.userRepo.AssertNotCalled(suite.T(), "Update", mock.Anything, mock.Anything)
	suite.Empty(suite.tokenRepo.Calls)
	suite.assertNothingRecorded()
}

func (suite *adminUsersTestSuite) Test_GivenNoSuchUser_WhenBlock_ThenErrUserNotFound() {
	suite.expectAdminTransaction(7, suite.admin)
	suite.userRepo.On("FindById", mocks.InTransactionCtx, uint(7)).Return(nil, domain.ErrUserNotFound).Once()

	user, err := suite.block()

	suite.ErrorIs(err, domain.ErrUserNotFound)
	suite.Nil(user)
	suite.userRepo.AssertNotCalled(suite.T(), "Update", mock.Anything, mock.Anything)
	suite.Empty(suite.tokenRepo.Calls)
	suite.assertNothingRecorded()
}

func (suite *adminUsersTestSuite) Test_GivenAStepFails_WhenBlock_ThenTheErrorRollsBackTheTransaction() {
	failure := errors.New("connection refused")
	for name, setup := range map[string]func(){
		"update": func() {
			suite.userRepo.On("Update", mock.Anything, mock.Anything).Return(failure).Once()
		},
		"revoke": func() {
			suite.userRepo.On("Update", mock.Anything, mock.Anything).Return(nil).Once()
			suite.expectEveryTokenRevoked(failure)
		},
		"record": func() {
			suite.userRepo.On("Update", mock.Anything, mock.Anything).Return(nil).Once()
			suite.expectEveryTokenRevoked(nil)
			suite.actions.On("Create", mock.Anything, mock.Anything).Return(failure).Once()
		},
		"publish": func() {
			suite.userRepo.On("Update", mock.Anything, mock.Anything).Return(nil).Once()
			suite.expectEveryTokenRevoked(nil)
			suite.actions.On("Create", mock.Anything, mock.Anything).Return(nil).Once()
			suite.events.Err = failure
		},
	} {
		suite.Run(name, func() {
			suite.SetupTest()
			suite.expectAdminTransaction(7, suite.admin)
			suite.userRepo.On("FindById", mocks.InTransactionCtx, uint(7)).Return(suite.target, nil).Once()
			setup()

			user, err := suite.block()

			suite.ErrorIs(err, failure)
			suite.Nil(user)
		})
	}
	suite.Run("transaction", func() {
		suite.SetupTest()
		suite.transactor.On("WithinTransaction", suite.ctx).Return(failure).Once()

		user, err := suite.block()

		suite.ErrorIs(err, failure)
		suite.Nil(user)
	})
}

func (suite *adminUsersTestSuite) Test_GivenABlockedUser_WhenUnblock_ThenUnblockedRecordedAndPublishedInOneTransaction() {
	blockedAt := time.Now().Add(-time.Hour)
	suite.target.BlockedAt = &blockedAt
	suite.expectAdminTransaction(7, suite.admin)
	suite.userRepo.On("FindById", mocks.InTransactionCtx, uint(7)).Return(suite.target, nil).Once()
	suite.userRepo.On("Update", mocks.InTransactionCtx, mock.MatchedBy(func(u *domain.User) bool {
		return u.ID == 7 && !u.IsBlocked()
	})).Return(nil).Once()
	suite.expectRecorded(domain.AdminActionUnblockUser, nil)

	user, err := suite.unblock()

	suite.Nil(err)
	suite.False(user.IsBlocked())
	suite.userRepo.AssertExpectations(suite.T())
	suite.actions.AssertExpectations(suite.T())
	suite.Equal([]domain.Event{domain.UserUnblocked{UserID: 7, ActorID: 1, At: user.UpdatedAt}}, suite.events.Events())
	suite.True(suite.events.AllInTransaction())
}

func (suite *adminUsersTestSuite) Test_GivenAUserNotBlocked_WhenUnblock_ThenNothingChangesNorIsRecorded() {
	suite.expectAdminTransaction(7, suite.admin)
	suite.userRepo.On("FindById", mocks.InTransactionCtx, uint(7)).Return(suite.target, nil).Once()

	user, err := suite.unblock()

	suite.Nil(err)
	suite.Same(suite.target, user)
	suite.userRepo.AssertNotCalled(suite.T(), "Update", mock.Anything, mock.Anything)
	suite.assertNothingRecorded()
}

func (suite *adminUsersTestSuite) Test_GivenAStepFails_WhenUnblock_ThenTheError() {
	failure := errors.New("connection refused")
	for name, setup := range map[string]func(){
		"find": func() {
			suite.userRepo.On("FindById", mocks.InTransactionCtx, uint(7)).Return(nil, domain.ErrUserNotFound).Once()
		},
		"update": func() {
			suite.userRepo.On("FindById", mocks.InTransactionCtx, uint(7)).Return(suite.target, nil).Once()
			suite.userRepo.On("Update", mock.Anything, mock.Anything).Return(failure).Once()
		},
		"record": func() {
			suite.userRepo.On("FindById", mocks.InTransactionCtx, uint(7)).Return(suite.target, nil).Once()
			suite.userRepo.On("Update", mock.Anything, mock.Anything).Return(nil).Once()
			suite.actions.On("Create", mock.Anything, mock.Anything).Return(failure).Once()
		},
		"publish": func() {
			suite.userRepo.On("FindById", mocks.InTransactionCtx, uint(7)).Return(suite.target, nil).Once()
			suite.userRepo.On("Update", mock.Anything, mock.Anything).Return(nil).Once()
			suite.actions.On("Create", mock.Anything, mock.Anything).Return(nil).Once()
			suite.events.Err = failure
		},
	} {
		suite.Run(name, func() {
			suite.SetupTest()
			blockedAt := time.Now()
			suite.target.BlockedAt = &blockedAt
			suite.expectAdminTransaction(7, suite.admin)
			setup()

			user, err := suite.unblock()

			suite.Error(err)
			if name == "find" {
				suite.ErrorIs(err, domain.ErrUserNotFound)
			} else {
				suite.ErrorIs(err, failure)
			}
			suite.Nil(user)
		})
	}
}

// --- delete ---

func (suite *adminUsersTestSuite) Test_GivenAUser_WhenDelete_ThenTokensRevokedUserDeletedRecordedAndPublishedInOneTransaction() {
	suite.expectAdminTransaction(7, suite.admin)
	suite.expectEveryTokenRevoked(nil)
	suite.userRepo.On("Delete", mocks.InTransactionCtx, uint(7)).Return(nil).Once()
	suite.expectRecorded(domain.AdminActionDeleteUser, nil)
	before := time.Now()

	err := suite.deleteUC().Execute(suite.ctx, suite.admin, 7)

	suite.Nil(err)
	suite.userRepo.AssertExpectations(suite.T())
	suite.actions.AssertExpectations(suite.T())
	suite.tokenRepo.AssertNumberOfCalls(suite.T(), "RevokeAllByUserIDAndPurpose", 4)
	events := suite.events.Events()
	suite.Require().Len(events, 1)
	deleted := events[0].(domain.UserDeleted)
	suite.Equal(uint(7), deleted.UserID)
	suite.Equal(uint(1), deleted.ActorID, "deleted by the admin")
	suite.False(deleted.At.Before(before))
	suite.True(suite.events.AllInTransaction())
}

func (suite *adminUsersTestSuite) Test_GivenNoSuchUser_WhenDelete_ThenErrUserNotFoundAndNothingRecorded() {
	suite.expectAdminTransaction(7, suite.admin)
	suite.expectEveryTokenRevoked(nil)
	suite.userRepo.On("Delete", mocks.InTransactionCtx, uint(7)).Return(domain.ErrUserNotFound).Once()

	err := suite.deleteUC().Execute(suite.ctx, suite.admin, 7)

	suite.ErrorIs(err, domain.ErrUserNotFound)
	suite.assertNothingRecorded()
}

func (suite *adminUsersTestSuite) Test_GivenAStepFails_WhenDelete_ThenTheError() {
	failure := errors.New("connection refused")
	suite.Run("revoke", func() {
		suite.SetupTest()
		suite.expectAdminTransaction(7, suite.admin)
		suite.expectEveryTokenRevoked(failure)

		suite.ErrorIs(suite.deleteUC().Execute(suite.ctx, suite.admin, 7), failure)
		suite.userRepo.AssertNotCalled(suite.T(), "Delete", mock.Anything, mock.Anything)
		suite.assertNothingRecorded()
	})
	suite.Run("record", func() {
		suite.SetupTest()
		suite.expectAdminTransaction(7, suite.admin)
		suite.expectEveryTokenRevoked(nil)
		suite.userRepo.On("Delete", mocks.InTransactionCtx, uint(7)).Return(nil).Once()
		suite.actions.On("Create", mock.Anything, mock.Anything).Return(failure).Once()

		suite.ErrorIs(suite.deleteUC().Execute(suite.ctx, suite.admin, 7), failure)
	})
}

// --- list actions ---

func (suite *adminUsersTestSuite) Test_GivenAFilter_WhenListActions_ThenThePageOfThatFilterWithinTheLimits() {
	page := &domain.PaginatedResult[domain.AdminAction]{}
	filter := domain.AdminActionFilter{ActorID: 1, TargetID: 7}
	suite.actions.On("FindAll", suite.ctx, filter, domain.PaginationParams{Page: 1, PageSize: maxPageSize}).Return(page, nil).Once()

	got, err := NewAdminListActionsUsecase(suite.actions).Execute(suite.ctx, suite.admin, filter, domain.PaginationParams{PageSize: 500})

	suite.Nil(err)
	suite.Same(page, got)
	suite.actions.AssertExpectations(suite.T())
}
