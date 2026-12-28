package gormrepo

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave-example/internal/domain"
	"gorm.io/gorm"
)

// These tests run on the test database (see databaseSuite).
type userRepositoryTestSuite struct {
	databaseSuite
	repo domain.UserRepository
}

func TestUserRepositoryTestSuite(t *testing.T) {
	suite.Run(t, &userRepositoryTestSuite{databaseSuite: databaseSuite{tables: []string{"user_roles", "tokens", "users"}}})
}

func (suite *userRepositoryTestSuite) SetupTest() {
	suite.databaseSuite.SetupTest()
	suite.repo = NewUserRepository(suite.db)
}

// newUser gives a user not stored yet. The times are whole seconds, as some
// databases store them.
func newUser(email string) *domain.User {
	now := time.Now().UTC().Truncate(time.Second)
	return &domain.User{
		FirstName: "John",
		LastName:  "Smith",
		Email:     email,
		Password:  "hash-of-the-password",
		CreatedAt: now,
		UpdatedAt: now,
	}
}

func (suite *userRepositoryTestSuite) createUser(email string) *domain.User {
	user := newUser(email)
	_, err := suite.repo.Create(suite.ctx, user)
	suite.Require().NoError(err)
	return user
}

func (suite *userRepositoryTestSuite) Test_GivenANewUser_WhenCreate_ThenItIsStoredWithItsID() {
	user := newUser("john@example.com")
	user.Active = true

	id, err := suite.repo.Create(suite.ctx, user)

	suite.Require().NoError(err)
	suite.NotZero(id)
	suite.Equal(id, user.ID, "the user gets its id")
	stored, err := suite.repo.FindById(suite.ctx, id)
	suite.Require().NoError(err)
	suite.Equal("John", stored.FirstName)
	suite.Equal("Smith", stored.LastName)
	suite.Equal("john@example.com", stored.Email)
	suite.True(stored.Active)
	suite.Equal("hash-of-the-password", stored.Password)
	suite.WithinDuration(user.CreatedAt, stored.CreatedAt, 0)
	suite.WithinDuration(user.UpdatedAt, stored.UpdatedAt, 0)
}

func (suite *userRepositoryTestSuite) Test_GivenAnEmailInUse_WhenCreate_ThenFailAndKeepTheFirstUser() {
	first := suite.createUser("john@example.com")

	_, err := suite.repo.Create(suite.ctx, newUser("john@example.com"))

	suite.Error(err)
	stored, err := suite.repo.FindByEmail(suite.ctx, "john@example.com")
	suite.Require().NoError(err)
	suite.Equal(first.ID, stored.ID)
}

func (suite *userRepositoryTestSuite) Test_GivenNoUserWithTheID_WhenFindById_ThenErrUserNotFound() {
	user := suite.createUser("john@example.com")

	_, err := suite.repo.FindById(suite.ctx, user.ID+1)

	suite.ErrorIs(err, domain.ErrUserNotFound)
}

func (suite *userRepositoryTestSuite) Test_GivenUsers_WhenFindByEmail_ThenGiveTheUserWithIt() {
	suite.createUser("john@example.com")
	jane := suite.createUser("jane@example.com")

	user, err := suite.repo.FindByEmail(suite.ctx, "jane@example.com")

	suite.Require().NoError(err)
	suite.Equal(jane.ID, user.ID)
	suite.Equal("jane@example.com", user.Email)
}

func (suite *userRepositoryTestSuite) Test_GivenNoUserWithTheEmail_WhenFindByEmail_ThenErrUserNotFound() {
	suite.createUser("john@example.com")

	_, err := suite.repo.FindByEmail(suite.ctx, "jane@example.com")

	suite.ErrorIs(err, domain.ErrUserNotFound)
}

