// Package messaging has the app's messaging code: the topology it declares
// at the broker, the relay that publishes the outbox, and the server of the
// consumers.
package messaging

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave-example/internal/framework/models"
	"github.com/tiagocosta/shipwave/pkg/database"
	"github.com/tiagocosta/shipwave/pkg/requestid"
)

const (
	// batchTimeout bounds each batch (lock, publish, commit), so a broker or
	// database that stops answering does not hold the lock of the events.
	batchTimeout = 30 * time.Second
	// cleanupInterval is how often the relay deletes the old published events,
	// and the consumers the old records of the inbox.
	cleanupInterval = time.Hour
	// cleanupBatchSize is the most rows a batch of a cleanup deletes; each
	// batch has batchTimeout (see database.DeleteInBatches).
	cleanupBatchSize = database.DefaultBatchSize
)

// Outbox is where the use cases store the events they publish (see
// gormrepo.OutboxRepository).
type Outbox interface {
	LockPending(ctx context.Context, limit int) ([]models.OutboxMessage, error)
	MarkPublished(ctx context.Context, ids []uuid.UUID, at time.Time) error
	DeletePublishedBefore(ctx context.Context, cutoff time.Time, limit int) (int64, error)
}

// Broker publishes a message and waits for the broker to confirm it took it
// (see amqpx.Conn).
type Broker interface {
	PublishConfirmed(ctx context.Context, exchange, key string, msg amqp.Publishing) error
}

// RelaySettings are the settings of the relay (RABBITMQ_* in .env).
type RelaySettings struct {
	// Exchange is where the events are published, with their name as the
	// routing key.
	Exchange string
	// Interval is how often the relay looks for pending events.
	Interval time.Duration
	// BatchSize is the most events published in one transaction.
	BatchSize int
	// Retention is how long a published event stays in the outbox.
	Retention time.Duration
}

// Relay publishes the events of the outbox to the broker. An event is marked
// as published only after the broker confirms it, so none is lost: a broker
// that is down leaves the events in the outbox for the next round. An event
// may be published twice, as when the app stops between the confirmation and
// the commit: the consumers must tell a redelivered message apart by its
// MessageId.
type Relay struct {
	transactor domain.Transactor
	outbox     Outbox
	broker     Broker
	settings   RelaySettings
	log        *slog.Logger
	// failing tells whether the last batch failed, so an outage is logged
	// when it starts and ends, not on every round
	failing bool
}

func NewRelay(transactor domain.Transactor, outbox Outbox, broker Broker, settings RelaySettings, log *slog.Logger) *Relay {
	return &Relay{
		transactor: transactor,
		outbox:     outbox,
		broker:     broker,
		settings:   settings,
		log:        log,
	}
}

// Start publishes the outbox until ctx is canceled: every Interval, the
// pending events, in batches, until none is left. Beside it, every hour, it
// deletes the events published more than Retention ago, so a long cleanup
// does not hold up the publishing.
func (r *Relay) Start(ctx context.Context) {
	var cleaning sync.WaitGroup
	cleaning.Go(func() { r.cleanEvery(ctx) })
	ticker := time.NewTicker(r.settings.Interval)
	defer ticker.Stop()

	r.drain(ctx)

	for {
		select {
		case <-ctx.Done():
			cleaning.Wait()
			r.log.Info("outbox relay stopped")
			return
		case <-ticker.C:
			r.drain(ctx)
		}
	}
}

