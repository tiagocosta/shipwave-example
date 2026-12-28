package domain

import "context"

// Transactor runs a unit of work atomically. Every repository call made with
// the ctx that fn receives takes part in the same transaction: if fn returns
// an error, or panics, everything is rolled back; otherwise it is committed.
//
// Keep slow side effects, such as sending e-mails or calling other services,
// out of fn: they cannot be rolled back, and they would hold the transaction
// open.
type Transactor interface {
	WithinTransaction(ctx context.Context, fn func(ctx context.Context) error) error
}