func (suite *userRepositoryTestSuite) Test_GivenUsers_WhenFindAll_ThenGiveThePageInTheOrderOfTheIDs() {
	var ids []uint
	for i := range 5 {
		ids = append(ids, suite.createUser(fmt.Sprintf("user%d@example.com", i)).ID)
	}

	cases := map[string]struct {
		params domain.PaginationParams
		ids    []uint
	}{
		"first page": {domain.PaginationParams{Page: 1, PageSize: 2}, ids[0:2]},
		"middle":     {domain.PaginationParams{Page: 2, PageSize: 2}, ids[2:4]},
		"last page":  {domain.PaginationParams{Page: 3, PageSize: 2}, ids[4:5]},
		"past it":    {domain.PaginationParams{Page: 4, PageSize: 2}, nil},
	}

	for name, tc := range cases {
		page, err := suite.repo.FindAll(suite.ctx, tc.params)

		suite.Require().NoError(err, name)
		var got []uint
		for _, user := range page.Items {
			got = append(got, user.ID)
		}
		suite.Equal(tc.ids, got, name)
		suite.Equal(int64(5), page.TotalItems, name)
		suite.Equal(3, page.TotalPages, name)
		suite.Equal(tc.params.Page, page.Page, name)
		suite.Equal(tc.params.PageSize, page.PageSize, name)
	}
}

func (suite *userRepositoryTestSuite) Test_GivenNoUser_WhenFindAll_ThenGiveAnEmptyPage() {
	page, err := suite.repo.FindAll(suite.ctx, domain.PaginationParams{Page: 1, PageSize: 10})

	suite.Require().NoError(err)
	suite.Empty(page.Items)
	suite.Zero(page.TotalItems)
	suite.Zero(page.TotalPages)
}

func (suite *userRepositoryTestSuite) Test_GivenChangedUser_WhenUpdate_ThenItsFieldsAreStored() {
	user := suite.createUser("john@example.com")
	createdAt := user.CreatedAt
	user.FirstName = "Johnny"
	user.LastName = "Smithers"
	user.Email = "johnny@example.com"
	user.Active = true
	user.Password = "hash-of-the-new-password"
	user.UpdatedAt = user.UpdatedAt.Add(time.Hour)
	user.CreatedAt = user.CreatedAt.Add(-time.Hour)

	suite.Require().NoError(suite.repo.Update(suite.ctx, user))

	stored, err := suite.repo.FindById(suite.ctx, user.ID)
	suite.Require().NoError(err)
	suite.Equal("Johnny", stored.FirstName)
	suite.Equal("Smithers", stored.LastName)
	suite.Equal("johnny@example.com", stored.Email)
	suite.True(stored.Active)
	suite.Equal("hash-of-the-new-password", stored.Password)
	suite.WithinDuration(user.UpdatedAt, stored.UpdatedAt, 0)
	suite.WithinDuration(createdAt, stored.CreatedAt, 0, "the creation time does not change")
}

func (suite *userRepositoryTestSuite) Test_GivenActiveUser_WhenUpdateItInactive_ThenItIsStoredInactive() {
	user := newUser("john@example.com")
	user.Active = true
	_, err := suite.repo.Create(suite.ctx, user)
	suite.Require().NoError(err)

	user.Active = false
	suite.Require().NoError(suite.repo.Update(suite.ctx, user))

	stored, err := suite.repo.FindById(suite.ctx, user.ID)
	suite.Require().NoError(err)
	suite.False(stored.Active, "false is a value, not a field left out")
}

func (suite *userRepositoryTestSuite) Test_GivenUsers_WhenUpdateOne_ThenTheOthersDoNotChange() {
	john := suite.createUser("john@example.com")
	jane := suite.createUser("jane@example.com")

	john.FirstName = "Johnny"
	suite.Require().NoError(suite.repo.Update(suite.ctx, john))

	stored, err := suite.repo.FindById(suite.ctx, jane.ID)
	suite.Require().NoError(err)
	suite.Equal("John", stored.FirstName)
	suite.Equal("jane@example.com", stored.Email)
}

func (suite *userRepositoryTestSuite) Test_GivenANewUser_WhenCreate_ThenItIsNotBlocked() {
	user := suite.createUser("john@example.com")

	stored, err := suite.repo.FindById(suite.ctx, user.ID)
	suite.Require().NoError(err)
	suite.Nil(stored.BlockedAt)
	suite.False(stored.IsBlocked())
}

