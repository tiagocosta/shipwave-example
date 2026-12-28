package mail

import (
	"context"
	"log/slog"
	"net/url"
)

// ConsoleMailer logs the auth emails instead of sending them, for
// development (DEBUG_MODE=true): the records have the address and the token,
// which the logs of production must never have.
type ConsoleMailer struct {
	log         *slog.Logger
	frontendURL string
}

func NewConsoleMailer(log *slog.Logger, frontendURL string) *ConsoleMailer {
	return &ConsoleMailer{
		log:         log,
		frontendURL: frontendURL,
	}
}

func (c *ConsoleMailer) SendActivationEmail(ctx context.Context, toEmail, firstName, activationToken string) error {
	c.logEmail(ctx, "dev mailer: activation email", toEmail, firstName, activationToken,
		c.frontendURL+"/activate?token="+url.QueryEscape(activationToken))
	return nil
}

func (c *ConsoleMailer) SendPasswordResetEmail(ctx context.Context, toEmail, firstName, resetToken string) error {
	c.logEmail(ctx, "dev mailer: password reset email", toEmail, firstName, resetToken,
		c.frontendURL+"/reset-password?token="+url.QueryEscape(resetToken))
	return nil
}

func (c *ConsoleMailer) logEmail(ctx context.Context, msg, toEmail, firstName, token, link string) {
	c.log.LogAttrs(ctx, slog.LevelInfo, msg,
		slog.String("to", toEmail),
		slog.String("first_name", firstName),
		slog.String("token", token),
		slog.String("link", link))
}
