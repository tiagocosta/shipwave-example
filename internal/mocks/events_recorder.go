package mocks

import (
	"context"
	"sync"

	"github.com/tiagocosta/shipwave-example/internal/domain"
)

var _ domain.EventPublisher = (*EventsRecorder)(nil)

// EventsRecorder is an EventPublisher that keeps the events it is given,
// with whether each was published inside the transaction of TransactorMock.
// Err, when set, is the error of every Publish.
type EventsRecorder struct {
	Err error

	mu     sync.Mutex
	events []domain.Event
	inTx   []bool
}

func (r *EventsRecorder) Publish(ctx context.Context, events ...domain.Event) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.Err != nil {
		return r.Err
	}
	for _, event := range events {
		r.events = append(r.events, event)
		r.inTx = append(r.inTx, InTransaction(ctx))
	}
	return nil
}

// Events returns the events published, in order.
func (r *EventsRecorder) Events() []domain.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]domain.Event(nil), r.events...)
}

// AllInTransaction tells whether every event was published inside the
// transaction of TransactorMock.
func (r *EventsRecorder) AllInTransaction() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, in := range r.inTx {
		if !in {
			return false
		}
	}
	return true
}
