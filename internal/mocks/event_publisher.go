package mocks

import (
	"context"

	"github.com/stretchr/testify/mock"
	"github.com/tiagocosta/shipwave-example/internal/domain"
)

var _ domain.EventPublisher = (*EventPublisherMock)(nil)

type EventPublisherMock struct {
	mock.Mock
}

func (m *EventPublisherMock) Publish(ctx context.Context, events ...domain.Event) error {
	args := m.Called(ctx, events)
	return args.Error(0)
}
