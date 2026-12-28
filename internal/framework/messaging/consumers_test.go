package messaging

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave/pkg/amqpx"
	"github.com/tiagocosta/shipwave/pkg/logtest"
	"github.com/tiagocosta/shipwave/pkg/logx"
	"github.com/tiagocosta/shipwave/pkg/requestid"
)

// fakeInbox keeps the records in memory.
type fakeInbox struct {
	mu        sync.Mutex
	processed map[string]bool
	markErr   error
	// batches are what the batches of a cleanup delete, in order; after
	// them, a batch deletes nothing, or fails with deleteErr.
	batches   []int64
	deleteErr error
	cutoffs   []time.Time
	limits    []int
	// deadlines tells whether each batch had a deadline.
	deadlines []bool
}

func newFakeInbox() *fakeInbox {
	return &fakeInbox{processed: map[string]bool{}}
}

func (i *fakeInbox) MarkProcessed(_ context.Context, messageID, consumer string) (bool, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.markErr != nil {
		return false, i.markErr
	}
	key := consumer + "/" + messageID
	if i.processed[key] {
		return false, nil
	}
	i.processed[key] = true
	return true, nil
}

func (i *fakeInbox) DeleteProcessedBefore(ctx context.Context, cutoff time.Time, limit int) (int64, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.cutoffs = append(i.cutoffs, cutoff)
	i.limits = append(i.limits, limit)
	_, ok := ctx.Deadline()
	i.deadlines = append(i.deadlines, ok)
	if len(i.batches) == 0 {
		return 0, i.deleteErr
	}
	deleted := i.batches[0]
	i.batches = i.batches[1:]
	return deleted, nil
}

func (i *fakeInbox) has(consumer, messageID string) bool {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.processed[consumer+"/"+messageID]
}

// inboxTransactor runs the function as a transaction of the inbox: on an
// error, the records it added are rolled back.
type inboxTransactor struct {
	inbox *fakeInbox
	// inTx tells whether a transaction is open
	inTx atomic.Bool
}

func (t *inboxTransactor) WithinTransaction(ctx context.Context, fn func(ctx context.Context) error) error {
	t.inbox.mu.Lock()
	before := maps.Clone(t.inbox.processed)
	t.inbox.mu.Unlock()

	t.inTx.Store(true)
	err := fn(ctx)
	t.inTx.Store(false)
	if err != nil {
		t.inbox.mu.Lock()
		t.inbox.processed = before
		t.inbox.mu.Unlock()
	}
	return err
}

// acker records how a delivery ended.
type acker struct {
	mu      sync.Mutex
	acks    int
	nacks   int
	requeue bool
	ackErr  error
}

func (a *acker) Ack(uint64, bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.acks++
	return a.ackErr
}

func (a *acker) Nack(_ uint64, _ bool, requeue bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.nacks++
	a.requeue = requeue
	return nil
}

func (a *acker) Reject(uint64, bool) error {
	return errors.New("not used")
}

// failure is a call of Fail.
type failure struct {
	queue    amqpx.Queue
	delivery amqp.Delivery
	cause    error
	ctxErr   error
}

// fakeConsumer hands the deliveries of each queue to the handle of Consume.
type fakeConsumer struct {
	mu         sync.Mutex
	deliveries map[string]chan amqp.Delivery
	consumed   map[string]int
	consumeErr map[string]error
	failures   []failure
	outcome    amqpx.Outcome
	failErr    error
}

func newFakeConsumer() *fakeConsumer {
	return &fakeConsumer{
		deliveries: map[string]chan amqp.Delivery{},
		consumed:   map[string]int{},
		consumeErr: map[string]error{},
		outcome:    amqpx.Retried,
	}
}

func (c *fakeConsumer) queue(name string) chan amqp.Delivery {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.deliveries[name] == nil {
		c.deliveries[name] = make(chan amqp.Delivery, 10)
	}
	return c.deliveries[name]
}

// Consume handles the deliveries one at a time until ctx is canceled, then
// returns once the one in progress ends, as amqpx.Conn does.
func (c *fakeConsumer) Consume(ctx context.Context, queue string, prefetch int, handle amqpx.Handle) error {
	c.mu.Lock()
	c.consumed[queue] = prefetch
	err := c.consumeErr[queue]
	c.mu.Unlock()
	if err != nil {
		return err
	}
	deliveries := c.queue(queue)
	for {
		select {
		case <-ctx.Done():
			return nil
		case d := <-deliveries:
			handle(context.WithoutCancel(ctx), d)
		}
	}
}

