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

type listUserTestSuite struct {
	suite.Suite
	ctx context.Context
}

func TestListUserTestSuite(t *testing.T) {
	suite.Run(t, new(listUserTestSuite))
}

func (suite *listUserTestSuite) SetupTest() {
	suite.ctx = context.Background()
}

func (suite *listUserTestSuite) Test_GivenPaginationParams_WhenList_ThenQueryWithinTheLimits() {
	cases := []struct {
		name     string
		given    domain.PaginationParams
		expected domain.PaginationParams
	}{
		{"valid values are kept", domain.PaginationParams{Page: 3, PageSize: 25}, domain.PaginationParams{Page: 3, PageSize: 25}},
		{"page below 1 becomes 1", domain.PaginationParams{Page: 0, PageSize: 25}, domain.PaginationParams{Page: 1, PageSize: 25}},
		{"negative page becomes 1", domain.PaginationParams{Page: -2, PageSize: 25}, domain.PaginationParams{Page: 1, PageSize: 25}},
		{"missing page size becomes 10", domain.PaginationParams{Page: 1, PageSize: 0}, domain.PaginationParams{Page: 1, PageSize: 10}},
		{"page size of 100 is kept", domain.PaginationParams{Page: 1, PageSize: 100}, domain.PaginationParams{Page: 1, PageSize: 100}},
		{"page size above 100 becomes 100", domain.PaginationParams{Page: 1, PageSize: 1000}, domain.PaginationParams{Page: 1, PageSize: 100}},
	}

	for _, tc := range cases {
		suite.Run(tc.name, func() {
			result := &domain.PaginatedResult[domain.User]{}
			userRepo := new(mocks.UserRepositoryMock)
			userRepo.On("FindAll", suite.ctx, tc.expected).Return(result, nil).Once()

			got, err := NewListUserUsecase(userRepo).Execute(suite.ctx, tc.given)

			suite.Nil(err)
			suite.Same(result, got)
			userRepo.AssertExpectations(suite.T())
		})
	}
}

type userRolesTestSuite struct {
	suite.Suite
	ctx      context.Context
	userRepo *mocks.UserRepositoryMock
	user     *domain.User
}

func TestUserRolesTestSuite(t *testing.T) {
	suite.Run(t, new(userRolesTestSuite))
}

func (suite *userRolesTestSuite) SetupTest() {
	suite.ctx = context.Background()
	suite.userRepo = new(mocks.UserRepositoryMock)
	suite.user = &domain.User{ID: 7, Email: "john@example.com"}
}

func (suite *userRolesTestSuite) expectUser() {
	suite.userRepo.On("FindByEmail", suite.ctx, "john@example.com").Return(suite.user, nil).Once()
}

func (suite *userRolesTestSuite) expectReread(roles ...domain.Role) *domain.User {
	reread := &domain.User{ID: 7, Email: "john@example.com", Roles: roles}
	suite.userRepo.On("FindById", suite.ctx, uint(7)).Return(reread, nil).Once()
	return reread
}

func (suite *userRolesTestSuite) assertNoChange() {
	suite.userRepo.AssertNotCalled(suite.T(), "GrantRole", mock.Anything, mock.Anything, mock.Anything)
	suite.userRepo.AssertNotCalled(suite.T(), "RevokeRole", mock.Anything, mock.Anything, mock.Anything)
}

func (suite *userRolesTestSuite) Test_GivenAKnownRole_WhenGrant_ThenGrantItToTheUserOfTheNormalizedEmail() {
	suite.expectUser()
	suite.userRepo.On("GrantRole", suite.ctx, uint(7), domain.RoleAdmin).Return(nil).Once()
	reread := suite.expectReread(domain.RoleAdmin)

	user, err := NewGrantRoleUsecase(suite.userRepo).Execute(suite.ctx, " John@Example.com ", " Admin ")

	suite.Nil(err)
	suite.Equal(reread, user, "the user as stored, with its roles")
	suite.userRepo.AssertExpectations(suite.T())
}

