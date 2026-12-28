package auth

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave-example/internal/mocks"
)

const (
	testRefreshTTL = 7 * 24 * time.Hour
	testAccessTTL  = 15 * time.Minute
)

type opaqueTokenManagerTestSuite struct {
	suite.Suite
	ctx            context.Context
	transactor     *mocks.TransactorMock
	tokenRepo      *mocks.TokenRepositoryMock
	tokenGenerator *mocks.TokenGeneratorMock
	meta           domain.SessionMetadata
}

func TestOpaqueTokenManagerTestSuite(t *testing.T) {
	suite.Run(t, new(opaqueTokenManagerTestSuite))
}

func (suite *opaqueTokenManagerTestSuite) SetupTest() {
	suite.ctx = context.Background()
	suite.transactor = new(mocks.TransactorMock)
	suite.transactor.On("WithinTransaction", mock.Anything).Return(nil)
	suite.tokenRepo = new(mocks.TokenRepositoryMock)
	suite.tokenGenerator = new(mocks.TokenGeneratorMock)
	suite.meta = domain.NewSessionMetadata("agent", "10.0.0.1")
}

func (suite *opaqueTokenManagerTestSuite) manager() *OpaqueTokenManager {
	return NewOpaqueTokenManager(suite.transactor, suite.tokenRepo, suite.tokenGenerator, testRefreshTTL, testAccessTTL)
}

// expectNewPair expects a refresh token (saved with id 10) and then an access
// token, both inside the transaction, and returns the saved tokens.
func (suite *opaqueTokenManagerTestSuite) expectNewPair() (refresh, access *domain.Token) {
	suite.tokenGenerator.On("Generate").Return("raw_refresh", "hash_refresh", nil).Once()
	suite.tokenGenerator.On("Generate").Return("raw_access", "hash_access", nil).Once()

	refresh, access = new(domain.Token), new(domain.Token)
	suite.tokenRepo.On("Create", mocks.InTransactionCtx, mock.MatchedBy(func(t *domain.Token) bool {
		return t.Purpose == domain.TokenPurposeRefresh
	})).Run(func(args mock.Arguments) {
		t := args.Get(1).(*domain.Token)
		t.ID = 10
		*refresh = *t
	}).Return(nil).Once()
	suite.tokenRepo.On("Create", mocks.InTransactionCtx, mock.MatchedBy(func(t *domain.Token) bool {
		return t.Purpose == domain.TokenPurposeAuth
	})).Run(func(args mock.Arguments) {
		*access = *args.Get(1).(*domain.Token)
	}).Return(nil).Once()

	return refresh, access
}

func (suite *opaqueTokenManagerTestSuite) Test_GivenUser_WhenIssueTokenPair_ThenSaveLinkedTokensOfOneNewSessionInOneTransaction() {
	refresh, access := suite.expectNewPair()

	pair, err := suite.manager().IssueTokenPair(suite.ctx, 7, suite.meta)

	suite.Require().Nil(err)
	suite.Equal(&domain.TokenPair{AccessToken: "raw_access", RefreshToken: "raw_refresh", ExpiresIn: 900}, pair)

	suite.Equal("hash_refresh", refresh.TokenHash, "only the hash is stored")
	suite.Equal("hash_access", access.TokenHash)
	suite.Equal(uint(7), refresh.UserID)
	suite.Equal(uint(7), access.UserID)
	suite.Require().NotNil(refresh.SessionID)
	suite.Equal(refresh.SessionID, access.SessionID, "both tokens belong to the same session")
	suite.Require().NotNil(access.ParentID)
	suite.Equal(uint(10), *access.ParentID, "the access token points to its refresh token")
	suite.Equal("agent", access.UserAgent)
	suite.WithinDuration(time.Now().Add(testRefreshTTL), refresh.ExpiresAt, time.Minute)
	suite.WithinDuration(time.Now().Add(testAccessTTL), access.ExpiresAt, time.Minute)
	suite.transactor.AssertNumberOfCalls(suite.T(), "WithinTransaction", 1)
}

