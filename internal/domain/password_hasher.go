package domain

import "time"

// ErrPasswordHasherBusy is the error of a PasswordHasher that has hashes
// running up to its limit: the app answers 503, with a wait, rather than let
// the hashes take all of the CPU from the other requests. It is not a wrong
// password: the usecases return it as is.
var ErrPasswordHasherBusy = WithRetryAfter(
	NewError(ErrUnavailable, "SERVER_BUSY", "the server is busy, try again shortly"),
	time.Second,
)

type PasswordHasher interface {
	// Hash returns the hash of password, or ErrPasswordHasherBusy.
	Hash(password string) (string, error)
	// Compare returns nil when password is the one of hashedPassword,
	// ErrPasswordHasherBusy, or another error when it is not.
	Compare(hashedPassword, password string) error
	// CompareUnknown is the Compare of an account that does not exist: it takes
	// as long, so the time of a login does not tell which e-mails are
	// registered. It returns ErrPasswordHasherBusy or another error, never nil.
	CompareUnknown(password string) error
}
