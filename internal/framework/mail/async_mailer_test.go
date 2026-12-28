package mail

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave/pkg/logtest"
	"github.com/tiagocosta/shipwave/pkg/requestid"
)

// sentEmail is a call to the fakeMailer.
type sentEmail struct {
	ctx                   context.Context
	kind, to, name, token string
}

// fakeMailer records the emails it is asked to send, on sent. While release
// is open-ended (not closed), every send waits for it.
type fakeMailer struct {
	sent    chan sentEmail
	release chan struct{}
	err     error
	// panics makes the sends panic with it.
	panics any
}

func newFakeMailer() *fakeMailer {
	release := make(chan struct{})
	close(release)
	return &fakeMailer{sent: make(chan sentEmail, 100), release: release}
}

// hold makes the sends wait until the returned func is called.
func (f *fakeMailer) hold() func() {
	f.release = make(chan struct{})
	var once sync.Once
	return func() { once.Do(func() { close(f.release) }) }
}

func (f *fakeMailer) record(ctx context.Context, kind, to, name, token string) error {
	f.sent <- sentEmail{ctx: ctx, kind: kind, to: to, name: name, token: token}
	<-f.release
	if f.panics != nil {
		panic(f.panics)
	}
	return f.err
}

func (f *fakeMailer) SendActivationEmail(ctx context.Context, toEmail, firstName, activationToken string) error {
	return f.record(ctx, "activation", toEmail, firstName, activationToken)
}

func (f *fakeMailer) SendWelcomeEmail(ctx context.Context, toEmail, firstName string) error {
	return f.record(ctx, "welcome", toEmail, firstName, "")
}

func (f *fakeMailer) SendPasswordResetEmail(ctx context.Context, toEmail, firstName, resetToken string) error {
	return f.record(ctx, "password reset", toEmail, firstName, resetToken)
}

type asyncMailerTestSuite struct {
	suite.Suite
	next   *fakeMailer
	logs   *logtest.Recorder
	log    *slog.Logger
	mailer *AsyncMailer
}

func TestAsyncMailerTestSuite(t *testing.T) {
	suite.Run(t, new(asyncMailerTestSuite))
}

func (suite *asyncMailerTestSuite) SetupTest() {
	suite.next = newFakeMailer()
	suite.log, suite.logs = logtest.New()
}

func (suite *asyncMailerTestSuite) TearDownTest() {
	if suite.mailer != nil {
		suite.Require().NoError(suite.mailer.Close(context.Background()))
	}
}

func (suite *asyncMailerTestSuite) start(workers, queueSize int) {
	suite.mailer = NewAsyncMailer(suite.next, workers, queueSize, suite.log)
}

// received waits for the next email given to next.
func (suite *asyncMailerTestSuite) received() sentEmail {
	select {
	case e := <-suite.next.sent:
		return e
	case <-time.After(2 * time.Second):
		suite.FailNow("no email was sent")
		return sentEmail{}
	}
}

func (suite *asyncMailerTestSuite) assertNoMoreSent() {
	select {
	case e := <-suite.next.sent:
		suite.Failf("an email was sent", "%+v", e)
	case <-time.After(50 * time.Millisecond):
	}
}

// eventually waits for the log message.
func (suite *asyncMailerTestSuite) eventually(message string) logtest.Record {
	var record logtest.Record
	suite.Eventually(func() bool {
		var ok bool
		record, ok = suite.logs.Find(message)
		return ok
	}, 2*time.Second, 5*time.Millisecond, message)
	return record
}

func (suite *asyncMailerTestSuite) Test_GivenAnActivation_WhenSend_ThenItIsSentThroughNext() {
	suite.start(1, 10)

	suite.Require().NoError(suite.mailer.SendActivationEmail(context.Background(), "john@example.com", "John", "tok"))

	e := suite.received()
	suite.Equal(sentEmail{ctx: e.ctx, kind: "activation", to: "john@example.com", name: "John", token: "tok"}, e)
}

