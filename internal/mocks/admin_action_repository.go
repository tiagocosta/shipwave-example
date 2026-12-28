package mocks

import (
	"context"

	"github.com/stretchr/testify/mock"
	"github.com/tiagocosta/shipwave-example/internal/domain"
)

var _ domain.AdminActionRepository = (*AdminActionRepositoryMock)(nil)

type AdminActionRepositoryMock struct {
	mock.Mock
}

func (m *AdminActionRepositoryMock) Create(ctx context.Context, action *domain.AdminAction) error {
	args := m.Called(ctx, action)

	return args.Error(0)
}

func (m *AdminActionRepositoryMock) FindAll(ctx context.Context, filter domain.AdminActionFilter, params domain.PaginationParams) (*domain.PaginatedResult[domain.AdminAction], error) {
	args := m.Called(ctx, filter, params)

	var result *domain.PaginatedResult[domain.AdminAction]
	if args.Get(0) != nil {
		result = args.Get(0).(*domain.PaginatedResult[domain.AdminAction])
	}

	return result, args.Error(1)
}
