package mail

import (
	"context"
	"fmt"
	"log/slog"
)

// The welcome email, sent by the consumer of domain.UserActivated
// (consumers.SendWelcomeEmail).

const welcomeTemplate = `
<!DOCTYPE html>
<html lang="en">
<body style="font-family: Arial, sans-serif; color: #333;">
	<h2>Welcome, {{.FirstName}}!</h2>
	<p>Your account is active. We are glad to have you with us.</p>
	<p><a href="{{.Link}}" style="background:#2563eb;color:#fff;padding:10px 18px;text-decoration:none;border-radius:6px;">Get started</a></p>
</body>
</html>
`

func (c *ConsoleMailer) SendWelcomeEmail(ctx context.Context, toEmail, firstName string) error {
	c.log.LogAttrs(ctx, slog.LevelInfo, "dev mailer: welcome email",
		slog.String("to", toEmail), slog.String("first_name", firstName), slog.String("link", c.frontendURL))
	return nil
}

// SendWelcomeEmail sends at once, not through the queue: the consumer that
// sends it gets the failure and has the message retried.
func (a *AsyncMailer) SendWelcomeEmail(ctx context.Context, toEmail, firstName string) error {
	return a.next.SendWelcomeEmail(ctx, toEmail, firstName)
}

func (m *SMTPMailer) SendWelcomeEmail(ctx context.Context, toEmail, firstName string) error {
	body, err := m.welcomeEmail(firstName)
	if err != nil {
		return err
	}

	return m.smtp.SendHTML(ctx, toEmail, "Welcome!", body)
}

// welcomeEmail is the body of the welcome email of firstName, with the link
// to the front-end.
func (m *SMTPMailer) welcomeEmail(firstName string) (string, error) {
	body, err := m.smtp.RenderTemplate(welcomeTemplate, map[string]string{
		"FirstName": firstName,
		"Link":      m.frontendURL,
	})
	if err != nil {
		return "", fmt.Errorf("failed to render welcome email: %w", err)
	}
	return body, nil
}
