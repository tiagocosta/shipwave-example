package messaging

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave-example/internal/framework/models"
	"github.com/tiagocosta/shipwave/pkg/logtest"
)

// fakeTransactor runs the function as a transaction would, counting them.
type fakeTransactor struct {
	transactions int
}

func (t *fakeTransactor) WithinTransaction(ctx context.Context, fn func(ctx context.Context) error) error {
	t.transactions++
	return fn(ctx)
}

// fakeOutbox keeps the events in memory.
type fakeOutbox struct {
	mu       sync.Mutex
	messages []models.OutboxMessage
	lockErr  error
	markErr  error
	// batches are what the batches of a cleanup delete, in order; after
	// them, a batch deletes nothing, or fails with deleteErr.
	batches   []int64
	deleteErr error
	// deleteBlock, when set, holds each batch until it is closed or the
	// batch is canceled.
	deleteBlock chan struct{}
	// canceled tells that a held batch gave up, canceled.
	canceled bool
	cutoffs  []time.Time
	limits   []int
	// deadlines has the time left to the deadline of each batch.
	deadlines []time.Duration
}

func (o *fakeOutbox) add(topic, payload string) models.OutboxMessage {
	return o.addFrom("", topic, payload)
}

// addFrom adds an event published by the request of requestID.
func (o *fakeOutbox) addFrom(requestID, topic, payload string) models.OutboxMessage {
	o.mu.Lock()
	defer o.mu.Unlock()
	m := models.OutboxMessage{ID: uuid.New(), Topic: topic, Payload: payload, RequestID: requestID, CreatedAt: time.Now()}
	o.messages = append(o.messages, m)
	return m
}

func (o *fakeOutbox) LockPending(_ context.Context, limit int) ([]models.OutboxMessage, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.lockErr != nil {
		return nil, o.lockErr
	}
	var pending []models.OutboxMessage
	for _, m := range o.messages {
		if m.PublishedAt == nil && len(pending) < limit {
			pending = append(pending, m)
		}
	}
	return pending, nil
}

func (o *fakeOutbox) MarkPublished(_ context.Context, ids []uuid.UUID, at time.Time) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.markErr != nil {
		return o.markErr
	}
	for _, id := range ids {
		for i := range o.messages {
			if o.messages[i].ID == id {
				o.messages[i].PublishedAt = &at
			}
		}
	}
	return nil
}

func (o *fakeOutbox) DeletePublishedBefore(ctx context.Context, cutoff time.Time, limit int) (int64, error) {
	if o.deleteBlock != nil {
		select {
		case <-o.deleteBlock:
		case <-ctx.Done():
			// a batch takes a while to give up
			time.Sleep(20 * time.Millisecond)
			o.mu.Lock()
			o.canceled = true
			o.mu.Unlock()
			return 0, ctx.Err()
		}
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.cutoffs = append(o.cutoffs, cutoff)
	o.limits = append(o.limits, limit)
	deadline, _ := ctx.Deadline()
	o.deadlines = append(o.deadlines, time.Until(deadline))
	if len(o.batches) == 0 {
		return 0, o.deleteErr
	}
	deleted := o.batches[0]
	o.batches = o.batches[1:]
	return deleted, nil
}

func (o *fakeOutbox) pending() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	n := 0
	for _, m := range o.messages {
		if m.PublishedAt == nil {
			n++
		}
	}
	return n
}

// errNotConfirmed is the error of a message the fakeBroker rejects.
var errNotConfirmed = errors.New("not confirmed")

// fakeBroker records the messages it confirms; failOn makes it reject the
// message of that topic.
type fakeBroker struct {
	mu        sync.Mutex
	published []published
	failOn    string
	err       error
	deadline  bool
}

type published struct {
	ctx           context.Context
	exchange, key string
	msg           amqp.Publishing
}

func (b *fakeBroker) PublishConfirmed(ctx context.Context, exchange, key string, msg amqp.Publishing) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	_, b.deadline = ctx.Deadline()
	if b.err != nil || key == b.failOn {
		return errors.Join(b.err, errNotConfirmed)
	}
	b.published = append(b.published, published{ctx, exchange, key, msg})
	return nil
}

func (b *fakeBroker) keys() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var keys []string
	for _, p := range b.published {
		keys = append(keys, p.key)
	}
	return keys
}

