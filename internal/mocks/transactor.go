package mocks

import (
	"context"

	"github.com/stretchr/testify/mock"
	"github.com/tiagocosta/shipwave-example/internal/domain"
)

var _ domain.Transactor = (*TransactorMock)(nil)

type inTransactionKey struct{}

// TransactorMock runs fn as a real transactor would, unless an error is set
// with On("WithinTransaction", ...).Return(err). The ctx given to fn is marked,
// so tests can check that the repositories were called inside the
// transaction: On("Create", mocks.InTransactionCtx, ...).
type TransactorMock struct {
	mock.Mock
}

func (m *TransactorMock) WithinTransaction(ctx context.Context, fn func(ctx context.Context) error) error {
	args := m.Called(ctx)
	if err := args.Error(0); err != nil {
		return err
	}
	return fn(context.WithValue(ctx, inTransactionKey{}, true))
}

// InTransaction reports whether ctx is the one TransactorMock passes to fn.
func InTransaction(ctx context.Context) bool {
	in, _ := ctx.Value(inTransactionKey{}).(bool)
	return in
}

// InTransactionCtx matches, as a mock argument, only the ctx given to fn: an
// expectation with it fails when the call happens outside the transaction.
var InTransactionCtx = mock.MatchedBy(InTransaction)
