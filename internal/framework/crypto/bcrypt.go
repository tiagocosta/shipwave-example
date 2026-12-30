package crypto

import (
	"fmt"
	"time"

	"github.com/tiagocosta/shipwave-example/internal/domain"
	"golang.org/x/crypto/bcrypt"
)

// BcryptHasher hashes the passwords with bcrypt, at most concurrency at once.
// A hash takes ~0.2s of CPU at cost 12: without a limit, a burst of logins
// or sign-ups takes all of the CPU, and every request of the app slows down
// until the readiness fails, as a load test showed at ~60 logins a second.
// Past the limit, a hash waits up to wait for its turn, then fails with
// domain.ErrPasswordHasherBusy, answered with 503.
type BcryptHasher struct {
	cost  int
	slots chan struct{}
	wait  time.Duration
}

// NewBcryptHasher returns a hasher of cost that runs at most concurrency
// hashes at once (at least 1), each waiting up to wait for its turn.
func NewBcryptHasher(cost, concurrency int, wait time.Duration) *BcryptHasher {
	return &BcryptHasher{cost: cost, slots: make(chan struct{}, max(1, concurrency)), wait: wait}
}

func (b *BcryptHasher) Hash(password string) (string, error) {
	if err := b.acquire(); err != nil {
		return "", err
	}
	defer b.release()
	bytes, err := bcrypt.GenerateFromPassword([]byte(password), b.cost)
	return string(bytes), err
}

func (b *BcryptHasher) Compare(hashedPassword, password string) error {
	if err := b.acquire(); err != nil {
		return err
	}
	defer b.release()
	return bcrypt.CompareHashAndPassword([]byte(hashedPassword), []byte(password))
}

// CompareUnknown compares password with a hash of no password, of the same
// cost as the ones of Hash, taking a turn as Compare does.
func (b *BcryptHasher) CompareUnknown(password string) error {
	if err := b.Compare(b.unknownHash(), password); err != nil {
		return err
	}
	return bcrypt.ErrMismatchedHashAndPassword
}

// unknownHash is a well-formed hash of b.cost, with a made-up salt and digest:
// bcrypt does all of the work before it finds that the digest differs, while
// a malformed hash would fail at once.
func (b *BcryptHasher) unknownHash() string {
	return fmt.Sprintf("$2a$%02d$%s", b.cost, "abcdefghijklmnopqrstuuABCDEFGHIJKLMNOPQRSTUVWXYZ01234")
}

// Concurrency is the most hashes at once.
func (b *BcryptHasher) Concurrency() int { return cap(b.slots) }

// Wait is how long a hash waits for its turn.
func (b *BcryptHasher) Wait() time.Duration { return b.wait }

// acquire takes a turn, waiting up to b.wait for one.
func (b *BcryptHasher) acquire() error {
	select {
	case b.slots <- struct{}{}:
		return nil
	default:
	}
	timer := time.NewTimer(b.wait)
	defer timer.Stop()
	select {
	case b.slots <- struct{}{}:
		return nil
	case <-timer.C:
		return domain.ErrPasswordHasherBusy
	}
}

func (b *BcryptHasher) release() { <-b.slots }
