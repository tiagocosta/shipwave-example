package domain

import "context"

type Cache interface {
	Has(ctx context.Context, key string) (bool, error)
	Get(ctx context.Context, key string) (any, error)
	Set(ctx context.Context, key string, value any, args ...int) error
	Forget(ctx context.Context, key string) error
	EmptyByMatch(ctx context.Context, key string) error
	Empty(ctx context.Context) error
	GetBytes(ctx context.Context, key string) ([]byte, error)
	Ping(ctx context.Context) error
}