func (suite *opaqueTokenManagerTestSuite) Test_GivenAccessTokenFailure_WhenIssueTokenPair_ThenReturnTheErrorFromTheTransaction() {
	createErr := errors.New("db down")
	suite.tokenGenerator.On("Generate").Return("raw", "hash", nil)
	suite.tokenRepo.On("Create", mocks.InTransactionCtx, mock.MatchedBy(func(t *domain.Token) bool {
		return t.Purpose == domain.TokenPurposeRefresh
	})).Return(nil).Once()
	suite.tokenRepo.On("Create", mocks.InTransactionCtx, mock.Anything).Return(createErr).Once()

	pair, err := suite.manager().IssueTokenPair(suite.ctx, 7, suite.meta)

	// returned from inside the transaction, so the refresh token is rolled back
	suite.Nil(pair)
	suite.ErrorIs(err, createErr)
}

func (suite *opaqueTokenManagerTestSuite) Test_GivenAccessTokens_WhenValidateAccessToken_ThenCheckTheAuthPurposeAndTheValidity() {
	suite.tokenGenerator.On("Hash", mock.Anything).Return("hash")
	valid := &domain.Token{UserID: 7, Purpose: domain.TokenPurposeAuth, ExpiresAt: time.Now().Add(time.Minute)}
	expired := &domain.Token{UserID: 7, Purpose: domain.TokenPurposeAuth, ExpiresAt: time.Now().Add(-time.Minute)}
	dbErr := errors.New("db down")

	cases := []struct {
		name     string
		token    *domain.Token
		repoErr  error
		expected error
	}{
		{"valid", valid, nil, nil},
		{"expired", expired, nil, domain.ErrTokenExpired},
		{"unknown", nil, domain.ErrTokenNotFound, domain.ErrTokenNotFound},
		{"database failure is not hidden", nil, dbErr, dbErr},
	}

	for _, tc := range cases {
		suite.Run(tc.name, func() {
			suite.tokenRepo = new(mocks.TokenRepositoryMock)
			suite.tokenRepo.On("FindByHashAndPurpose", suite.ctx, "hash", domain.TokenPurposeAuth).Return(tc.token, tc.repoErr).Once()

			got, err := suite.manager().ValidateAccessToken(suite.ctx, "raw")

			if tc.expected == nil {
				suite.Nil(err)
				suite.Same(tc.token, got)
				return
			}
			suite.Nil(got)
			suite.ErrorIs(err, tc.expected)
		})
	}
}

// A revoked refresh token being used again means a copy was stolen: one of
// the two holders is an attacker, so every session of the user is ended.
func (suite *opaqueTokenManagerTestSuite) Test_GivenReusedRefreshToken_WhenValidateRefreshToken_ThenRevokeEverySessionInOneTransaction() {
	suite.tokenGenerator.On("Hash", "raw").Return("hash")
	reused := &domain.Token{UserID: 7, Purpose: domain.TokenPurposeRefresh, ExpiresAt: time.Now().Add(time.Hour)}
	reused.Revoke()
	suite.tokenRepo.On("FindByHashAndPurpose", suite.ctx, "hash", domain.TokenPurposeRefresh).Return(reused, nil).Once()
	suite.tokenRepo.On("RevokeAllByUserIDAndPurpose", mocks.InTransactionCtx, uint(7), domain.TokenPurposeAuth).Return(nil).Once()
	suite.tokenRepo.On("RevokeAllByUserIDAndPurpose", mocks.InTransactionCtx, uint(7), domain.TokenPurposeRefresh).Return(nil).Once()

	got, err := suite.manager().ValidateRefreshToken(suite.ctx, "raw")

	suite.Nil(got)
	suite.ErrorIs(err, domain.ErrTokenRevoked)
	suite.tokenRepo.AssertExpectations(suite.T())
}

func (suite *opaqueTokenManagerTestSuite) Test_GivenReusedRefreshTokenAndRevokeFailure_WhenValidateRefreshToken_ThenReturnTheFailure() {
	revokeErr := errors.New("db down")
	suite.tokenGenerator.On("Hash", "raw").Return("hash")
	reused := &domain.Token{UserID: 7, Purpose: domain.TokenPurposeRefresh, ExpiresAt: time.Now().Add(time.Hour)}
	reused.Revoke()
	suite.tokenRepo.On("FindByHashAndPurpose", suite.ctx, "hash", domain.TokenPurposeRefresh).Return(reused, nil).Once()
	suite.tokenRepo.On("RevokeAllByUserIDAndPurpose", mocks.InTransactionCtx, uint(7), domain.TokenPurposeAuth).Return(revokeErr).Once()

	_, err := suite.manager().ValidateRefreshToken(suite.ctx, "raw")

	// the sessions were not ended: that must not pass unnoticed
	suite.ErrorIs(err, revokeErr)
}

