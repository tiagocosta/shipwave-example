package messaging

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/tiagocosta/shipwave-example/internal/domain"
)

// ErrNoMessage is returned by Encode for an event it has no message for.
var ErrNoMessage = errors.New("no message for the event")

// The messages of the app's events: the body other apps read, the contract
// of each event, as the HTTP responses are the contract of the handlers. The
// domain events have no json tags; each has a message here, with the json
// tags of its contract, so a change to the domain does not change it. Give a
// message a new name, such as OrderPaidMessageV2, for a change the consumers
// would not understand.
//
//	type OrderPaidMessage struct {
//		OrderID uint `json:"order_id"`
//	}
//
// The consumers of the app decode the message of an event of the app.

// UserBlockedMessage is the body of users.blocked.
type UserBlockedMessage struct {
	UserID    uint      `json:"user_id"`
	ActorID   uint      `json:"actor_id"`
	BlockedAt time.Time `json:"blocked_at"`
}

// UserUnblockedMessage is the body of users.unblocked.
type UserUnblockedMessage struct {
	UserID      uint      `json:"user_id"`
	ActorID     uint      `json:"actor_id"`
	UnblockedAt time.Time `json:"unblocked_at"`
}

// UserRolesChangedMessage is the body of users.roles_changed: Roles are all
// the roles of the user now, [] for a regular user.
type UserRolesChangedMessage struct {
	UserID    uint      `json:"user_id"`
	ActorID   uint      `json:"actor_id"`
	Roles     []string  `json:"roles"`
	ChangedAt time.Time `json:"changed_at"`
}

// UserDeletedMessage is the body of users.deleted: actor_id is user_id when
// the user deleted its own account.
type UserDeletedMessage struct {
	UserID    uint      `json:"user_id"`
	ActorID   uint      `json:"actor_id"`
	DeletedAt time.Time `json:"deleted_at"`
}

// UserActivatedMessage is the body of users.activated.
type UserActivatedMessage struct {
	UserID      uint      `json:"user_id"`
	ActivatedAt time.Time `json:"activated_at"`
}

// Encode makes the body of the message of event, which the outbox stores
// (gormrepo.OutboxRepository). Add a case for each event the use cases
// publish:
//
//	case domain.OrderPaid:
//		return json.Marshal(OrderPaidMessage{OrderID: e.OrderID})
//
// An event without a case fails with ErrNoMessage: inside the use case's
// transaction, which rolls back, so no message goes out wrong.
func Encode(event domain.Event) ([]byte, error) {
	switch e := event.(type) {
	case domain.UserActivated:
		return json.Marshal(UserActivatedMessage{UserID: e.UserID, ActivatedAt: e.ActivatedAt})
	case domain.UserBlocked:
		return json.Marshal(UserBlockedMessage{UserID: e.UserID, ActorID: e.ActorID, BlockedAt: e.At})
	case domain.UserUnblocked:
		return json.Marshal(UserUnblockedMessage{UserID: e.UserID, ActorID: e.ActorID, UnblockedAt: e.At})
	case domain.UserRolesChanged:
		roles := make([]string, len(e.Roles))
		for i, role := range e.Roles {
			roles[i] = string(role)
		}
		return json.Marshal(UserRolesChangedMessage{UserID: e.UserID, ActorID: e.ActorID, Roles: roles, ChangedAt: e.At})
	case domain.UserDeleted:
		return json.Marshal(UserDeletedMessage{UserID: e.UserID, ActorID: e.ActorID, DeletedAt: e.At})
	}
	return nil, fmt.Errorf("%w %s: add it to messaging.Encode", ErrNoMessage, event.EventName())
}