// logged returns the record with message, failing the test without it.
func logged(require *require.Assertions, logs *logtest.Recorder, message string) logtest.Record {
	record, ok := logs.Find(message)
	require.True(ok, "%q in %v", message, logs.Messages())
	return record
}

// errorText is the error of record, as text.
func errorText(record logtest.Record) string {
	return fmt.Sprint(record.Attrs["error"])
}

type relayTestSuite struct {
	suite.Suite
	transactor *fakeTransactor
	outbox     *fakeOutbox
	broker     *fakeBroker
	logs       *logtest.Recorder
	relay      *Relay
}

func TestRelayTestSuite(t *testing.T) {
	suite.Run(t, new(relayTestSuite))
}

func (suite *relayTestSuite) SetupTest() {
	suite.transactor, suite.outbox, suite.broker = &fakeTransactor{}, &fakeOutbox{}, &fakeBroker{}
	var log *slog.Logger
	log, suite.logs = logtest.New()
	suite.relay = NewRelay(suite.transactor, suite.outbox, suite.broker, RelaySettings{
		Exchange:  "shop.events",
		Interval:  10 * time.Millisecond,
		BatchSize: 2,
		Retention: 24 * time.Hour,
	}, log)
}

func (suite *relayTestSuite) Test_GivenAPendingEvent_WhenDrain_ThenItIsPublishedAndMarked() {
	event := suite.outbox.add("users.activated", `{"user_id":7}`)

	suite.relay.drain(context.Background())

	suite.Require().Len(suite.broker.published, 1)
	p := suite.broker.published[0]
	suite.Equal("shop.events", p.exchange)
	suite.Equal("users.activated", p.key)
	suite.Equal(event.ID.String(), p.msg.MessageId, "the consumers tell a redelivered message apart by it")
	suite.Equal("users.activated", p.msg.Type)
	suite.Equal("shipwave-example", p.msg.AppId, "the consumers of other apps tell where it came from")
	suite.Equal("application/json", p.msg.ContentType)
	suite.Equal(amqp.Persistent, p.msg.DeliveryMode)
	suite.Equal(event.CreatedAt, p.msg.Timestamp)
	suite.Equal(`{"user_id":7}`, string(p.msg.Body))
	suite.Empty(p.msg.Headers, "no request id")
	suite.Zero(suite.outbox.pending())
	suite.True(suite.broker.deadline, "a batch has a timeout")
}

func (suite *relayTestSuite) Test_GivenAnEventOfARequest_WhenDrain_ThenItsMessageAndRecordHaveTheRequestID() {
	event := suite.outbox.addFrom("r-1", "users.activated", `{"user_id":7}`)

	suite.relay.drain(context.Background())

	suite.Require().Len(suite.broker.published, 1)
	suite.Equal(amqp.Table{"x-request-id": "r-1"}, suite.broker.published[0].msg.Headers)
	published := logged(suite.Require(), suite.logs, "outbox relay published event")
	suite.Equal(map[string]any{"event_id": event.ID.String(), "topic": "users.activated", "request_id": "r-1"}, published.Attrs)
}

func (suite *relayTestSuite) Test_GivenTheBrokerRejectsAnEventOfARequest_WhenDrain_ThenTheFailureHasTheRequestID() {
	suite.outbox.addFrom("r-1", "a", "{}")
	suite.broker.failOn = "a"

	suite.relay.drain(context.Background())

	suite.Equal("r-1", logged(suite.Require(), suite.logs, "outbox relay failed").Attrs["request_id"])
}

func (suite *relayTestSuite) Test_GivenMoreEventsThanABatch_WhenDrain_ThenAllArePublishedInOrder() {
	for _, topic := range []string{"a", "b", "c", "d", "e"} {
		suite.outbox.add(topic, "{}")
	}

	suite.relay.drain(context.Background())

	suite.Equal([]string{"a", "b", "c", "d", "e"}, suite.broker.keys())
	suite.Zero(suite.outbox.pending())
	suite.Equal(3, suite.transactor.transactions, "batches of 2, the last one found 1")
}

func (suite *relayTestSuite) Test_GivenAFullLastBatch_WhenDrain_ThenItLooksOnceMore() {
	suite.outbox.add("a", "{}")
	suite.outbox.add("b", "{}")

	suite.relay.drain(context.Background())

	suite.Equal(2, suite.transactor.transactions, "a full batch may not be the last one")
}

