package gormrepo

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave-example/internal/framework/models"
	"github.com/tiagocosta/shipwave/pkg/requestid"
	"gorm.io/gorm"
)

// These tests need no database: GORM runs in dry run mode (see dryRunSuite).
// They check the SQL of the outbox, for PostgreSQL and MySQL.
type outboxRepositoryTestSuite struct {
	dryRunSuite
}

func TestOutboxRepositoryTestSuite(t *testing.T) {
	suite.Run(t, new(outboxRepositoryTestSuite))
}

type userActivated struct {
	UserID uint
}

func (userActivated) EventName() string { return "users.activated" }

type orderPaid struct {
	OrderID uint
}

func (orderPaid) EventName() string { return "orders.paid" }

// unknown is an event without a message.
type unknown struct{}

func (unknown) EventName() string { return "unknown" }

// fakeEncode makes the body of the events, as messaging.Encode does.
func fakeEncode(event domain.Event) ([]byte, error) {
	switch e := event.(type) {
	case userActivated:
		return fmt.Appendf(nil, `{"user_id":%d}`, e.UserID), nil
	case orderPaid:
		return fmt.Appendf(nil, `{"order_id":%d}`, e.OrderID), nil
	}
	return nil, errors.New("no message for the event")
}

// outboxColumns are the columns of the outbox, in the order of the INSERT.
var outboxColumns = []string{"id", "topic", "payload", "request_id", "created_at", "published_at"}

// stored is the value of column in the row-th row the INSERT stored.
func (suite *outboxRepositoryTestSuite) stored(row int, column string) any {
	index := slices.Index(outboxColumns, column)
	suite.Require().NotEqual(-1, index, column)
	suite.Require().Greater(len(suite.vars), row*len(outboxColumns)+index, "no row %d", row)
	return suite.vars[row*len(outboxColumns)+index]
}

func (suite *outboxRepositoryTestSuite) Test_GivenEvents_WhenPublish_ThenEachOneIsStoredInOrder() {
	repo := NewOutboxRepository(suite.dryRun(postgresDialector()), fakeEncode)
	ctx := requestid.With(context.Background(), "r-1")

	err := repo.Publish(ctx, userActivated{UserID: 7}, orderPaid{OrderID: 3})

	suite.Require().NoError(err)
	suite.Require().Len(suite.statements, 1, "one INSERT for every event")
	suite.Contains(suite.statements[0], `INSERT INTO "outbox" ("`+strings.Join(outboxColumns, `","`)+`")`)
	suite.Require().Len(suite.vars, 2*len(outboxColumns))
	suite.Equal("users.activated", suite.stored(0, "topic"))
	suite.Equal(`{"user_id":7}`, suite.stored(0, "payload"))
	suite.Equal("orders.paid", suite.stored(1, "topic"))
	suite.Equal(`{"order_id":3}`, suite.stored(1, "payload"))
	suite.Equal("r-1", suite.stored(0, "request_id"), "the request that published them")
	suite.Equal("r-1", suite.stored(1, "request_id"))
	suite.NotEqual(suite.stored(0, "id"), suite.stored(1, "id"), "each event has its own id")
	suite.NotEqual(uuid.Nil, suite.stored(0, "id"))
	suite.True(suite.stored(0, "created_at").(time.Time).Before(suite.stored(1, "created_at").(time.Time)), "the relay publishes them in order")
	suite.Nil(suite.stored(0, "published_at"), "not published yet")
}

func (suite *outboxRepositoryTestSuite) Test_GivenAContextWithoutRequestID_WhenPublish_ThenTheEventHasNone() {
	repo := NewOutboxRepository(suite.dryRun(postgresDialector()), fakeEncode)

	suite.Require().NoError(repo.Publish(context.Background(), userActivated{UserID: 7}))

	suite.Require().Len(suite.vars, len(outboxColumns))
	suite.Equal("", suite.stored(0, "request_id"))
}

func (suite *outboxRepositoryTestSuite) Test_GivenNoEvent_WhenPublish_ThenNothingIsStored() {
	repo := NewOutboxRepository(suite.dryRun(postgresDialector()), fakeEncode)

	suite.Require().NoError(repo.Publish(context.Background()))

	suite.Empty(suite.statements)
}

func (suite *outboxRepositoryTestSuite) Test_GivenAnEventWithoutMessage_WhenPublish_ThenNothingIsStored() {
	repo := NewOutboxRepository(suite.dryRun(postgresDialector()), fakeEncode)

	err := repo.Publish(context.Background(), userActivated{UserID: 7}, unknown{})

	suite.EqualError(err, "encode event unknown: no message for the event")
	suite.Empty(suite.statements, "none of the events is stored")
}

func (suite *outboxRepositoryTestSuite) Test_GivenOpenTransaction_WhenPublish_ThenTheEventsAreStoredInIt() {
	repo := NewOutboxRepository(nil, fakeEncode) // a query outside the transaction would panic
	ctx := context.WithValue(context.Background(), txKey{}, suite.dryRun(postgresDialector()))

	suite.Require().NoError(repo.Publish(ctx, userActivated{UserID: 7}))

	suite.Len(suite.statements, 1)
}

