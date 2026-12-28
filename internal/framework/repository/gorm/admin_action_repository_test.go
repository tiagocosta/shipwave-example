package gormrepo

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave-example/internal/domain"
)

// These tests run on the test database (see databaseSuite).
type adminActionRepositoryTestSuite struct {
	databaseSuite
	repo domain.AdminActionRepository
}

func TestAdminActionRepositoryTestSuite(t *testing.T) {
	suite.Run(t, &adminActionRepositoryTestSuite{databaseSuite: databaseSuite{tables: []string{"admin_actions"}}})
}

func (suite *adminActionRepositoryTestSuite) SetupTest() {
	suite.databaseSuite.SetupTest()
	suite.repo = NewAdminActionRepository(suite.db)
}

// record stores an action of actorID on targetID; the times are whole
// seconds, as some databases store them.
func (suite *adminActionRepositoryTestSuite) record(actorID uint, action domain.AdminActionType, targetID uint, details map[string]any) *domain.AdminAction {
	a := domain.NewAdminAction(actorID, action, targetID, details)
	a.CreatedAt = a.CreatedAt.UTC().Truncate(time.Second)
	suite.Require().NoError(suite.repo.Create(suite.ctx, a))
	return a
}

func (suite *adminActionRepositoryTestSuite) all(filter domain.AdminActionFilter) *domain.PaginatedResult[domain.AdminAction] {
	page, err := suite.repo.FindAll(suite.ctx, filter, domain.PaginationParams{Page: 1, PageSize: 10})
	suite.Require().NoError(err)
	return page
}

// No foreign key: the actions name users that need not exist, such as a
// deleted one.
func (suite *adminActionRepositoryTestSuite) Test_GivenAnAction_WhenCreate_ThenItIsStoredWithItsIDAndDetails() {
	action := suite.record(1, domain.AdminActionSetRoles, 999, map[string]any{"before": []string{"support"}, "after": []string{}})

	suite.NotZero(action.ID)
	page := suite.all(domain.AdminActionFilter{})
	suite.Require().Len(page.Items, 1)
	stored := page.Items[0]
	suite.Equal(action.ID, stored.ID)
	suite.Equal(uint(1), stored.ActorID)
	suite.Equal(domain.AdminActionSetRoles, stored.Action)
	suite.Equal(uint(999), stored.TargetID)
	suite.Equal(map[string]any{"before": []any{"support"}, "after": []any{}}, stored.Details, "the details as JSON")
	suite.WithinDuration(action.CreatedAt, stored.CreatedAt, 0)
}

func (suite *adminActionRepositoryTestSuite) Test_GivenAnActionWithoutDetails_WhenCreate_ThenItHasNone() {
	suite.record(1, domain.AdminActionBlockUser, 7, nil)

	page := suite.all(domain.AdminActionFilter{})
	suite.Require().Len(page.Items, 1)
	suite.Nil(page.Items[0].Details)
}

func (suite *adminActionRepositoryTestSuite) Test_GivenActions_WhenFindAll_ThenThePagesNewestFirst() {
	var ids []uint
	for range 5 {
		ids = append(ids, suite.record(1, domain.AdminActionBlockUser, 7, nil).ID)
	}

	first, err := suite.repo.FindAll(suite.ctx, domain.AdminActionFilter{}, domain.PaginationParams{Page: 1, PageSize: 2})
	suite.Require().NoError(err)
	last, err := suite.repo.FindAll(suite.ctx, domain.AdminActionFilter{}, domain.PaginationParams{Page: 3, PageSize: 2})
	suite.Require().NoError(err)

	suite.Equal(int64(5), first.TotalItems)
	suite.Equal(3, first.TotalPages)
	suite.Equal(1, first.Page)
	suite.Equal(2, first.PageSize)
	suite.Require().Len(first.Items, 2)
	suite.Equal([]uint{ids[4], ids[3]}, []uint{first.Items[0].ID, first.Items[1].ID})
	suite.Require().Len(last.Items, 1)
	suite.Equal(ids[0], last.Items[0].ID)
}

func (suite *adminActionRepositoryTestSuite) Test_GivenActionsOfAdminsOnUsers_WhenFindAllWithAFilter_ThenOnlyTheirs() {
	byOneOnSeven := suite.record(1, domain.AdminActionBlockUser, 7, nil)
	byOneOnEight := suite.record(1, domain.AdminActionBlockUser, 8, nil)
	byTwoOnSeven := suite.record(2, domain.AdminActionUnblockUser, 7, nil)

	ids := func(page *domain.PaginatedResult[domain.AdminAction]) []uint {
		var ids []uint
		for _, item := range page.Items {
			ids = append(ids, item.ID)
		}
		return ids
	}

	suite.Equal([]uint{byOneOnEight.ID, byOneOnSeven.ID}, ids(suite.all(domain.AdminActionFilter{ActorID: 1})))
	suite.Equal([]uint{byTwoOnSeven.ID, byOneOnSeven.ID}, ids(suite.all(domain.AdminActionFilter{TargetID: 7})))
	both := suite.all(domain.AdminActionFilter{ActorID: 1, TargetID: 7})
	suite.Equal([]uint{byOneOnSeven.ID}, ids(both))
	suite.Equal(int64(1), both.TotalItems, "the total counts the filter")
}

func (suite *adminActionRepositoryTestSuite) Test_GivenNoAction_WhenFindAll_ThenAnEmptyPage() {
	page := suite.all(domain.AdminActionFilter{})

	suite.Empty(page.Items)
	suite.NotNil(page.Items)
	suite.Zero(page.TotalItems)
	suite.Zero(page.TotalPages)
}

func (suite *adminActionRepositoryTestSuite) Test_GivenATransactionThatFails_WhenCreate_ThenTheActionIsNotStored() {
	err := NewTransactor(suite.db).WithinTransaction(suite.ctx, func(ctx context.Context) error {
		suite.Require().NoError(suite.repo.Create(ctx, domain.NewAdminAction(1, domain.AdminActionDeleteUser, 7, nil)))
		return errors.New("the action failed")
	})

	suite.Error(err)
	suite.Empty(suite.all(domain.AdminActionFilter{}).Items)
}