func (suite *userRepositoryTestSuite) Test_GivenABlockedUser_WhenUpdate_ThenEveryFindGivesItBlocked() {
	user := suite.createUser("john@example.com")
	suite.createUser("jane@example.com")
	blockedAt := user.CreatedAt.Add(time.Hour)
	user.Block(blockedAt)

	suite.Require().NoError(suite.repo.Update(suite.ctx, user))

	byID, err := suite.repo.FindById(suite.ctx, user.ID)
	suite.Require().NoError(err)
	suite.Require().NotNil(byID.BlockedAt)
	suite.WithinDuration(blockedAt, *byID.BlockedAt, 0)

	byEmail, err := suite.repo.FindByEmail(suite.ctx, "john@example.com")
	suite.Require().NoError(err)
	suite.True(byEmail.IsBlocked())

	page, err := suite.repo.FindAll(suite.ctx, domain.PaginationParams{Page: 1, PageSize: 10})
	suite.Require().NoError(err)
	suite.Require().Len(page.Items, 2)
	suite.True(page.Items[0].IsBlocked())
	suite.False(page.Items[1].IsBlocked(), "only the blocked user")
}

func (suite *userRepositoryTestSuite) Test_GivenABlockedUser_WhenUpdateItUnblocked_ThenItIsStoredUnblocked() {
	user := suite.createUser("john@example.com")
	user.Block(user.CreatedAt.Add(time.Hour))
	suite.Require().NoError(suite.repo.Update(suite.ctx, user))

	user.Unblock()
	suite.Require().NoError(suite.repo.Update(suite.ctx, user))

	stored, err := suite.repo.FindById(suite.ctx, user.ID)
	suite.Require().NoError(err)
	suite.Nil(stored.BlockedAt, "nil is stored as NULL, not left out")
}

func (suite *userRepositoryTestSuite) Test_GivenUsers_WhenDelete_ThenOnlyThatUserIsDeleted() {
	john := suite.createUser("john@example.com")
	jane := suite.createUser("jane@example.com")

	suite.Require().NoError(suite.repo.Delete(suite.ctx, john.ID))

	_, err := suite.repo.FindById(suite.ctx, john.ID)
	suite.ErrorIs(err, domain.ErrUserNotFound)
	_, err = suite.repo.FindById(suite.ctx, jane.ID)
	suite.NoError(err)
}

func (suite *userRepositoryTestSuite) Test_GivenNoUserWithTheID_WhenDelete_ThenErrUserNotFound() {
	user := suite.createUser("john@example.com")

	err := suite.repo.Delete(suite.ctx, user.ID+1)

	suite.ErrorIs(err, domain.ErrUserNotFound)
}

func (suite *userRepositoryTestSuite) Test_GivenTransactionThatFails_WhenCreate_ThenTheUserIsNotStored() {
	fnErr := errors.New("a later step failed")

	err := NewTransactor(suite.db).WithinTransaction(suite.ctx, func(ctx context.Context) error {
		if _, err := suite.repo.Create(ctx, newUser("john@example.com")); err != nil {
			return err
		}
		return fnErr
	})

	suite.ErrorIs(err, fnErr)
	_, err = suite.repo.FindByEmail(suite.ctx, "john@example.com")
	suite.ErrorIs(err, domain.ErrUserNotFound, "the transaction was rolled back")
}

func (suite *userRepositoryTestSuite) grant(user *domain.User, roles ...domain.Role) {
	for _, role := range roles {
		suite.Require().NoError(suite.repo.GrantRole(suite.ctx, user.ID, role))
	}
}

// storedRoles reads the roles of the user straight from user_roles.
func (suite *userRepositoryTestSuite) storedRoles(userID uint) []domain.Role {
	var roles []domain.Role
	suite.Require().NoError(suite.db.Table("user_roles").Where("user_id = ?", userID).Order("role").Pluck("role", &roles).Error)
	return roles
}

func (suite *userRepositoryTestSuite) Test_GivenAUserWithRoles_WhenFindByIdOrEmail_ThenTheRolesComeWithIt() {
	john := suite.createUser("john@example.com")
	suite.grant(john, "support", domain.RoleAdmin)

	byID, err := suite.repo.FindById(suite.ctx, john.ID)
	suite.Require().NoError(err)
	byEmail, err := suite.repo.FindByEmail(suite.ctx, john.Email)
	suite.Require().NoError(err)

	want := []domain.Role{domain.RoleAdmin, "support"}
	suite.Equal(want, byID.Roles, "in the order of the names")
	suite.Equal(want, byEmail.Roles)
}