func (suite *relayTestSuite) Test_GivenAnEmptyOutbox_WhenDrain_ThenNothingIsPublished() {
	suite.relay.drain(context.Background())

	suite.Empty(suite.broker.published)
	suite.Equal(1, suite.transactor.transactions)
	suite.Empty(suite.logs.Records())
}

func (suite *relayTestSuite) Test_GivenTheBrokerRejectsAnEvent_WhenDrain_ThenTheOnesBeforeItAreMarkedAndTheRestWait() {
	first := suite.outbox.add("a", "{}")
	rejected := suite.outbox.add("b", "{}")
	suite.outbox.add("c", "{}")
	suite.broker.failOn = "b"

	suite.relay.drain(context.Background())

	suite.Equal([]string{"a"}, suite.broker.keys())
	suite.Equal(2, suite.outbox.pending(), "b and c wait for the next round")
	failed := logged(suite.Require(), suite.logs, "outbox relay failed")
	suite.Equal(slog.LevelError, failed.Level)
	suite.Contains(errorText(failed), "publish event "+rejected.ID.String()+" (b)")
	suite.ErrorIs(failed.Attrs["error"].(error), errNotConfirmed, "the broker's error is kept")
	suite.Equal(rejected.ID.String(), failed.Attrs["event_id"])
	suite.Equal("b", failed.Attrs["topic"])
	suite.NotContains(failed.Attrs, "request_id", "the event has none")
	suite.Equal(10*time.Millisecond, failed.Attrs["retry_every"])
	suite.Equal(1, suite.transactor.transactions, "it stops at the failure")
	published := logged(suite.Require(), suite.logs, "outbox relay published event")
	suite.Equal(slog.LevelDebug, published.Level)
	suite.Equal(map[string]any{"event_id": first.ID.String(), "topic": "a"}, published.Attrs)
	suite.Equal(1, suite.logs.Count("outbox relay published event"), "only a")
}

func (suite *relayTestSuite) Test_GivenAnOutage_WhenDrainFailsAgain_ThenItIsLoggedOnceAndTheRecoveryToo() {
	suite.outbox.add("a", "{}")
	suite.broker.err = errors.New("amqpx: not connected to the broker")

	suite.relay.drain(context.Background())
	suite.relay.drain(context.Background())

	suite.Equal([]string{"outbox relay failed"}, suite.logs.Messages(), "the outage is logged once")
	suite.Contains(errorText(suite.logs.Records()[0]), "not connected")

	suite.broker.err = nil
	suite.relay.drain(context.Background())
	suite.relay.drain(context.Background())

	suite.Equal([]string{"outbox relay failed", "outbox relay published event", "outbox relay publishing again"},
		suite.logs.Messages(), "the recovery too")
	suite.Equal(slog.LevelInfo, suite.logs.Records()[2].Level)
	suite.Zero(suite.outbox.pending())
}

func (suite *relayTestSuite) Test_GivenTheOutboxCannotBeRead_WhenDrain_ThenNothingIsPublished() {
	suite.outbox.add("a", "{}")
	suite.outbox.lockErr = errors.New("connection refused")

	suite.relay.drain(context.Background())

	suite.Empty(suite.broker.published)
	failed := logged(suite.Require(), suite.logs, "outbox relay failed")
	suite.Contains(errorText(failed), "read the outbox: connection refused")
	suite.NotContains(failed.Attrs, "event_id", "no event failed")
}

func (suite *relayTestSuite) Test_GivenTheEventsCannotBeMarked_WhenPublishBatch_ThenItFailsSoTheTransactionRollsBack() {
	suite.outbox.add("a", "{}")
	suite.outbox.markErr = errors.New("connection refused")

	locked, err := suite.relay.publishBatch(context.Background())

	suite.ErrorContains(err, "mark the events as published: connection refused")
	suite.Zero(locked)
	suite.Equal(1, suite.outbox.pending(), "published again next round: the consumers drop the copy")
}

func (suite *relayTestSuite) Test_GivenACanceledContext_WhenDrain_ThenNothingRuns() {
	suite.outbox.add("a", "{}")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	suite.relay.drain(ctx)

	suite.Zero(suite.transactor.transactions)
}