func (c *fakeConsumer) Fail(ctx context.Context, q amqpx.Queue, d amqp.Delivery, cause error) (amqpx.Outcome, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.failures = append(c.failures, failure{queue: q, delivery: d, cause: cause, ctxErr: ctx.Err()})
	if c.failErr != nil {
		return 0, c.failErr
	}
	return c.outcome, nil
}

func (c *fakeConsumer) failed() []failure {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]failure(nil), c.failures...)
}

func (c *fakeConsumer) prefetchOf(queue string) (int, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p, ok := c.consumed[queue]
	return p, ok
}

type consumersTestSuite struct {
	suite.Suite
	consumer   *fakeConsumer
	inbox      *fakeInbox
	transactor *inboxTransactor
	logs       *logtest.Recorder
	consumers  *Consumers
	queue      amqpx.Queue
}

func TestConsumersTestSuite(t *testing.T) {
	suite.Run(t, new(consumersTestSuite))
}

func (suite *consumersTestSuite) SetupTest() {
	suite.consumer = newFakeConsumer()
	suite.inbox = newFakeInbox()
	suite.transactor = &inboxTransactor{inbox: suite.inbox}
	var log *slog.Logger
	log, suite.logs = logtest.New()
	suite.consumers = NewConsumers(suite.consumer, suite.transactor, suite.inbox, ConsumerSettings{
		Prefetch:  5,
		Timeout:   time.Second,
		Retention: 24 * time.Hour,
	}, log)
	suite.queue = amqpx.Queue{Name: "shop.send-email", Retry: []time.Duration{time.Second}}
}

func (suite *consumersTestSuite) delivery(id string) (amqp.Delivery, *acker) {
	a := &acker{}
	return amqp.Delivery{
		Acknowledger: a, MessageId: id, Type: "orders.paid", Body: []byte(`{"order_id":1}`),
		Headers: amqp.Table{"x-request-id": "r-1"},
	}, a
}

// process runs h on d as the consumer of suite.queue.
func (suite *consumersTestSuite) process(h HandlerFunc, d amqp.Delivery) {
	suite.consumers.process(context.Background(), route{queue: suite.queue, handler: h}, d)
}

// The logs of the handler, and of the use cases it calls, carry the ids of
// the message; what a handler adds stays with its message.
func (suite *consumersTestSuite) Test_GivenMessages_WhenProcessed_ThenTheLogsOfEachHandlerCarryItsIds() {
	var scopes [][]slog.Attr
	h := func(ctx context.Context, d amqp.Delivery) error {
		scopes = append(scopes, logx.Attrs(ctx))
		logx.Add(ctx, slog.Int("user_id", 7))
		return nil
	}
	first, _ := suite.delivery("m-1")
	second, _ := suite.delivery("m-2")

	suite.process(h, first)
	suite.process(h, second)

	suite.Equal([][]slog.Attr{
		{slog.String("request_id", "r-1"), slog.String("queue", "shop.send-email"), slog.String("message_id", "m-1"), slog.String("type", "orders.paid")},
		{slog.String("request_id", "r-1"), slog.String("queue", "shop.send-email"), slog.String("message_id", "m-2"), slog.String("type", "orders.paid")},
	}, scopes)
}

// The handler's context has the request id of the message, so the events
// it publishes keep it (gormrepo.OutboxRepository stores it).
func (suite *consumersTestSuite) Test_GivenAMessageOfARequest_WhenProcessed_ThenTheHandlerHasItsRequestID() {
	var id string
	d, _ := suite.delivery("m-1")

	suite.process(func(ctx context.Context, _ amqp.Delivery) error {
		id, _ = requestid.From(ctx)
		return nil
	}, d)

	suite.Equal("r-1", id)
}

