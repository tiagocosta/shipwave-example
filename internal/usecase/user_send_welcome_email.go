package usecase

import (
	"context"
	"errors"

	"github.com/tiagocosta/shipwave-example/internal/domain"
)

// SendWelcomeEmailUsecase welcomes a user who activated the account: it
// reacts to domain.UserActivated, through its consumer
// (consumers.SendWelcomeEmail).
type SendWelcomeEmailUsecase struct {
	userRepo domain.UserRepository
	mailer   domain.Mailer
}

func NewSendWelcomeEmailUsecase(userRepo domain.UserRepository, mailer domain.Mailer) *SendWelcomeEmailUsecase {
	return &SendWelcomeEmailUsecase{
		userRepo: userRepo,
		mailer:   mailer,
	}
}

// Execute sends the welcome email to the user userID, with the e-mail and
// name it has now. A user who deleted the account since gets none.
func (uc *SendWelcomeEmailUsecase) Execute(ctx context.Context, userID uint) error {
	user, err := uc.userRepo.FindById(ctx, userID)
	if errors.Is(err, domain.ErrUserNotFound) {
		// nobody to welcome: not a failure to retry
		return nil
	}
	if err != nil {
		return err
	}

	return uc.mailer.SendWelcomeEmail(ctx, user.Email, user.FirstName)
}
