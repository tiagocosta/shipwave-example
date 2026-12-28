package servers

import (
	"context"
	"testing"

	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave-example/internal/framework/auth"
	"github.com/tiagocosta/shipwave-example/internal/framework/grpc/usersv1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type accountTestSuite struct {
	suite.Suite
	server *AccountServer
}

func TestAccountTestSuite(t *testing.T) {
	suite.Run(t, new(accountTestSuite))
}

func (suite *accountTestSuite) SetupTest() {
	suite.server = NewAccountServer()
}

func (suite *accountTestSuite) Test_GivenAnAuthenticatedUser_WhenGetMe_ThenReturnIt() {
	ctx := auth.WithAuthentication(context.Background(), ada(), "access-token", nil)

	res, err := suite.server.GetMe(ctx, &usersv1.GetMeRequest{})

	suite.Require().NoError(err)
	suite.Equal(uint64(7), res.GetId())
	suite.Equal("Ada", res.GetFirstName())
	suite.Equal("Lovelace", res.GetLastName())
	suite.Equal("ada@example.com", res.GetEmail())
	suite.True(res.GetActive())
}

// The auth policy of the gRPC server authenticates GetMe: a call that did not
// go through it has no user.
func (suite *accountTestSuite) Test_GivenNoAuthentication_WhenGetMe_ThenUnauthenticated() {
	_, err := suite.server.GetMe(context.Background(), &usersv1.GetMeRequest{})

	suite.Equal(codes.Unauthenticated, status.Code(err))
	suite.Equal("authentication required", status.Convert(err).Message())
}