func (suite *consumersTestSuite) Test_GivenAMessageWithoutAValidRequestID_WhenProcessed_ThenItGetsANewOne() {
	for name, headers := range map[string]amqp.Table{
		"no header":  nil,
		"invalid":    {"x-request-id": `bad "id"`},
		"not a text": {"x-request-id": int32(7)},
	} {
		var id string
		var scope []slog.Attr
		d, _ := suite.delivery("m-1")
		d.Headers = headers

		suite.process(func(ctx context.Context, _ amqp.Delivery) error {
			id, _ = requestid.From(ctx)
			scope = logx.Attrs(ctx)
			return nil
		}, d)

		suite.Regexp(`^[0-9a-f]{32}$`, id, name)
		suite.Require().NotEmpty(scope, name)
		suite.Equal(slog.String("request_id", id), scope[0], name)
		suite.inbox.processed = map[string]bool{}
	}
}

func (suite *consumersTestSuite) Test_GivenANewMessage_WhenProcessed_ThenTheHandlerRunsInATransactionWithTheInboxAndItIsAcked() {
	d, a := suite.delivery("m-1")
	var got amqp.Delivery
	var inTx bool

	suite.process(func(_ context.Context, d amqp.Delivery) error {
		got, inTx = d, suite.transactor.inTx.Load()
		return nil
	}, d)

	suite.Equal("m-1", got.MessageId)
	suite.True(inTx, "the handler's writes are committed with the inbox record")
	suite.True(suite.inbox.has("shop.send-email", "m-1"))
	suite.Equal(1, a.acks)
	suite.Empty(suite.consumer.failed())
}

func (suite *consumersTestSuite) Test_GivenAMessageProcessedBefore_WhenProcessed_ThenItIsAckedWithoutRunningTheHandler() {
	d, a := suite.delivery("m-1")
	suite.inbox.processed["shop.send-email/m-1"] = true
	ran := false

	suite.process(func(context.Context, amqp.Delivery) error { ran = true; return nil }, d)

	suite.False(ran)
	suite.Equal(1, a.acks)
	suite.Equal([]logtest.Record{{
		Level:   slog.LevelInfo,
		Message: "consumer message processed before, ignored",
		Attrs:   map[string]any{"request_id": "r-1", "queue": "shop.send-email", "message_id": "m-1", "type": "orders.paid"},
	}}, suite.logs.Records())
}

func (suite *consumersTestSuite) Test_GivenTheSameMessageForAnotherConsumer_WhenProcessed_ThenItRuns() {
	d, _ := suite.delivery("m-1")
	suite.inbox.processed["shop.other/m-1"] = true
	ran := false

	suite.process(func(context.Context, amqp.Delivery) error { ran = true; return nil }, d)

	suite.True(ran, "the inbox is per consumer")
}

func (suite *consumersTestSuite) Test_GivenAHandlerThatFails_WhenProcessed_ThenTheMessageIsRetriedAndTheInboxRecordRolledBack() {
	d, a := suite.delivery("m-1")

	suite.process(func(context.Context, amqp.Delivery) error { return errors.New("database down") }, d)

	failures := suite.consumer.failed()
	suite.Require().Len(failures, 1)
	suite.Equal(suite.queue, failures[0].queue)
	suite.Equal("m-1", failures[0].delivery.MessageId)
	suite.EqualError(failures[0].cause, "database down")
	suite.False(amqpx.IsPermanent(failures[0].cause), "another attempt may work")
	suite.False(suite.inbox.has("shop.send-email", "m-1"), "the next attempt runs the handler again")
	suite.Equal(0, a.acks, "Fail acks it")
	suite.Equal(0, a.nacks)
	suite.Equal([]logtest.Record{{
		Level:   slog.LevelWarn,
		Message: "consumer message failed",
		Attrs: map[string]any{
			"request_id": "r-1", "queue": "shop.send-email", "message_id": "m-1", "type": "orders.paid",
			"outcome": "retried", "attempt": int64(1), "error": failures[0].cause,
		},
	}}, suite.logs.Records(), "ids, never the body")
}

func (suite *consumersTestSuite) Test_GivenAMessageDeadLettered_WhenProcessed_ThenTheFailureIsLoggedAsAnError() {
	suite.consumer.outcome = amqpx.DeadLettered
	d, _ := suite.delivery("m-1")

	suite.process(func(context.Context, amqp.Delivery) error { return errors.New("bad order") }, d)

	failed := logged(suite.Require(), suite.logs, "consumer message failed")
	suite.Equal(slog.LevelError, failed.Level, "someone has to look at it")
	suite.Equal("dead-lettered", failed.Attrs["outcome"])
}

