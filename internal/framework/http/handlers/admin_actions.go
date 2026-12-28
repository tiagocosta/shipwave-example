package handlers

import (
	"net/http"
	"strconv"
	"time"

	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave-example/internal/framework/auth"
	"github.com/tiagocosta/shipwave-example/internal/usecase"
)

// adminActionResponse is a record of the audit trail of the admins.
type adminActionResponse struct {
	ID       uint   `json:"id"`
	ActorID  uint   `json:"actor_id"`
	Action   string `json:"action"`
	TargetID uint   `json:"target_id"`
	// Details are what changed, such as {"before": [...], "after": [...]} for
	// the roles; null when the action says it all.
	Details   map[string]any `json:"details"`
	CreatedAt time.Time      `json:"created_at"`
}

func toAdminActionResponse(a *domain.AdminAction) adminActionResponse {
	return adminActionResponse{
		ID:        a.ID,
		ActorID:   a.ActorID,
		Action:    string(a.Action),
		TargetID:  a.TargetID,
		Details:   a.Details,
		CreatedAt: a.CreatedAt,
	}
}

// AdminActionsHandler serves the audit trail of the admins (/admin/actions).
type AdminActionsHandler struct {
	uc *usecase.AdminListActionsUsecase
}

func NewAdminActionsHandler(uc *usecase.AdminListActionsUsecase) *AdminActionsHandler {
	return &AdminActionsHandler{uc: uc}
}

// ListActions answers GET /admin/actions?actor_id=&target_id=&page=&page_size=:
// the actions of an admin, on a user, or both, the newest first.
func (h *AdminActionsHandler) ListActions(w http.ResponseWriter, r *http.Request) {
	actor, err := auth.GetAuthenticatedUser(r.Context())
	if err != nil {
		RespondError(w, r, err)
		return
	}

	query := r.URL.Query()
	var filter domain.AdminActionFilter
	if filter.ActorID, err = idQueryParam(query.Get("actor_id")); err != nil {
		RespondError(w, r, err)
		return
	}
	if filter.TargetID, err = idQueryParam(query.Get("target_id")); err != nil {
		RespondError(w, r, err)
		return
	}
	params, err := pageQuery(r)
	if err != nil {
		RespondError(w, r, err)
		return
	}

	result, err := h.uc.Execute(r.Context(), actor, filter, params)
	if err != nil {
		RespondError(w, r, err)
		return
	}

	RespondSuccess(w, toPageResponse(result, toAdminActionResponse))
}

// idQueryParam reads an id of the query: 0 when it is not given, a filter
// left out.
func idQueryParam(value string) (uint, error) {
	if value == "" {
		return 0, nil
	}
	id, err := strconv.ParseUint(value, 10, 64)
	if err != nil || id == 0 {
		return 0, ErrInvalidID
	}
	return uint(id), nil
}
