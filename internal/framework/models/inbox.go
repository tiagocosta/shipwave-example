package models

import "time"

// InboxMessage records that a consumer processed a message (see
// gormrepo.InboxRepository and messaging.Consumers): stored in the
// transaction of the consumer's writes, it makes a redelivered message a
// no-op.
type InboxMessage struct {
	// MessageID is the MessageId of the message, given by its publisher.
	MessageID string `gorm:"type:varchar(255);primaryKey"`
	// Consumer is the queue of the consumer: each consumer of a message
	// processes it once.
	Consumer    string    `gorm:"type:varchar(255);primaryKey"`
	ProcessedAt time.Time `gorm:"not null"`
}

func (InboxMessage) TableName() string {
	return "inbox"
}
