package models

import (
	"time"

	"github.com/google/uuid"
)

// OutboxMessage is an event waiting in the outbox table to be published (see
// gormrepo.OutboxRepository and messaging.Relay).
type OutboxMessage struct {
	// ID is the message's id at the broker too (MessageId), which a consumer
	// uses to tell a redelivered message from a new one.
	ID uuid.UUID `gorm:"type:uuid;primaryKey"`
	// Topic is the event name, the routing key of the message.
	Topic string `gorm:"type:varchar(255);not null"`
	// Payload is the JSON of the event, the body of the message.
	Payload string `gorm:"not null"`
	// RequestID is the request id of the request or message that published
	// the event (requestid.From), sent on in the message; "" when it had none.
	RequestID string    `gorm:"type:varchar(128);not null"`
	CreatedAt time.Time `gorm:"not null"`
	// PublishedAt is when the broker confirmed the message; nil while it waits.
	PublishedAt *time.Time
}

func (OutboxMessage) TableName() string {
	return "outbox"
}
