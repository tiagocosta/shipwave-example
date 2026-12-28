package mocks

import (
	"context"

	"github.com/stretchr/testify/mock"
	"github.com/tiagocosta/shipwave-example/internal/domain"
)

var _ domain.Cache = (*CacheMock)(nil)

type CacheMock struct {
	mock.Mock
}

func (m *CacheMock) Has(ctx context.Context, key string) (bool, error) {
	args := m.Called(ctx, key)
	return args.Bool(0), args.Error(1)
}

func (m *CacheMock) Get(ctx context.Context, key string) (any, error) {
	args := m.Called(ctx, key)
	return args.Get(0), args.Error(1)
}

func (m *CacheMock) Set(ctx context.Context, key string, value any, ttl ...int) error {
	args := m.Called(ctx, key, value, ttl)
	return args.Error(0)
}

func (m *CacheMock) Forget(ctx context.Context, key string) error {
	args := m.Called(ctx, key)
	return args.Error(0)
}

func (m *CacheMock) EmptyByMatch(ctx context.Context, key string) error {
	args := m.Called(ctx, key)
	return args.Error(0)
}

func (m *CacheMock) Empty(ctx context.Context) error {
	args := m.Called(ctx)
	return args.Error(0)
}

func (m *CacheMock) GetBytes(ctx context.Context, key string) ([]byte, error) {
	args := m.Called(ctx, key)
	b, _ := args.Get(0).([]byte)
	return b, args.Error(1)
}

func (m *CacheMock) Ping(ctx context.Context) error {
	args := m.Called(ctx)
	return args.Error(0)
}
