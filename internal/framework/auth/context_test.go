package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave-example/internal/domain"
)

type contextTestSuite struct {
	suite.Suite
}

func TestContextTestSuite(t *testing.T) {
	suite.Run(t, new(contextTestSuite))
}

func (suite *contextTestSuite) Test_GivenAnAuthentication_WhenGetFromContext_ThenReturnsIt() {
	sessionID := uuid.New()
	ctx := WithAuthentication(context.Background(), &domain.User{ID: 1}, "access-token", &sessionID)

	user, err := GetAuthenticatedUser(ctx)
	suite.Require().NoError(err)
	suite.Equal(uint(1), user.ID)

	token, err := GetAuthenticatedToken(ctx)
	suite.Require().NoError(err)
	suite.Equal("access-token", token)

	gotSession, err := GetAuthenticatedSessionID(ctx)
	suite.Require().NoError(err)
	suite.Equal(sessionID, gotSession)
}

func (suite *contextTestSuite) Test_GivenNoAuthentication_WhenGetFromContext_ThenErrUnauthorized() {
	ctx := context.Background()

	_, err := GetAuthenticatedUser(ctx)
	suite.ErrorIs(err, domain.ErrUnauthorized)

	_, err = GetAuthenticatedSessionID(ctx)
	suite.ErrorIs(err, domain.ErrUnauthorized)

	_, err = GetAuthenticatedToken(ctx)
	suite.ErrorIs(err, domain.ErrUnauthorized)
}

// A token without a session (such as one issued before sessions existed)
// authenticates the user, with no session in the context.
func (suite *contextTestSuite) Test_GivenNoSession_WhenGetFromContext_ThenOnlyTheSessionIsMissing() {
	ctx := WithAuthentication(context.Background(), &domain.User{ID: 1}, "access-token", nil)

	_, err := GetAuthenticatedUser(ctx)
	suite.NoError(err)
	_, err = GetAuthenticatedSessionID(ctx)
	suite.ErrorIs(err, domain.ErrUnauthorized)

	nilSession := uuid.Nil
	_, err = GetAuthenticatedSessionID(WithAuthentication(ctx, &domain.User{ID: 1}, "access-token", &nilSession))
	suite.ErrorIs(err, domain.ErrUnauthorized)
}

func (suite *contextTestSuite) Test_GivenAnEmptyUserOrToken_WhenGetFromContext_ThenErrUnauthorized() {
	sessionID := uuid.New()

	_, err := GetAuthenticatedUser(WithAuthentication(context.Background(), nil, "access-token", &sessionID))
	suite.ErrorIs(err, domain.ErrUnauthorized)

	_, err = GetAuthenticatedToken(WithAuthentication(context.Background(), &domain.User{ID: 1}, "", &sessionID))
	suite.ErrorIs(err, domain.ErrUnauthorized)
}

// Only this package can write the authentication in the context: a value set
// under a look-alike key is not taken as an authenticated user.
func (suite *contextTestSuite) Test_GivenAForeignContextValue_WhenGetFromContext_ThenErrUnauthorized() {
	type foreignKey int
	ctx := context.WithValue(context.Background(), foreignKey(0), &domain.User{ID: 1})

	_, err := GetAuthenticatedUser(ctx)

	suite.ErrorIs(err, domain.ErrUnauthorized)
}

func (suite *contextTestSuite) Test_GivenTheErrorsOfATokenValidation_WhenIsInvalidAuthentication_ThenOnlyTheClientOnesAre() {
	for _, err := range []error{
		domain.ErrTokenNotFound,
		domain.ErrTokenExpired,
		domain.ErrTokenRevoked,
		domain.ErrUserNotFound,
		fmt.Errorf("validate: %w", domain.ErrTokenExpired),
	} {
		suite.True(IsInvalidAuthentication(err), "%v", err)
	}
	for _, err := range []error{nil, errors.New("db down"), domain.ErrUserInactive} {
		suite.False(IsInvalidAuthentication(err), "%v", err)
	}
}

func (suite *contextTestSuite) Test_GivenAUserAndASession_WhenLogAttrs_ThenTheirIdsOnly() {
	sessionID := uuid.New()
	user := &domain.User{ID: 7, Email: "ana@example.com", FirstName: "Ana"}

	suite.Equal([]slog.Attr{slog.Any("user_id", uint(7)), slog.String("session_id", sessionID.String())},
		LogAttrs(user, &sessionID))
	suite.Equal([]slog.Attr{slog.Any("user_id", uint(7))}, LogAttrs(user, nil), "a token without a session")
}
