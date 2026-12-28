package usecase

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/tiagocosta/shipwave-example/internal/domain"
)

// The admin usecases manage the users of the app. Each one takes the actor,
// the authenticated user doing the action, and refuses it with
// domain.ErrAdminOnly unless the actor is an admin, before reading anything:
// the rule holds on every transport, HTTP or gRPC.
//
// The ones that change a user do it in one transaction with the record of
// the action (domain.AdminAction) and its event (domain.UserBlocked...), and
// check the actor again inside it (see withinAdminTransaction). An admin
// cannot block or delete its own account, nor take its own admin role
// (ErrCannotChangeOwnAccount): with both rules, they never leave the app
// without an admin, even when two admins act on each other at the same time.

// ErrCannotChangeOwnAccount: an admin tried to block or delete its own
// account, or to take its own admin role.
var ErrCannotChangeOwnAccount = domain.NewError(domain.ErrInvalid, "CANNOT_CHANGE_OWN_ACCOUNT",
	"an admin cannot block or delete their own account, nor remove their own admin role")

// withinAdminTransaction runs fn in a transaction that first locks the actor
// and the target user, then reads the actor again: it must still be an
// admin, and not blocked. Two admins acting on each other at the same time
// take turns, and the second is refused when the first demoted, blocked or
// deleted it.
func withinAdminTransaction(ctx context.Context, transactor domain.Transactor, userRepo domain.UserRepository, actor *domain.User, targetID uint, fn func(ctx context.Context) error) error {
	return transactor.WithinTransaction(ctx, func(ctx context.Context) error {
		if err := userRepo.LockUsers(ctx, actor.ID, targetID); err != nil {
			return err
		}
		current, err := userRepo.FindById(ctx, actor.ID)
		if errors.Is(err, domain.ErrNotFound) {
			return domain.ErrAdminOnly
		}
		if err != nil {
			return err
		}
		if err := domain.RequireAdmin(current); err != nil {
			return err
		}
		if err := current.CheckAccess(); err != nil {
			return err
		}
		return fn(ctx)
	})
}

// AdminListUsersUsecase lists the users, a page at a time, or finds the one
// with an e-mail.
type AdminListUsersUsecase struct {
	userRepo domain.UserRepository
}

func NewAdminListUsersUsecase(userRepo domain.UserRepository) *AdminListUsersUsecase {
	return &AdminListUsersUsecase{userRepo: userRepo}
}

// Execute returns the page of params (see normalizePagination) or, when
// email is given, the page of the user with it: one user, or none.
func (uc *AdminListUsersUsecase) Execute(ctx context.Context, actor *domain.User, params domain.PaginationParams, email string) (*domain.PaginatedResult[domain.User], error) {
	if err := domain.RequireAdmin(actor); err != nil {
		return nil, err
	}

	params = normalizePagination(params)
	if email == "" {
		return uc.userRepo.FindAll(ctx, params)
	}

	page := &domain.PaginatedResult[domain.User]{Items: []domain.User{}, Page: 1, PageSize: params.PageSize}
	user, err := uc.userRepo.FindByEmail(ctx, domain.NormalizeEmail(email))
	if errors.Is(err, domain.ErrNotFound) {
		return page, nil
	}
	if err != nil {
		return nil, err
	}
	page.Items = append(page.Items, *user)
	page.TotalItems, page.TotalPages = 1, 1
	return page, nil
}

// AdminGetUserUsecase reads any user.
type AdminGetUserUsecase struct {
	userRepo domain.UserRepository
}

func NewAdminGetUserUsecase(userRepo domain.UserRepository) *AdminGetUserUsecase {
	return &AdminGetUserUsecase{userRepo: userRepo}
}

func (uc *AdminGetUserUsecase) Execute(ctx context.Context, actor *domain.User, userID uint) (*domain.User, error) {
	if err := domain.RequireAdmin(actor); err != nil {
		return nil, err
	}
	return uc.userRepo.FindById(ctx, userID)
}

// AdminSetRolesUsecase replaces the roles of a user.
type AdminSetRolesUsecase struct {
	transactor domain.Transactor
	userRepo   domain.UserRepository
	actions    domain.AdminActionRepository
	events     domain.EventPublisher
}

func NewAdminSetRolesUsecase(transactor domain.Transactor, userRepo domain.UserRepository, actions domain.AdminActionRepository, events domain.EventPublisher) *AdminSetRolesUsecase {
	return &AdminSetRolesUsecase{transactor: transactor, userRepo: userRepo, actions: actions, events: events}
}

