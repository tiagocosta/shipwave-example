package domain

import "context"

// Event is something that happened in the domain, which other parts of the
// app, or other apps, may react to, such as a user whose account was
// activated. EventName is its routing key. It has no json tags: the body of
// its message, the contract other apps read, is made by messaging.Encode
// (internal/framework/messaging/messages.go), as the HTTP handlers make their
// responses, so a change to the domain does not change the contract.
//
//	type OrderPaid struct {
//		OrderID uint
//	}
//
//	func (OrderPaid) EventName() string { return "orders.paid" }
type Event interface {
	// EventName names the event, as <subject>.<what happened> in the past
	// tense, such as "orders.paid": the consumers bind their queues to it,
	// or to a pattern such as "orders.*".
	EventName() string
}

// EventPublisher publishes events. Call it inside the use case's transaction
// (see Transactor): the events are published only if the transaction
// commits, so a consumer never sees an event of writes that were rolled back,
// and an event of committed writes is never lost.
type EventPublisher interface {
	Publish(ctx context.Context, events ...Event) error
}

// NoEvents publishes nothing: the publisher of the usecases of an app without
// messaging, so they publish their events the same way with it or without.
var NoEvents EventPublisher = noEvents{}

type noEvents struct{}

func (noEvents) Publish(context.Context, ...Event) error { return nil }
