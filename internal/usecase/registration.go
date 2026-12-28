package usecase

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/tiagocosta/shipwave-example/internal/domain"
)

type CreateUserUsecase struct {
	transactor     domain.Transactor
	userRepo       domain.UserRepository
	tokenRepo      domain.TokenRepository
	passwordHasher domain.PasswordHasher
	tokenGenerator domain.TokenGenerator
	tokenTTL       time.Duration
	mailer         domain.Mailer
}

func NewCreateUserUsecase(
	transactor domain.Transactor,
	userRepo domain.UserRepository,
	tokenRepo domain.TokenRepository,
	passwordHasher domain.PasswordHasher,
	tokenGenerator domain.TokenGenerator,
	tokenTTL time.Duration,
	mailer domain.Mailer,
) *CreateUserUsecase {
	return &CreateUserUsecase{
		transactor:     transactor,
		userRepo:       userRepo,
		tokenRepo:      tokenRepo,
		passwordHasher: passwordHasher,
		tokenGenerator: tokenGenerator,
		tokenTTL:       tokenTTL,
		mailer:         mailer,
	}
}

func (uc *CreateUserUsecase) Execute(ctx context.Context, input *domain.User, rawPassword string) (uint, error) {
	user, err := domain.NewUser(input.FirstName, input.LastName, input.Email, rawPassword, uc.passwordHasher)
	if err != nil {
		return 0, err
	}

	// The user and the activation token are saved together or not at all, so a
	// failed sign-up can be retried instead of finding the e-mail already taken.
	var id uint
	var rawToken string
	err = uc.transactor.WithinTransaction(ctx, func(ctx context.Context) error {
		existing, err := uc.userRepo.FindByEmail(ctx, user.Email)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return err
		}
		if existing != nil {
			return domain.ErrEmailAlreadyInUse
		}

		id, err = uc.userRepo.Create(ctx, user)
		if err != nil {
			return err
		}

		var tokenHash string
		rawToken, tokenHash, err = uc.tokenGenerator.Generate()
		if err != nil {
			return err
		}

		return uc.tokenRepo.Create(ctx, domain.NewActivationToken(id, tokenHash, uc.tokenTTL))
	})
	if err != nil {
		return 0, err
	}

	// Sent after the commit: an e-mail cannot be rolled back. If it fails, the
	// account still exists and the user can ask for a new link through
	// "resend activation", so the sign-up succeeds and the failure is logged.
	if err := uc.mailer.SendActivationEmail(ctx, user.Email, user.FirstName, rawToken); err != nil {
		slog.ErrorContext(ctx, "failed to send the activation e-mail", "user_id", id, "error", err)
	}

	return id, nil
}

type ActivateUserUsecase struct {
	transactor     domain.Transactor
	userRepo       domain.UserRepository
	tokenRepo      domain.TokenRepository
	tokenGenerator domain.TokenGenerator
	events         domain.EventPublisher
}

func NewActivateUserUsecase(
	transactor domain.Transactor,
	userRepo domain.UserRepository,
	tokenRepo domain.TokenRepository,
	tokenGenerator domain.TokenGenerator,
	events domain.EventPublisher,
) *ActivateUserUsecase {
	return &ActivateUserUsecase{
		transactor:     transactor,
		userRepo:       userRepo,
		tokenRepo:      tokenRepo,
		tokenGenerator: tokenGenerator,
		events:         events,
	}
}

func (uc *ActivateUserUsecase) Execute(ctx context.Context, rawToken string) error {
	tokenHash := uc.tokenGenerator.Hash(rawToken)

	token, err := uc.tokenRepo.FindByHashAndPurpose(ctx, tokenHash, domain.TokenPurposeActivation)
	if err != nil {
		return err
	}

	if err := token.IsValid(); err != nil {
		return err
	}

	user, err := uc.userRepo.FindById(ctx, token.UserID)
	if err != nil {
		return err
	}

	if err := user.Activate(); err != nil {
		return err
	}

	// Activating the account, using up the token and announcing it happen
	// together: the event is stored in the outbox with the writes, and
	// published only if they are saved.
	return uc.transactor.WithinTransaction(ctx, func(ctx context.Context) error {
		if err := uc.userRepo.Update(ctx, user); err != nil {
			return err
		}

		// invalidates activation token after use
		token.Revoke()
		if err := uc.tokenRepo.Update(ctx, token); err != nil {
			return err
		}

		return uc.events.Publish(ctx, domain.UserActivated{UserID: user.ID, ActivatedAt: time.Now()})
	})
}

type ResendActivationUserUsecase struct {
	transactor     domain.Transactor
	userRepo       domain.UserRepository
	tokenRepo      domain.TokenRepository
	tokenGenerator domain.TokenGenerator
	tokenTTL       time.Duration
	mailer         domain.Mailer
	emails         domain.AttemptLimiter
}

// NewResendActivationUserUsecase returns the use case. emails limits the requests for each
// e-mail address, shared with the other use cases that send e-mails.
func NewResendActivationUserUsecase(
	transactor domain.Transactor,
	userRepo domain.UserRepository,
	tokenRepo domain.TokenRepository,
	tokenGenerator domain.TokenGenerator,
	tokenTTL time.Duration,
	mailer domain.Mailer,
	emails domain.AttemptLimiter,
) *ResendActivationUserUsecase {
	return &ResendActivationUserUsecase{
		transactor:     transactor,
		userRepo:       userRepo,
		tokenRepo:      tokenRepo,
		tokenGenerator: tokenGenerator,
		tokenTTL:       tokenTTL,
		mailer:         mailer,
		emails:         emails,
	}
}

func (uc *ResendActivationUserUsecase) Execute(ctx context.Context, email string) error {
	email = domain.NormalizeEmail(email)

	// Each request counts, whether the e-mail is registered or not, so the
	// limit does not reveal it either: the e-mails sent to an address are
	// limited, and so is the flooding of a mailbox.
	if err := uc.emails.Attempt(ctx, email); err != nil {
		return err
	}

	user, err := uc.userRepo.FindByEmail(ctx, email)
	if errors.Is(err, domain.ErrNotFound) {
		// Does not reveal to the client whether the email is registered
		return nil
	}
	if err != nil {
		return err
	}

	// If already active, or blocked, does not send a new email and does not
	// expose the status: a blocked user must not get in by activating again
	if user.IsActive() || user.IsBlocked() {
		return nil
	}

	// 1. Generates a new activation token
	rawToken, tokenHash, err := uc.tokenGenerator.Generate()
	if err != nil {
		return err
	}

	// 2. Invalidates old activation links and saves the new one together, so
	// that only the latest one works
	err = uc.transactor.WithinTransaction(ctx, func(ctx context.Context) error {
		if err := uc.tokenRepo.RevokeAllByUserIDAndPurpose(ctx, user.ID, domain.TokenPurposeActivation); err != nil {
			return err
		}

		return uc.tokenRepo.Create(ctx, domain.NewActivationToken(user.ID, tokenHash, uc.tokenTTL))
	})
	if err != nil {
		return err
	}

	// 3. Sends the new e-mail, after the commit
	return uc.mailer.SendActivationEmail(ctx, user.Email, user.FirstName, rawToken)
}
