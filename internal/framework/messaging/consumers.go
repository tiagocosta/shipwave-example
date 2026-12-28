package messaging

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave/pkg/amqpx"
	"github.com/tiagocosta/shipwave/pkg/database"
	"github.com/tiagocosta/shipwave/pkg/logx"
	"github.com/tiagocosta/shipwave/pkg/requestid"
)

// failTimeout bounds sending a failed message to its retry or dead letter
// queue, which runs after the handler, even one that timed out.
const failTimeout = 10 * time.Second

// Handler processes the messages of a queue: the messaging adapter of a use
// case, as the HTTP handlers are the HTTP one. It decodes the body, calls the
// use case and returns its error. Return amqpx.Permanent(err) for a failure
// that a new attempt would not fix, such as a body that cannot be decoded:
// the message goes to the dead letter queue at once. An error of a domain
// kind (domain.ErrInvalid, ErrNotFound...) is permanent too (see classify).
//
// The handler runs inside a transaction, with the inbox record of the
// message: its writes through the repositories (which use the ctx) are
// committed with the record, so a message delivered again does not run it
// again. What it does outside the database, such as sending an e-mail,
// cannot be rolled back: a failure after it repeats it on the next attempt.
type Handler interface {
	Handle(ctx context.Context, d amqp.Delivery) error
}

// HandlerFunc is a function used as a Handler.
type HandlerFunc func(ctx context.Context, d amqp.Delivery) error

func (f HandlerFunc) Handle(ctx context.Context, d amqp.Delivery) error {
	return f(ctx, d)
}

// Consumer consumes queues and sends the failed messages to their retry or
// dead letter queues (see amqpx.Conn).
type Consumer interface {
	Consume(ctx context.Context, queue string, prefetch int, handle amqpx.Handle) error
	Fail(ctx context.Context, q amqpx.Queue, d amqp.Delivery, cause error) (amqpx.Outcome, error)
}

// Inbox records the messages each consumer processed (see
// gormrepo.InboxRepository).
type Inbox interface {
	MarkProcessed(ctx context.Context, messageID, consumer string) (bool, error)
	DeleteProcessedBefore(ctx context.Context, cutoff time.Time, limit int) (int64, error)
}

// ConsumerSettings are the settings of the consumers (RABBITMQ_* in .env).
type ConsumerSettings struct {
	// Prefetch is the most messages of each queue processed at a time.
	Prefetch int
	// Timeout bounds the processing of each message.
	Timeout time.Duration
	// Retention is how long the inbox keeps the record of a processed message.
	Retention time.Duration
}

// route is a queue with its handler.
type route struct {
	queue   amqpx.Queue
	handler Handler
}

// Consumers is the server of the app's consumers: it runs each handler on
// the messages of its queue (see Handle), once per message, and sends the
// failed ones to their retries and then to the dead letter queue. As the
// HTTP and gRPC servers, it runs from Serve until Shutdown.
type Consumers struct {
	consumer   Consumer
	transactor domain.Transactor
	inbox      Inbox
	settings   ConsumerSettings
	log        *slog.Logger
	routes     []route

	mu       sync.Mutex
	stopped  bool
	cancel   context.CancelFunc
	finished chan struct{}
}

func NewConsumers(consumer Consumer, transactor domain.Transactor, inbox Inbox, settings ConsumerSettings, log *slog.Logger) *Consumers {
	return &Consumers{
		consumer:   consumer,
		transactor: transactor,
		inbox:      inbox,
		settings:   settings,
		log:        log,
		finished:   make(chan struct{}),
	}
}

// Handle makes h the handler of the messages of q. Declare q in the topology
// too (queues in topology.go), so it exists with its retry and dead letter
// queues. Call it before Serve.
func (s *Consumers) Handle(q amqpx.Queue, h Handler) {
	s.routes = append(s.routes, route{queue: q, handler: h})
}

// Queues are the names of the queues with a handler, in the order given.
func (s *Consumers) Queues() []string {
	names := make([]string, 0, len(s.routes))
	for _, r := range s.routes {
		names = append(names, r.queue.Name)
	}
	return names
}

// Serve consumes the queues until Shutdown, and deletes the old records of
// the inbox. It returns nil after Shutdown, and an error when a queue has two
// handlers or cannot be consumed, as when it does not exist.
func (s *Consumers) Serve() error {
	defer close(s.finished)

	seen := make(map[string]bool, len(s.routes))
	for _, r := range s.routes {
		if seen[r.queue.Name] {
			return fmt.Errorf("the queue %s has two handlers", r.queue.Name)
		}
		seen[r.queue.Name] = true
	}

	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.mu.Unlock()
	defer cancel()

	s.log.Info("consumers started", slog.Int("queues", len(s.routes)))
	var wg sync.WaitGroup
	errs := make(chan error, len(s.routes))
	for _, r := range s.routes {
		wg.Go(func() {
			err := s.consumer.Consume(ctx, r.queue.Name, s.settings.Prefetch, func(ctx context.Context, d amqp.Delivery) {
				s.process(ctx, r, d)
			})
			if err != nil {
				errs <- err
				// a queue that cannot be consumed stops them all, as a
				// server that cannot listen
				cancel()
			}
		})
	}
	wg.Go(func() { s.cleanInbox(ctx) })
	wg.Wait()

	close(errs)
	return <-errs
}

