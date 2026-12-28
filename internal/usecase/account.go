package usecase

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/tiagocosta/shipwave-example/internal/domain"
)

type UpdateUserUsecase struct {
	repo domain.UserRepository
}

func NewUpdateUserUsecase(repo domain.UserRepository) *UpdateUserUsecase {
	return &UpdateUserUsecase{repo: repo}
}

func (uc *UpdateUserUsecase) Execute(
	ctx context.Context,
	targetID uint,
	firstName string,
	lastName string,
) (*domain.User, error) {
	user, err := uc.repo.FindById(ctx, targetID)
	if err != nil {
		return nil, err
	}

	user.Update(firstName, lastName)
	if err := user.Validate(); err != nil {
		return nil, err
	}

	if err := uc.repo.Update(ctx, user); err != nil {
		return nil, err
	}

	return user, nil
}

var (
	// ErrWrongCurrentPassword: the current password given does not match.
	ErrWrongCurrentPassword = domain.NewError(domain.ErrUnauthorized, "WRONG_CURRENT_PASSWORD", "current password is incorrect")
	// ErrSamePassword: the new password equals the current one.
	ErrSamePassword = domain.NewError(domain.ErrInvalid, domain.CodeInvalidInput, "new password must be different from current password")
)

type ChangePasswordUsecase struct {
	transactor     domain.Transactor
	userRepo       domain.UserRepository
	passwordHasher domain.PasswordHasher
	tokenManager   domain.TokenManager
}

func NewChangePasswordUsecase(
	transactor domain.Transactor,
	userRepo domain.UserRepository,
	passwordHasher domain.PasswordHasher,
	tokenManager domain.TokenManager,
) *ChangePasswordUsecase {
	return &ChangePasswordUsecase{
		transactor:     transactor,
		userRepo:       userRepo,
		passwordHasher: passwordHasher,
		tokenManager:   tokenManager,
	}
}

func (uc *ChangePasswordUsecase) Execute(
	ctx context.Context,
	userID uint,
	currentSessionID uuid.UUID,
	currentPassword string,
	newPassword string,
) error {
	if currentPassword == newPassword {
		return ErrSamePassword
	}

	user, err := uc.userRepo.FindById(ctx, userID)
	if err != nil {
		return err
	}

	// 1. Checks that the current password is correct
	if err := uc.passwordHasher.Compare(user.Password, currentPassword); err != nil {
		if errors.Is(err, domain.ErrPasswordHasherBusy) {
			return err
		}
		return ErrWrongCurrentPassword
	}

	// 2. Validates the new password's strength and generates the new hash through the domain
	if err := user.SetPassword(newPassword, uc.passwordHasher); err != nil {
		return err
	}

	// 3. Saves the new password and logs out all other sessions (access and
	// refresh tokens) together, keeping the current session active
	return uc.transactor.WithinTransaction(ctx, func(ctx context.Context) error {
		if err := uc.userRepo.Update(ctx, user); err != nil {
			return err
		}

		return uc.tokenManager.RevokeOtherSessions(ctx, user.ID, currentSessionID)
	})
}

// DeleteAccountUsecase lets users delete their own account. The current
// password is asked again, so a stolen access token or an unattended session
// is not enough to destroy the account.
type DeleteAccountUsecase struct {
	transactor     domain.Transactor
	userRepo       domain.UserRepository
	tokenRepo      domain.TokenRepository
	passwordHasher domain.PasswordHasher
	events         domain.EventPublisher
}

func NewDeleteAccountUsecase(
	transactor domain.Transactor,
	userRepo domain.UserRepository,
	tokenRepo domain.TokenRepository,
	passwordHasher domain.PasswordHasher,
	events domain.EventPublisher,
) *DeleteAccountUsecase {
	return &DeleteAccountUsecase{
		transactor:     transactor,
		userRepo:       userRepo,
		tokenRepo:      tokenRepo,
		passwordHasher: passwordHasher,
		events:         events,
	}
}

func (uc *DeleteAccountUsecase) Execute(ctx context.Context, userID uint, currentPassword string) error {
	user, err := uc.userRepo.FindById(ctx, userID)
	if err != nil {
		return err
	}

	if err := uc.passwordHasher.Compare(user.Password, currentPassword); err != nil {
		if errors.Is(err, domain.ErrPasswordHasherBusy) {
			return err
		}
		return ErrWrongCurrentPassword
	}

	return uc.transactor.WithinTransaction(ctx, func(ctx context.Context) error {
		return deleteAccount(ctx, uc.userRepo, uc.tokenRepo, uc.events, user.ID, user.ID)
	})
}

// deleteAccount revokes every token of the account, deletes the user and
// publishes domain.UserDeleted, done by actorID. The tokens table may also
// remove the tokens on cascade, but the use cases do not rely on how the
// storage is set up: no session or e-mailed link must outlive the account.
// ErrUserNotFound when there is no such user. Call it inside a transaction.
func deleteAccount(ctx context.Context, userRepo domain.UserRepository, tokenRepo domain.TokenRepository, events domain.EventPublisher, userID, actorID uint) error {
	if err := revokeAllTokens(ctx, tokenRepo, userID); err != nil {
		return err
	}
	if err := userRepo.Delete(ctx, userID); err != nil {
		return err
	}
	return events.Publish(ctx, domain.UserDeleted{UserID: userID, ActorID: actorID, At: time.Now()})
}

// revokeAllTokens revokes every token of the user: its sessions and the links
// e-mailed to it. Call it inside a transaction.
func revokeAllTokens(ctx context.Context, tokenRepo domain.TokenRepository, userID uint) error {
	for _, purpose := range []domain.TokenPurpose{
		domain.TokenPurposeAuth,
		domain.TokenPurposeRefresh,
		domain.TokenPurposeActivation,
		domain.TokenPurposePasswordReset,
	} {
		if err := tokenRepo.RevokeAllByUserIDAndPurpose(ctx, userID, purpose); err != nil {
			return err
		}
	}
	return nil
}