// Execute gives the user exactly roles, each one of domain.KnownRoles (none
// for a regular user): the roles it has and roles leaves out are revoked,
// whether known or not. When they change, the action is recorded, with the
// roles before and after, and domain.UserRolesChanged published. It returns
// the user with its roles.
func (uc *AdminSetRolesUsecase) Execute(ctx context.Context, actor *domain.User, userID uint, roles []string) (*domain.User, error) {
	if err := domain.RequireAdmin(actor); err != nil {
		return nil, err
	}

	wanted := make([]domain.Role, 0, len(roles))
	for _, name := range roles {
		role, err := domain.ParseRole(name)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(wanted, role) {
			wanted = append(wanted, role)
		}
	}
	slices.Sort(wanted)
	if userID == actor.ID && !slices.Contains(wanted, domain.RoleAdmin) {
		return nil, ErrCannotChangeOwnAccount
	}

	err := withinAdminTransaction(ctx, uc.transactor, uc.userRepo, actor, userID, func(ctx context.Context) error {
		user, err := uc.userRepo.FindById(ctx, userID)
		if err != nil {
			return err
		}
		changed := false
		for _, role := range user.Roles {
			if !slices.Contains(wanted, role) {
				if err := uc.userRepo.RevokeRole(ctx, userID, role); err != nil {
					return err
				}
				changed = true
			}
		}
		for _, role := range wanted {
			if !user.HasRole(role) {
				if err := uc.userRepo.GrantRole(ctx, userID, role); err != nil {
					return err
				}
				changed = true
			}
		}
		if !changed {
			return nil
		}

		details := map[string]any{"before": sortedRoleNames(user.Roles), "after": sortedRoleNames(wanted)}
		if err := uc.actions.Create(ctx, domain.NewAdminAction(actor.ID, domain.AdminActionSetRoles, userID, details)); err != nil {
			return err
		}
		return uc.events.Publish(ctx, domain.UserRolesChanged{UserID: userID, ActorID: actor.ID, Roles: wanted, At: time.Now()})
	})
	if err != nil {
		return nil, err
	}

	return uc.userRepo.FindById(ctx, userID)
}

// sortedRoleNames returns the names of roles, sorted: [] for none.
func sortedRoleNames(roles []domain.Role) []string {
	names := make([]string, len(roles))
	for i, role := range roles {
		names[i] = string(role)
	}
	slices.Sort(names)
	return names
}

// AdminBlockUserUsecase blocks a user: it can no longer sign in, and its
// sessions and e-mailed links end at once.
type AdminBlockUserUsecase struct {
	transactor domain.Transactor
	userRepo   domain.UserRepository
	tokenRepo  domain.TokenRepository
	actions    domain.AdminActionRepository
	events     domain.EventPublisher
}

func NewAdminBlockUserUsecase(transactor domain.Transactor, userRepo domain.UserRepository, tokenRepo domain.TokenRepository, actions domain.AdminActionRepository, events domain.EventPublisher) *AdminBlockUserUsecase {
	return &AdminBlockUserUsecase{transactor: transactor, userRepo: userRepo, tokenRepo: tokenRepo, actions: actions, events: events}
}

// Execute blocks the user, revokes every token of its account, records the
// action and publishes domain.UserBlocked, in one transaction, and returns
// the user. Blocking a blocked user changes nothing: it stays blocked since
// the first time.
func (uc *AdminBlockUserUsecase) Execute(ctx context.Context, actor *domain.User, userID uint) (*domain.User, error) {
	if err := domain.RequireAdmin(actor); err != nil {
		return nil, err
	}
	if userID == actor.ID {
		return nil, ErrCannotChangeOwnAccount
	}

	var user *domain.User
	err := withinAdminTransaction(ctx, uc.transactor, uc.userRepo, actor, userID, func(ctx context.Context) error {
		var err error
		user, err = uc.userRepo.FindById(ctx, userID)
		if err != nil {
			return err
		}
		if user.IsBlocked() {
			return nil
		}
		now := time.Now()
		user.Block(now)
		if err := uc.userRepo.Update(ctx, user); err != nil {
			return err
		}
		if err := revokeAllTokens(ctx, uc.tokenRepo, userID); err != nil {
			return err
		}
		if err := uc.actions.Create(ctx, domain.NewAdminAction(actor.ID, domain.AdminActionBlockUser, userID, nil)); err != nil {
			return err
		}
		return uc.events.Publish(ctx, domain.UserBlocked{UserID: userID, ActorID: actor.ID, At: now})
	})
	if err != nil {
		return nil, err
	}
	return user, nil
}