// Shutdown stops taking messages and waits for the ones in progress, up to
// the deadline of ctx. Those not acked by then go back to their queues.
func (s *Consumers) Shutdown(ctx context.Context) {
	s.mu.Lock()
	s.stopped = true
	cancel := s.cancel
	s.mu.Unlock()
	if cancel == nil {
		// not serving
		return
	}

	s.log.Info("consumers stopping")
	cancel()
	select {
	case <-s.finished:
	case <-ctx.Done():
		s.log.Error("consumers did not finish in time", slog.Any("error", ctx.Err()))
	}
}

// process runs the handler of r on d, then acks d, or sends it to its retry
// or dead letter queue.
//
// The records logged with the contexts of d, those of its handler and of the
// use cases it calls included, carry its request_id, queue, message_id and
// type. The request id is the one of the request that published d (see
// deliveryRequestID): the events its handler publishes keep it, so the logs
// of a request are found together across the apps.
func (s *Consumers) process(ctx context.Context, r route, d amqp.Delivery) {
	id := deliveryRequestID(d)
	ctx = requestid.With(ctx, id)
	ctx = logx.NewScope(ctx, messageAttrs(r, d, id)...)
	handleCtx, cancel := context.WithTimeout(ctx, s.settings.Timeout)
	err := s.handle(handleCtx, r, d)
	cancel()
	if err == nil {
		if err := d.Ack(false); err != nil {
			// the broker delivers it again, and the inbox ignores it
			s.log.LogAttrs(ctx, slog.LevelError, "consumer ack failed", slog.Any("error", err))
		}
		return
	}

	failCtx, cancel := context.WithTimeout(ctx, failTimeout)
	defer cancel()
	outcome, failErr := s.consumer.Fail(failCtx, r.queue, d, classify(err))
	if failErr != nil {
		s.log.LogAttrs(ctx, slog.LevelError, "consumer message failed, returned to the queue: it could not be sent to its retry",
			slog.Any("error", err), slog.Any("fail_error", failErr))
		_ = d.Nack(false, true)
		return
	}
	// a retried message may still succeed; a dead lettered one needs someone
	level := slog.LevelWarn
	if outcome == amqpx.DeadLettered {
		level = slog.LevelError
	}
	s.log.LogAttrs(ctx, level, "consumer message failed", slog.String("outcome", outcome.String()),
		slog.Int("attempt", amqpx.Attempt(d)), slog.Any("error", err))
}

// deliveryRequestID is the request id of the x-request-id header of d
// (requestid.MetadataKey), which the relay sets, when requestid.Parse accepts
// it, or a new one, as for a message published without one.
func deliveryRequestID(d amqp.Delivery) string {
	received, _ := d.Headers[requestid.MetadataKey].(string)
	if id, ok := requestid.Parse(received); ok {
		return id
	}
	return requestid.New()
}

// messageAttrs are the attributes of the log scope of d: ids, never its body.
func messageAttrs(r route, d amqp.Delivery, requestID string) []slog.Attr {
	return []slog.Attr{
		slog.String("request_id", requestID),
		slog.String("queue", r.queue.Name),
		slog.String("message_id", d.MessageId),
		slog.String("type", d.Type),
	}
}

// handle runs the handler of r on d in a transaction, with the inbox record
// of d, unless the inbox has it: then d was processed before.
func (s *Consumers) handle(ctx context.Context, r route, d amqp.Delivery) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v", p)
		}
	}()

	if d.MessageId == "" {
		return amqpx.Permanent(errors.New("the message has no MessageId, which the inbox needs"))
	}
	return s.transactor.WithinTransaction(ctx, func(ctx context.Context) error {
		first, err := s.inbox.MarkProcessed(ctx, d.MessageId, r.queue.Name)
		if err != nil {
			return fmt.Errorf("record the message in the inbox: %w", err)
		}
		if !first {
			s.log.InfoContext(ctx, "consumer message processed before, ignored")
			return nil
		}
		return r.handler.Handle(ctx, d)
	})
}

// classify tells Fail whether a new attempt could fix err. An error of a
// domain kind (see domain.AsError), such as ErrNotFound, fails the same way
// again, so its message goes to the dead letter queue at once; any other,
// such as the database down or a timeout, is retried.
func classify(err error) error {
	if _, ok := domain.AsError(err); ok {
		return amqpx.Permanent(err)
	}
	return err
}

// cleanInbox deletes the records older than the retention, in batches (see
// database.DeleteInBatches), at once and then every cleanupInterval, until
// ctx is canceled.
func (s *Consumers) cleanInbox(ctx context.Context) {
	ticker := time.NewTicker(cleanupInterval)
	defer ticker.Stop()
	for {
		cutoff := time.Now().Add(-s.settings.Retention)
		deleted, err := database.DeleteInBatches(ctx, cleanupBatchSize, batchTimeout, func(ctx context.Context, limit int) (int64, error) {
			return s.inbox.DeleteProcessedBefore(ctx, cutoff, limit)
		})
		if err != nil {
			if ctx.Err() == nil {
				s.log.ErrorContext(ctx, "consumers inbox cleanup failed", slog.Any("error", err), slog.Int64("deleted", deleted))
			}
		} else if deleted > 0 {
			s.log.InfoContext(ctx, "consumers deleted old inbox records", slog.Int64("deleted", deleted))
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
