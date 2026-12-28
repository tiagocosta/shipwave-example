package mocks

import (
	"context"

	"github.com/stretchr/testify/mock"
	"github.com/tiagocosta/shipwave-example/internal/domain"
)

var _ domain.Mailer = (*MailerMock)(nil)

type MailerMock struct {
	mock.Mock
}

func (m *MailerMock) SendActivationEmail(ctx context.Context, toEmail, firstName, activationToken string) error {
	args := m.Called(ctx, toEmail, firstName, activationToken)
	return args.Error(0)
}

func (m *MailerMock) SendPasswordResetEmail(ctx context.Context, toEmail, firstName, resetToken string) error {
	args := m.Called(ctx, toEmail, firstName, resetToken)
	return args.Error(0)
}

func (m *MailerMock) SendWelcomeEmail(ctx context.Context, toEmail, firstName string) error {
	args := m.Called(ctx, toEmail, firstName)
	return args.Error(0)
}
