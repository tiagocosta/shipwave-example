package crypto

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave-example/internal/domain"
	"golang.org/x/crypto/bcrypt"
)

type bcryptHasherTestSuite struct {
	suite.Suite
}

func TestBcryptHasherTestSuite(t *testing.T) {
	suite.Run(t, new(bcryptHasherTestSuite))
}

func (suite *bcryptHasherTestSuite) Test_GivenAPassword_WhenHashedAndCompared_ThenOnlyItMatches() {
	hasher := NewBcryptHasher(bcrypt.MinCost, 1, 0)

	hash, err := hasher.Hash("Secret-123")

	suite.Require().NoError(err)
	cost, err := bcrypt.Cost([]byte(hash))
	suite.Require().NoError(err)
	suite.Equal(bcrypt.MinCost, cost)
	suite.NoError(hasher.Compare(hash, "Secret-123"))
	suite.ErrorIs(hasher.Compare(hash, "Wrong-123"), bcrypt.ErrMismatchedHashAndPassword)
}

// A malformed hash fails before any work, and one of another cost takes
// another time: either would tell an unknown account from a known one.
func (suite *bcryptHasherTestSuite) Test_GivenAnUnknownAccount_WhenCompared_ThenItMismatchesAHashOfTheSameCost() {
	for _, cost := range []int{bcrypt.MinCost, bcrypt.DefaultCost} {
		hasher := NewBcryptHasher(cost, 1, 0)

		unknownCost, err := bcrypt.Cost([]byte(hasher.unknownHash()))

		suite.Require().NoError(err)
		suite.Equal(cost, unknownCost)
		suite.ErrorIs(hasher.CompareUnknown("Secret-123"), bcrypt.ErrMismatchedHashAndPassword)
		suite.Empty(hasher.slots, "the turn given back")
	}
}

// busy takes every turn of hasher, and gives them back at the end of the test.
func (suite *bcryptHasherTestSuite) busy(hasher *BcryptHasher) {
	for range cap(hasher.slots) {
		suite.Require().NoError(hasher.acquire())
	}
	suite.T().Cleanup(func() {
		for range cap(hasher.slots) {
			hasher.release()
		}
	})
}

func (suite *bcryptHasherTestSuite) Test_GivenEveryTurnTaken_WhenHashOrCompare_ThenTheyFailBusyAfterTheWait() {
	hasher := NewBcryptHasher(bcrypt.MinCost, 2, 50*time.Millisecond)
	suite.busy(hasher)

	start := time.Now()
	_, err := hasher.Hash("Secret-123")
	suite.ErrorIs(err, domain.ErrPasswordHasherBusy)
	suite.ErrorIs(err, domain.ErrUnavailable)
	suite.GreaterOrEqual(time.Since(start), 50*time.Millisecond, "it waited for a turn")
	suite.ErrorIs(hasher.Compare("$2a$04$x", "Secret-123"), domain.ErrPasswordHasherBusy)
	suite.ErrorIs(hasher.CompareUnknown("Secret-123"), domain.ErrPasswordHasherBusy)
}

func (suite *bcryptHasherTestSuite) Test_GivenNoWait_WhenEveryTurnIsTaken_ThenItFailsAtOnce() {
	hasher := NewBcryptHasher(bcrypt.MinCost, 1, 0)
	suite.busy(hasher)

	start := time.Now()
	_, err := hasher.Hash("Secret-123")

	suite.ErrorIs(err, domain.ErrPasswordHasherBusy)
	suite.Less(time.Since(start), 20*time.Millisecond)
}

func (suite *bcryptHasherTestSuite) Test_GivenATurnFreedDuringTheWait_WhenHash_ThenItTakesIt() {
	hasher := NewBcryptHasher(bcrypt.MinCost, 1, time.Second)
	suite.Require().NoError(hasher.acquire())
	time.AfterFunc(30*time.Millisecond, hasher.release)

	_, err := hasher.Hash("Secret-123")

	suite.NoError(err)
}

// Each hash gives its turn back, whatever its result: more hashes than turns
// wait for one and all end, never more than concurrency at once.
func (suite *bcryptHasherTestSuite) Test_GivenMoreHashesThanTurns_WhenTheyRun_ThenAtMostConcurrencyAtOnceAndAllEnd() {
	hasher := NewBcryptHasher(bcrypt.MinCost, 2, 5*time.Second)
	hash, err := hasher.Hash("Secret-123")
	suite.Require().NoError(err)

	// most is the most turns taken at once, sampled while the hashes run
	done := make(chan struct{})
	most := make(chan int)
	go func() {
		seen := 0
		for {
			select {
			case <-done:
				most <- seen
				return
			default:
				seen = max(seen, len(hasher.slots))
			}
		}
	}()
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			suite.ErrorIs(hasher.Compare(hash, "Wrong-123"), bcrypt.ErrMismatchedHashAndPassword, "it got a turn")
		})
	}
	wg.Wait()
	close(done)

	// a sample can miss the moment two run at once, so it only bounds them:
	// that two run at once is the test below
	suite.LessOrEqual(<-most, 2, "never more than two at once")
	suite.Empty(hasher.slots, "every turn given back")
}

// A turn taken leaves the others free: up to concurrency hashes run at once.
func (suite *bcryptHasherTestSuite) Test_GivenOneOfTwoTurnsTaken_WhenHash_ThenItRunsWithoutWaiting() {
	hasher := NewBcryptHasher(bcrypt.MinCost, 2, 0)
	suite.Require().NoError(hasher.acquire())
	defer hasher.release()

	_, err := hasher.Hash("Secret-123")

	suite.NoError(err, "the second turn is free")
}

func (suite *bcryptHasherTestSuite) Test_GivenAConcurrencyBelowOne_WhenNew_ThenItRunsOneAtOnce() {
	suite.Equal(1, NewBcryptHasher(bcrypt.MinCost, 0, 0).Concurrency())
	suite.Equal(4, NewBcryptHasher(bcrypt.MinCost, 4, 0).Concurrency())
	suite.Equal(time.Second, NewBcryptHasher(bcrypt.MinCost, 4, time.Second).Wait())
}