func (suite *asyncMailerTestSuite) Test_GivenAPasswordReset_WhenSend_ThenItIsSentThroughNext() {
	suite.start(1, 10)

	suite.Require().NoError(suite.mailer.SendPasswordResetEmail(context.Background(), "john@example.com", "John", "r1"))

	e := suite.received()
	suite.Equal(sentEmail{ctx: e.ctx, kind: "password reset", to: "john@example.com", name: "John", token: "r1"}, e)
}

func (suite *asyncMailerTestSuite) Test_GivenASlowMailServer_WhenSend_ThenItReturnsAtOnce() {
	release := suite.next.hold()
	defer release()
	suite.start(1, 10)

	start := time.Now()
	suite.Require().NoError(suite.mailer.SendActivationEmail(context.Background(), "john@example.com", "John", "tok"))
	suite.Require().NoError(suite.mailer.SendPasswordResetEmail(context.Background(), "john@example.com", "John", "r1"))

	suite.Less(time.Since(start), 100*time.Millisecond)
	suite.Equal("activation", suite.received().kind, "sending while the request answered")
}

func (suite *asyncMailerTestSuite) Test_GivenTheRequestEnded_WhenTheEmailIsSent_ThenItsContextIsNotCanceledButKeepsItsValues() {
	release := suite.next.hold()
	suite.start(1, 10)
	ctx, cancel := context.WithCancel(requestid.With(context.Background(), "req-1"))

	suite.Require().NoError(suite.mailer.SendActivationEmail(ctx, "john@example.com", "John", "tok"))
	suite.Require().NoError(suite.mailer.SendActivationEmail(ctx, "jane@example.com", "Jane", "tok2"))
	cancel()
	release()

	for _, to := range []string{"john@example.com", "jane@example.com"} {
		e := suite.received()
		suite.Equal(to, e.to)
		suite.NoError(e.ctx.Err(), "the end of the request does not cancel the email")
		id, ok := requestid.From(e.ctx)
		suite.True(ok)
		suite.Equal("req-1", id, "the logs of the send have the request id")
	}
}

func (suite *asyncMailerTestSuite) Test_GivenAFailedSend_WhenSend_ThenTheFailureIsLogged() {
	suite.next.err = errors.New("smtp: connection refused")
	suite.start(1, 10)

	suite.Require().NoError(suite.mailer.SendPasswordResetEmail(context.Background(), "john@example.com", "John", "r1"))

	record := suite.eventually("sending an email failed")
	suite.Equal(slog.LevelError, record.Level)
	suite.Equal("password reset", record.Attrs["email"])
	suite.Equal("smtp: connection refused", record.Attrs["error"].(error).Error())
	suite.NotContains(record.Attrs, "to", "the address is not logged")
}

func (suite *asyncMailerTestSuite) Test_GivenASendThatPanics_WhenSend_ThenThePanicIsLoggedAndTheNextEmailsAreSent() {
	suite.next.panics = "nil mailer"
	suite.start(1, 10)

	suite.Require().NoError(suite.mailer.SendActivationEmail(context.Background(), "a@example.com", "A", "1"))
	record := suite.eventually("sending an email panicked")
	suite.Equal(slog.LevelError, record.Level)
	suite.Equal("activation", record.Attrs["email"])
	suite.Equal("nil mailer", record.Attrs["panic"])
	suite.received()

	suite.Require().NoError(suite.mailer.SendActivationEmail(context.Background(), "b@example.com", "B", "2"))
	suite.Equal("b@example.com", suite.received().to, "the worker goes on")
}

