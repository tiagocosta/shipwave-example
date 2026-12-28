package auth

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/tiagocosta/shipwave-example/internal/domain"
)

type OpaqueTokenManager struct {
	transactor      domain.Transactor
	tokenRepo       domain.TokenRepository
	tokenGenerator  domain.TokenGenerator
	refreshTokenTTL time.Duration
	accessTokenTTL  time.Duration
}

func NewOpaqueTokenManager(
	transactor domain.Transactor,
	tokenRepo domain.TokenRepository,
	tokenGenerator domain.TokenGenerator,
	refreshTokenTTL time.Duration,
	accessTokenTTL time.Duration,
) *OpaqueTokenManager {
	return &OpaqueTokenManager{
		transactor:      transactor,
		tokenRepo:       tokenRepo,
		tokenGenerator:  tokenGenerator,
		refreshTokenTTL: refreshTokenTTL,
		accessTokenTTL:  accessTokenTTL,
	}
}

// IssueTokenPair creates a new session (SessionID) and issues the initial token pair (Login).
func (m *OpaqueTokenManager) IssueTokenPair(ctx context.Context, userID uint, meta domain.SessionMetadata) (*domain.TokenPair, error) {
	sessionID := uuid.New()

	var pair *domain.TokenPair
	err := m.transactor.WithinTransaction(ctx, func(ctx context.Context) error {
		var err error
		pair, err = m.issuePairForSession(ctx, userID, sessionID, meta)
		return err
	})
	if err != nil {
		return nil, err
	}

	return pair, nil
}

func (m *OpaqueTokenManager) issuePairForSession(
	ctx context.Context,
	userID uint,
	sessionID uuid.UUID,
	meta domain.SessionMetadata,
) (*domain.TokenPair, error) {
	// 1. Creates the Refresh Token (long-lived, e.g. 7 days)
	rawRefresh, hashRefresh, err := m.tokenGenerator.Generate()
	if err != nil {
		return nil, err
	}

	refreshToken := domain.NewRefreshToken(sessionID, userID, hashRefresh, m.refreshTokenTTL, meta)
	if err := m.tokenRepo.Create(ctx, refreshToken); err != nil {
		return nil, err
	}

	// 2. Creates the Access Token linked to the Refresh Token and the same session (short-lived, e.g. 15 min)
	rawAccess, hashAccess, err := m.tokenGenerator.Generate()
	if err != nil {
		return nil, err
	}

	accessToken := domain.NewAccessToken(sessionID, &refreshToken.ID, userID, hashAccess, m.accessTokenTTL, meta)
	if err := m.tokenRepo.Create(ctx, accessToken); err != nil {
		return nil, err
	}

	return domain.NewTokenPair(rawAccess, rawRefresh, m.accessTokenTTL), nil
}

// ValidateAccessToken checks the hash, the purpose ("auth") and the validity (expiration/revocation).
func (m *OpaqueTokenManager) ValidateAccessToken(ctx context.Context, rawToken string) (*domain.Token, error) {
	tokenHash := m.tokenGenerator.Hash(rawToken)

	token, err := m.tokenRepo.FindByHashAndPurpose(ctx, tokenHash, domain.TokenPurposeAuth)
	if err != nil {
		return nil, err
	}

	if err := token.IsValid(); err != nil {
		return nil, err
	}

	return token, nil
}

func (m *OpaqueTokenManager) ValidateRefreshToken(ctx context.Context, rawRefreshToken string) (*domain.Token, error) {
	tokenHash := m.tokenGenerator.Hash(rawRefreshToken)

	token, err := m.tokenRepo.FindByHashAndPurpose(ctx, tokenHash, domain.TokenPurposeRefresh)
	if err != nil {
		return nil, err
	}

	// Protection against replay attacks (reuse of an already rotated token):
	// someone holds a stolen copy, so every session of the user is ended
	if token.RevokedAt != nil {
		if err := m.revokeEverySession(ctx, token.UserID); err != nil {
			return nil, err
		}
		return nil, domain.ErrTokenRevoked
	}

	if err := token.IsValid(); err != nil {
		return nil, err
	}

	return token, nil
}

