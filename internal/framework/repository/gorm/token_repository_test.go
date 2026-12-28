package gormrepo

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave-example/internal/domain"
)

// These tests run on the test database (see databaseSuite).
type tokenRepositoryTestSuite struct {
	databaseSuite
	repo domain.TokenRepository
	// now is the time of the test, in whole seconds, as some databases store
	// times.
	now time.Time
	// user and other own the tokens.
	user, other uint
}

func TestTokenRepositoryTestSuite(t *testing.T) {
	suite.Run(t, &tokenRepositoryTestSuite{databaseSuite: databaseSuite{tables: []string{"tokens", "users"}}})
}

func (suite *tokenRepositoryTestSuite) SetupTest() {
	suite.databaseSuite.SetupTest()
	suite.repo = NewTokenRepository(suite.db)
	suite.now = time.Now().UTC().Truncate(time.Second)

	users := NewUserRepository(suite.db)
	for _, id := range []*uint{&suite.user, &suite.other} {
		user := newUser(uuid.NewString() + "@example.com")
		_, err := users.Create(suite.ctx, user)
		suite.Require().NoError(err)
		*id = user.ID
	}
}

// at gives a pointer to the time of the test moved by d.
func (suite *tokenRepositoryTestSuite) at(d time.Duration) *time.Time {
	t := suite.now.Add(d)
	return &t
}

// newToken gives an activation token of the user, not stored yet, valid for
// an hour; change gives it the fields of the test.
func (suite *tokenRepositoryTestSuite) newToken(change func(*domain.Token)) *domain.Token {
	token := &domain.Token{
		UserID:    suite.user,
		Purpose:   domain.TokenPurposeActivation,
		TokenHash: uuid.NewString(),
		ExpiresAt: suite.now.Add(time.Hour),
		CreatedAt: suite.now,
	}
	if change != nil {
		change(token)
	}
	return token
}

func (suite *tokenRepositoryTestSuite) createToken(change func(*domain.Token)) *domain.Token {
	token := suite.newToken(change)
	suite.Require().NoError(suite.repo.Create(suite.ctx, token))
	return token
}

// session gives the fields of a token of a session.
func session(id uuid.UUID, purpose domain.TokenPurpose, lastUsedAt *time.Time) func(*domain.Token) {
	return func(t *domain.Token) {
		t.SessionID = &id
		t.Purpose = purpose
		t.UserAgent = "Firefox"
		t.IPAddress = "203.0.113.7"
		t.LastUsedAt = lastUsedAt
	}
}

func (suite *tokenRepositoryTestSuite) find(id uint) *domain.Token {
	token, err := suite.repo.FindByID(suite.ctx, id)
	suite.Require().NoError(err)
	return token
}

func (suite *tokenRepositoryTestSuite) ids(tokens []*domain.Token) []uint {
	ids := make([]uint, 0, len(tokens))
	for _, token := range tokens {
		ids = append(ids, token.ID)
	}
	return ids
}

func (suite *tokenRepositoryTestSuite) Test_GivenATokenOfASession_WhenCreate_ThenItIsStoredWithItsID() {
	sessionID := uuid.New()
	refresh := suite.createToken(session(sessionID, domain.TokenPurposeRefresh, suite.at(0)))
	token := suite.newToken(session(sessionID, domain.TokenPurposeAuth, suite.at(0)))
	token.ParentID = &refresh.ID

	suite.Require().NoError(suite.repo.Create(suite.ctx, token))

	suite.NotZero(token.ID, "the token gets its id")
	stored := suite.find(token.ID)
	suite.Equal(&sessionID, stored.SessionID)
	suite.Equal(&refresh.ID, stored.ParentID)
	suite.Equal(suite.user, stored.UserID)
	suite.Equal(domain.TokenPurposeAuth, stored.Purpose)
	suite.Equal(token.TokenHash, stored.TokenHash)
	suite.Equal("Firefox", stored.UserAgent)
	suite.Equal("203.0.113.7", stored.IPAddress)
	suite.Require().NotNil(stored.LastUsedAt)
	suite.WithinDuration(suite.now, *stored.LastUsedAt, 0)
	suite.WithinDuration(suite.now.Add(time.Hour), stored.ExpiresAt, 0)
	suite.WithinDuration(suite.now, stored.CreatedAt, 0)
	suite.Nil(stored.RevokedAt)
}

func (suite *tokenRepositoryTestSuite) Test_GivenATokenWithoutSession_WhenCreate_ThenItsOptionalFieldsAreStoredEmpty() {
	token := suite.createToken(nil)

	stored := suite.find(token.ID)
	suite.Nil(stored.SessionID)
	suite.Nil(stored.ParentID)
	suite.Nil(stored.LastUsedAt)
	suite.Nil(stored.RevokedAt)
	suite.Empty(stored.UserAgent)
	suite.Empty(stored.IPAddress)
}

