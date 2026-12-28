package sqlrepo

import (
	"context"
	"database/sql"

	"github.com/tiagocosta/shipwave-example/internal/domain"
)

type userRepo struct {
	db *sql.DB
}

func NewUserRepository(db *sql.DB) domain.UserRepository {
	return &userRepo{db: db}
}

func (r *userRepo) FindAll(ctx context.Context, params domain.PaginationParams) (*domain.PaginatedResult[domain.User], error) {
	return nil, nil
}

func (r *userRepo) FindById(ctx context.Context, id uint) (*domain.User, error) {
	return nil, nil
}

func (r *userRepo) FindByEmail(ctx context.Context, email string) (*domain.User, error) {
	return nil, nil
}

func (r *userRepo) FindByToken(ctx context.Context, token string) (*domain.User, error) {
	return nil, nil
}

func (r *userRepo) Update(ctx context.Context, user *domain.User) error {
	return nil
}

func (r *userRepo) Delete(ctx context.Context, id uint) error {
	return nil
}

func (r *userRepo) Create(ctx context.Context, user *domain.User) (uint, error) {
	return 0, nil
}

func (r *userRepo) GrantRole(ctx context.Context, userID uint, role domain.Role) error {
	return nil
}

func (r *userRepo) RevokeRole(ctx context.Context, userID uint, role domain.Role) error {
	return nil
}

func (r *userRepo) LockUsers(ctx context.Context, ids ...uint) error {
	return nil
}
