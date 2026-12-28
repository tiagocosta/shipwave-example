package handlers

import (
	"net/http"

	"github.com/tiagocosta/shipwave-example/internal/domain"
	"github.com/tiagocosta/shipwave-example/internal/usecase"
)

// RegistrationUsecases are the usecases of RegistrationHandler.
type RegistrationUsecases struct {
	SignUp           *usecase.CreateUserUsecase
	Activate         *usecase.ActivateUserUsecase
	ResendActivation *usecase.ResendActivationUserUsecase
}

// RegistrationHandler serves the sign-up and the activation of the account.
type RegistrationHandler struct {
	uc RegistrationUsecases
}

func NewRegistrationHandler(uc RegistrationUsecases) *RegistrationHandler {
	return &RegistrationHandler{uc: uc}
}

type createUserRequest struct {
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Email     string `json:"email"`
	Password  string `json:"password"`
}

type createUserResponse struct {
	ID uint `json:"id"`
}

func (dto *createUserRequest) toDomain() *domain.User {
	return &domain.User{
		FirstName: dto.FirstName,
		LastName:  dto.LastName,
		Email:     dto.Email,
	}
}

// SignUp answers POST /users.
func (h *RegistrationHandler) SignUp(w http.ResponseWriter, r *http.Request) {
	var input createUserRequest
	if err := decodeJSON(w, r, &input); err != nil {
		RespondValidationError(w, err)
		return
	}

	id, err := h.uc.SignUp.Execute(r.Context(), input.toDomain(), input.Password)
	if err != nil {
		RespondError(w, r, err)
		return
	}

	RespondCreated(w, createUserResponse{
		ID: id,
	})
}

type activateAccountRequest struct {
	Token string `json:"token" validate:"required"`
}

// Activate answers POST /users/activate.
func (h *RegistrationHandler) Activate(w http.ResponseWriter, r *http.Request) {
	var req activateAccountRequest
	if err := decodeJSON(w, r, &req); err != nil {
		RespondValidationError(w, err)
		return
	}

	err := h.uc.Activate.Execute(r.Context(), req.Token)
	if err != nil {
		RespondError(w, r, err)
		return
	}

	RespondMessage(w, "account activated successfully")
}

type resendActivationRequest struct {
	Email string `json:"email" validate:"required,email"`
}

// ResendActivation answers POST /users/resend-activation.
func (h *RegistrationHandler) ResendActivation(w http.ResponseWriter, r *http.Request) {
	var req resendActivationRequest
	if err := decodeJSON(w, r, &req); err != nil {
		RespondValidationError(w, err)
		return
	}

	if err := h.uc.ResendActivation.Execute(r.Context(), req.Email); err != nil {
		RespondError(w, r, err)
		return
	}

	// Neutral message for security (anti user enumeration)
	RespondMessage(w, "if the email is registered and inactive, a new activation link has been sent")
}