// AdminUnblockUserUsecase lets a blocked user sign in again.
type AdminUnblockUserUsecase struct {
	transactor domain.Transactor
	userRepo   domain.UserRepository
	actions    domain.AdminActionRepository
	events     domain.EventPublisher
}

func NewAdminUnblockUserUsecase(transactor domain.Transactor, userRepo domain.UserRepository, actions domain.AdminActionRepository, events domain.EventPublisher) *AdminUnblockUserUsecase {
	return &AdminUnblockUserUsecase{transactor: transactor, userRepo: userRepo, actions: actions, events: events}
}

// Execute unblocks the user, records the action and publishes
// domain.UserUnblocked, in one transaction, and returns the user; unblocking
// a user that is not blocked changes nothing. The user signs in again:
// blocking ended its sessions.
func (uc *AdminUnblockUserUsecase) Execute(ctx context.Context, actor *domain.User, userID uint) (*domain.User, error) {
	if err := domain.RequireAdmin(actor); err != nil {
		return nil, err
	}

	var user *domain.User
	err := withinAdminTransaction(ctx, uc.transactor, uc.userRepo, actor, userID, func(ctx context.Context) error {
		var err error
		user, err = uc.userRepo.FindById(ctx, userID)
		if err != nil {
			return err
		}
		if !user.IsBlocked() {
			return nil
		}
		user.Unblock()
		if err := uc.userRepo.Update(ctx, user); err != nil {
			return err
		}
		if err := uc.actions.Create(ctx, domain.NewAdminAction(actor.ID, domain.AdminActionUnblockUser, userID, nil)); err != nil {
			return err
		}
		return uc.events.Publish(ctx, domain.UserUnblocked{UserID: userID, ActorID: actor.ID, At: user.UpdatedAt})
	})
	if err != nil {
		return nil, err
	}
	return user, nil
}

// AdminDeleteUserUsecase deletes a user's account. Unlike DeleteAccountUsecase
// it asks for no password: the admin acts on someone else's account.
type AdminDeleteUserUsecase struct {
	transactor domain.Transactor
	userRepo   domain.UserRepository
	tokenRepo  domain.TokenRepository
	actions    domain.AdminActionRepository
	events     domain.EventPublisher
}

func NewAdminDeleteUserUsecase(transactor domain.Transactor, userRepo domain.UserRepository, tokenRepo domain.TokenRepository, actions domain.AdminActionRepository, events domain.EventPublisher) *AdminDeleteUserUsecase {
	return &AdminDeleteUserUsecase{transactor: transactor, userRepo: userRepo, tokenRepo: tokenRepo, actions: actions, events: events}
}

// Execute deletes the user and every token of its account, records the
// action and publishes domain.UserDeleted, in one transaction (see
// deleteAccount). ErrUserNotFound when there is no such user.
func (uc *AdminDeleteUserUsecase) Execute(ctx context.Context, actor *domain.User, userID uint) error {
	if err := domain.RequireAdmin(actor); err != nil {
		return err
	}
	if userID == actor.ID {
		return ErrCannotChangeOwnAccount
	}
	return withinAdminTransaction(ctx, uc.transactor, uc.userRepo, actor, userID, func(ctx context.Context) error {
		if err := deleteAccount(ctx, uc.userRepo, uc.tokenRepo, uc.events, userID, actor.ID); err != nil {
			return err
		}
		return uc.actions.Create(ctx, domain.NewAdminAction(actor.ID, domain.AdminActionDeleteUser, userID, nil))
	})
}

// AdminListActionsUsecase lists the actions of the admins, the newest first.
type AdminListActionsUsecase struct {
	actions domain.AdminActionRepository
}

func NewAdminListActionsUsecase(actions domain.AdminActionRepository) *AdminListActionsUsecase {
	return &AdminListActionsUsecase{actions: actions}
}

// Execute returns the page of params (see normalizePagination) of the
// actions of filter: by an admin, on a user, or both.
func (uc *AdminListActionsUsecase) Execute(ctx context.Context, actor *domain.User, filter domain.AdminActionFilter, params domain.PaginationParams) (*domain.PaginatedResult[domain.AdminAction], error) {
	if err := domain.RequireAdmin(actor); err != nil {
		return nil, err
	}
	return uc.actions.FindAll(ctx, filter, normalizePagination(params))
}
