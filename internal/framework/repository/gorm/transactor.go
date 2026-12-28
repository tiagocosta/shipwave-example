package gormrepo

import (
	"context"

	"github.com/tiagocosta/shipwave-example/internal/domain"
	"gorm.io/gorm"
)

// txKey is the context key that carries the open *gorm.DB transaction.
type txKey struct{}

var _ domain.Transactor = (*Transactor)(nil)

// Transactor implements domain.Transactor with GORM transactions.
type Transactor struct {
	db *gorm.DB
}

func NewTransactor(db *gorm.DB) *Transactor {
	return &Transactor{db: db}
}

// WithinTransaction runs fn inside a transaction. A call made while another
// transaction is open in ctx joins it, so use cases can be composed.
func (t *Transactor) WithinTransaction(ctx context.Context, fn func(ctx context.Context) error) error {
	if _, ok := ctx.Value(txKey{}).(*gorm.DB); ok {
		return fn(ctx)
	}

	return t.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return fn(context.WithValue(ctx, txKey{}, tx))
	})
}

// conn returns the transaction open in ctx or, outside a transaction, db.
// Every GORM repository must start its queries with it instead of
// db.WithContext(ctx), or its writes would not take part in the transaction.
func conn(ctx context.Context, db *gorm.DB) *gorm.DB {
	if tx, ok := ctx.Value(txKey{}).(*gorm.DB); ok {
		return tx.WithContext(ctx)
	}
	return db.WithContext(ctx)
}
