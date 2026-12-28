package mocks

import (
	"context"

	"github.com/google/uuid"
	"github.com/stretchr/testify/mock"
	"github.com/tiagocosta/shipwave-example/internal/domain"
)

var _ domain.TokenManager = (*TokenManagerMock)(nil)

type TokenManagerMock struct {
	mock.Mock
}

func (m *TokenManagerMock) IssueTokenPair(ctx context.Context, userID uint, meta domain.SessionMetadata) (*domain.TokenPair, error) {
	args := m.Called(ctx, userID, meta)

	var pair *domain.TokenPair
	if args.Get(0) != nil {
		pair = args.Get(0).(*domain.TokenPair)
	}

	return pair, args.Error(1)
}

func (m *TokenManagerMock) ValidateAccessToken(ctx context.Context, rawToken string) (*domain.Token, error) {
	args := m.Called(ctx, rawToken)

	var token *domain.Token
	if args.Get(0) != nil {
		token = args.Get(0).(*domain.Token)
	}

	return token, args.Error(1)
}

func (m *TokenManagerMock) ValidateRefreshToken(ctx context.Context, rawRefreshToken string) (*domain.Token, error) {
	args := m.Called(ctx, rawRefreshToken)

	var token *domain.Token
	if args.Get(0) != nil {
		token = args.Get(0).(*domain.Token)
	}

	return token, args.Error(1)
}

func (m *TokenManagerMock) RotateRefreshToken(ctx context.Context, rawRefreshToken string, meta domain.SessionMetadata) (*domain.TokenPair, error) {
	args := m.Called(ctx, rawRefreshToken, meta)

	var pair *domain.TokenPair
	if args.Get(0) != nil {
		pair = args.Get(0).(*domain.TokenPair)
	}

	return pair, args.Error(1)
}

func (m *TokenManagerMock) RevokeSession(ctx context.Context, rawAccessToken string) error {
	args := m.Called(ctx, rawAccessToken)
	return args.Error(0)
}

func (m *TokenManagerMock) RevokeSessionByID(ctx context.Context, userID uint, sessionID uuid.UUID) error {
	args := m.Called(ctx, userID, sessionID)
	return args.Error(0)
}

func (m *TokenManagerMock) RevokeOtherSessions(ctx context.Context, userID uint, exceptSessionID uuid.UUID) error {
	args := m.Called(ctx, userID, exceptSessionID)
	return args.Error(0)
}

func (m *TokenManagerMock) ListActiveSessions(ctx context.Context, userID uint, currentSessionID uuid.UUID) ([]domain.ActiveSession, error) {
	args := m.Called(ctx, userID, currentSessionID)

	var sessions []domain.ActiveSession
	if args.Get(0) != nil {
		sessions = args.Get(0).([]domain.ActiveSession)
	}

	return sessions, args.Error(1)
}