func (suite *userRepositoryTestSuite) Test_GivenAUserWithoutRoles_WhenFindById_ThenItHasNone() {
	john := suite.createUser("john@example.com")
	jane := suite.createUser("jane@example.com")
	suite.grant(jane, domain.RoleAdmin)

	stored, err := suite.repo.FindById(suite.ctx, john.ID)

	suite.Require().NoError(err)
	suite.Empty(stored.Roles, "the roles of another user are not its")
	suite.False(stored.HasRole(domain.RoleAdmin))
}

func (suite *userRepositoryTestSuite) Test_GivenUsersWithRoles_WhenFindAll_ThenEachHasItsOwnInOneQuery() {
	john := suite.createUser("john@example.com")
	jane := suite.createUser("jane@example.com")
	ann := suite.createUser("ann@example.com")
	suite.grant(john, domain.RoleAdmin)
	suite.grant(ann, "support", domain.RoleAdmin)

	roleQueries := 0
	countQueries := func(db *gorm.DB) {
		if db.Statement.Table == "user_roles" {
			roleQueries++
		}
	}
	suite.Require().NoError(suite.db.Callback().Query().After("gorm:query").Register("test:count_queries", countQueries))
	defer func() { suite.Require().NoError(suite.db.Callback().Query().Remove("test:count_queries")) }()

	page, err := suite.repo.FindAll(suite.ctx, domain.PaginationParams{Page: 1, PageSize: 10})

	suite.Require().NoError(err)
	suite.Require().Len(page.Items, 3)
	suite.Equal([]domain.Role{domain.RoleAdmin}, page.Items[0].Roles)
	suite.Empty(page.Items[1].Roles)
	suite.Equal([]domain.Role{domain.RoleAdmin, "support"}, page.Items[2].Roles)
	suite.Equal(jane.ID, page.Items[1].ID)
	suite.Equal(1, roleQueries, "one query for the roles of the whole page")
}

func (suite *userRepositoryTestSuite) Test_GivenARoleTheUserHas_WhenGrantRole_ThenItIsKeptOnce() {
	john := suite.createUser("john@example.com")

	suite.Require().NoError(suite.repo.GrantRole(suite.ctx, john.ID, domain.RoleAdmin))
	suite.Require().NoError(suite.repo.GrantRole(suite.ctx, john.ID, domain.RoleAdmin), "granting it again is no error")

	suite.Equal([]domain.Role{domain.RoleAdmin}, suite.storedRoles(john.ID))
}

func (suite *userRepositoryTestSuite) Test_GivenNoUserWithTheID_WhenGrantRole_ThenErrUserNotFound() {
	john := suite.createUser("john@example.com")

	err := suite.repo.GrantRole(suite.ctx, john.ID+1, domain.RoleAdmin)

	suite.ErrorIs(err, domain.ErrUserNotFound)
	suite.Empty(suite.storedRoles(john.ID + 1))
}

func (suite *userRepositoryTestSuite) Test_GivenUsersWithARole_WhenRevokeRoleFromOne_ThenOnlyThatRoleOfThatUserGoes() {
	john := suite.createUser("john@example.com")
	jane := suite.createUser("jane@example.com")
	suite.grant(john, "support", domain.RoleAdmin)
	suite.grant(jane, domain.RoleAdmin)

	suite.Require().NoError(suite.repo.RevokeRole(suite.ctx, john.ID, domain.RoleAdmin))

	suite.Equal([]domain.Role{"support"}, suite.storedRoles(john.ID))
	suite.Equal([]domain.Role{domain.RoleAdmin}, suite.storedRoles(jane.ID))
}

func (suite *userRepositoryTestSuite) Test_GivenARoleTheUserDoesNotHave_WhenRevokeRole_ThenNoError() {
	john := suite.createUser("john@example.com")

	suite.NoError(suite.repo.RevokeRole(suite.ctx, john.ID, domain.RoleAdmin))
	suite.NoError(suite.repo.RevokeRole(suite.ctx, john.ID+1, domain.RoleAdmin), "nor for an unknown user")
}

