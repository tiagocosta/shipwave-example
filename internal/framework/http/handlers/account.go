package handlers

import (
	"net/http"
	"time"

	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave-example/internal/framework/auth"
	"github.com/tiagocosta/shipwave-example/internal/usecase"
	"github.com/tiagocosta/shipwave/pkg/authcookie"
)

// AccountUsecases are the usecases of AccountHandler.
type AccountUsecases struct {
	Update         *usecase.UpdateUserUsecase
	ChangePassword *usecase.ChangePasswordUsecase
	Delete         *usecase.DeleteAccountUsecase
}

// AccountHandler serves /users/me: each route acts only on the authenticated
// user, never on an id of the request.
type AccountHandler struct {
	uc            AccountUsecases
	refreshCookie authcookie.RefreshToken
}

func NewAccountHandler(uc AccountUsecases, refreshCookie authcookie.RefreshToken) *AccountHandler {
	return &AccountHandler{uc: uc, refreshCookie: refreshCookie}
}

type meResponse struct {
	ID        uint   `json:"id"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Email     string `json:"email"`
	Active    bool   `json:"active"`
	// Roles lets a front-end show what the user may do, such as an admin
	// menu; the server checks the roles itself, whatever the client shows.
	Roles []string `json:"roles"`
}

func toMeResponse(u *domain.User) meResponse {
	return meResponse{
		ID:        u.ID,
		FirstName: u.FirstName,
		LastName:  u.LastName,
		Email:     u.Email,
		Active:    u.Active,
		Roles:     roleNames(u.Roles),
	}
}

// roleNames is the roles of a response: [] rather than null for none.
func roleNames(roles []domain.Role) []string {
	names := make([]string, len(roles))
	for i, role := range roles {
		names[i] = string(role)
	}
	return names
}

// Me answers GET /users/me.
func (h *AccountHandler) Me(w http.ResponseWriter, r *http.Request) {
	user, err := auth.GetAuthenticatedUser(r.Context())
	if err != nil {
		RespondError(w, r, err)
		return
	}

	RespondSuccess(w, toMeResponse(user))
}

type updateProfileRequest struct {
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
}

type updateProfileResponse struct {
	ID        uint      `json:"id"`
	FirstName string    `json:"first_name"`
	LastName  string    `json:"last_name"`
	Email     string    `json:"email"`
	Active    bool      `json:"active"`
	Roles     []string  `json:"roles"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func toUpdateProfileResponse(user *domain.User) updateProfileResponse {
	return updateProfileResponse{
		ID:        user.ID,
		FirstName: user.FirstName,
		LastName:  user.LastName,
		Email:     user.Email,
		Active:    user.Active,
		Roles:     roleNames(user.Roles),
		CreatedAt: user.CreatedAt,
		UpdatedAt: user.UpdatedAt,
	}
}

// Update answers PUT /users/me.
func (h *AccountHandler) Update(w http.ResponseWriter, r *http.Request) {
	// 1. Gets the authenticated user straight from the token (trusted source)
	authUser, err := auth.GetAuthenticatedUser(r.Context())
	if err != nil {
		RespondError(w, r, err)
		return
	}

	var req updateProfileRequest
	if err := decodeJSON(w, r, &req); err != nil {
		RespondValidationError(w, err)
		return
	}

	// 2. Passes authUser.ID (never an ID from the payload/URL) to the use case
	updatedUser, err := h.uc.Update.Execute(r.Context(), authUser.ID, req.FirstName, req.LastName)
	if err != nil {
		RespondError(w, r, err)
		return
	}

	RespondSuccess(w, toUpdateProfileResponse(updatedUser))
}

type changePasswordRequest struct {
	CurrentPassword string `json:"current_password" validate:"required"`
	NewPassword     string `json:"new_password" validate:"required"`
}

// ChangePassword answers PATCH /users/me/password.
func (h *AccountHandler) ChangePassword(w http.ResponseWriter, r *http.Request) {
	user, err := auth.GetAuthenticatedUser(r.Context())
	if err != nil {
		RespondError(w, r, err)
		return
	}

	sessionID, err := auth.GetAuthenticatedSessionID(r.Context())
	if err != nil {
		RespondError(w, r, err)
		return
	}

	var req changePasswordRequest
	if err := decodeJSON(w, r, &req); err != nil {
		RespondValidationError(w, err)
		return
	}

	err = h.uc.ChangePassword.Execute(
		r.Context(),
		user.ID,
		sessionID,
		req.CurrentPassword,
		req.NewPassword,
	)
	if err != nil {
		RespondError(w, r, err)
		return
	}

	RespondMessage(w, "password changed successfully")
}

type deleteAccountRequest struct {
	CurrentPassword string `json:"current_password" validate:"required"`
}

// Delete answers DELETE /users/me, with the current password; the refresh token cookie is cleared.
func (h *AccountHandler) Delete(w http.ResponseWriter, r *http.Request) {
	user, err := auth.GetAuthenticatedUser(r.Context())
	if err != nil {
		RespondError(w, r, err)
		return
	}

	var req deleteAccountRequest
	if err := decodeJSON(w, r, &req); err != nil {
		RespondValidationError(w, err)
		return
	}

	if err := h.uc.Delete.Execute(r.Context(), user.ID, req.CurrentPassword); err != nil {
		RespondError(w, r, err)
		return
	}

	// the sessions are gone with the account: the browser drops the cookie too
	h.refreshCookie.Clear(w)
	RespondNoContent(w)
}