func (suite *asyncMailerTestSuite) Test_GivenAFullQueue_WhenSend_ThenTheEmailIsDroppedAndLogged() {
	release := suite.next.hold()
	suite.start(1, 1)

	suite.Require().NoError(suite.mailer.SendActivationEmail(context.Background(), "a@example.com", "A", "1"))
	suite.Equal("a@example.com", suite.received().to, "the worker holds the first")
	suite.Require().NoError(suite.mailer.SendActivationEmail(context.Background(), "b@example.com", "B", "2"))
	suite.Require().NoError(suite.mailer.SendPasswordResetEmail(context.Background(), "c@example.com", "C", "3"))

	record, ok := suite.logs.Find("email dropped: the queue is full")
	suite.Require().True(ok)
	suite.Equal(slog.LevelError, record.Level)
	suite.Equal("password reset", record.Attrs["email"])
	suite.Equal(1, suite.logs.Count("email dropped: the queue is full"))

	release()
	suite.Equal("b@example.com", suite.received().to, "the queued one is sent")
	suite.assertNoMoreSent()
}

func (suite *asyncMailerTestSuite) Test_GivenWorkers_WhenSend_ThenAsManyAreSentAtOnce() {
	release := suite.next.hold()
	defer release()
	suite.start(3, 10)

	for range 4 {
		suite.Require().NoError(suite.mailer.SendActivationEmail(context.Background(), "john@example.com", "John", "tok"))
	}

	for range 3 {
		suite.received()
	}
	suite.assertNoMoreSent()
}

func (suite *asyncMailerTestSuite) Test_GivenLessThanOne_WhenNewAsyncMailer_ThenOneWorkerAndOneInTheQueue() {
	release := suite.next.hold()
	suite.start(0, 0)

	suite.Require().NoError(suite.mailer.SendActivationEmail(context.Background(), "a@example.com", "A", "1"))
	suite.Equal("a@example.com", suite.received().to, "one worker")
	suite.Require().NoError(suite.mailer.SendActivationEmail(context.Background(), "b@example.com", "B", "2"))
	suite.Equal(0, suite.logs.Count("email dropped: the queue is full"), "one in the queue")
	suite.Require().NoError(suite.mailer.SendActivationEmail(context.Background(), "c@example.com", "C", "3"))
	suite.Equal(1, suite.logs.Count("email dropped: the queue is full"))

	release()
	suite.Equal("b@example.com", suite.received().to)
}

func (suite *asyncMailerTestSuite) Test_GivenQueuedEmails_WhenClose_ThenTheyAreSentFirst() {
	release := suite.next.hold()
	suite.start(1, 10)
	for _, to := range []string{"a@example.com", "b@example.com", "c@example.com"} {
		suite.Require().NoError(suite.mailer.SendActivationEmail(context.Background(), to, "X", "t"))
	}
	time.AfterFunc(50*time.Millisecond, release)

	suite.Require().NoError(suite.mailer.Close(context.Background()))

	suite.Len(suite.next.sent, 3, "every queued email was sent before Close returned")
}

func (suite *asyncMailerTestSuite) Test_GivenAClosedMailer_WhenSend_ThenTheEmailIsDroppedAndLogged() {
	suite.start(1, 10)
	suite.Require().NoError(suite.mailer.Close(context.Background()))

	suite.Require().NoError(suite.mailer.SendActivationEmail(context.Background(), "john@example.com", "John", "tok"))

	record, ok := suite.logs.Find("email dropped: the mailer is closed")
	suite.Require().True(ok)
	suite.Equal(slog.LevelError, record.Level)
	suite.Equal("activation", record.Attrs["email"])
	suite.assertNoMoreSent()
	suite.NoError(suite.mailer.Close(context.Background()), "closing twice")
}

func (suite *asyncMailerTestSuite) Test_GivenAStuckMailServer_WhenCloseUntilAContextEnds_ThenItReturnsWhenItEnds() {
	release := suite.next.hold()
	defer release()
	suite.start(1, 10)
	suite.Require().NoError(suite.mailer.SendActivationEmail(context.Background(), "john@example.com", "John", "tok"))
	suite.received()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	start := time.Now()
	err := suite.mailer.Close(ctx)

	suite.ErrorIs(err, context.DeadlineExceeded)
	suite.Less(time.Since(start), time.Second)
	release()
}
