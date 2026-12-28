package mocks

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/mock"
	"github.com/tiagocosta/shipwave-example/internal/domain"
)

var _ domain.TokenRepository = (*TokenRepositoryMock)(nil)

type TokenRepositoryMock struct {
	mock.Mock
}

func (m *TokenRepositoryMock) Create(ctx context.Context, token *domain.Token) error {
	args := m.Called(ctx, token)
	return args.Error(0)
}

func (m *TokenRepositoryMock) FindByID(ctx context.Context, id uint) (*domain.Token, error) {
	args := m.Called(ctx, id)

	var token *domain.Token
	if args.Get(0) != nil {
		token = args.Get(0).(*domain.Token)
	}

	return token, args.Error(1)
}

func (m *TokenRepositoryMock) FindByHash(ctx context.Context, tokenHash string) (*domain.Token, error) {
	args := m.Called(ctx, tokenHash)

	var token *domain.Token
	if args.Get(0) != nil {
		token = args.Get(0).(*domain.Token)
	}

	return token, args.Error(1)
}

func (m *TokenRepositoryMock) FindByHashAndPurpose(ctx context.Context, tokenHash string, purpose domain.TokenPurpose) (*domain.Token, error) {
	args := m.Called(ctx, tokenHash, purpose)

	var token *domain.Token
	if args.Get(0) != nil {
		token = args.Get(0).(*domain.Token)
	}

	return token, args.Error(1)
}

func (m *TokenRepositoryMock) FindActiveSessionsByUserID(ctx context.Context, userID uint) ([]*domain.Token, error) {
	args := m.Called(ctx, userID)

	var sessions []*domain.Token
	if args.Get(0) != nil {
		sessions = args.Get(0).([]*domain.Token)
	}

	return sessions, args.Error(1)
}

func (m *TokenRepositoryMock) Update(ctx context.Context, token *domain.Token) error {
	args := m.Called(ctx, token)
	return args.Error(0)
}

func (m *TokenRepositoryMock) RevokeBySessionID(ctx context.Context, userID uint, sessionID uuid.UUID) error {
	args := m.Called(ctx, userID, sessionID)
	return args.Error(0)
}

func (m *TokenRepositoryMock) RevokeAllByUserIDAndPurpose(ctx context.Context, userID uint, purpose domain.TokenPurpose) error {
	args := m.Called(ctx, userID, purpose)
	return args.Error(0)
}

func (m *TokenRepositoryMock) RevokeOtherSessions(ctx context.Context, userID uint, exceptSessionID uuid.UUID) error {
	args := m.Called(ctx, userID, exceptSessionID)
	return args.Error(0)
}

func (m *TokenRepositoryMock) DeleteExpiredBefore(ctx context.Context, cutoff time.Time, limit int) (int64, error) {
	args := m.Called(ctx, cutoff, limit)
	return int64(args.Int(0)), args.Error(1)
}