func (suite *consumersTestSuite) Test_GivenAHandlerThatFailsWithADomainError_WhenProcessed_ThenTheFailureIsPermanent() {
	for _, err := range []error{
		fmt.Errorf("order 1 %w", domain.ErrNotFound),
		domain.NewError(domain.ErrInvalid, "BAD_ORDER", "bad order"),
		amqpx.Permanent(errors.New("bad body")),
	} {
		suite.consumer.failures = nil
		d, _ := suite.delivery("m-1")

		suite.process(func(context.Context, amqp.Delivery) error { return err }, d)

		failures := suite.consumer.failed()
		suite.Require().Len(failures, 1, err.Error())
		suite.True(amqpx.IsPermanent(failures[0].cause), err.Error())
		suite.ErrorIs(failures[0].cause, err)
	}
}

func (suite *consumersTestSuite) Test_GivenAMessageWithoutId_WhenProcessed_ThenItFailsForGoodWithoutRunningTheHandler() {
	d, _ := suite.delivery("")
	ran := false

	suite.process(func(context.Context, amqp.Delivery) error { ran = true; return nil }, d)

	suite.False(ran)
	failures := suite.consumer.failed()
	suite.Require().Len(failures, 1)
	suite.True(amqpx.IsPermanent(failures[0].cause))
	suite.ErrorContains(failures[0].cause, "no MessageId")
}

func (suite *consumersTestSuite) Test_GivenAHandlerThatPanics_WhenProcessed_ThenTheMessageIsRetried() {
	d, _ := suite.delivery("m-1")

	suite.process(func(context.Context, amqp.Delivery) error { panic("boom") }, d)

	failures := suite.consumer.failed()
	suite.Require().Len(failures, 1)
	suite.EqualError(failures[0].cause, "panic: boom")
	suite.False(amqpx.IsPermanent(failures[0].cause))
}

func (suite *consumersTestSuite) Test_GivenTheInboxFails_WhenProcessed_ThenTheMessageIsRetriedWithoutRunningTheHandler() {
	d, _ := suite.delivery("m-1")
	suite.inbox.markErr = errors.New("database down")
	ran := false

	suite.process(func(context.Context, amqp.Delivery) error { ran = true; return nil }, d)

	suite.False(ran)
	failures := suite.consumer.failed()
	suite.Require().Len(failures, 1)
	suite.EqualError(failures[0].cause, "record the message in the inbox: database down")
	suite.False(amqpx.IsPermanent(failures[0].cause))
}

func (suite *consumersTestSuite) Test_GivenAHandlerThatTimesOut_WhenProcessed_ThenItsContextEndsAndFailStillRuns() {
	suite.consumers.settings.Timeout = 50 * time.Millisecond
	d, _ := suite.delivery("m-1")

	suite.process(func(ctx context.Context, _ amqp.Delivery) error {
		<-ctx.Done()
		return ctx.Err()
	}, d)

	failures := suite.consumer.failed()
	suite.Require().Len(failures, 1)
	suite.ErrorIs(failures[0].cause, context.DeadlineExceeded)
	suite.NoError(failures[0].ctxErr, "Fail gets a context of its own")
}

func (suite *consumersTestSuite) Test_GivenFailCannotSendTheMessage_WhenProcessed_ThenItIsReturnedToTheQueue() {
	d, a := suite.delivery("m-1")
	suite.consumer.failErr = errors.New("retry queue not found")

	suite.process(func(context.Context, amqp.Delivery) error { return errors.New("database down") }, d)

	suite.Equal(1, a.nacks)
	suite.True(a.requeue)
	suite.Equal(0, a.acks)
	failed := logged(suite.Require(), suite.logs, "consumer message failed, returned to the queue: it could not be sent to its retry")
	suite.Equal(slog.LevelError, failed.Level)
	suite.Equal("m-1", failed.Attrs["message_id"])
	suite.Equal("database down", errorText(failed))
	suite.Equal(suite.consumer.failErr, failed.Attrs["fail_error"])
}

