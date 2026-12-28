package gormrepo

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave-example/internal/framework/models"
	"gorm.io/gorm"
)

// These tests need no database: GORM runs in dry run mode (see dryRunSuite).
// They check the SQL of the inbox, for PostgreSQL and MySQL.
type inboxRepositoryTestSuite struct {
	dryRunSuite
}

func TestInboxRepositoryTestSuite(t *testing.T) {
	suite.Run(t, new(inboxRepositoryTestSuite))
}

func (suite *inboxRepositoryTestSuite) Test_GivenEachDatabase_WhenMarkProcessed_ThenAnInsertIgnoresTheRecordThatExists() {
	cases := map[string]struct {
		dialector gorm.Dialector
		sql       string
	}{
		"postgres": {postgresDialector(), `INSERT INTO "inbox" ("message_id","consumer","processed_at") VALUES ('m-1','shop.send-email',`},
		"mysql":    {mysqlDialector(), "INSERT INTO `inbox` (`message_id`,`consumer`,`processed_at`) VALUES ('m-1','shop.send-email',"},
	}
	conflict := map[string]string{
		"postgres": `) ON CONFLICT DO NOTHING`,
		// no change to the row: MySQL counts no affected row
		"mysql": ") ON DUPLICATE KEY UPDATE `message_id`=`message_id`",
	}

	for name, tc := range cases {
		suite.statements = nil
		repo := NewInboxRepository(suite.dryRun(tc.dialector))

		first, err := repo.MarkProcessed(context.Background(), "m-1", "shop.send-email")

		suite.Require().NoError(err, name)
		suite.Require().Len(suite.statements, 1, name)
		suite.True(strings.HasPrefix(suite.statements[0], tc.sql), "%s: %s", name, suite.statements[0])
		suite.True(strings.HasSuffix(suite.statements[0], conflict[name]), "%s: %s", name, suite.statements[0])
		suite.False(first, "%s: a dry run affects no row", name)
		suite.WithinDuration(time.Now(), suite.vars[2].(time.Time), time.Minute, name)
	}
}

func (suite *inboxRepositoryTestSuite) Test_GivenOpenTransaction_WhenMarkProcessed_ThenTheRecordIsStoredInIt() {
	repo := NewInboxRepository(nil) // a query outside the transaction would panic
	ctx := context.WithValue(context.Background(), txKey{}, suite.dryRun(postgresDialector()))

	_, err := repo.MarkProcessed(ctx, "m-1", "shop.send-email")

	suite.Require().NoError(err)
	suite.Len(suite.statements, 1)
}

// These tests run on the test database (see databaseSuite).
type inboxCleanupTestSuite struct {
	databaseSuite
	repo *InboxRepository
	now  time.Time
}

func TestInboxCleanupTestSuite(t *testing.T) {
	suite.Run(t, &inboxCleanupTestSuite{databaseSuite: databaseSuite{tables: []string{"inbox"}}})
}

func (suite *inboxCleanupTestSuite) SetupTest() {
	suite.databaseSuite.SetupTest()
	suite.repo = NewInboxRepository(suite.db)
	suite.now = time.Now().UTC().Truncate(time.Second)
}

// store records the message as processed by the consumer at processedAt.
func (suite *inboxCleanupTestSuite) store(messageID, consumer string, processedAt time.Time) {
	suite.Require().NoError(suite.db.Create(&models.InboxMessage{
		MessageID: messageID, Consumer: consumer, ProcessedAt: processedAt,
	}).Error)
}

// left gives the records left, as message/consumer, in order.
func (suite *inboxCleanupTestSuite) left() []string {
	var records []models.InboxMessage
	suite.Require().NoError(suite.db.Order("message_id, consumer").Find(&records).Error)
	keys := make([]string, 0, len(records))
	for _, r := range records {
		keys = append(keys, r.MessageID+"/"+r.Consumer)
	}
	return keys
}

func (suite *inboxCleanupTestSuite) Test_GivenACutoff_WhenDeleteProcessedBefore_ThenTheOlderRecordsAreDeleted() {
	suite.store("m-1", "shop.send-email", suite.now.Add(-time.Hour))
	// the same message, of another consumer, processed later
	suite.store("m-1", "shop.audit", suite.now.Add(time.Second))
	suite.store("m-2", "shop.send-email", suite.now)

	deleted, err := suite.repo.DeleteProcessedBefore(suite.ctx, suite.now, 10)

	suite.Require().NoError(err)
	suite.Equal(int64(1), deleted)
	suite.Equal([]string{"m-1/shop.audit", "m-2/shop.send-email"}, suite.left())
}

func (suite *inboxCleanupTestSuite) Test_GivenMoreRecordsThanTheLimit_WhenDeleteProcessedBefore_ThenItDeletesOnlyTheLimit() {
	for _, id := range []string{"m-1", "m-2", "m-3"} {
		suite.store(id, "shop.send-email", suite.now.Add(-time.Hour))
		suite.store(id, "shop.audit", suite.now.Add(-time.Hour))
	}
	suite.store("m-4", "shop.audit", suite.now)

	first, err := suite.repo.DeleteProcessedBefore(suite.ctx, suite.now, 4)
	suite.Require().NoError(err)
	second, err := suite.repo.DeleteProcessedBefore(suite.ctx, suite.now, 4)
	suite.Require().NoError(err)

	suite.Equal([]int64{4, 2}, []int64{first, second})
	suite.Equal([]string{"m-4/shop.audit"}, suite.left())
}
