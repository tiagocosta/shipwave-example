package handlers

import (
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/tiagocosta/shipwave-example/internal/framework/auth"
	"github.com/tiagocosta/shipwave-example/internal/usecase"
)

// SessionsUsecases are the usecases of SessionsHandler.
type SessionsUsecases struct {
	List         *usecase.ListSessionsUsecase
	Revoke       *usecase.RevokeSessionByIDUsecase
	RevokeOthers *usecase.RevokeOtherSessionsUsecase
}

// SessionsHandler serves /sessions, the sessions of the authenticated user.
type SessionsHandler struct {
	uc SessionsUsecases
}

func NewSessionsHandler(uc SessionsUsecases) *SessionsHandler {
	return &SessionsHandler{uc: uc}
}

type sessionResponse struct {
	SessionID  string     `json:"session_id"`
	UserAgent  string     `json:"user_agent"`
	IPAddress  string     `json:"ip_address"`
	IsCurrent  bool       `json:"is_current"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  time.Time  `json:"expires_at"`
}

// List answers GET /sessions.
func (h *SessionsHandler) List(w http.ResponseWriter, r *http.Request) {
	user, err := auth.GetAuthenticatedUser(r.Context())
	if err != nil {
		RespondError(w, r, err)
		return
	}

	currentSessionID, err := auth.GetAuthenticatedSessionID(r.Context())
	if err != nil {
		RespondError(w, r, err)
		return
	}

	sessions, err := h.uc.List.Execute(r.Context(), user.ID, currentSessionID)
	if err != nil {
		RespondError(w, r, err)
		return
	}

	res := make([]sessionResponse, 0, len(sessions))
	for _, s := range sessions {
		res = append(res, sessionResponse{
			SessionID:  s.SessionID.String(),
			UserAgent:  s.UserAgent,
			IPAddress:  s.IPAddress,
			IsCurrent:  s.IsCurrent,
			LastUsedAt: s.LastUsedAt,
			CreatedAt:  s.CreatedAt,
			ExpiresAt:  s.ExpiresAt,
		})
	}

	RespondSuccess(w, res)
}

// Revoke answers DELETE /sessions/{session_id}.
func (h *SessionsHandler) Revoke(w http.ResponseWriter, r *http.Request) {
	user, err := auth.GetAuthenticatedUser(r.Context())
	if err != nil {
		RespondError(w, r, err)
		return
	}

	currentSessionID, err := auth.GetAuthenticatedSessionID(r.Context())
	if err != nil {
		RespondError(w, r, err)
		return
	}

	targetSessionID, err := uuid.Parse(r.PathValue("session_id"))
	if err != nil {
		RespondError(w, r, ErrInvalidSessionID)
		return
	}

	if err := h.uc.Revoke.Execute(r.Context(), user.ID, currentSessionID, targetSessionID); err != nil {
		RespondError(w, r, err)
		return
	}

	RespondMessage(w, "session revoked successfully")
}

// RevokeOthers answers DELETE /sessions, every session but the current one.
func (h *SessionsHandler) RevokeOthers(w http.ResponseWriter, r *http.Request) {
	user, err := auth.GetAuthenticatedUser(r.Context())
	if err != nil {
		RespondError(w, r, err)
		return
	}

	currentSessionID, err := auth.GetAuthenticatedSessionID(r.Context())
	if err != nil {
		RespondError(w, r, err)
		return
	}

	if err := h.uc.RevokeOthers.Execute(r.Context(), user.ID, currentSessionID); err != nil {
		RespondError(w, r, err)
		return
	}

	RespondMessage(w, "all other sessions revoked successfully")
}
