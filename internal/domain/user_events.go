package domain

import "time"

// UserActivated: a user activated the account. ActivateUserUsecase publishes
// it in the transaction of the activation, so it is published only if the
// activation is saved. Its message, the contract other apps read, is
// messaging.UserActivatedMessage.
type UserActivated struct {
	UserID      uint
	ActivatedAt time.Time
}

func (UserActivated) EventName() string { return "users.activated" }
