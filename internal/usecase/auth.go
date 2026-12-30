package usecase

import (
	"context"
	"errors"
	"time"

	"github.com/tiagocosta/shipwave-example/internal/domain"
)

// ErrInvalidCredentials is returned for an unknown e-mail and for a wrong
// password alike, after the same work, so neither the answer of a login nor
// its time reveals which accounts exist.
var ErrInvalidCredentials = domain.NewError(domain.ErrUnauthorized, "INVALID_CREDENTIALS", "invalid email or password")

type LoginUsecase struct {
	userRepo       domain.UserRepository
	passwordHasher domain.PasswordHasher
	tokenManager   domain.TokenManager
	attempts       domain.AttemptLimiter
}

// NewLoginUsecase returns the login. attempts limits the logins of each
// e-mail: a successful one forgets the failed ones before it.
func NewLoginUsecase(
	userRepo domain.UserRepository,
	passwordHasher domain.PasswordHasher,
	tokenManager domain.TokenManager,
	attempts domain.AttemptLimiter,
) *LoginUsecase {
	return &LoginUsecase{
		userRepo:       userRepo,
		passwordHasher: passwordHasher,
		tokenManager:   tokenManager,
		attempts:       attempts,
	}
}

func (uc *LoginUsecase) Execute(
	ctx context.Context,
	email string,
	rawPassword string,
	meta domain.SessionMetadata,
) (*domain.TokenPair, error) {
	email = domain.NormalizeEmail(email)

	// Every attempt counts, before the password is checked, so attempts from
	// many IPs at one account are limited too, and an unknown e-mail is
	// limited as a known one is. A successful login forgets them.
	if err := uc.attempts.Attempt(ctx, email); err != nil {
		return nil, err
	}

	user, err := uc.userRepo.FindByEmail(ctx, email)
	if errors.Is(err, domain.ErrNotFound) {
		// hashes the password all the same: answering at once would tell that
		// the e-mail is not registered
		if err := uc.passwordHasher.CompareUnknown(rawPassword); errors.Is(err, domain.ErrPasswordHasherBusy) {
			return nil, err
		}
		return nil, ErrInvalidCredentials
	}
	if err != nil {
		return nil, err
	}

	if err := uc.passwordHasher.Compare(user.Password, rawPassword); err != nil {
		if errors.Is(err, domain.ErrPasswordHasherBusy) {
			return nil, err
		}
		return nil, ErrInvalidCredentials
	}

	// refuses a blocked or inactive account. Checked only after the password,
	// so the account status is not revealed to whoever does not know it
	if err := user.CheckAccess(); err != nil {
		return nil, err
	}

	pair, err := uc.tokenManager.IssueTokenPair(ctx, user.ID, meta)
	if err != nil {
		return nil, err
	}

	uc.attempts.Reset(ctx, email)

	return pair, nil
}

type LogoutUsecase struct {
	tokenManager domain.TokenManager
}

func NewLogoutUsecase(
	tokenManager domain.TokenManager,
) *LogoutUsecase {
	return &LogoutUsecase{
		tokenManager: tokenManager,
	}
}

func (uc *LogoutUsecase) Execute(ctx context.Context, rawAccessToken string) error {
	return uc.tokenManager.RevokeSession(ctx, rawAccessToken)
}

type RefreshTokenUsecase struct {
	userRepo     domain.UserRepository
	tokenManager domain.TokenManager
}

func NewRefreshTokenUsecase(
	userRepo domain.UserRepository,
	tokenManager domain.TokenManager,
) *RefreshTokenUsecase {
	return &RefreshTokenUsecase{
		userRepo:     userRepo,
		tokenManager: tokenManager,
	}
}

