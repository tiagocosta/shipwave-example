package handlers

import (
	"errors"
	"net/http"

	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave-example/internal/framework/auth"
	"github.com/tiagocosta/shipwave-example/internal/usecase"
	"github.com/tiagocosta/shipwave/pkg/authcookie"
	"github.com/tiagocosta/shipwave/pkg/httpx"
)

// AuthUsecases are the usecases of AuthHandler.
type AuthUsecases struct {
	Login          *usecase.LoginUsecase
	Refresh        *usecase.RefreshTokenUsecase
	Logout         *usecase.LogoutUsecase
	ForgotPassword *usecase.ForgotPasswordUsecase
	ResetPassword  *usecase.ResetPasswordUsecase
}

// AuthHandler serves the routes of /auth: the sign-in and its tokens, and the
// password reset. refreshCookie tells how the refresh token travels.
type AuthHandler struct {
	uc            AuthUsecases
	refreshCookie authcookie.RefreshToken
}

func NewAuthHandler(uc AuthUsecases, refreshCookie authcookie.RefreshToken) *AuthHandler {
	return &AuthHandler{uc: uc, refreshCookie: refreshCookie}
}

type loginRequest struct {
	Email    string `json:"email" validate:"required,email"`
	Password string `json:"password" validate:"required"`
}

type loginResponse struct {
	AccessToken string `json:"access_token"`
	// RefreshToken is only in the body when REFRESH_TOKEN_TRANSPORT is body or
	// both; with cookie it goes in an HttpOnly cookie.
	RefreshToken string `json:"refresh_token,omitempty"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
}

// Login answers POST /auth/login.
func (h *AuthHandler) Login(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := decodeJSON(w, r, &req); err != nil {
		RespondValidationError(w, err)
		return
	}

	meta := domain.NewSessionMetadata(r.UserAgent(), httpx.ClientIP(r))
	pair, err := h.uc.Login.Execute(r.Context(), req.Email, req.Password, meta)
	if err != nil {
		RespondError(w, r, err)
		return
	}

	h.refreshCookie.Set(w, pair.RefreshToken)

	output := loginResponse{
		AccessToken: pair.AccessToken,
		TokenType:   "Bearer",
		ExpiresIn:   pair.ExpiresIn,
	}
	if h.refreshCookie.InBody() {
		output.RefreshToken = pair.RefreshToken
	}

	RespondSuccess(w, output)
}

type refreshTokenResponse struct {
	AccessToken string `json:"access_token"`
	// RefreshToken is only in the body when REFRESH_TOKEN_TRANSPORT is body or
	// both; with cookie it goes in an HttpOnly cookie.
	RefreshToken string `json:"refresh_token,omitempty"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
}

// refreshTokenRequest is optional: with the cookie transport the body is empty.
type refreshTokenRequest struct {
	RefreshToken string `json:"refresh_token"`
}

// Refresh answers POST /auth/refresh.
func (h *AuthHandler) Refresh(w http.ResponseWriter, r *http.Request) {
	var req refreshTokenRequest
	if err := decodeJSON(w, r, &req); err != nil && !errors.Is(err, ErrEmptyBody) {
		RespondValidationError(w, err)
		return
	}

	rawRefreshToken, err := h.refreshCookie.FromRequest(r, req.RefreshToken)
	if err != nil {
		RespondError(w, r, err)
		return
	}

	meta := domain.NewSessionMetadata(r.UserAgent(), httpx.ClientIP(r))
	pair, err := h.uc.Refresh.Execute(r.Context(), rawRefreshToken, meta)
	if err != nil {
		// a token that will never work again is dropped from the browser
		if isDeadRefreshToken(err) {
			h.refreshCookie.Clear(w)
		}
		RespondError(w, r, err)
		return
	}

	h.refreshCookie.Set(w, pair.RefreshToken)

	output := refreshTokenResponse{
		AccessToken: pair.AccessToken,
		TokenType:   "Bearer",
		ExpiresIn:   pair.ExpiresIn,
	}
	if h.refreshCookie.InBody() {
		output.RefreshToken = pair.RefreshToken
	}

	RespondSuccess(w, output)
}

func isDeadRefreshToken(err error) bool {
	return errors.Is(err, domain.ErrTokenNotFound) ||
		errors.Is(err, domain.ErrTokenExpired) ||
		errors.Is(err, domain.ErrTokenRevoked) ||
		errors.Is(err, domain.ErrUserInactive)
}

// Logout answers POST /auth/logout.
func (h *AuthHandler) Logout(w http.ResponseWriter, r *http.Request) {
	rawToken, err := auth.GetAuthenticatedToken(r.Context())
	if err != nil {
		RespondError(w, r, err)
		return
	}

	if err := h.uc.Logout.Execute(r.Context(), rawToken); err != nil {
		RespondError(w, r, err)
		return
	}

	h.refreshCookie.Clear(w)
	RespondNoContent(w)
}

type forgotPasswordRequest struct {
	Email string `json:"email" validate:"required,email"`
}

// ForgotPassword answers POST /auth/forgot-password.
func (h *AuthHandler) ForgotPassword(w http.ResponseWriter, r *http.Request) {
	var req forgotPasswordRequest
	if err := decodeJSON(w, r, &req); err != nil {
		RespondValidationError(w, err)
		return
	}

	if err := h.uc.ForgotPassword.Execute(r.Context(), req.Email); err != nil {
		RespondError(w, r, err)
		return
	}

	RespondMessage(w, "if the email is registered, a password reset link has been sent")
}

type resetPasswordRequest struct {
	Token       string `json:"token" validate:"required"`
	NewPassword string `json:"new_password" validate:"required"`
}

// ResetPassword answers POST /auth/reset-password.
func (h *AuthHandler) ResetPassword(w http.ResponseWriter, r *http.Request) {
	var req resetPasswordRequest
	if err := decodeJSON(w, r, &req); err != nil {
		RespondValidationError(w, err)
		return
	}

	err := h.uc.ResetPassword.Execute(r.Context(), req.Token, req.NewPassword)
	if err != nil {
		RespondError(w, r, err)
		return
	}

	RespondMessage(w, "password reset successfully")
}
