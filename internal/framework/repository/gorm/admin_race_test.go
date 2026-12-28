package gormrepo

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave-example/internal/usecase"
)

// adminRaceTestSuite runs the admin usecases on the test database, where two
// transactions really run at the same time (see databaseSuite).
type adminRaceTestSuite struct {
	databaseSuite
	users domain.UserRepository
}

func TestAdminRaceTestSuite(t *testing.T) {
	suite.Run(t, &adminRaceTestSuite{databaseSuite: databaseSuite{tables: []string{"admin_actions", "user_roles", "tokens", "users"}}})
}

func (suite *adminRaceTestSuite) SetupTest() {
	suite.databaseSuite.SetupTest()
	suite.users = NewUserRepository(suite.db)
}

func (suite *adminRaceTestSuite) admin(email string) *domain.User {
	user := newUser(email)
	user.Active = true
	_, err := suite.users.Create(suite.ctx, user)
	suite.Require().NoError(err)
	suite.Require().NoError(suite.users.GrantRole(suite.ctx, user.ID, domain.RoleAdmin))
	user.Roles = []domain.Role{domain.RoleAdmin}
	return user
}

// Without the lock, both would read the other as an admin, both demote, and
// the app would be left without an admin. Each round starts both at once.
func (suite *adminRaceTestSuite) Test_GivenTwoAdminsDemotingEachOtherAtOnce_WhenSetRoles_ThenOneAdminIsLeft() {
	setRoles := usecase.NewAdminSetRolesUsecase(NewTransactor(suite.db), suite.users, NewAdminActionRepository(suite.db), domain.NoEvents)

	for round := range 10 {
		suite.SetupTest()
		ann, bob := suite.admin("ann@example.com"), suite.admin("bob@example.com")

		start := make(chan struct{})
		errs := make([]error, 2)
		var wg sync.WaitGroup
		actors, targets := []*domain.User{ann, bob}, []*domain.User{bob, ann}
		for i := range actors {
			wg.Go(func() {
				<-start
				_, errs[i] = setRoles.Execute(suite.ctx, actors[i], targets[i].ID, []string{})
			})
		}
		close(start)
		wg.Wait()

		admins := 0
		for _, user := range []*domain.User{ann, bob} {
			stored, err := suite.users.FindById(suite.ctx, user.ID)
			suite.Require().NoError(err)
			if stored.HasRole(domain.RoleAdmin) {
				admins++
			}
		}
		suite.Require().Equal(1, admins, "round %d: errors %v", round, errs)
		suite.Require().ElementsMatch([]bool{true, false}, []bool{errs[0] == nil, errs[1] == nil}, "round %d: %v", round, errs)
		for _, err := range errs {
			if err != nil {
				suite.Require().ErrorIs(err, domain.ErrAdminOnly, "round %d: the second, demoted, is refused", round)
			}
		}
	}
}