func (uc *RefreshTokenUsecase) Execute(
	ctx context.Context,
	rawRefreshToken string,
	meta domain.SessionMetadata,
) (*domain.TokenPair, error) {
	// 1. Validates the refresh token (without revoking it yet)
	token, err := uc.tokenManager.ValidateRefreshToken(ctx, rawRefreshToken)
	if err != nil {
		return nil, err
	}

	// 2. Loads the user and refuses a blocked or inactive account
	user, err := uc.userRepo.FindById(ctx, token.UserID)
	if errors.Is(err, domain.ErrNotFound) {
		// the account was deleted: the session is gone with it
		return nil, domain.ErrTokenNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := user.CheckAccess(); err != nil {
		return nil, err
	}

	// 3. All valid: rotates the old refresh token and issues the new pair keeping the SessionID
	return uc.tokenManager.RotateRefreshToken(ctx, rawRefreshToken, meta)
}

type ValidateAccessTokenUsecase struct {
	userRepo     domain.UserRepository
	tokenManager domain.TokenManager
}

func NewValidateAccessTokenUsecase(
	userRepo domain.UserRepository,
	tokenManager domain.TokenManager,
) *ValidateAccessTokenUsecase {
	return &ValidateAccessTokenUsecase{
		userRepo:     userRepo,
		tokenManager: tokenManager,
	}
}

func (uc *ValidateAccessTokenUsecase) Execute(ctx context.Context, rawToken string) (*domain.User, *domain.Token, error) {
	token, err := uc.tokenManager.ValidateAccessToken(ctx, rawToken)
	if err != nil {
		return nil, nil, err
	}

	user, err := uc.userRepo.FindById(ctx, token.UserID)
	if err != nil {
		return nil, nil, err
	}

	return user, token, nil
}

type ForgotPasswordUsecase struct {
	transactor     domain.Transactor
	userRepo       domain.UserRepository
	tokenRepo      domain.TokenRepository
	tokenGenerator domain.TokenGenerator
	tokenTTL       time.Duration
	mailer         domain.Mailer
	emails         domain.AttemptLimiter
}

// NewForgotPasswordUsecase returns the use case. emails limits the requests for each
// e-mail address, shared with the other use cases that send e-mails.
func NewForgotPasswordUsecase(
	transactor domain.Transactor,
	userRepo domain.UserRepository,
	tokenRepo domain.TokenRepository,
	tokenGenerator domain.TokenGenerator,
	tokenTTL time.Duration,
	mailer domain.Mailer,
	emails domain.AttemptLimiter,
) *ForgotPasswordUsecase {
	return &ForgotPasswordUsecase{
		transactor:     transactor,
		userRepo:       userRepo,
		tokenRepo:      tokenRepo,
		tokenGenerator: tokenGenerator,
		tokenTTL:       tokenTTL,
		mailer:         mailer,
		emails:         emails,
	}
}

func (uc *ForgotPasswordUsecase) Execute(ctx context.Context, email string) error {
	email = domain.NormalizeEmail(email)

	// Each request counts, whether the e-mail is registered or not, so the
	// limit does not reveal it either: the e-mails sent to an address are
	// limited, and so is the flooding of a mailbox.
	if err := uc.emails.Attempt(ctx, email); err != nil {
		return err
	}

	user, err := uc.userRepo.FindByEmail(ctx, email)
	if errors.Is(err, domain.ErrNotFound) {
		// Does not reveal whether the email exists in the database
		return nil
	}
	if err != nil {
		return err
	}

	// Only an active account that is not blocked gets the link, with the
	// same answer as an unknown e-mail
	if user.CheckAccess() != nil {
		return nil
	}

	rawToken, tokenHash, err := uc.tokenGenerator.Generate()
	if err != nil {
		return err
	}

	// Revokes this user's previous password reset requests and saves the new
	// one together, so exactly one link works at a time
	err = uc.transactor.WithinTransaction(ctx, func(ctx context.Context) error {
		if err := uc.tokenRepo.RevokeAllByUserIDAndPurpose(ctx, user.ID, domain.TokenPurposePasswordReset); err != nil {
			return err
		}

		return uc.tokenRepo.Create(ctx, domain.NewPasswordResetToken(user.ID, tokenHash, uc.tokenTTL))
	})
	if err != nil {
		return err
	}

	// Sent after the commit, since an e-mail cannot be rolled back. A failure is
	// returned: the user asked for the link and can ask again.
	return uc.mailer.SendPasswordResetEmail(ctx, user.Email, user.FirstName, rawToken)
}

type ResetPasswordUsecase struct {
	transactor     domain.Transactor
	userRepo       domain.UserRepository
	tokenRepo      domain.TokenRepository
	passwordHasher domain.PasswordHasher
	tokenGenerator domain.TokenGenerator
}

func NewResetPasswordUsecase(
	transactor domain.Transactor,
	userRepo domain.UserRepository,
	tokenRepo domain.TokenRepository,
	passwordHasher domain.PasswordHasher,
	tokenGenerator domain.TokenGenerator,
) *ResetPasswordUsecase {
	return &ResetPasswordUsecase{
		transactor:     transactor,
		userRepo:       userRepo,
		tokenRepo:      tokenRepo,
		passwordHasher: passwordHasher,
		tokenGenerator: tokenGenerator,
	}
}

func (uc *ResetPasswordUsecase) Execute(ctx context.Context, rawToken, newPassword string) error {
	tokenHash := uc.tokenGenerator.Hash(rawToken)

	token, err := uc.tokenRepo.FindByHashAndPurpose(ctx, tokenHash, domain.TokenPurposePasswordReset)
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

	// Reuses the domain's password strength validation and hashing!
	if err := user.SetPassword(newPassword, uc.passwordHasher); err != nil {
		return err
	}

	// The new password, the used token and the ended sessions are saved
	// together: a password changed while the old sessions stay alive would
	// defeat the reset.
	return uc.transactor.WithinTransaction(ctx, func(ctx context.Context) error {
		if err := uc.userRepo.Update(ctx, user); err != nil {
			return err
		}

		// 1. Invalidates the used reset token
		token.Revoke()
		if err := uc.tokenRepo.Update(ctx, token); err != nil {
			return err
		}

		// 2. Security best practice: logs out all signed-in devices. Both purposes
		// are revoked: revoking only the access tokens would let anyone holding a
		// refresh token (for example, whoever stole the old password) mint a new
		// access token right after the reset.
		for _, purpose := range []domain.TokenPurpose{domain.TokenPurposeAuth, domain.TokenPurposeRefresh} {
			if err := uc.tokenRepo.RevokeAllByUserIDAndPurpose(ctx, user.ID, purpose); err != nil {
				return err
			}
		}

		return nil
	})
}