func (suite *outboxRepositoryTestSuite) Test_GivenEachDatabase_WhenLockPending_ThenTheOldestPendingAreLockedSkippingTheLockedOnes() {
	cases := map[string]struct {
		dialector gorm.Dialector
		sql       string
	}{
		"postgres": {postgresDialector(), `SELECT * FROM "outbox" WHERE published_at IS NULL ORDER BY created_at LIMIT 100 FOR UPDATE SKIP LOCKED`},
		"mysql":    {mysqlDialector(), "SELECT * FROM `outbox` WHERE published_at IS NULL ORDER BY created_at LIMIT 100 FOR UPDATE SKIP LOCKED"},
	}

	for name, tc := range cases {
		suite.statements = nil
		repo := NewOutboxRepository(suite.dryRun(tc.dialector), fakeEncode)

		_, err := repo.LockPending(context.Background(), 100)

		suite.Require().NoError(err, name)
		suite.Equal([]string{tc.sql}, suite.statements, name)
	}
}

func (suite *outboxRepositoryTestSuite) Test_GivenIDs_WhenMarkPublished_ThenOnlyTheirEventsAreUpdated() {
	repo := NewOutboxRepository(suite.dryRun(postgresDialector()), fakeEncode)
	first, second := uuid.New(), uuid.New()
	at := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)

	suite.Require().NoError(repo.MarkPublished(context.Background(), []uuid.UUID{first, second}, at))

	suite.Require().Len(suite.statements, 1)
	suite.Contains(suite.statements[0], `UPDATE "outbox" SET "published_at"=`)
	suite.Contains(suite.statements[0], `WHERE id IN ('`+first.String()+`','`+second.String()+`')`)
	suite.Equal(at, suite.vars[0])
}

func (suite *outboxRepositoryTestSuite) Test_GivenNoID_WhenMarkPublished_ThenNothingIsUpdated() {
	repo := NewOutboxRepository(suite.dryRun(postgresDialector()), fakeEncode)

	suite.Require().NoError(repo.MarkPublished(context.Background(), nil, time.Now()))

	suite.Empty(suite.statements)
}

// These tests run on the test database (see databaseSuite).
type outboxCleanupTestSuite struct {
	databaseSuite
	repo *OutboxRepository
	now  time.Time
}

func TestOutboxCleanupTestSuite(t *testing.T) {
	suite.Run(t, &outboxCleanupTestSuite{databaseSuite: databaseSuite{tables: []string{"outbox"}}})
}

func (suite *outboxCleanupTestSuite) SetupTest() {
	suite.databaseSuite.SetupTest()
	suite.repo = NewOutboxRepository(suite.db, fakeEncode)
	suite.now = time.Now().UTC().Truncate(time.Second)
}

// store stores an event published at publishedAt, or pending when nil, and
// gives its id.
func (suite *outboxCleanupTestSuite) store(createdAt time.Time, publishedAt *time.Time) uuid.UUID {
	event := models.OutboxMessage{
		ID: uuid.New(), Topic: "users.activated", Payload: "{}", CreatedAt: createdAt, PublishedAt: publishedAt,
	}
	suite.Require().NoError(suite.db.Create(&event).Error)
	return event.ID
}

func (suite *outboxCleanupTestSuite) left() []uuid.UUID {
	var ids []uuid.UUID
	suite.Require().NoError(suite.db.Model(&models.OutboxMessage{}).Order("created_at").Pluck("id", &ids).Error)
	return ids
}

func (suite *outboxCleanupTestSuite) Test_GivenACutoff_WhenDeletePublishedBefore_ThenOnlyThePublishedBeforeItAreDeleted() {
	before := suite.now.Add(-time.Hour)
	after := suite.now.Add(time.Second)
	suite.store(suite.now.Add(-3*time.Hour), &before)
	oldPending := suite.store(suite.now.Add(-2*time.Hour), nil)
	publishedAfter := suite.store(suite.now.Add(-time.Hour), &after)
	atCutoff := suite.store(suite.now, &suite.now)

	deleted, err := suite.repo.DeletePublishedBefore(suite.ctx, suite.now, 10)

	suite.Require().NoError(err)
	suite.Equal(int64(1), deleted)
	suite.Equal([]uuid.UUID{oldPending, publishedAfter, atCutoff}, suite.left(), "the pending ones are kept, however old")
}

func (suite *outboxCleanupTestSuite) Test_GivenMorePublishedThanTheLimit_WhenDeletePublishedBefore_ThenItDeletesOnlyTheLimit() {
	published := suite.now.Add(-time.Hour)
	for i := range 5 {
		suite.store(suite.now.Add(-time.Duration(10-i)*time.Minute), &published)
	}
	pending := suite.store(suite.now, nil)

	first, err := suite.repo.DeletePublishedBefore(suite.ctx, suite.now, 3)
	suite.Require().NoError(err)
	second, err := suite.repo.DeletePublishedBefore(suite.ctx, suite.now, 3)
	suite.Require().NoError(err)

	suite.Equal([]int64{3, 2}, []int64{first, second})
	suite.Equal([]uuid.UUID{pending}, suite.left())
}
