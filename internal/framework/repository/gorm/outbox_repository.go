package gormrepo

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave-example/internal/framework/models"
	"github.com/tiagocosta/shipwave/pkg/requestid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var _ domain.EventPublisher = (*OutboxRepository)(nil)

// EventEncoder makes the body of the message of an event (messaging.Encode).
type EventEncoder func(event domain.Event) ([]byte, error)

// OutboxRepository stores the events the use cases publish in the outbox
// table, and gives them to the relay (messaging.Relay), which publishes them
// to the broker.
type OutboxRepository struct {
	db     *gorm.DB
	encode EventEncoder
}

// NewOutboxRepository stores the events with the body encode makes of them.
func NewOutboxRepository(db *gorm.DB, encode EventEncoder) *OutboxRepository {
	return &OutboxRepository{db: db, encode: encode}
}

// Publish stores events in the outbox, in the order given, with the request
// id of ctx (requestid.From), which the relay sends on. Called inside a
// transaction (see domain.Transactor), they are stored with the use case's
// writes or not at all, and the relay publishes only what was committed.
func (r *OutboxRepository) Publish(ctx context.Context, events ...domain.Event) error {
	if len(events) == 0 {
		return nil
	}

	now := time.Now()
	// the request or message that publishes them, for their consumers' logs
	requestID, _ := requestid.From(ctx)
	records := make([]models.OutboxMessage, 0, len(events))
	for i, event := range events {
		payload, err := r.encode(event)
		if err != nil {
			return fmt.Errorf("encode event %s: %w", event.EventName(), err)
		}
		records = append(records, models.OutboxMessage{
			ID:        uuid.New(),
			Topic:     event.EventName(),
			Payload:   string(payload),
			RequestID: requestID,
			// a microsecond apart (the precision of the database), so the
			// relay publishes the events of one call in their order
			CreatedAt: now.Add(time.Duration(i) * time.Microsecond),
		})
	}
	return conn(ctx, r.db).Create(&records).Error
}

// LockPending returns up to limit events not published yet, oldest first,
// and locks them until the transaction ends. Another instance of the app
// skips the locked ones (SKIP LOCKED), so each event is published by one
// relay at a time. Call it inside a transaction.
func (r *OutboxRepository) LockPending(ctx context.Context, limit int) ([]models.OutboxMessage, error) {
	var records []models.OutboxMessage
	err := conn(ctx, r.db).
		Clauses(clause.Locking{Strength: clause.LockingStrengthUpdate, Options: clause.LockingOptionsSkipLocked}).
		Where("published_at IS NULL").
		Order("created_at").
		Limit(limit).
		Find(&records).Error
	return records, err
}

// MarkPublished records that the broker confirmed the events of ids at at.
func (r *OutboxRepository) MarkPublished(ctx context.Context, ids []uuid.UUID, at time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	return conn(ctx, r.db).Model(&models.OutboxMessage{}).Where("id IN ?", ids).Update("published_at", at).Error
}

// DeletePublishedBefore deletes at most limit of the events published before
// cutoff, and returns how many: a batch of the cleanup (see
// database.DeleteInBatches). The pending ones are kept, however old.
func (r *OutboxRepository) DeletePublishedBefore(ctx context.Context, cutoff time.Time, limit int) (int64, error) {
	db := conn(ctx, r.db)
	batch := db.Model(&models.OutboxMessage{}).Select("id").
		Where("published_at IS NOT NULL AND published_at < ?", cutoff).
		Limit(limit)
	result := db.Where("id IN (?)", db.Table("(?) AS batch", batch).Select("id")).
		Delete(&models.OutboxMessage{})
	return result.RowsAffected, result.Error
}
