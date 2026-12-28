package handlers

import (
	"net/http"
)

type WelcomeHandler struct {
}

func NewWelcomeHandler() *WelcomeHandler {
	return &WelcomeHandler{}
}

func (h *WelcomeHandler) Welcome(w http.ResponseWriter, r *http.Request) {
	RespondMessage(w, "Welcome to Shipwave!")
}
