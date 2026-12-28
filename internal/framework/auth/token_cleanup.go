package auth

import (
	"context"
	"log/slog"
	"time"

	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave/pkg/database"
)

// TokenCleanupWorker deletes, every interval, the tokens expired or revoked
// more than retention ago, in batches (see database.DeleteInBatches).
type TokenCleanupWorker struct {
	tokenRepo domain.TokenRepository
	interval  time.Duration // e.g. time.Hour (runs once an hour)
	retention time.Duration // e.g. 7 * 24 * time.Hour (deletes tokens expired more than 7 days ago)
	timeout   time.Duration // of each batch
	batchSize int
	log       *slog.Logger
}

func NewTokenCleanupWorker(
	tokenRepo domain.TokenRepository,
	interval time.Duration,
	retention time.Duration,
	timeout time.Duration,
	batchSize int,
	log *slog.Logger,
) *TokenCleanupWorker {
	return &TokenCleanupWorker{
		tokenRepo: tokenRepo,
		interval:  interval,
		retention: retention,
		timeout:   timeout,
		batchSize: batchSize,
		log:       log,
	}
}

// Start runs the loop in the background until ctx is canceled.
func (w *TokenCleanupWorker) Start(ctx context.Context) {
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()

	// Runs a first cleanup right when the application starts
	w.runOnce(ctx)

	for {
		select {
		case <-ctx.Done():
			w.log.Info("token cleanup stopped")
			return
		case <-ticker.C:
			w.runOnce(ctx)
		}
	}
}

// runOnce deletes the batches until one is short. A batch that fails stops
// the cleanup; the next one goes on from there, as the batches before it
// stay deleted.
func (w *TokenCleanupWorker) runOnce(ctx context.Context) {
	cutoff := time.Now().Add(-w.retention)
	deleted, err := database.DeleteInBatches(ctx, w.batchSize, w.timeout, func(ctx context.Context, limit int) (int64, error) {
		return w.tokenRepo.DeleteExpiredBefore(ctx, cutoff, limit)
	})
	if err != nil && ctx.Err() == nil {
		w.log.ErrorContext(ctx, "token cleanup failed", slog.Any("error", err), slog.Int64("deleted", deleted))
		return
	}

	if deleted > 0 {
		w.log.InfoContext(ctx, "token cleanup removed expired tokens", slog.Int64("deleted", deleted))
	}
}