func (suite *userRepositoryTestSuite) Test_GivenAUserWithRoles_WhenDelete_ThenItsRolesGoWithIt() {
	john := suite.createUser("john@example.com")
	suite.grant(john, domain.RoleAdmin)

	suite.Require().NoError(suite.repo.Delete(suite.ctx, john.ID))

	suite.Empty(suite.storedRoles(john.ID))
}

// Create and Update never write the roles: a field of a request body, or a
// bug, that sets User.Roles cannot make anyone an admin.
func (suite *userRepositoryTestSuite) Test_GivenAUserWithRolesSet_WhenCreate_ThenNoRoleIsStored() {
	user := newUser("john@example.com")
	user.Roles = []domain.Role{domain.RoleAdmin}

	_, err := suite.repo.Create(suite.ctx, user)

	suite.Require().NoError(err)
	suite.Empty(suite.storedRoles(user.ID))
}

func (suite *userRepositoryTestSuite) Test_GivenChangedRoles_WhenUpdate_ThenTheStoredRolesDoNotChange() {
	john := suite.createUser("john@example.com")
	suite.grant(john, "support")
	stored, err := suite.repo.FindById(suite.ctx, john.ID)
	suite.Require().NoError(err)

	stored.Roles = []domain.Role{domain.RoleAdmin}
	stored.FirstName = "Johnny"
	suite.Require().NoError(suite.repo.Update(suite.ctx, stored))

	suite.Equal([]domain.Role{"support"}, suite.storedRoles(john.ID))
}

func (suite *userRepositoryTestSuite) Test_GivenATransactionThatFails_WhenGrantRole_ThenTheRoleIsNotStored() {
	john := suite.createUser("john@example.com")
	fnErr := errors.New("a later step failed")

	err := NewTransactor(suite.db).WithinTransaction(suite.ctx, func(ctx context.Context) error {
		if err := suite.repo.GrantRole(ctx, john.ID, domain.RoleAdmin); err != nil {
			return err
		}
		return fnErr
	})

	suite.ErrorIs(err, fnErr)
	suite.Empty(suite.storedRoles(john.ID), "the grant was rolled back")
}

func (suite *userRepositoryTestSuite) Test_GivenIdsWithDuplicatesAndUnknownOnes_WhenLockUsers_ThenNoError() {
	john := suite.createUser("john@example.com")

	err := NewTransactor(suite.db).WithinTransaction(suite.ctx, func(ctx context.Context) error {
		return suite.repo.LockUsers(ctx, 999, john.ID, john.ID)
	})

	suite.NoError(err)
}

// A transaction locking a user waits until the one holding its lock ends:
// here jane, the second of the users the first transaction locked.
func (suite *userRepositoryTestSuite) Test_GivenUsersLockedByATransaction_WhenAnotherLocksOne_ThenItWaitsForTheFirstToEnd() {
	john := suite.createUser("john@example.com")
	jane := suite.createUser("jane@example.com")
	transactor := NewTransactor(suite.db)
	locked, release := make(chan struct{}), make(chan struct{})
	first, second := make(chan error, 1), make(chan error, 1)

	go func() {
		first <- transactor.WithinTransaction(suite.ctx, func(ctx context.Context) error {
			if err := suite.repo.LockUsers(ctx, jane.ID, john.ID); err != nil {
				close(locked)
				return err
			}
			close(locked)
			<-release
			return nil
		})
	}()
	<-locked
	go func() {
		second <- transactor.WithinTransaction(suite.ctx, func(ctx context.Context) error {
			return suite.repo.LockUsers(ctx, jane.ID)
		})
	}()

	select {
	case err := <-second:
		suite.Failf("not locked", "the second transaction locked jane at once: %v", err)
	case <-time.After(500 * time.Millisecond):
	}
	close(release)
	suite.NoError(<-first)
	select {
	case err := <-second:
		suite.NoError(err)
	case <-time.After(10 * time.Second):
		suite.Fail("the second transaction still waits after the first ended")
	}
}
