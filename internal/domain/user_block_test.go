package domain_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave-example/internal/domain"
)

type userBlockTestSuite struct {
	suite.Suite
	createdAt time.Time
}

func TestUserBlockTestSuite(t *testing.T) {
	suite.Run(t, new(userBlockTestSuite))
}

func (suite *userBlockTestSuite) SetupTest() {
	suite.createdAt = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
}

func (suite *userBlockTestSuite) user(active bool) *domain.User {
	return &domain.User{ID: 7, Active: active, CreatedAt: suite.createdAt, UpdatedAt: suite.createdAt}
}

func (suite *userBlockTestSuite) Test_GivenAUser_WhenBlock_ThenBlockedAtTheTime() {
	user := suite.user(true)
	at := suite.createdAt.Add(time.Hour)

	user.Block(at)

	suite.True(user.IsBlocked())
	suite.Require().NotNil(user.BlockedAt)
	suite.Equal(at, *user.BlockedAt)
	suite.Equal(at, user.UpdatedAt)
	suite.True(user.Active, "being blocked is not being inactive")
}

func (suite *userBlockTestSuite) Test_GivenABlockedUser_WhenBlockAgain_ThenItKeepsTheFirstTime() {
	user := suite.user(true)
	first := suite.createdAt.Add(time.Hour)
	user.Block(first)

	user.Block(first.Add(time.Hour))

	suite.Equal(first, *user.BlockedAt)
	suite.Equal(first, user.UpdatedAt)
}

func (suite *userBlockTestSuite) Test_GivenABlockedUser_WhenUnblock_ThenNotBlocked() {
	user := suite.user(true)
	user.Block(suite.createdAt.Add(time.Hour))
	before := time.Now()

	user.Unblock()

	suite.False(user.IsBlocked())
	suite.Nil(user.BlockedAt)
	suite.False(user.UpdatedAt.Before(before), "the update time is now")
}

func (suite *userBlockTestSuite) Test_GivenAUserNotBlocked_WhenUnblock_ThenNothingChanges() {
	user := suite.user(true)

	user.Unblock()

	suite.False(user.IsBlocked())
	suite.Equal(suite.createdAt, user.UpdatedAt)
}

func (suite *userBlockTestSuite) Test_GivenTheStatesOfAUser_WhenCheckAccess_ThenOnlyAnActiveUserNotBlockedGetsIn() {
	blockedActive := suite.user(true)
	blockedActive.Block(suite.createdAt)
	blockedInactive := suite.user(false)
	blockedInactive.Block(suite.createdAt)

	suite.Nil(suite.user(true).CheckAccess())
	suite.ErrorIs(suite.user(false).CheckAccess(), domain.ErrUserInactive)
	suite.ErrorIs(blockedActive.CheckAccess(), domain.ErrUserBlocked)
	// told it is blocked, not to confirm an e-mail that would not let it in
	suite.ErrorIs(blockedInactive.CheckAccess(), domain.ErrUserBlocked)
	suite.ErrorIs(domain.ErrUserBlocked, domain.ErrForbidden)
}
