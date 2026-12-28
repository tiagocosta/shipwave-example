package mocks

import (
	"context"

	"github.com/stretchr/testify/mock"
	"github.com/tiagocosta/shipwave-example/internal/domain"
)

var _ domain.AttemptLimiter = (*AttemptLimiterMock)(nil)

type AttemptLimiterMock struct {
	mock.Mock
}

func (m *AttemptLimiterMock) Attempt(ctx context.Context, key string) error {
	args := m.Called(ctx, key)
	return args.Error(0)
}

func (m *AttemptLimiterMock) Reset(ctx context.Context, key string) {
	m.Called(ctx, key)
}

// AllowingAttempts returns a limiter that lets every attempt through and
// accepts any reset: for tests that are not about attempt limits.
func AllowingAttempts() *AttemptLimiterMock {
	m := new(AttemptLimiterMock)
	m.On("Attempt", mock.Anything, mock.Anything).Return(nil)
	m.On("Reset", mock.Anything, mock.Anything).Return()
	return m
}
