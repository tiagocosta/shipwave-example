package handlers

import (
	"context"
	"net/http"
	"time"

	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave-example/internal/framework/auth"
	"github.com/tiagocosta/shipwave-example/internal/usecase"
)

// adminUserResponse is a user as an admin sees it: its state and roles,
// never its password.
type adminUserResponse struct {
	ID        uint       `json:"id"`
	FirstName string     `json:"first_name"`
	LastName  string     `json:"last_name"`
	Email     string     `json:"email"`
	Active    bool       `json:"active"`
	BlockedAt *time.Time `json:"blocked_at"`
	Roles     []string   `json:"roles"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
}

func toAdminUserResponse(u *domain.User) adminUserResponse {
	return adminUserResponse{
		ID:        u.ID,
		FirstName: u.FirstName,
		LastName:  u.LastName,
		Email:     u.Email,
		Active:    u.Active,
		BlockedAt: u.BlockedAt,
		Roles:     roleNames(u.Roles),
		CreatedAt: u.CreatedAt,
		UpdatedAt: u.UpdatedAt,
	}
}

type setRolesRequest struct {
	// Roles are all the roles the user will have: [] for a regular user.
	Roles []string `json:"roles" validate:"required"`
}

// AdminUsersUsecases are the usecases of AdminUsersHandler.
type AdminUsersUsecases struct {
	List     *usecase.AdminListUsersUsecase
	Get      *usecase.AdminGetUserUsecase
	SetRoles *usecase.AdminSetRolesUsecase
	Block    *usecase.AdminBlockUserUsecase
	Unblock  *usecase.AdminUnblockUserUsecase
	Delete   *usecase.AdminDeleteUserUsecase
}

// AdminUsersHandler serves the admin routes of the users (/admin/users). The
// usecases check that the authenticated user is an admin, so the routes only
// need the auth middleware.
type AdminUsersHandler struct {
	uc AdminUsersUsecases
}

func NewAdminUsersHandler(uc AdminUsersUsecases) *AdminUsersHandler {
	return &AdminUsersHandler{uc: uc}
}

// ListUsers answers GET /admin/users?page=&page_size=, or ?email= for the
// page of the user with an e-mail.
func (h *AdminUsersHandler) ListUsers(w http.ResponseWriter, r *http.Request) {
	actor, err := auth.GetAuthenticatedUser(r.Context())
	if err != nil {
		RespondError(w, r, err)
		return
	}

	params, err := pageQuery(r)
	if err != nil {
		RespondError(w, r, err)
		return
	}

	result, err := h.uc.List.Execute(r.Context(), actor, params, r.URL.Query().Get("email"))
	if err != nil {
		RespondError(w, r, err)
		return
	}

	RespondSuccess(w, toPageResponse(result, toAdminUserResponse))
}

// GetUser answers GET /admin/users/{id}.
func (h *AdminUsersHandler) GetUser(w http.ResponseWriter, r *http.Request) {
	h.actOnUser(w, r, h.uc.Get.Execute)
}

// BlockUser answers POST /admin/users/{id}/block.
func (h *AdminUsersHandler) BlockUser(w http.ResponseWriter, r *http.Request) {
	h.actOnUser(w, r, h.uc.Block.Execute)
}

// UnblockUser answers POST /admin/users/{id}/unblock.
func (h *AdminUsersHandler) UnblockUser(w http.ResponseWriter, r *http.Request) {
	h.actOnUser(w, r, h.uc.Unblock.Execute)
}

// SetRoles answers PUT /admin/users/{id}/roles, with {"roles": ["admin"]}.
func (h *AdminUsersHandler) SetRoles(w http.ResponseWriter, r *http.Request) {
	actor, userID, ok := actorAndUserID(w, r)
	if !ok {
		return
	}

	var req setRolesRequest
	if err := decodeJSON(w, r, &req); err != nil {
		RespondValidationError(w, err)
		return
	}

	user, err := h.uc.SetRoles.Execute(r.Context(), actor, userID, req.Roles)
	if err != nil {
		RespondError(w, r, err)
		return
	}

	RespondSuccess(w, toAdminUserResponse(user))
}

// DeleteUser answers DELETE /admin/users/{id}.
func (h *AdminUsersHandler) DeleteUser(w http.ResponseWriter, r *http.Request) {
	actor, userID, ok := actorAndUserID(w, r)
	if !ok {
		return
	}

	if err := h.uc.Delete.Execute(r.Context(), actor, userID); err != nil {
		RespondError(w, r, err)
		return
	}

	RespondMessage(w, "user deleted successfully")
}

// actOnUser runs act, by the authenticated user on the user of the {id} of
// the path, and answers with the user it returns.
func (h *AdminUsersHandler) actOnUser(w http.ResponseWriter, r *http.Request, act func(ctx context.Context, actor *domain.User, userID uint) (*domain.User, error)) {
	actor, userID, ok := actorAndUserID(w, r)
	if !ok {
		return
	}

	user, err := act(r.Context(), actor, userID)
	if err != nil {
		RespondError(w, r, err)
		return
	}

	RespondSuccess(w, toAdminUserResponse(user))
}

// actorAndUserID reads the authenticated user and the {id} of the path; it
// answers the error and returns false when one is missing or invalid.
func actorAndUserID(w http.ResponseWriter, r *http.Request) (*domain.User, uint, bool) {
	actor, err := auth.GetAuthenticatedUser(r.Context())
	if err != nil {
		RespondError(w, r, err)
		return nil, 0, false
	}

	userID, err := parseID(r, "id")
	if err != nil {
		RespondError(w, r, err)
		return nil, 0, false
	}

	return actor, userID, true
}
