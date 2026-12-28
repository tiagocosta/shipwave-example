package auth

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave-example/internal/mocks"
	"github.com/tiagocosta/shipwave/pkg/logtest"
)

type tokenCleanupTestSuite struct {
	suite.Suite
	tokenRepo *mocks.TokenRepositoryMock
	logs      *logtest.Recorder
	worker    *TokenCleanupWorker
}

func TestTokenCleanupTestSuite(t *testing.T) {
	suite.Run(t, new(tokenCleanupTestSuite))
}

func (suite *tokenCleanupTestSuite) SetupTest() {
	suite.tokenRepo = new(mocks.TokenRepositoryMock)
	var log *slog.Logger
	log, suite.logs = logtest.New()
	suite.worker = NewTokenCleanupWorker(suite.tokenRepo, time.Hour, 7*24*time.Hour, time.Second, 2, log)
}

// cutoffNear matches a cutoff retention before now.
func cutoffNear(retention time.Duration) any {
	return mock.MatchedBy(func(cutoff time.Time) bool {
		want := time.Now().Add(-retention)
		return cutoff.After(want.Add(-time.Minute)) && !cutoff.After(want)
	})
}

// withinTheBatchTimeout matches the context of a batch, with its own deadline.
func withinTheBatchTimeout() any {
	return mock.MatchedBy(func(ctx context.Context) bool {
		deadline, ok := ctx.Deadline()
		return ok && time.Until(deadline) <= time.Second
	})
}

func (suite *tokenCleanupTestSuite) Test_GivenExpiredTokens_WhenRunOnce_ThenDeletesThemInBatchesAndLogsHowMany() {
	var cutoffs []time.Time
	suite.tokenRepo.On("DeleteExpiredBefore", withinTheBatchTimeout(), cutoffNear(7*24*time.Hour), 2).
		Run(func(args mock.Arguments) { cutoffs = append(cutoffs, args.Get(1).(time.Time)) }).
		Return(2, nil).Twice()
	suite.tokenRepo.On("DeleteExpiredBefore", withinTheBatchTimeout(), cutoffNear(7*24*time.Hour), 2).
		Run(func(args mock.Arguments) { cutoffs = append(cutoffs, args.Get(1).(time.Time)) }).
		Return(1, nil).Once()

	suite.worker.runOnce(context.Background())

	suite.tokenRepo.AssertExpectations(suite.T())
	suite.Require().Len(cutoffs, 3)
	suite.Equal(cutoffs[0], cutoffs[2], "the batches of a cleanup have one cutoff")
	suite.Equal([]logtest.Record{{
		Level:   slog.LevelInfo,
		Message: "token cleanup removed expired tokens",
		Attrs:   map[string]any{"deleted": int64(5)},
	}}, suite.logs.Records())
}

func (suite *tokenCleanupTestSuite) Test_GivenNoExpiredTokens_WhenRunOnce_ThenLogsNothing() {
	suite.tokenRepo.On("DeleteExpiredBefore", mock.Anything, mock.Anything, 2).Return(0, nil).Once()

	suite.worker.runOnce(context.Background())

	suite.tokenRepo.AssertExpectations(suite.T())
	suite.Empty(suite.logs.Records())
}

func (suite *tokenCleanupTestSuite) Test_GivenABatchFails_WhenRunOnce_ThenLogsTheErrorAndWhatWasDeleted() {
	cause := errors.New("connection refused")
	suite.tokenRepo.On("DeleteExpiredBefore", mock.Anything, mock.Anything, 2).Return(2, nil).Once()
	suite.tokenRepo.On("DeleteExpiredBefore", mock.Anything, mock.Anything, 2).Return(0, cause).Once()

	suite.worker.runOnce(context.Background())

	suite.tokenRepo.AssertExpectations(suite.T())
	suite.Equal([]logtest.Record{{
		Level:   slog.LevelError,
		Message: "token cleanup failed",
		Attrs:   map[string]any{"error": cause, "deleted": int64(2)},
	}}, suite.logs.Records())
}

func (suite *tokenCleanupTestSuite) Test_GivenTheAppStopping_WhenRunOnce_ThenTheCanceledBatchIsNotAnError() {
	ctx, cancel := context.WithCancel(context.Background())
	suite.tokenRepo.On("DeleteExpiredBefore", mock.Anything, mock.Anything, 2).
		Run(func(mock.Arguments) { cancel() }).
		Return(0, context.Canceled).Once()

	suite.worker.runOnce(ctx)

	suite.Empty(suite.logs.Records())
}

func (suite *tokenCleanupTestSuite) Test_GivenAStartedWorker_WhenCanceled_ThenItCleansOnceAndStops() {
	cleaned := make(chan struct{})
	suite.tokenRepo.On("DeleteExpiredBefore", mock.Anything, mock.Anything, 2).Return(0, nil).Once().
		Run(func(mock.Arguments) { close(cleaned) })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})

	go func() {
		suite.worker.Start(ctx)
		close(done)
	}()
	select {
	case <-cleaned:
	case <-time.After(time.Second):
		suite.FailNow("no first cleanup at the start")
	}
	cancel()

	select {
	case <-done:
	case <-time.After(time.Second):
		suite.FailNow("the worker did not stop")
	}
	suite.Equal([]string{"token cleanup stopped"}, suite.logs.Messages())
}
