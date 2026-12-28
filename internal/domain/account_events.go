package domain

import "time"

// The events of the accounts, which other parts of the app, or other apps,
// may react to, such as a service that cancels the subscription of a deleted
// user. The usecases publish them inside their transaction (see
// EventPublisher); with --with-messaging, messaging.Encode makes their
// messages. ActorID is who did it: an admin, or the user itself.

// UserBlocked: an admin blocked the user.
type UserBlocked struct {
	UserID  uint
	ActorID uint
	At      time.Time
}

func (UserBlocked) EventName() string { return "users.blocked" }

// UserUnblocked: an admin unblocked the user.
type UserUnblocked struct {
	UserID  uint
	ActorID uint
	At      time.Time
}

func (UserUnblocked) EventName() string { return "users.unblocked" }

// UserRolesChanged: an admin changed the roles of the user; Roles are all of
// them now, none for a regular user.
type UserRolesChanged struct {
	UserID  uint
	ActorID uint
	Roles   []Role
	At      time.Time
}

func (UserRolesChanged) EventName() string { return "users.roles_changed" }

// UserDeleted: the account was deleted, by an admin or, when ActorID is
// UserID, by the user itself.
type UserDeleted struct {
	UserID  uint
	ActorID uint
	At      time.Time
}

func (UserDeleted) EventName() string { return "users.deleted" }