// cleanEvery runs cleanup at once and then every cleanupInterval, until ctx
// is canceled.
func (r *Relay) cleanEvery(ctx context.Context) {
	ticker := time.NewTicker(cleanupInterval)
	defer ticker.Stop()
	for {
		r.cleanup(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// drain publishes batches until the outbox has no pending event, a batch
// fails or ctx is canceled.
func (r *Relay) drain(ctx context.Context) {
	for ctx.Err() == nil {
		locked, err := r.publishBatch(ctx)
		if err != nil {
			if !r.failing {
				attrs := []slog.Attr{slog.Any("error", err), slog.Duration("retry_every", r.settings.Interval)}
				if failed, ok := errors.AsType[*publishError](err); ok {
					attrs = append(attrs, eventAttrs(failed.event)...)
				}
				r.log.LogAttrs(ctx, slog.LevelError, "outbox relay failed", attrs...)
			}
			r.failing = true
			return
		}
		if r.failing {
			r.log.InfoContext(ctx, "outbox relay publishing again")
			r.failing = false
		}
		if locked < r.settings.BatchSize {
			return
		}
	}
}

// publishBatch publishes up to BatchSize pending events, in one transaction,
// and returns how many it found. It stops at the first event the broker does
// not confirm, and still commits the ones published before it.
func (r *Relay) publishBatch(ctx context.Context) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, batchTimeout)
	defer cancel()

	var locked int
	var publishErr error
	err := r.transactor.WithinTransaction(ctx, func(ctx context.Context) error {
		messages, err := r.outbox.LockPending(ctx, r.settings.BatchSize)
		if err != nil {
			return fmt.Errorf("read the outbox: %w", err)
		}
		locked = len(messages)

		published := make([]uuid.UUID, 0, len(messages))
		for _, m := range messages {
			if err := r.publish(ctx, m); err != nil {
				publishErr = &publishError{event: m, err: err}
				break
			}
			published = append(published, m.ID)
		}

		if err := r.outbox.MarkPublished(ctx, published, time.Now()); err != nil {
			return fmt.Errorf("mark the events as published: %w", err)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return locked, publishErr
}

// publish publishes the message of m and waits for the broker to confirm it.
func (r *Relay) publish(ctx context.Context, m models.OutboxMessage) error {
	msg := publishing(m)
	if err := r.broker.PublishConfirmed(ctx, r.settings.Exchange, m.Topic, msg); err != nil {
		return err
	}
	r.log.LogAttrs(ctx, slog.LevelDebug, "outbox relay published event", eventAttrs(m)...)
	return nil
}

// publishError is the failure to publish an event, whose ids the relay logs.
type publishError struct {
	event models.OutboxMessage
	err   error
}

func (e *publishError) Error() string {
	return fmt.Sprintf("publish event %s (%s): %v", e.event.ID, e.event.Topic, e.err)
}

func (e *publishError) Unwrap() error { return e.err }

// eventAttrs are the attributes of the records of an event: its id, its
// topic and, when it has one, the request id of the request or message that
// published it, so the publishing is found with the rest of that request.
func eventAttrs(m models.OutboxMessage) []slog.Attr {
	attrs := []slog.Attr{slog.String("event_id", m.ID.String()), slog.String("topic", m.Topic)}
	if m.RequestID != "" {
		attrs = append(attrs, slog.String("request_id", m.RequestID))
	}
	return attrs
}

// publishing is the message of an event: its id goes as the MessageId, for
// the consumers to tell a redelivered message apart, its name as the Type,
// the app as the AppId, and the request id, when it has one, in the
// x-request-id header (requestid.MetadataKey), for the consumers to log with
// it.
func publishing(m models.OutboxMessage) amqp.Publishing {
	var headers amqp.Table
	if m.RequestID != "" {
		headers = amqp.Table{requestid.MetadataKey: m.RequestID}
	}
	return amqp.Publishing{
		Headers:      headers,
		MessageId:    m.ID.String(),
		AppId:        AppID,
		Type:         m.Topic,
		ContentType:  "application/json",
		DeliveryMode: amqp.Persistent,
		Timestamp:    m.CreatedAt,
		Body:         []byte(m.Payload),
	}
}

// cleanup deletes the events published more than Retention ago, in batches.
// A batch that fails stops it; the next one goes on from there.
func (r *Relay) cleanup(ctx context.Context) {
	cutoff := time.Now().Add(-r.settings.Retention)
	deleted, err := database.DeleteInBatches(ctx, cleanupBatchSize, batchTimeout, func(ctx context.Context, limit int) (int64, error) {
		return r.outbox.DeletePublishedBefore(ctx, cutoff, limit)
	})
	if err != nil {
		if ctx.Err() == nil {
			r.log.ErrorContext(ctx, "outbox relay cleanup failed", slog.Any("error", err), slog.Int64("deleted", deleted))
		}
		return
	}
	if deleted > 0 {
		r.log.InfoContext(ctx, "outbox relay deleted published events", slog.Int64("deleted", deleted))
	}
}
