package usecase

import (
	"context"

	"github.com/tiagocosta/shipwave-example/internal/domain"
)

type GetUserByIDUsecase struct {
	repo domain.UserRepository
}

func NewGetUserByIDUsecase(repo domain.UserRepository) *GetUserByIDUsecase {
	return &GetUserByIDUsecase{repo: repo}
}

func (uc *GetUserByIDUsecase) Execute(ctx context.Context, id uint) (*domain.User, error) {
	user, err := uc.repo.FindById(ctx, id)
	if err != nil {
		return nil, err
	}
	return user, nil
}

type GetUserByEmailUsecase struct {
	repo domain.UserRepository
}

func NewGetUserByEmailUsecase(repo domain.UserRepository) *GetUserByEmailUsecase {
	return &GetUserByEmailUsecase{repo: repo}
}

func (uc *GetUserByEmailUsecase) Execute(ctx context.Context, email string) (*domain.User, error) {
	user, err := uc.repo.FindByEmail(ctx, domain.NormalizeEmail(email))
	if err != nil {
		return nil, err
	}
	return user, nil
}

type ListUserUsecase struct {
	repo domain.UserRepository
}

func NewListUserUsecase(repo domain.UserRepository) *ListUserUsecase {
	return &ListUserUsecase{repo: repo}
}

func (uc *ListUserUsecase) Execute(ctx context.Context, params domain.PaginationParams) (*domain.PaginatedResult[domain.User], error) {
	result, err := uc.repo.FindAll(ctx, normalizePagination(params))
	if err != nil {
		return nil, err
	}
	return result, nil
}

// GrantRoleUsecase gives a role to the user with an e-mail. It checks no
// permission of its own: the roles command of the app calls it, run by
// whoever operates the server. A usecase that lets an admin grant roles
// must check the caller's roles first.
type GrantRoleUsecase struct {
	repo domain.UserRepository
}

func NewGrantRoleUsecase(repo domain.UserRepository) *GrantRoleUsecase {
	return &GrantRoleUsecase{repo: repo}
}

// Execute grants role, one of domain.KnownRoles, and returns the user with
// its roles. Granting a role the user has already is no error.
func (uc *GrantRoleUsecase) Execute(ctx context.Context, email, role string) (*domain.User, error) {
	known, err := domain.ParseRole(role)
	if err != nil {
		return nil, err
	}

	user, err := uc.repo.FindByEmail(ctx, domain.NormalizeEmail(email))
	if err != nil {
		return nil, err
	}

	if err := uc.repo.GrantRole(ctx, user.ID, known); err != nil {
		return nil, err
	}

	return uc.repo.FindById(ctx, user.ID)
}

// RevokeRoleUsecase takes a role from the user with an e-mail. As
// GrantRoleUsecase, it checks no permission of its own.
type RevokeRoleUsecase struct {
	repo domain.UserRepository
}

func NewRevokeRoleUsecase(repo domain.UserRepository) *RevokeRoleUsecase {
	return &RevokeRoleUsecase{repo: repo}
}

// Execute revokes role and returns the user with the roles left. The role
// need not be one of domain.KnownRoles, so one taken out of the list can
// still be revoked; revoking a role the user does not have is no error.
func (uc *RevokeRoleUsecase) Execute(ctx context.Context, email, role string) (*domain.User, error) {
	name := domain.NormalizeRole(role)
	if name == "" {
		return nil, domain.ErrInvalidRole
	}

	user, err := uc.repo.FindByEmail(ctx, domain.NormalizeEmail(email))
	if err != nil {
		return nil, err
	}

	if err := uc.repo.RevokeRole(ctx, user.ID, name); err != nil {
		return nil, err
	}

	return uc.repo.FindById(ctx, user.ID)
}