func (suite *consumersTestSuite) Test_GivenTheAckFails_WhenProcessed_ThenItIsLogged() {
	d, a := suite.delivery("m-1")
	a.ackErr = errors.New("channel closed")

	suite.process(func(context.Context, amqp.Delivery) error { return nil }, d)

	failed := logged(suite.Require(), suite.logs, "consumer ack failed")
	suite.Equal(slog.LevelError, failed.Level)
	suite.Equal("shop.send-email", failed.Attrs["queue"])
	suite.Equal("m-1", failed.Attrs["message_id"])
	suite.Equal("channel closed", errorText(failed))
}

// serve runs Serve in a goroutine and returns what it returns.
func (suite *consumersTestSuite) serve() chan error {
	served := make(chan error, 1)
	go func() { served <- suite.consumers.Serve() }()
	return served
}

func (suite *consumersTestSuite) wait(served chan error) error {
	select {
	case err := <-served:
		return err
	case <-time.After(5 * time.Second):
		suite.FailNow("Serve did not return")
		return nil
	}
}

func (suite *consumersTestSuite) Test_GivenHandlers_WhenServe_ThenEachQueueIsConsumedUntilShutdown() {
	other := amqpx.Queue{Name: "shop.other"}
	handled := make(chan string, 2)
	suite.consumers.Handle(suite.queue, HandlerFunc(func(_ context.Context, d amqp.Delivery) error {
		handled <- "send-email " + d.MessageId
		return nil
	}))
	suite.consumers.Handle(other, HandlerFunc(func(_ context.Context, d amqp.Delivery) error {
		handled <- "other " + d.MessageId
		return nil
	}))
	suite.Equal([]string{"shop.send-email", "shop.other"}, suite.consumers.Queues())

	served := suite.serve()
	d1, a1 := suite.delivery("m-1")
	d2, a2 := suite.delivery("m-2")
	suite.consumer.queue("shop.send-email") <- d1
	suite.consumer.queue("shop.other") <- d2

	suite.ElementsMatch([]string{"send-email m-1", "other m-2"}, []string{<-handled, <-handled})
	prefetch, ok := suite.consumer.prefetchOf("shop.other")
	suite.True(ok)
	suite.Equal(5, prefetch)
	suite.consumers.Shutdown(context.Background())
	suite.NoError(suite.wait(served))
	a1.mu.Lock()
	a2.mu.Lock()
	defer a1.mu.Unlock()
	defer a2.mu.Unlock()
	suite.Equal(1, a1.acks)
	suite.Equal(1, a2.acks)
	suite.Equal(int64(2), logged(suite.Require(), suite.logs, "consumers started").Attrs["queues"])
	suite.Zero(suite.logs.Count("consumers deleted old inbox records"), "nothing to delete")
	suite.Equal(1, suite.logs.Count("consumers stopping"))
}

func (suite *consumersTestSuite) Test_GivenTwoHandlersOfAQueue_WhenServe_ThenFails() {
	h := HandlerFunc(func(context.Context, amqp.Delivery) error { return nil })
	suite.consumers.Handle(suite.queue, h)
	suite.consumers.Handle(suite.queue, h)

	suite.EqualError(suite.consumers.Serve(), "the queue shop.send-email has two handlers")
}

func (suite *consumersTestSuite) Test_GivenAQueueThatCannotBeConsumed_WhenServe_ThenItStopsTheOthersAndFails() {
	h := HandlerFunc(func(context.Context, amqp.Delivery) error { return nil })
	suite.consumers.Handle(amqpx.Queue{Name: "shop.other"}, h)
	suite.consumers.Handle(suite.queue, h)
	suite.consumer.consumeErr["shop.send-email"] = errors.New("NOT_FOUND - no queue 'shop.send-email'")

	err := suite.wait(suite.serve())

	suite.EqualError(err, "NOT_FOUND - no queue 'shop.send-email'")
}

func (suite *consumersTestSuite) Test_GivenShutdownBeforeServe_WhenServe_ThenItReturnsAtOnce() {
	suite.consumers.Handle(suite.queue, HandlerFunc(func(context.Context, amqp.Delivery) error { return nil }))

	suite.consumers.Shutdown(context.Background())

	suite.NoError(suite.wait(suite.serve()))
	_, consumed := suite.consumer.prefetchOf("shop.send-email")
	suite.False(consumed)
}