func (suite *relayTestSuite) Test_GivenPublishedEvents_WhenCleanup_ThenTheOnesPastTheRetentionAreDeletedInBatches() {
	suite.outbox.batches = []int64{1000, 1000, 3}

	suite.relay.cleanup(context.Background())

	suite.Equal([]int{1000, 1000, 1000}, suite.outbox.limits)
	suite.Require().Len(suite.outbox.cutoffs, 3)
	suite.WithinDuration(time.Now().Add(-24*time.Hour), suite.outbox.cutoffs[0], time.Second)
	suite.Equal(suite.outbox.cutoffs[0], suite.outbox.cutoffs[2], "the batches of a cleanup have one cutoff")
	for i, left := range suite.outbox.deadlines {
		suite.InDelta(30*time.Second, left, float64(time.Second), "each batch has its own timeout: batch %d", i)
	}
	suite.Equal([]logtest.Record{{
		Level:   slog.LevelInfo,
		Message: "outbox relay deleted published events",
		Attrs:   map[string]any{"deleted": int64(2003)},
	}}, suite.logs.Records())
}

func (suite *relayTestSuite) Test_GivenNothingToDelete_WhenCleanup_ThenNothingIsLogged() {
	suite.relay.cleanup(context.Background())

	suite.Empty(suite.logs.Records())
}

func (suite *relayTestSuite) Test_GivenABatchFails_WhenCleanup_ThenItIsLoggedWithWhatWasDeleted() {
	suite.outbox.batches = []int64{1000}
	suite.outbox.deleteErr = errors.New("connection refused")

	suite.relay.cleanup(context.Background())

	failed := logged(suite.Require(), suite.logs, "outbox relay cleanup failed")
	suite.Equal(slog.LevelError, failed.Level)
	suite.Equal("connection refused", errorText(failed))
	suite.Equal(int64(1000), failed.Attrs["deleted"])
	suite.Len(suite.outbox.limits, 2)
}

func (suite *relayTestSuite) Test_GivenTheRelayStopping_WhenCleanup_ThenTheCanceledBatchIsNotAnError() {
	suite.outbox.deleteBlock = make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	suite.relay.cleanup(ctx)

	suite.Empty(suite.logs.Records())
}

func (suite *relayTestSuite) Test_GivenALongCleanup_WhenStarted_ThenTheEventsArePublishedMeanwhile() {
	suite.outbox.deleteBlock = make(chan struct{})
	suite.outbox.add("during", "{}")
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() {
		suite.relay.Start(ctx)
		close(stopped)
	}()

	suite.Eventually(func() bool { return suite.outbox.pending() == 0 }, time.Second, 5*time.Millisecond,
		"published while the cleanup runs")
	suite.outbox.add("after", "{}")
	suite.Eventually(func() bool { return suite.outbox.pending() == 0 }, time.Second, 5*time.Millisecond,
		"published on a tick while the cleanup runs")

	cancel()
	select {
	case <-stopped:
	case <-time.After(time.Second):
		suite.Fail("the relay did not stop")
	}
	suite.Equal([]string{"during", "after"}, suite.broker.keys())
	suite.outbox.mu.Lock()
	suite.True(suite.outbox.canceled, "the relay stops once the cleanup has")
	suite.outbox.mu.Unlock()
	suite.Equal(1, suite.logs.Count("outbox relay stopped"))
	suite.Zero(suite.logs.Count("outbox relay cleanup failed"), "a cleanup canceled by the stop is no failure")
}

func (suite *relayTestSuite) Test_GivenAStartedRelay_WhenEventsArrive_ThenTheyArePublishedUntilItStops() {
	suite.outbox.add("before", "{}")
	suite.outbox.batches = []int64{1}
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() {
		suite.relay.Start(ctx)
		close(stopped)
	}()

	suite.Eventually(func() bool { return suite.outbox.pending() == 0 }, time.Second, 5*time.Millisecond, "published at start")
	suite.Eventually(func() bool { return suite.logs.Count("outbox relay deleted published events") == 1 }, time.Second, 5*time.Millisecond,
		"cleaned up at start")
	suite.outbox.add("after", "{}")
	suite.Eventually(func() bool { return suite.outbox.pending() == 0 }, time.Second, 5*time.Millisecond, "published on a tick")

	cancel()
	select {
	case <-stopped:
	case <-time.After(time.Second):
		suite.Fail("the relay did not stop")
	}
	suite.Equal([]string{"before", "after"}, suite.broker.keys())
	suite.Equal(1, suite.logs.Count("outbox relay stopped"))
}
