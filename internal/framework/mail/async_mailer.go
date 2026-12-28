package mail

import (
	"context"
	"log/slog"
	"sync"

	"github.com/tiagocosta/shipwave-example/internal/domain"
)

var _ domain.Mailer = (*AsyncMailer)(nil)

// AsyncMailer sends the emails of next in the background, after the request
// answers: a slow or unreachable mail server does not hold the sign-ups and
// the password resets, a client that gives up does not cancel the email, and
// the time of the answer does not tell whether the address has an account.
//
// The emails wait in a queue. When it is full, as when the mail server is down
// for a while, the email is dropped and logged: the user can ask for it again
// (resend activation, forgot password). A failed send is logged too, with the
// request id of the request that asked for it. Close sends those still in the
// queue, on shutdown.
type AsyncMailer struct {
	next  domain.Mailer
	log   *slog.Logger
	queue chan email
	// mu guards closed: no email is queued after Close closes the queue.
	mu      sync.RWMutex
	closed  bool
	workers sync.WaitGroup
}

// email is one email in the queue: the kind names it in the logs.
type email struct {
	ctx  context.Context
	kind string
	send func(ctx context.Context) error
}

// NewAsyncMailer sends the emails through next, as many at once as workers
// (at least 1), with up to queueSize (at least 1) waiting.
func NewAsyncMailer(next domain.Mailer, workers, queueSize int, log *slog.Logger) *AsyncMailer {
	a := &AsyncMailer{
		next:  next,
		log:   log,
		queue: make(chan email, max(1, queueSize)),
	}
	for range max(1, workers) {
		a.workers.Go(a.work)
	}
	return a
}

// SendActivationEmail queues the email and returns at once, with no error.
func (a *AsyncMailer) SendActivationEmail(ctx context.Context, toEmail, firstName, activationToken string) error {
	a.enqueue(ctx, "activation", func(ctx context.Context) error {
		return a.next.SendActivationEmail(ctx, toEmail, firstName, activationToken)
	})
	return nil
}

// SendPasswordResetEmail queues the email and returns at once, with no error.
func (a *AsyncMailer) SendPasswordResetEmail(ctx context.Context, toEmail, firstName, resetToken string) error {
	a.enqueue(ctx, "password reset", func(ctx context.Context) error {
		return a.next.SendPasswordResetEmail(ctx, toEmail, firstName, resetToken)
	})
	return nil
}

// Close stops taking emails and waits for those in the queue to be sent,
// until ctx ends.
func (a *AsyncMailer) Close(ctx context.Context) error {
	a.mu.Lock()
	if !a.closed {
		a.closed = true
		close(a.queue)
	}
	a.mu.Unlock()

	done := make(chan struct{})
	go func() {
		a.workers.Wait()
		close(done)
	}()

	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// enqueue keeps the values of ctx, such as the request id and the trace, but
// not its end: the request answers before the email is sent.
func (a *AsyncMailer) enqueue(ctx context.Context, kind string, send func(ctx context.Context) error) {
	a.mu.RLock()
	defer a.mu.RUnlock()

	if a.closed {
		a.dropped(ctx, "email dropped: the mailer is closed", kind)
		return
	}

	select {
	case a.queue <- email{ctx: context.WithoutCancel(ctx), kind: kind, send: send}:
	default:
		a.dropped(ctx, "email dropped: the queue is full", kind)
	}
}

func (a *AsyncMailer) dropped(ctx context.Context, msg, kind string) {
	a.log.LogAttrs(ctx, slog.LevelError, msg, slog.String("email", kind))
}

func (a *AsyncMailer) work() {
	for e := range a.queue {
		a.send(e)
	}
}

// send logs a failure, and a panic, which out of a request has no middleware
// to recover it and would stop the app.
func (a *AsyncMailer) send(e email) {
	defer func() {
		if r := recover(); r != nil {
			a.log.LogAttrs(e.ctx, slog.LevelError, "sending an email panicked",
				slog.String("email", e.kind), slog.Any("panic", r))
		}
	}()

	if err := e.send(e.ctx); err != nil {
		a.log.LogAttrs(e.ctx, slog.LevelError, "sending an email failed",
			slog.String("email", e.kind), slog.Any("error", err))
	}
}
