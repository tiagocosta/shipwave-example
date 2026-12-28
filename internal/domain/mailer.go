package domain

import "context"

type Mailer interface {
	SendActivationEmail(ctx context.Context, toEmail, firstName, activationToken string) error
	SendPasswordResetEmail(ctx context.Context, toEmail, firstName, resetToken string) error
	// SendWelcomeEmail welcomes a user who activated the account.
	SendWelcomeEmail(ctx context.Context, toEmail, firstName string) error
}
