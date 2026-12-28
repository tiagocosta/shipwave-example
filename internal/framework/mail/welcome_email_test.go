package mail

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"github.com/tiagocosta/shipwave/pkg/logtest"
	"github.com/tiagocosta/shipwave/pkg/mailer"
)

type welcomeEmailTestSuite struct {
	suite.Suite
}

func TestWelcomeEmailTestSuite(t *testing.T) {
	suite.Run(t, new(welcomeEmailTestSuite))
}

func (suite *welcomeEmailTestSuite) Test_GivenTheConsoleMailer_WhenSendWelcomeEmail_ThenItIsLogged() {
	log, logs := logtest.New()
	m := NewConsoleMailer(log, "https://app.example.com")

	suite.Require().NoError(m.SendWelcomeEmail(context.Background(), "ana@example.com", "Ana"))

	suite.Equal([]logtest.Record{{
		Level:   slog.LevelInfo,
		Message: "dev mailer: welcome email",
		Attrs:   map[string]any{"to": "ana@example.com", "first_name": "Ana", "link": "https://app.example.com"},
	}}, logs.Records())
}

func (suite *welcomeEmailTestSuite) Test_GivenTheSMTPMailer_WhenWelcomeEmail_ThenItGreetsTheUserWithTheLink() {
	smtp := mailer.NewSMTPMailer("", "", "localhost", "App", "app@example.com", 1025)
	m := NewSMTPMailer(smtp, "https://app.example.com", time.Hour, time.Hour)

	body, err := m.welcomeEmail("Ana")

	suite.Require().NoError(err)
	suite.Contains(body, "<h2>Welcome, Ana!</h2>")
	suite.Contains(body, `href="https://app.example.com"`)
}

func (suite *welcomeEmailTestSuite) Test_GivenTheAsyncMailer_WhenSendWelcomeEmail_ThenItIsSentAtOnceWithItsError() {
	next := newFakeMailer()
	next.err = errors.New("smtp: connection refused")
	log, logs := logtest.New()
	m := NewAsyncMailer(next, 1, 10, log)
	defer m.Close(context.Background())

	err := m.SendWelcomeEmail(context.Background(), "ana@example.com", "Ana")

	suite.EqualError(err, "smtp: connection refused", "the consumer retries it")
	suite.Len(next.sent, 1, "sent before it returned")
	e := <-next.sent
	suite.Equal("welcome", e.kind)
	suite.Equal("ana@example.com", e.to)
	suite.Equal("Ana", e.name)
	suite.Empty(logs.Records(), "the consumer logs it")
}
