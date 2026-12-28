package domain_test

import (
	"testing"

	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave-example/internal/domain"
)

type roleTestSuite struct {
	suite.Suite
}

func TestRoleTestSuite(t *testing.T) {
	suite.Run(t, new(roleTestSuite))
}

func (suite *roleTestSuite) Test_GivenAKnownRole_WhenParseRole_ThenReturnIt() {
	for _, s := range []string{"admin", " Admin ", "ADMIN"} {
		role, err := domain.ParseRole(s)

		suite.Nil(err, s)
		suite.Equal(domain.RoleAdmin, role, s)
	}
}

func (suite *roleTestSuite) Test_GivenAnyName_WhenNormalizeRole_ThenTrimmedAndLowercased() {
	suite.Equal(domain.RoleAdmin, domain.NormalizeRole(" Admin "))
	suite.Equal(domain.Role("legacy"), domain.NormalizeRole("LEGACY"), "an unknown role too")
	suite.Empty(domain.NormalizeRole("  "))
}

func (suite *roleTestSuite) Test_GivenAnUnknownRole_WhenParseRole_ThenErrInvalidRole() {
	for _, s := range []string{"", "root", "admins"} {
		role, err := domain.ParseRole(s)

		suite.ErrorIs(err, domain.ErrInvalidRole, s)
		suite.ErrorIs(err, domain.ErrInvalid, "%s: answered with 400", s)
		suite.Empty(role, s)
	}
}

func (suite *roleTestSuite) Test_GivenEveryKnownRole_WhenParseRole_ThenEachIsAccepted() {
	suite.NotEmpty(domain.KnownRoles)
	for _, known := range domain.KnownRoles {
		role, err := domain.ParseRole(string(known))

		suite.Nil(err, known)
		suite.Equal(known, role)
	}
}

func (suite *roleTestSuite) Test_GivenAUserWithoutRoles_WhenHasRole_ThenFalse() {
	for _, user := range []*domain.User{{}, {Roles: []domain.Role{}}} {
		suite.False(user.HasRole(domain.RoleAdmin))
		suite.False(user.HasAnyRole(domain.RoleAdmin, "support"))
		suite.False(user.HasAnyRole())
	}
}

func (suite *roleTestSuite) Test_GivenAUserWithRoles_WhenHasRole_ThenTrueOnlyForItsRoles() {
	user := &domain.User{Roles: []domain.Role{"support", domain.RoleAdmin}}

	suite.True(user.HasRole(domain.RoleAdmin))
	suite.True(user.HasRole("support"))
	suite.False(user.HasRole("billing"))
	suite.True(user.HasAnyRole("billing", domain.RoleAdmin))
	suite.False(user.HasAnyRole("billing", "editor"))
}

func (suite *roleTestSuite) Test_GivenAnAdmin_WhenRequireAdmin_ThenNil() {
	suite.Nil(domain.RequireAdmin(&domain.User{ID: 1, Roles: []domain.Role{"support", domain.RoleAdmin}}))
}

func (suite *roleTestSuite) Test_GivenANonAdminOrNoUser_WhenRequireAdmin_ThenErrAdminOnly() {
	for name, user := range map[string]*domain.User{
		"no user":     nil,
		"no roles":    {ID: 1},
		"other roles": {ID: 1, Roles: []domain.Role{"support"}},
		"cased name":  {ID: 1, Roles: []domain.Role{"Admin"}},
	} {
		err := domain.RequireAdmin(user)

		suite.ErrorIs(err, domain.ErrAdminOnly, name)
		suite.ErrorIs(err, domain.ErrForbidden, "%s: answered with 403", name)
	}
}