func (suite *tokenRepositoryTestSuite) Test_GivenATokenHashInUse_WhenCreate_ThenFail() {
	token := suite.createToken(nil)

	err := suite.repo.Create(suite.ctx, suite.newToken(func(t *domain.Token) { t.TokenHash = token.TokenHash }))

	suite.Error(err)
}

func (suite *tokenRepositoryTestSuite) Test_GivenNoTokenWithTheID_WhenFindByID_ThenErrTokenNotFound() {
	token := suite.createToken(nil)

	_, err := suite.repo.FindByID(suite.ctx, token.ID+1)

	suite.ErrorIs(err, domain.ErrTokenNotFound)
}

func (suite *tokenRepositoryTestSuite) Test_GivenTokens_WhenFindByHash_ThenGiveTheTokenWithIt() {
	suite.createToken(nil)
	token := suite.createToken(nil)

	found, err := suite.repo.FindByHash(suite.ctx, token.TokenHash)

	suite.Require().NoError(err)
	suite.Equal(token.ID, found.ID)
}

func (suite *tokenRepositoryTestSuite) Test_GivenNoTokenWithTheHash_WhenFindByHash_ThenErrTokenNotFound() {
	suite.createToken(nil)

	_, err := suite.repo.FindByHash(suite.ctx, "unknown")

	suite.ErrorIs(err, domain.ErrTokenNotFound)
}

func (suite *tokenRepositoryTestSuite) Test_GivenATokenOfThePurpose_WhenFindByHashAndPurpose_ThenGiveIt() {
	token := suite.createToken(nil)

	found, err := suite.repo.FindByHashAndPurpose(suite.ctx, token.TokenHash, domain.TokenPurposeActivation)

	suite.Require().NoError(err)
	suite.Equal(token.ID, found.ID)
}

func (suite *tokenRepositoryTestSuite) Test_GivenATokenOfAnotherPurpose_WhenFindByHashAndPurpose_ThenErrTokenNotFound() {
	token := suite.createToken(nil)

	_, err := suite.repo.FindByHashAndPurpose(suite.ctx, token.TokenHash, domain.TokenPurposePasswordReset)

	suite.ErrorIs(err, domain.ErrTokenNotFound, "an activation token does not reset a password")
}

func (suite *tokenRepositoryTestSuite) Test_GivenTokens_WhenFindActiveSessionsByUserID_ThenGiveTheUsableRefreshTokensOfTheUserLastUsedFirst() {
	older := suite.createToken(session(uuid.New(), domain.TokenPurposeRefresh, suite.at(-time.Hour)))
	recent := suite.createToken(session(uuid.New(), domain.TokenPurposeRefresh, suite.at(-time.Minute)))
	// used at the same time as recent, but created later
	newer := suite.createToken(func(t *domain.Token) {
		session(uuid.New(), domain.TokenPurposeRefresh, suite.at(-time.Minute))(t)
		t.CreatedAt = suite.now.Add(time.Second)
	})
	// not sessions to list
	suite.createToken(func(t *domain.Token) {
		session(uuid.New(), domain.TokenPurposeRefresh, suite.at(0))(t)
		t.RevokedAt = suite.at(-time.Second)
	})
	suite.createToken(func(t *domain.Token) {
		session(uuid.New(), domain.TokenPurposeRefresh, suite.at(0))(t)
		t.ExpiresAt = suite.now.Add(-time.Second)
	})
	suite.createToken(session(uuid.New(), domain.TokenPurposeAuth, suite.at(0)))
	suite.createToken(nil)
	suite.createToken(func(t *domain.Token) {
		session(uuid.New(), domain.TokenPurposeRefresh, suite.at(0))(t)
		t.UserID = suite.other
	})

	sessions, err := suite.repo.FindActiveSessionsByUserID(suite.ctx, suite.user)

	suite.Require().NoError(err)
	suite.Equal([]uint{newer.ID, recent.ID, older.ID}, suite.ids(sessions))
}

func (suite *tokenRepositoryTestSuite) Test_GivenNoActiveSession_WhenFindActiveSessionsByUserID_ThenGiveAnEmptyList() {
	sessions, err := suite.repo.FindActiveSessionsByUserID(suite.ctx, suite.user)

	suite.Require().NoError(err)
	suite.NotNil(sessions, "an empty list, not nil")
	suite.Empty(sessions)
}

