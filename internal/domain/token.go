package domain

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// The errors of a token that does not authenticate or authorize anything. They
// share their code and message: the client is not told which one it is.
var (
	ErrTokenNotFound = NewError(ErrInvalid, "INVALID_OR_EXPIRED_TOKEN", "the provided token is invalid or has expired")
	ErrTokenExpired  = NewError(ErrInvalid, "INVALID_OR_EXPIRED_TOKEN", "the provided token is invalid or has expired")
	ErrTokenRevoked  = NewError(ErrInvalid, "INVALID_OR_EXPIRED_TOKEN", "the provided token is invalid or has expired")
)

type TokenPurpose string

const (
	TokenPurposeAuth          TokenPurpose = "auth"
	TokenPurposeRefresh       TokenPurpose = "refresh"
	TokenPurposeActivation    TokenPurpose = "activation"
	TokenPurposePasswordReset TokenPurpose = "password_reset"
)

type TokenRepository interface {
	Create(ctx context.Context, token *Token) error
	FindByID(ctx context.Context, id uint) (*Token, error)
	FindByHash(ctx context.Context, tokenHash string) (*Token, error)
	FindByHashAndPurpose(ctx context.Context, tokenHash string, purpose TokenPurpose) (*Token, error)
	FindActiveSessionsByUserID(ctx context.Context, userID uint) ([]*Token, error)
	Update(ctx context.Context, token *Token) error
	RevokeBySessionID(ctx context.Context, userID uint, sessionID uuid.UUID) error
	RevokeAllByUserIDAndPurpose(ctx context.Context, userID uint, purpose TokenPurpose) error
	RevokeOtherSessions(ctx context.Context, userID uint, exceptSessionID uuid.UUID) error
	// DeleteExpiredBefore deletes at most limit of the tokens expired or
	// revoked before cutoff, and returns how many.
	DeleteExpiredBefore(ctx context.Context, cutoff time.Time, limit int) (int64, error)
}

type TokenManager interface {
	IssueTokenPair(ctx context.Context, userID uint, meta SessionMetadata) (*TokenPair, error)
	ValidateAccessToken(ctx context.Context, rawToken string) (*Token, error)
	ValidateRefreshToken(ctx context.Context, rawRefreshToken string) (*Token, error)
	RotateRefreshToken(ctx context.Context, rawRefreshToken string, meta SessionMetadata) (*TokenPair, error)
	RevokeSession(ctx context.Context, rawAccessToken string) error
	RevokeSessionByID(ctx context.Context, userID uint, sessionID uuid.UUID) error
	RevokeOtherSessions(ctx context.Context, userID uint, exceptSessionID uuid.UUID) error
	ListActiveSessions(ctx context.Context, userID uint, currentSessionID uuid.UUID) ([]ActiveSession, error)
}

type TokenPair struct {
	AccessToken  string
	RefreshToken string
	ExpiresIn    int64 // seconds until the access_token expires (e.g. 900)
}

type SessionMetadata struct {
	UserAgent string
	IPAddress string
}

type ActiveSession struct {
	SessionID  uuid.UUID
	UserAgent  string
	IPAddress  string
	IsCurrent  bool
	LastUsedAt *time.Time
	CreatedAt  time.Time
	ExpiresAt  time.Time
}

type Token struct {
	ID         uint
	SessionID  *uuid.UUID
	ParentID   *uint
	UserID     uint
	Purpose    TokenPurpose
	TokenHash  string
	UserAgent  string
	IPAddress  string
	LastUsedAt *time.Time
	ExpiresAt  time.Time
	RevokedAt  *time.Time
	CreatedAt  time.Time
}

func NewSessionMetadata(userAgent, ipAddress string) SessionMetadata {
	return SessionMetadata{
		UserAgent: userAgent,
		IPAddress: ipAddress,
	}
}

func newToken(sessionID *uuid.UUID, parentID *uint, userID uint, tokenHash string, ttl time.Duration, purpose TokenPurpose, meta *SessionMetadata) *Token {
	now := time.Now()
	token := &Token{
		SessionID: sessionID,
		ParentID:  parentID,
		UserID:    userID,
		Purpose:   purpose,
		TokenHash: tokenHash,
		CreatedAt: now,
		ExpiresAt: now.Add(ttl),
	}

	if meta != nil {
		token.UserAgent = meta.UserAgent
		token.IPAddress = meta.IPAddress
		token.LastUsedAt = &now
	}

	return token
}

func NewAccessToken(sessionID uuid.UUID, parentID *uint, userID uint, tokenHash string, ttl time.Duration, meta SessionMetadata) *Token {
	return newToken(&sessionID, parentID, userID, tokenHash, ttl, TokenPurposeAuth, &meta)
}

func NewRefreshToken(sessionID uuid.UUID, userID uint, tokenHash string, ttl time.Duration, meta SessionMetadata) *Token {
	return newToken(&sessionID, nil, userID, tokenHash, ttl, TokenPurposeRefresh, &meta)
}

func NewActivationToken(userID uint, tokenHash string, ttl time.Duration) *Token {
	return newToken(nil, nil, userID, tokenHash, ttl, TokenPurposeActivation, nil)
}

func NewPasswordResetToken(userID uint, tokenHash string, ttl time.Duration) *Token {
	return newToken(nil, nil, userID, tokenHash, ttl, TokenPurposePasswordReset, nil)
}

func NewTokenPair(accessToken, refreshToken string, accessTokenTTL time.Duration) *TokenPair {
	return &TokenPair{
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		ExpiresIn:    int64(accessTokenTTL.Seconds()),
	}
}

// IsValid encapsulates the business rules that define whether a session can still be used.
func (t *Token) IsValid() error {
	if t.RevokedAt != nil {
		return ErrTokenRevoked
	}
	if time.Now().After(t.ExpiresAt) {
		return ErrTokenExpired
	}
	return nil
}

// Revoke applies the business rule for logging out / invalidating the token.
func (t *Token) Revoke() {
	now := time.Now()
	t.RevokedAt = &now
}

func (t *Token) ToActiveSession(currentSessionID uuid.UUID) (ActiveSession, bool) {
	if t.SessionID == nil {
		return ActiveSession{}, false
	}

	return ActiveSession{
		SessionID:  *t.SessionID,
		UserAgent:  t.UserAgent,
		IPAddress:  t.IPAddress,
		IsCurrent:  *t.SessionID == currentSessionID,
		LastUsedAt: t.LastUsedAt,
		CreatedAt:  t.CreatedAt,
		ExpiresAt:  t.ExpiresAt,
	}, true
}
