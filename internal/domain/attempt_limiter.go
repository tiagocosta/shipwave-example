package domain

import "context"

// ErrTooManyAttempts is the error of an account, or an e-mail address, with
// too many attempts in a while, such as failed logins: the client waits the
// time of RetryAfter. It does not tell whether the account exists: the
// attempts at an unknown e-mail count too.
var ErrTooManyAttempts = NewError(ErrTooManyRequests, "TOO_MANY_ATTEMPTS", "too many attempts, try again later")

// AttemptLimiter limits the attempts of a key, such as the logins of an
// e-mail, across every instance of the app.
type AttemptLimiter interface {
	// Attempt counts an attempt of key. Past the limit, it returns
	// ErrTooManyAttempts, with the wait (see RetryAfter), and does not count
	// it. A failure of the limiter itself lets the attempt through.
	Attempt(ctx context.Context, key string) error
	// Reset forgets the attempts of key, such as after a successful login.
	Reset(ctx context.Context, key string)
}