func (suite *opaqueTokenManagerTestSuite) Test_GivenValidRefreshToken_WhenRotate_ThenRevokeItAndIssueAPairOfTheSameSessionInOneTransaction() {
	sessionID := uuid.New()
	old := domain.NewRefreshToken(sessionID, 7, "hash_old", time.Hour, suite.meta)
	suite.tokenGenerator.On("Hash", "raw_old").Return("hash_old")
	suite.tokenRepo.On("FindByHashAndPurpose", suite.ctx, "hash_old", domain.TokenPurposeRefresh).Return(old, nil).Once()
	suite.tokenRepo.On("Update", mocks.InTransactionCtx, mock.MatchedBy(func(t *domain.Token) bool {
		return t.TokenHash == "hash_old" && t.RevokedAt != nil
	})).Return(nil).Once()
	refresh, access := suite.expectNewPair()

	pair, err := suite.manager().RotateRefreshToken(suite.ctx, "raw_old", suite.meta)

	suite.Require().Nil(err)
	suite.Equal("raw_refresh", pair.RefreshToken)
	suite.Equal(sessionID, *refresh.SessionID, "the device keeps its session")
	suite.Equal(sessionID, *access.SessionID)
	suite.tokenRepo.AssertExpectations(suite.T())
	suite.transactor.AssertNumberOfCalls(suite.T(), "WithinTransaction", 1)
}

func (suite *opaqueTokenManagerTestSuite) Test_GivenIssueFailure_WhenRotate_ThenReturnTheErrorFromTheTransaction() {
	createErr := errors.New("db down")
	old := domain.NewRefreshToken(uuid.New(), 7, "hash_old", time.Hour, suite.meta)
	suite.tokenGenerator.On("Hash", "raw_old").Return("hash_old")
	suite.tokenGenerator.On("Generate").Return("raw", "hash", nil)
	suite.tokenRepo.On("FindByHashAndPurpose", suite.ctx, "hash_old", domain.TokenPurposeRefresh).Return(old, nil).Once()
	suite.tokenRepo.On("Update", mocks.InTransactionCtx, mock.Anything).Return(nil).Once()
	suite.tokenRepo.On("Create", mocks.InTransactionCtx, mock.Anything).Return(createErr).Once()

	pair, err := suite.manager().RotateRefreshToken(suite.ctx, "raw_old", suite.meta)

	// returned from inside the transaction, so the old token is not revoked
	// and the device can try again
	suite.Nil(pair)
	suite.ErrorIs(err, createErr)
}

func (suite *opaqueTokenManagerTestSuite) Test_GivenAccessTokenWithSession_WhenRevokeSession_ThenRevokeTheWholeSession() {
	sessionID := uuid.New()
	suite.tokenGenerator.On("Hash", "raw").Return("hash")
	suite.tokenRepo.On("FindByHashAndPurpose", suite.ctx, "hash", domain.TokenPurposeAuth).
		Return(&domain.Token{UserID: 7, SessionID: &sessionID}, nil).Once()
	suite.tokenRepo.On("RevokeBySessionID", suite.ctx, uint(7), sessionID).Return(nil).Once()

	suite.Nil(suite.manager().RevokeSession(suite.ctx, "raw"))
	suite.tokenRepo.AssertExpectations(suite.T())
}

func (suite *opaqueTokenManagerTestSuite) Test_GivenLegacyAccessTokenWithoutSession_WhenRevokeSession_ThenRevokeItAndItsRefreshToken() {
	parentID := uint(10)
	access := &domain.Token{ID: 11, UserID: 7, ParentID: &parentID}
	parent := &domain.Token{ID: 10, UserID: 7}
	suite.tokenGenerator.On("Hash", "raw").Return("hash")
	suite.tokenRepo.On("FindByHashAndPurpose", suite.ctx, "hash", domain.TokenPurposeAuth).Return(access, nil).Once()
	suite.tokenRepo.On("FindByID", suite.ctx, parentID).Return(parent, nil).Once()
	suite.tokenRepo.On("Update", suite.ctx, mock.Anything).Return(nil).Twice()

	suite.Nil(suite.manager().RevokeSession(suite.ctx, "raw"))
	suite.NotNil(access.RevokedAt)
	suite.NotNil(parent.RevokedAt)
}