func (suite *consumersTestSuite) Test_GivenAMessageInProgress_WhenShutdown_ThenItWaitsForIt() {
	started, release := make(chan struct{}), make(chan struct{})
	suite.consumers.Handle(suite.queue, HandlerFunc(func(context.Context, amqp.Delivery) error {
		close(started)
		<-release
		return nil
	}))
	served := suite.serve()
	d, a := suite.delivery("m-1")
	suite.consumer.queue("shop.send-email") <- d
	<-started

	stopped := make(chan struct{})
	go func() {
		suite.consumers.Shutdown(context.Background())
		close(stopped)
	}()
	select {
	case <-stopped:
		suite.FailNow("Shutdown returned with a message in progress")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	<-stopped

	suite.NoError(suite.wait(served))
	a.mu.Lock()
	defer a.mu.Unlock()
	suite.Equal(1, a.acks)
}

func (suite *consumersTestSuite) Test_GivenAMessageThatDoesNotEndInTime_WhenShutdown_ThenItGivesUpAtTheDeadline() {
	started, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	suite.consumers.Handle(suite.queue, HandlerFunc(func(context.Context, amqp.Delivery) error {
		close(started)
		<-release
		return nil
	}))
	suite.serve()
	d, _ := suite.delivery("m-1")
	suite.consumer.queue("shop.send-email") <- d
	<-started
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	suite.consumers.Shutdown(ctx)

	late := logged(suite.Require(), suite.logs, "consumers did not finish in time")
	suite.Equal(slog.LevelError, late.Level)
	suite.Equal(context.DeadlineExceeded, late.Attrs["error"])
}

func (suite *consumersTestSuite) Test_GivenNotServing_WhenShutdown_ThenItReturns() {
	suite.consumers.Shutdown(context.Background())

	suite.Zero(suite.logs.Count("consumers stopping"))
}

func (suite *consumersTestSuite) Test_GivenTheRetention_WhenServe_ThenTheOldInboxRecordsAreDeletedInBatches() {
	suite.inbox.batches = []int64{1000, 3}
	served := suite.serve()

	suite.Eventually(func() bool { return suite.logs.Count("consumers deleted old inbox records") > 0 },
		time.Second, 10*time.Millisecond)
	suite.Equal(int64(1003), logged(suite.Require(), suite.logs, "consumers deleted old inbox records").Attrs["deleted"])
	suite.consumers.Shutdown(context.Background())
	suite.NoError(suite.wait(served))
	suite.inbox.mu.Lock()
	defer suite.inbox.mu.Unlock()
	suite.Equal([]int{1000, 1000}, suite.inbox.limits)
	suite.Equal([]bool{true, true}, suite.inbox.deadlines, "each batch has its own timeout")
	suite.WithinDuration(time.Now().Add(-24*time.Hour), suite.inbox.cutoffs[0], time.Minute)
	suite.Equal(suite.inbox.cutoffs[0], suite.inbox.cutoffs[1], "the batches of a cleanup have one cutoff")
}

func (suite *consumersTestSuite) Test_GivenTheInboxCleanupFails_WhenServe_ThenItIsLoggedWithWhatWasDeleted() {
	suite.inbox.batches = []int64{1000}
	suite.inbox.deleteErr = errors.New("database down")
	served := suite.serve()

	suite.Eventually(func() bool { return suite.logs.Count("consumers inbox cleanup failed") > 0 },
		time.Second, 10*time.Millisecond)
	failed := logged(suite.Require(), suite.logs, "consumers inbox cleanup failed")
	suite.Equal("database down", errorText(failed))
	suite.Equal(int64(1000), failed.Attrs["deleted"])
	suite.consumers.Shutdown(context.Background())
	suite.NoError(suite.wait(served))
}

func (suite *consumersTestSuite) Test_GivenErrors_WhenClassify_ThenOnlyTheDomainKindsArePermanent() {
	suite.True(amqpx.IsPermanent(classify(domain.ErrConflict)))
	suite.True(amqpx.IsPermanent(classify(fmt.Errorf("user: %w", domain.ErrForbidden))))
	suite.False(amqpx.IsPermanent(classify(errors.New("timeout"))))
	suite.True(amqpx.IsPermanent(classify(amqpx.Permanent(errors.New("bad body")))))
	suite.NoError(classify(nil))
}
