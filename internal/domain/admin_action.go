package domain

import (
	"context"
	"time"
)

// AdminActionType names what an admin did, such as AdminActionBlockUser.
type AdminActionType string

// The actions of the admin usecases; add yours.
const (
	AdminActionSetRoles    AdminActionType = "roles.set"
	AdminActionBlockUser   AdminActionType = "user.block"
	AdminActionUnblockUser AdminActionType = "user.unblock"
	AdminActionDeleteUser  AdminActionType = "user.delete"
)

// AdminAction is what an admin did to a user: the audit trail of the admin
// usecases, stored in the transaction of the action, so there is no action
// without its record, and no record of an action rolled back. It outlives
// the users it names: deleting a user keeps the record of its deletion.
type AdminAction struct {
	ID       uint
	ActorID  uint
	Action   AdminActionType
	TargetID uint
	// Details are what changed, such as the roles before and after; nil when
	// the action says it all.
	Details   map[string]any
	CreatedAt time.Time
}

// NewAdminAction returns the record of action, done now by the admin actorID
// to the user targetID.
func NewAdminAction(actorID uint, action AdminActionType, targetID uint, details map[string]any) *AdminAction {
	return &AdminAction{
		ActorID:   actorID,
		Action:    action,
		TargetID:  targetID,
		Details:   details,
		CreatedAt: time.Now(),
	}
}

// AdminActionFilter picks the actions of a listing; a zero field picks any.
type AdminActionFilter struct {
	ActorID  uint
	TargetID uint
}

type AdminActionRepository interface {
	Create(ctx context.Context, action *AdminAction) error
	// FindAll returns a page of the actions of filter, the newest first.
	FindAll(ctx context.Context, filter AdminActionFilter, params PaginationParams) (*PaginatedResult[AdminAction], error)
}
