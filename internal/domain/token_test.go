package domain

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/suite"
)

type tokenTestSuite struct {
	suite.Suite
}

func TestTokenTestSuite(t *testing.T) {
	suite.Run(t, new(tokenTestSuite))
}

func (suite *tokenTestSuite) SetupSuite() {
}

func (suite *tokenTestSuite) Test_GivenValidParams_WhenCreateNewAccesToken_ThenReturnToken() {
	expectedSessionID, _ := uuid.NewV7()
	expectedParentID := uint(1)
	expectedUserID := uint(1)
	expectedTokenHash := "token_hash"
	expectedTokenTTL := time.Minute * 5
	expectedPurpose := TokenPurposeAuth

	refreshToken := &Token{
		ID:        1,
		SessionID: &expectedSessionID,
		UserID:    1,
	}

	meta := NewSessionMetadata("Mozilla/5.0 (X11; Linux x86_64)", "192.168.1.10")

	actualToken := NewAccessToken(*refreshToken.SessionID, &refreshToken.ID, refreshToken.UserID, expectedTokenHash, expectedTokenTTL, meta)

	suite.NotNil(actualToken.ParentID)
	suite.Equal(expectedParentID, *actualToken.ParentID)
	suite.NotNil(actualToken.SessionID)
	suite.Equal(expectedSessionID, *actualToken.SessionID)
	suite.Equal(expectedUserID, actualToken.UserID)
	suite.Equal(expectedTokenHash, actualToken.TokenHash)
	suite.Nil(actualToken.RevokedAt)
	suite.NotNil(actualToken.CreatedAt)
	suite.Greater(actualToken.ExpiresAt, time.Now())
	suite.Equal(expectedPurpose, actualToken.Purpose)
}

func (suite *tokenTestSuite) Test_GivenValidParams_WhenCreateRefreshToken_ThenReturnToken() {
	expectedSessionID, _ := uuid.NewV7()
	var expectedParentID *uint = nil
	expectedUserID := uint(1)
	expectedTokenHash := "token_hash"
	expectedTokenTTL := time.Minute * 5
	expectedPurpose := TokenPurposeRefresh

	meta := NewSessionMetadata("Mozilla/5.0 (X11; Linux x86_64)", "192.168.1.10")
	actualToken := NewRefreshToken(expectedSessionID, expectedUserID, expectedTokenHash, expectedTokenTTL, meta)

	suite.Nil(actualToken.ParentID)
	suite.Equal(expectedParentID, actualToken.ParentID)
	suite.Equal(expectedSessionID, *actualToken.SessionID)
	suite.Equal(expectedUserID, actualToken.UserID)
	suite.Equal(expectedTokenHash, actualToken.TokenHash)
	suite.Nil(actualToken.RevokedAt)
	suite.NotNil(actualToken.CreatedAt)
	suite.Greater(actualToken.ExpiresAt, time.Now())
	suite.Equal(expectedPurpose, actualToken.Purpose)
}

func (suite *tokenTestSuite) Test_GivenValidParams_WhenCreateActivationToken_ThenReturnToken() {
	var expectedParentID *uint = nil
	expectedUserID := uint(1)
	expectedTokenHash := "token_hash"
	expectedTokenTTL := time.Minute * 5
	expectedPurpose := TokenPurposeActivation

	actualToken := NewActivationToken(expectedUserID, expectedTokenHash, expectedTokenTTL)

	suite.Nil(actualToken.ParentID)
	suite.Equal(expectedParentID, actualToken.ParentID)
	suite.Equal(expectedUserID, actualToken.UserID)
	suite.Equal(expectedTokenHash, actualToken.TokenHash)
	suite.Nil(actualToken.RevokedAt)
	suite.NotNil(actualToken.CreatedAt)
	suite.Greater(actualToken.ExpiresAt, time.Now())
	suite.Equal(expectedPurpose, actualToken.Purpose)
}

func (suite *tokenTestSuite) Test_GivenValidParams_WhenCreatePasswordResetToken_ThenReturnToken() {
	var expectedParentID *uint = nil
	expectedUserID := uint(1)
	expectedTokenHash := "token_hash"
	expectedTokenTTL := time.Minute * 5
	expectedPurpose := TokenPurposePasswordReset

	actualToken := NewPasswordResetToken(expectedUserID, expectedTokenHash, expectedTokenTTL)

	suite.Nil(actualToken.ParentID)
	suite.Equal(expectedParentID, actualToken.ParentID)
	suite.Equal(expectedUserID, actualToken.UserID)
	suite.Equal(expectedTokenHash, actualToken.TokenHash)
	suite.Nil(actualToken.RevokedAt)
	suite.NotNil(actualToken.CreatedAt)
	suite.Greater(actualToken.ExpiresAt, time.Now())
	suite.Equal(expectedPurpose, actualToken.Purpose)
}

func (suite *tokenTestSuite) Test_GivenValidToken_WhenCallIsValid_ThenReturnNoError() {
	tokenHash := "token_hash"
	tokenTTL := time.Minute
	sessionID, _ := uuid.NewV7()

	refreshToken := &Token{
		ID:        1,
		SessionID: &sessionID,
		UserID:    1,
	}

	meta := NewSessionMetadata("Mozilla/5.0 (X11; Linux x86_64)", "192.168.1.10")
	token := NewAccessToken(*refreshToken.SessionID, &refreshToken.ID, refreshToken.UserID, tokenHash, tokenTTL, meta)

	err := token.IsValid()
	suite.Nil(err)
}

func (suite *tokenTestSuite) Test_GivenValidToken_WhenCallRevoke_ThenReturnRevokedToken() {
	tokenHash := "token_hash"
	tokenTTL := time.Minute * 5
	sessionID, _ := uuid.NewV7()

	refreshToken := &Token{
		ID:        1,
		SessionID: &sessionID,
		UserID:    1,
	}

	meta := NewSessionMetadata("Mozilla/5.0 (X11; Linux x86_64)", "192.168.1.10")
	token := NewAccessToken(*refreshToken.SessionID, &refreshToken.ID, refreshToken.UserID, tokenHash, tokenTTL, meta)
	err := token.IsValid()
	suite.Nil(err)

	token.Revoke()
	err = token.IsValid()
	suite.NotNil(err)
	suite.Equal(ErrTokenRevoked.Error(), err.Error())
	suite.NotNil(token.RevokedAt)
}

func (suite *tokenTestSuite) Test_GivenExpiredToken_WhenCallIsValid_ThenReturnError() {
	tokenHash := "token_hash"
	tokenTTL := time.Minute
	sessionID, _ := uuid.NewV7()

	refreshToken := &Token{
		ID:        1,
		SessionID: &sessionID,
		UserID:    1,
	}

	meta := NewSessionMetadata("Mozilla/5.0 (X11; Linux x86_64)", "192.168.1.10")
	token := NewAccessToken(*refreshToken.SessionID, &refreshToken.ID, refreshToken.UserID, tokenHash, tokenTTL, meta)

	err := token.IsValid()
	suite.Nil(err)

	token.ExpiresAt = time.Now().Add(-tokenTTL)
	err = token.IsValid()
	suite.NotNil(err)
	suite.Equal(ErrTokenExpired.Error(), err.Error())
}
