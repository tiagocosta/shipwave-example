package gormrepo

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/suite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// These tests need no database: GORM opens lazily, so with the automatic
// ping disabled no connection is made. They check how a transaction is found
// in the context; GORM itself does the begin, commit and rollback.
type transactorTestSuite struct {
	suite.Suite
	db *gorm.DB
	tx *gorm.DB
}

func TestTransactorTestSuite(t *testing.T) {
	suite.Run(t, new(transactorTestSuite))
}

func (suite *transactorTestSuite) open(dsn string) *gorm.DB {
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{DisableAutomaticPing: true})
	suite.Require().NoError(err)
	return db
}

func (suite *transactorTestSuite) SetupTest() {
	suite.db = suite.open("host=127.0.0.1 port=1 dbname=main")
	suite.tx = suite.open("host=127.0.0.1 port=1 dbname=tx")
}

func (suite *transactorTestSuite) Test_GivenNoTransaction_WhenConn_ThenUseTheRepositoryDBBoundToTheContext() {
	ctx := context.WithValue(context.Background(), struct{ name string }{"request"}, "id")

	got := conn(ctx, suite.db)

	suite.Same(suite.db.ConnPool, got.Statement.ConnPool)
	suite.Equal(ctx, got.Statement.Context)
}

func (suite *transactorTestSuite) Test_GivenOpenTransaction_WhenConn_ThenUseTheTransaction() {
	ctx := context.WithValue(context.Background(), txKey{}, suite.tx)

	got := conn(ctx, suite.db)

	suite.Same(suite.tx.ConnPool, got.Statement.ConnPool)
	suite.Equal(ctx, got.Statement.Context)
}

func (suite *transactorTestSuite) Test_GivenOpenTransaction_WhenWithinTransaction_ThenJoinItWithoutOpeningAnother() {
	ctx := context.WithValue(context.Background(), txKey{}, suite.tx)
	// A nil db would panic if a new transaction were opened.
	transactor := NewTransactor(nil)

	var inner context.Context
	err := transactor.WithinTransaction(ctx, func(ctx context.Context) error {
		inner = ctx
		return nil
	})

	suite.NoError(err)
	suite.Equal(ctx, inner)
}

func (suite *transactorTestSuite) Test_GivenOpenTransaction_WhenFnFails_ThenReturnItsError() {
	ctx := context.WithValue(context.Background(), txKey{}, suite.tx)
	fnErr := errors.New("fn failed")

	err := NewTransactor(nil).WithinTransaction(ctx, func(context.Context) error { return fnErr })

	suite.ErrorIs(err, fnErr)
}
