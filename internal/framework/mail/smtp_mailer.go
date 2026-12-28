package mail

import (
	"context"
	"fmt"
	"net/url"
	"time"

	"github.com/tiagocosta/shipwave/pkg/mailer"
)

// SMTPMailer sends the auth emails through the SMTP server.
type SMTPMailer struct {
	smtp *mailer.SMTPMailer
	// frontendURL is the address of the front-end the links point to.
	frontendURL   string
	activationTTL time.Duration
	resetTTL      time.Duration
}

// NewSMTPMailer sends the emails through smtp. The links point to
// frontendURL, and the emails tell how long they last: activationTTL and
// resetTTL, the lifetimes of the activation and password reset tokens.
func NewSMTPMailer(smtp *mailer.SMTPMailer, frontendURL string, activationTTL, resetTTL time.Duration) *SMTPMailer {
	return &SMTPMailer{
		smtp:          smtp,
		frontendURL:   frontendURL,
		activationTTL: activationTTL,
		resetTTL:      resetTTL,
	}
}

func (m *SMTPMailer) SendActivationEmail(ctx context.Context, toEmail, firstName, activationToken string) error {
	activationLink := fmt.Sprintf("%s/activate?token=%s", m.frontendURL, url.QueryEscape(activationToken))

	body, err := m.smtp.RenderTemplate(activationTemplate, map[string]string{
		"FirstName": firstName,
		"Link":      activationLink,
		"ExpiresIn": mailer.HumanizeDuration(m.activationTTL),
	})
	if err != nil {
		return fmt.Errorf("failed to render activation email: %w", err)
	}

	return m.smtp.SendHTML(ctx, toEmail, "Activate your account", body)
}

func (m *SMTPMailer) SendPasswordResetEmail(ctx context.Context, toEmail, firstName, resetToken string) error {
	resetLink := fmt.Sprintf("%s/reset-password?token=%s", m.frontendURL, url.QueryEscape(resetToken))

	body, err := m.smtp.RenderTemplate(passwordResetTemplate, map[string]string{
		"FirstName": firstName,
		"Link":      resetLink,
		"ExpiresIn": mailer.HumanizeDuration(m.resetTTL),
	})
	if err != nil {
		return fmt.Errorf("failed to render password reset email: %w", err)
	}

	return m.smtp.SendHTML(ctx, toEmail, "Reset your password", body)
}
