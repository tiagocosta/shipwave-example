package domain

import (
	"slices"
	"strings"
)

// Role is a role of a user, such as RoleAdmin. A user has any number of
// roles, none for a regular user. The usecases check them (User.HasRole),
// so the rule holds on every transport, HTTP or gRPC.
type Role string

// RoleAdmin is the role of the users who manage the app.
const RoleAdmin Role = "admin"

// KnownRoles lists the roles of the app: add yours here. The database stores
// any role; ParseRole refuses the ones left out of this list.
var KnownRoles = []Role{RoleAdmin}

var (
	// ErrInvalidRole: the role is not one of KnownRoles.
	ErrInvalidRole = NewError(ErrInvalid, "INVALID_ROLE", "unknown role")
	// ErrAdminOnly: only a user with RoleAdmin may do the action.
	ErrAdminOnly = NewError(ErrForbidden, "ADMIN_ONLY", "only an admin may do this")
)

// NormalizeRole returns the role named s, trimmed and lowercased, known or
// not: "Admin " is RoleAdmin.
func NormalizeRole(s string) Role {
	return Role(strings.ToLower(strings.TrimSpace(s)))
}

// ParseRole returns the role named s (see NormalizeRole), or ErrInvalidRole
// when it is not one of KnownRoles.
func ParseRole(s string) (Role, error) {
	role := NormalizeRole(s)
	if !slices.Contains(KnownRoles, role) {
		return "", ErrInvalidRole
	}
	return role, nil
}

// HasRole tells whether the user has role.
func (u *User) HasRole(role Role) bool {
	return slices.Contains(u.Roles, role)
}

// HasAnyRole tells whether the user has at least one of roles.
func (u *User) HasAnyRole(roles ...Role) bool {
	return slices.ContainsFunc(roles, u.HasRole)
}

// RequireAdmin returns ErrAdminOnly unless user, the one doing the action,
// has RoleAdmin. Every admin usecase calls it first, before reading anything.
func RequireAdmin(user *User) error {
	if user == nil || !user.HasRole(RoleAdmin) {
		return ErrAdminOnly
	}
	return nil
}
