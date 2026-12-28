package consumers

import (
	"context"
	"encoding/json"
	"fmt"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/tiagocosta/shipwave-example/internal/framework/messaging"
	"github.com/tiagocosta/shipwave/pkg/amqpx"
)

var _ messaging.Handler = (*SendWelcomeEmail)(nil)

// welcomer sends the welcome email (usecase.SendWelcomeEmailUsecase).
type welcomer interface {
	Execute(ctx context.Context, userID uint) error
}

// SendWelcomeEmail consumes the users.activated events, from messaging.SendWelcomeEmailQueue:
// the messaging adapter of a use case, as the HTTP handlers are the HTTP one.
// The consumers (messaging.Consumers) run it once per message, inside a
// transaction with the message's record in the inbox.
type SendWelcomeEmail struct {
	usecase welcomer
}

func NewSendWelcomeEmail(usecase welcomer) *SendWelcomeEmail {
	return &SendWelcomeEmail{usecase: usecase}
}

// Handle decodes the event and sends the welcome email. A failure of the
// database or of the SMTP server is retried; the e-mail is not transactional,
// so a failure after it is sent sends it again.
func (c *SendWelcomeEmail) Handle(ctx context.Context, d amqp.Delivery) error {
	var event messaging.UserActivatedMessage
	if err := json.Unmarshal(d.Body, &event); err != nil {
		// a body that cannot be decoded never will be
		return amqpx.Permanent(fmt.Errorf("decode %s: %w", d.Type, err))
	}
	if event.UserID == 0 {
		return amqpx.Permanent(fmt.Errorf("decode %s: no user_id", d.Type))
	}

	return c.usecase.Execute(ctx, event.UserID)
}