// RotateRefreshToken validates the refresh token, detects reuse attempts and issues a new pair keeping the SessionID.
func (m *OpaqueTokenManager) RotateRefreshToken(ctx context.Context, rawRefreshToken string, meta domain.SessionMetadata) (*domain.TokenPair, error) {
	token, err := m.ValidateRefreshToken(ctx, rawRefreshToken)
	if err != nil {
		return nil, err
	}

	// Ensures a valid SessionID even for legacy tokens without a SessionID
	sessionID := uuid.New()
	if token.SessionID != nil {
		sessionID = *token.SessionID
	}

	// Revoking the old refresh token and issuing the new pair happen together:
	// a failure in between must not leave the device without a valid token
	var pair *domain.TokenPair
	err = m.transactor.WithinTransaction(ctx, func(ctx context.Context) error {
		// Revokes the current refresh token (single use)
		token.Revoke()
		if err := m.tokenRepo.Update(ctx, token); err != nil {
			return err
		}

		// Issues the new pair keeping the device's SessionID
		pair, err = m.issuePairForSession(ctx, token.UserID, sessionID, meta)
		return err
	})
	if err != nil {
		return nil, err
	}

	return pair, nil
}

// revokeEverySession ends all the user's sessions, access and refresh tokens.
func (m *OpaqueTokenManager) revokeEverySession(ctx context.Context, userID uint) error {
	return m.transactor.WithinTransaction(ctx, func(ctx context.Context) error {
		if err := m.tokenRepo.RevokeAllByUserIDAndPurpose(ctx, userID, domain.TokenPurposeAuth); err != nil {
			return err
		}
		return m.tokenRepo.RevokeAllByUserIDAndPurpose(ctx, userID, domain.TokenPurposeRefresh)
	})
}

// RevokeSession invalidates the current session from the access token (logout of the current device).
func (m *OpaqueTokenManager) RevokeSession(ctx context.Context, rawAccessToken string) error {
	tokenHash := m.tokenGenerator.Hash(rawAccessToken)

	accessToken, err := m.tokenRepo.FindByHashAndPurpose(ctx, tokenHash, domain.TokenPurposeAuth)
	if err != nil {
		return err
	}

	// If the token has a SessionID, revokes the whole session (linked access + refresh tokens)
	if accessToken.SessionID != nil {
		return m.tokenRepo.RevokeBySessionID(ctx, accessToken.UserID, *accessToken.SessionID)
	}

	// Fallback for legacy tokens without a SessionID
	accessToken.Revoke()
	if err := m.tokenRepo.Update(ctx, accessToken); err != nil {
		return err
	}

	if accessToken.ParentID != nil {
		if parent, err := m.tokenRepo.FindByID(ctx, *accessToken.ParentID); err == nil && parent.RevokedAt == nil {
			parent.Revoke()
			_ = m.tokenRepo.Update(ctx, parent)
		}
	}

	return nil
}

// ListActiveSessions returns all the user's active sessions, flagging the current one.
func (m *OpaqueTokenManager) ListActiveSessions(ctx context.Context, userID uint, currentSessionID uuid.UUID) ([]domain.ActiveSession, error) {
	tokens, err := m.tokenRepo.FindActiveSessionsByUserID(ctx, userID)
	if err != nil {
		return nil, err
	}

	sessions := make([]domain.ActiveSession, 0, len(tokens))
	for _, t := range tokens {
		if session, ok := t.ToActiveSession(currentSessionID); ok {
			sessions = append(sessions, session)
		}
	}

	return sessions, nil
}

// RevokeSessionByID revokes a specific session by its SessionID (e.g. removing a remote device).
func (m *OpaqueTokenManager) RevokeSessionByID(ctx context.Context, userID uint, sessionID uuid.UUID) error {
	return m.tokenRepo.RevokeBySessionID(ctx, userID, sessionID)
}

// RevokeOtherSessions ends all the user's other sessions, keeping only the current session active.
func (m *OpaqueTokenManager) RevokeOtherSessions(ctx context.Context, userID uint, exceptSessionID uuid.UUID) error {
	return m.tokenRepo.RevokeOtherSessions(ctx, userID, exceptSessionID)
}
