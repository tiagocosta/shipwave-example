package gormrepo

import (
	"context"
	"time"

	"github.com/tiagocosta/shipwave-example/internal/framework/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// InboxRepository records the messages each consumer processed, in the
// inbox table, so a message the broker delivers again is not processed
// twice (see messaging.Consumers).
type InboxRepository struct {
	db *gorm.DB
}

func NewInboxRepository(db *gorm.DB) *InboxRepository {
	return &InboxRepository{db: db}
}

// MarkProcessed records that consumer processed the message messageID, and
// tells whether it is the first time. Call it inside the transaction of the
// consumer's writes: they are committed with the record or not at all, so a
// message is processed once. A copy of the message processed at the same
// time by another instance waits for this transaction, then gets false.
func (r *InboxRepository) MarkProcessed(ctx context.Context, messageID, consumer string) (bool, error) {
	result := conn(ctx, r.db).
		Clauses(clause.OnConflict{DoNothing: true}).
		Create(&models.InboxMessage{MessageID: messageID, Consumer: consumer, ProcessedAt: time.Now()})
	return result.RowsAffected == 1, result.Error
}

// DeleteProcessedBefore deletes at most limit of the records of the messages
// processed before cutoff, and returns how many: a batch of the cleanup (see
// database.DeleteInBatches). A message delivered again after that is
// processed again: keep the records longer than a message may take to come
// back, as after its retries.
func (r *InboxRepository) DeleteProcessedBefore(ctx context.Context, cutoff time.Time, limit int) (int64, error) {
	db := conn(ctx, r.db)
	batch := db.Model(&models.InboxMessage{}).Select("message_id, consumer").
		Where("processed_at < ?", cutoff).
		Limit(limit)
	result := db.Where("(message_id, consumer) IN (?)", db.Table("(?) AS batch", batch).Select("message_id, consumer")).
		Delete(&models.InboxMessage{})
	return result.RowsAffected, result.Error
}