func (suite *tokenRepositoryTestSuite) Test_GivenAChangedToken_WhenUpdate_ThenOnlyItsUseExpiryAndRevocationAreStored() {
	token := suite.createToken(session(uuid.New(), domain.TokenPurposeRefresh, suite.at(-time.Hour)))
	other := suite.createToken(session(uuid.New(), domain.TokenPurposeRefresh, suite.at(-time.Hour)))
	hash := token.TokenHash

	token.LastUsedAt = suite.at(0)
	token.ExpiresAt = suite.now.Add(2 * time.Hour)
	token.RevokedAt = suite.at(time.Minute)
	token.TokenHash = "changed"
	token.UserAgent = "changed"
	suite.Require().NoError(suite.repo.Update(suite.ctx, token))

	stored := suite.find(token.ID)
	suite.Require().NotNil(stored.LastUsedAt)
	suite.WithinDuration(suite.now, *stored.LastUsedAt, 0)
	suite.WithinDuration(suite.now.Add(2*time.Hour), stored.ExpiresAt, 0)
	suite.Require().NotNil(stored.RevokedAt)
	suite.WithinDuration(suite.now.Add(time.Minute), *stored.RevokedAt, 0)
	suite.Equal(hash, stored.TokenHash, "the hash of a token does not change")
	suite.Equal("Firefox", stored.UserAgent, "neither does its session")
	unchanged := suite.find(other.ID)
	suite.Nil(unchanged.RevokedAt, "the other tokens do not change")
	suite.WithinDuration(suite.now.Add(-time.Hour), *unchanged.LastUsedAt, 0)
}

func (suite *tokenRepositoryTestSuite) Test_GivenASession_WhenRevokeBySessionID_ThenRevokeAllItsTokensOnly() {
	sessionID := uuid.New()
	refresh := suite.createToken(session(sessionID, domain.TokenPurposeRefresh, suite.at(0)))
	access := suite.createToken(session(sessionID, domain.TokenPurposeAuth, suite.at(0)))
	other := suite.createToken(session(uuid.New(), domain.TokenPurposeRefresh, suite.at(0)))

	suite.Require().NoError(suite.repo.RevokeBySessionID(suite.ctx, suite.user, sessionID))

	for _, token := range []*domain.Token{refresh, access} {
		revokedAt := suite.find(token.ID).RevokedAt
		suite.Require().NotNil(revokedAt, token.Purpose)
		suite.WithinDuration(time.Now(), *revokedAt, 2*time.Second, token.Purpose)
	}
	suite.Nil(suite.find(other.ID).RevokedAt, "another session of the user")
}

func (suite *tokenRepositoryTestSuite) Test_GivenASessionOfAnotherUser_WhenRevokeBySessionID_ThenErrTokenNotFound() {
	sessionID := uuid.New()
	token := suite.createToken(func(t *domain.Token) {
		session(sessionID, domain.TokenPurposeRefresh, suite.at(0))(t)
		t.UserID = suite.other
	})

	err := suite.repo.RevokeBySessionID(suite.ctx, suite.user, sessionID)

	suite.ErrorIs(err, domain.ErrTokenNotFound)
	suite.Nil(suite.find(token.ID).RevokedAt, "a user does not end the session of another")
}

func (suite *tokenRepositoryTestSuite) Test_GivenARevokedSession_WhenRevokeBySessionID_ThenErrTokenNotFoundAndKeepWhenItWasRevoked() {
	sessionID := uuid.New()
	token := suite.createToken(func(t *domain.Token) {
		session(sessionID, domain.TokenPurposeRefresh, suite.at(0))(t)
		t.RevokedAt = suite.at(-time.Hour)
	})

	err := suite.repo.RevokeBySessionID(suite.ctx, suite.user, sessionID)

	suite.ErrorIs(err, domain.ErrTokenNotFound)
	suite.WithinDuration(suite.now.Add(-time.Hour), *suite.find(token.ID).RevokedAt, 0)
}

func (suite *tokenRepositoryTestSuite) Test_GivenTokens_WhenRevokeAllByUserIDAndPurpose_ThenRevokeTheTokensOfThePurposeOfTheUserOnly() {
	first := suite.createToken(nil)
	second := suite.createToken(nil)
	revoked := suite.createToken(func(t *domain.Token) { t.RevokedAt = suite.at(-time.Hour) })
	reset := suite.createToken(func(t *domain.Token) { t.Purpose = domain.TokenPurposePasswordReset })
	ofOther := suite.createToken(func(t *domain.Token) { t.UserID = suite.other })

	suite.Require().NoError(suite.repo.RevokeAllByUserIDAndPurpose(suite.ctx, suite.user, domain.TokenPurposeActivation))

	for _, token := range []*domain.Token{first, second} {
		revokedAt := suite.find(token.ID).RevokedAt
		suite.Require().NotNil(revokedAt)
		suite.WithinDuration(time.Now(), *revokedAt, 2*time.Second)
	}
	suite.WithinDuration(suite.now.Add(-time.Hour), *suite.find(revoked.ID).RevokedAt, 0, "keeps when it was revoked")
	suite.Nil(suite.find(reset.ID).RevokedAt, "another purpose")
	suite.Nil(suite.find(ofOther.ID).RevokedAt, "another user")
}

