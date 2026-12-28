package mail

import (
	"context"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave/pkg/logtest"
)

type consoleMailerTestSuite struct {
	suite.Suite
	logs   *logtest.Recorder
	mailer *ConsoleMailer
}

func TestConsoleMailerTestSuite(t *testing.T) {
	suite.Run(t, new(consoleMailerTestSuite))
}

func (suite *consoleMailerTestSuite) SetupTest() {
	var log *slog.Logger
	log, suite.logs = logtest.New()
	suite.mailer = NewConsoleMailer(log, "http://localhost:5173")
}

func (suite *consoleMailerTestSuite) Test_GivenAnActivation_WhenSend_ThenTheEmailIsLoggedWithItsLink() {
	suite.Require().NoError(suite.mailer.SendActivationEmail(context.Background(), "john@example.com", "John", "a+b/c"))

	suite.Equal([]logtest.Record{{
		Level:   slog.LevelInfo,
		Message: "dev mailer: activation email",
		Attrs: map[string]any{
			"to":         "john@example.com",
			"first_name": "John",
			"token":      "a+b/c",
			"link":       "http://localhost:5173/activate?token=a%2Bb%2Fc",
		},
	}}, suite.logs.Records())
}

func (suite *consoleMailerTestSuite) Test_GivenAPasswordReset_WhenSend_ThenTheEmailIsLoggedWithItsLink() {
	suite.Require().NoError(suite.mailer.SendPasswordResetEmail(context.Background(), "john@example.com", "John", "r 1"))

	suite.Equal([]logtest.Record{{
		Level:   slog.LevelInfo,
		Message: "dev mailer: password reset email",
		Attrs: map[string]any{
			"to":         "john@example.com",
			"first_name": "John",
			"token":      "r 1",
			"link":       "http://localhost:5173/reset-password?token=r+1",
		},
	}}, suite.logs.Records())
}