func (suite *userRolesTestSuite) Test_GivenAnUnknownRole_WhenGrant_ThenErrInvalidRoleBeforeTheLookup() {
	_, err := NewGrantRoleUsecase(suite.userRepo).Execute(suite.ctx, "john@example.com", "root")

	suite.ErrorIs(err, domain.ErrInvalidRole)
	suite.userRepo.AssertNotCalled(suite.T(), "FindByEmail", mock.Anything, mock.Anything)
	suite.assertNoChange()
}

func (suite *userRolesTestSuite) Test_GivenAnUnknownEmail_WhenGrantOrRevoke_ThenErrUserNotFound() {
	suite.userRepo.On("FindByEmail", suite.ctx, "nobody@example.com").Return(nil, domain.ErrUserNotFound).Twice()

	_, grantErr := NewGrantRoleUsecase(suite.userRepo).Execute(suite.ctx, "nobody@example.com", "admin")
	_, revokeErr := NewRevokeRoleUsecase(suite.userRepo).Execute(suite.ctx, "nobody@example.com", "admin")

	suite.ErrorIs(grantErr, domain.ErrUserNotFound)
	suite.ErrorIs(revokeErr, domain.ErrUserNotFound)
	suite.assertNoChange()
}

func (suite *userRolesTestSuite) Test_GivenTheGrantFails_WhenGrant_ThenReturnTheError() {
	failure := errors.New("connection refused")
	suite.expectUser()
	suite.userRepo.On("GrantRole", suite.ctx, uint(7), domain.RoleAdmin).Return(failure).Once()

	_, err := NewGrantRoleUsecase(suite.userRepo).Execute(suite.ctx, "john@example.com", "admin")

	suite.ErrorIs(err, failure)
	suite.userRepo.AssertNotCalled(suite.T(), "FindById", mock.Anything, mock.Anything)
}

func (suite *userRolesTestSuite) Test_GivenARole_WhenRevoke_ThenRevokeItFromTheUserOfTheNormalizedEmail() {
	suite.expectUser()
	suite.userRepo.On("RevokeRole", suite.ctx, uint(7), domain.RoleAdmin).Return(nil).Once()
	reread := suite.expectReread()

	user, err := NewRevokeRoleUsecase(suite.userRepo).Execute(suite.ctx, "JOHN@example.com", "ADMIN")

	suite.Nil(err)
	suite.Equal(reread, user)
	suite.userRepo.AssertExpectations(suite.T())
}

func (suite *userRolesTestSuite) Test_GivenARoleNoLongerKnown_WhenRevoke_ThenItIsRevokedAnyway() {
	suite.expectUser()
	suite.userRepo.On("RevokeRole", suite.ctx, uint(7), domain.Role("legacy")).Return(nil).Once()
	suite.expectReread()

	_, err := NewRevokeRoleUsecase(suite.userRepo).Execute(suite.ctx, "john@example.com", "Legacy")

	suite.Nil(err)
	suite.userRepo.AssertExpectations(suite.T())
}

func (suite *userRolesTestSuite) Test_GivenAnEmptyRole_WhenRevoke_ThenErrInvalidRole() {
	_, err := NewRevokeRoleUsecase(suite.userRepo).Execute(suite.ctx, "john@example.com", "  ")

	suite.ErrorIs(err, domain.ErrInvalidRole)
	suite.assertNoChange()
}

func (suite *userRolesTestSuite) Test_GivenTheRevokeFails_WhenRevoke_ThenReturnTheError() {
	failure := errors.New("connection refused")
	suite.expectUser()
	suite.userRepo.On("RevokeRole", suite.ctx, uint(7), domain.RoleAdmin).Return(failure).Once()

	_, err := NewRevokeRoleUsecase(suite.userRepo).Execute(suite.ctx, "john@example.com", "admin")

	suite.ErrorIs(err, failure)
	suite.userRepo.AssertNotCalled(suite.T(), "FindById", mock.Anything, mock.Anything)
}