func (suite *tokenRepositoryTestSuite) Test_GivenSessions_WhenRevokeOtherSessions_ThenRevokeTheOtherSessionsOfTheUserOnly() {
	current := uuid.New()
	currentRefresh := suite.createToken(session(current, domain.TokenPurposeRefresh, suite.at(0)))
	currentAccess := suite.createToken(session(current, domain.TokenPurposeAuth, suite.at(0)))
	otherRefresh := suite.createToken(session(uuid.New(), domain.TokenPurposeRefresh, suite.at(0)))
	otherAccess := suite.createToken(session(uuid.New(), domain.TokenPurposeAuth, suite.at(0)))
	withoutSession := suite.createToken(nil)
	ofOther := suite.createToken(func(t *domain.Token) {
		session(uuid.New(), domain.TokenPurposeRefresh, suite.at(0))(t)
		t.UserID = suite.other
	})

	suite.Require().NoError(suite.repo.RevokeOtherSessions(suite.ctx, suite.user, current))

	for _, token := range []*domain.Token{otherRefresh, otherAccess} {
		suite.NotNil(suite.find(token.ID).RevokedAt, token.Purpose)
	}
	suite.Nil(suite.find(currentRefresh.ID).RevokedAt, "the current session")
	suite.Nil(suite.find(currentAccess.ID).RevokedAt, "the current session")
	suite.Nil(suite.find(withoutSession.ID).RevokedAt, "a token of no session")
	suite.Nil(suite.find(ofOther.ID).RevokedAt, "another user")
}

func (suite *tokenRepositoryTestSuite) Test_GivenACutoff_WhenDeleteExpiredBefore_ThenDeleteTheTokensExpiredOrRevokedBeforeIt() {
	cutoff := suite.now
	expired := suite.createToken(func(t *domain.Token) { t.ExpiresAt = cutoff.Add(-time.Second) })
	revoked := suite.createToken(func(t *domain.Token) { t.RevokedAt = suite.at(-time.Second) })
	valid := suite.createToken(nil)
	expiresAtCutoff := suite.createToken(func(t *domain.Token) { t.ExpiresAt = cutoff })
	revokedAfter := suite.createToken(func(t *domain.Token) { t.RevokedAt = suite.at(time.Second) })

	deleted, err := suite.repo.DeleteExpiredBefore(suite.ctx, cutoff, 10)

	suite.Require().NoError(err)
	suite.Equal(int64(2), deleted)
	for _, token := range []*domain.Token{expired, revoked} {
		_, err := suite.repo.FindByID(suite.ctx, token.ID)
		suite.ErrorIs(err, domain.ErrTokenNotFound)
	}
	for _, token := range []*domain.Token{valid, expiresAtCutoff, revokedAfter} {
		_, err := suite.repo.FindByID(suite.ctx, token.ID)
		suite.NoError(err)
	}
}

func (suite *tokenRepositoryTestSuite) Test_GivenMoreTokensToDeleteThanTheLimit_WhenDeleteExpiredBefore_ThenItDeletesOnlyTheLimit() {
	cutoff := suite.now
	for range 3 {
		suite.createToken(func(t *domain.Token) { t.ExpiresAt = cutoff.Add(-time.Second) })
		suite.createToken(func(t *domain.Token) { t.RevokedAt = suite.at(-time.Second) })
	}
	valid := suite.createToken(nil)

	first, err := suite.repo.DeleteExpiredBefore(suite.ctx, cutoff, 4)
	suite.Require().NoError(err)
	second, err := suite.repo.DeleteExpiredBefore(suite.ctx, cutoff, 4)
	suite.Require().NoError(err)
	third, err := suite.repo.DeleteExpiredBefore(suite.ctx, cutoff, 4)
	suite.Require().NoError(err)

	suite.Equal([]int64{4, 2, 0}, []int64{first, second, third})
	var left int64
	suite.Require().NoError(suite.db.Table("tokens").Count(&left).Error)
	suite.Equal(int64(1), left)
	_, err = suite.repo.FindByID(suite.ctx, valid.ID)
	suite.NoError(err)
}
