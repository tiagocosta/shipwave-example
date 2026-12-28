package mocks

import (
	"context"

	"github.com/stretchr/testify/mock"
	"github.com/tiagocosta/shipwave-example/internal/domain"
)

var _ domain.UserRepository = (*UserRepositoryMock)(nil)

type UserRepositoryMock struct {
	mock.Mock
}

func (m *UserRepositoryMock) FindAll(ctx context.Context, params domain.PaginationParams) (*domain.PaginatedResult[domain.User], error) {
	args := m.Called(ctx, params)

	var result *domain.PaginatedResult[domain.User]
	if args.Get(0) != nil {
		result = args.Get(0).(*domain.PaginatedResult[domain.User])
	}

	return result, args.Error(1)
}

func (m *UserRepositoryMock) FindById(ctx context.Context, id uint) (*domain.User, error) {
	args := m.Called(ctx, id)

	var user *domain.User
	if args.Get(0) != nil {
		user = args.Get(0).(*domain.User)
	}

	return user, args.Error(1)
}

func (m *UserRepositoryMock) FindByEmail(ctx context.Context, email string) (*domain.User, error) {
	args := m.Called(ctx, email)

	var user *domain.User
	if args.Get(0) != nil {
		user = args.Get(0).(*domain.User)
	}

	return user, args.Error(1)
}

func (m *UserRepositoryMock) Update(ctx context.Context, user *domain.User) error {
	args := m.Called(ctx, user)

	return args.Error(0)
}

func (m *UserRepositoryMock) Delete(ctx context.Context, id uint) error {
	args := m.Called(ctx, id)
	return args.Error(0)
}

func (m *UserRepositoryMock) Create(ctx context.Context, user *domain.User) (uint, error) {
	args := m.Called(ctx, user)

	return uint(args.Int(0)), args.Error(1)
}

func (m *UserRepositoryMock) GrantRole(ctx context.Context, userID uint, role domain.Role) error {
	args := m.Called(ctx, userID, role)

	return args.Error(0)
}

func (m *UserRepositoryMock) RevokeRole(ctx context.Context, userID uint, role domain.Role) error {
	args := m.Called(ctx, userID, role)

	return args.Error(0)
}

func (m *UserRepositoryMock) LockUsers(ctx context.Context, ids ...uint) error {
	args := m.Called(ctx, ids)

	return args.Error(0)
}
