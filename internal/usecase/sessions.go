package usecase

import (
	"context"

	"github.com/google/uuid"
	"github.com/tiagocosta/shipwave-example/internal/domain"
)

type ListSessionsUsecase struct {
	tokenManager domain.TokenManager
}

func NewListSessionsUsecase(tokenManager domain.TokenManager) *ListSessionsUsecase {
	return &ListSessionsUsecase{
		tokenManager: tokenManager,
	}
}

func (uc *ListSessionsUsecase) Execute(
	ctx context.Context,
	userID uint,
	currentSessionID uuid.UUID,
) ([]domain.ActiveSession, error) {
	return uc.tokenManager.ListActiveSessions(ctx, userID, currentSessionID)
}

// ErrCannotRevokeCurrentSession: the session in use is ended by logout, which
// also clears the refresh token cookie.
var ErrCannotRevokeCurrentSession = domain.NewError(domain.ErrInvalid, "CANNOT_REVOKE_CURRENT_SESSION", "cannot revoke current session via this endpoint, use logout instead")

type RevokeSessionByIDUsecase struct {
	tokenManager domain.TokenManager
}

func NewRevokeSessionByIDUsecase(tokenManager domain.TokenManager) *RevokeSessionByIDUsecase {
	return &RevokeSessionByIDUsecase{
		tokenManager: tokenManager,
	}
}

func (uc *RevokeSessionByIDUsecase) Execute(
	ctx context.Context,
	userID uint,
	currentSessionID uuid.UUID,
	targetSessionID uuid.UUID,
) error {
	// Prevents users from ending their own session by mistake in the device list
	if targetSessionID == currentSessionID {
		return ErrCannotRevokeCurrentSession
	}

	return uc.tokenManager.RevokeSessionByID(ctx, userID, targetSessionID)
}

type RevokeOtherSessionsUsecase struct {
	tokenManager domain.TokenManager
}

func NewRevokeOtherSessionsUsecase(tokenManager domain.TokenManager) *RevokeOtherSessionsUsecase {
	return &RevokeOtherSessionsUsecase{
		tokenManager: tokenManager,
	}
}

func (uc *RevokeOtherSessionsUsecase) Execute(
	ctx context.Context,
	userID uint,
	currentSessionID uuid.UUID,
) error {
	return uc.tokenManager.RevokeOtherSessions(ctx, userID, currentSessionID)
}
