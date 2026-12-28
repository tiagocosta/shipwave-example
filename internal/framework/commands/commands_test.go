package commands

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave-example/internal/mocks"
	"github.com/tiagocosta/shipwave-example/internal/usecase"
)

type commandsTestSuite struct {
	suite.Suite
	ctx      context.Context
	userRepo *mocks.UserRepositoryMock
	commands *Commands
	out      *bytes.Buffer
	user     *domain.User
}

func TestCommandsTestSuite(t *testing.T) {
	suite.Run(t, new(commandsTestSuite))
}

func (suite *commandsTestSuite) SetupTest() {
	suite.ctx = context.Background()
	suite.userRepo = new(mocks.UserRepositoryMock)
	suite.commands = New(
		usecase.NewGrantRoleUsecase(suite.userRepo),
		usecase.NewRevokeRoleUsecase(suite.userRepo),
		usecase.NewGetUserByEmailUsecase(suite.userRepo),
	)
	suite.out = new(bytes.Buffer)
	suite.user = &domain.User{ID: 7, Email: "john@example.com"}
}

func (suite *commandsTestSuite) run(args ...string) error {
	return suite.commands.Run(suite.ctx, args, suite.out)
}

func (suite *commandsTestSuite) expectUserWithRoles(roles ...domain.Role) {
	suite.userRepo.On("FindByEmail", suite.ctx, "john@example.com").Return(suite.user, nil).Once()
	suite.userRepo.On("FindById", suite.ctx, uint(7)).Return(&domain.User{ID: 7, Email: "john@example.com", Roles: roles}, nil).Once()
}

func (suite *commandsTestSuite) Test_GivenRolesGrant_WhenRun_ThenGrantTheRoleAndPrintTheRoles() {
	suite.expectUserWithRoles("support", domain.RoleAdmin)
	suite.userRepo.On("GrantRole", suite.ctx, uint(7), domain.RoleAdmin).Return(nil).Once()

	err := suite.run("roles", "grant", "John@Example.com", "admin")

	suite.Nil(err)
	suite.Equal("john@example.com: admin, support\n", suite.out.String())
	suite.userRepo.AssertExpectations(suite.T())
}

func (suite *commandsTestSuite) Test_GivenRolesRevoke_WhenRun_ThenRevokeTheRoleAndPrintTheRolesLeft() {
	suite.expectUserWithRoles()
	suite.userRepo.On("RevokeRole", suite.ctx, uint(7), domain.RoleAdmin).Return(nil).Once()

	err := suite.run("roles", "revoke", "john@example.com", "admin")

	suite.Nil(err)
	suite.Equal("john@example.com: no roles\n", suite.out.String())
	suite.userRepo.AssertExpectations(suite.T())
}

func (suite *commandsTestSuite) Test_GivenRolesList_WhenRun_ThenPrintTheRolesOfTheUser() {
	suite.userRepo.On("FindByEmail", suite.ctx, "john@example.com").
		Return(&domain.User{ID: 7, Email: "john@example.com", Roles: []domain.Role{domain.RoleAdmin}}, nil).Once()

	err := suite.run("roles", "list", "john@example.com")

	suite.Nil(err)
	suite.Equal("john@example.com: admin\n", suite.out.String())
}

func (suite *commandsTestSuite) Test_GivenWrongArguments_WhenRun_ThenErrUsageAndNothingIsDone() {
	cases := [][]string{
		{},
		{"users"},
		{"roles"},
		{"roles", "promote", "john@example.com", "admin"},
		{"roles", "grant", "john@example.com"},
		{"roles", "grant", "john@example.com", "admin", "support"},
		{"roles", "revoke", "john@example.com"},
		{"roles", "list"},
		{"roles", "list", "john@example.com", "admin"},
	}

	for _, args := range cases {
		err := suite.run(args...)

		suite.ErrorIs(err, ErrUsage, "%v", args)
		suite.Empty(suite.out.String(), "%v", args)
	}
	suite.userRepo.AssertNotCalled(suite.T(), "FindByEmail", mock.Anything, mock.Anything)
}

func (suite *commandsTestSuite) Test_GivenAFailingUsecase_WhenRun_ThenItsErrorAndNoOutput() {
	suite.userRepo.On("FindByEmail", suite.ctx, "nobody@example.com").Return(nil, domain.ErrUserNotFound)

	for _, args := range [][]string{
		{"roles", "grant", "nobody@example.com", "admin"},
		{"roles", "revoke", "nobody@example.com", "admin"},
		{"roles", "list", "nobody@example.com"},
	} {
		err := suite.run(args...)

		suite.ErrorIs(err, domain.ErrUserNotFound, "%v", args)
		suite.False(errors.Is(err, ErrUsage), "%v: not a usage error", args)
		suite.Empty(suite.out.String(), "%v", args)
	}
}

func (suite *commandsTestSuite) Test_GivenAnUnknownRole_WhenGrant_ThenErrInvalidRole() {
	err := suite.run("roles", "grant", "john@example.com", "root")

	suite.ErrorIs(err, domain.ErrInvalidRole)
}

func (suite *commandsTestSuite) Test_GivenTheKnownRoles_WhenUsage_ThenItListsThem() {
	usage := Usage()

	for _, sub := range []string{"roles grant", "roles revoke", "roles list"} {
		suite.Contains(usage, sub)
	}
	suite.Contains(usage, "roles: admin")
}
