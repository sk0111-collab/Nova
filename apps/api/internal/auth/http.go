package auth

import (
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/go-playground/validator/v10"

	"github.com/nova/nova/apps/api/internal/httpx"
)

var requestValidator = validator.New(validator.WithRequiredStructEnabled())

// Handler exposes the /auth routes from Section 8.1.
type Handler struct {
	service *Service
}

// NewHandler builds the auth router. It is mounted at /v1/auth by the API.
func NewHandler(service *Service) http.Handler {
	h := &Handler{service: service}
	r := chi.NewRouter()
	r.Post("/register", h.register)
	r.Post("/verify-email", h.verifyEmail)
	r.Post("/resend-verification", h.resendVerification)
	return r
}

func (h *Handler) register(w http.ResponseWriter, r *http.Request) {
	if err := clientKind(r); err != nil {
		httpx.WriteError(w, err)
		return
	}
	var req struct {
		Email    string `json:"email" validate:"required,email,max=254"`
		Username string `json:"username" validate:"required,max=30"`
		Password string `json:"password" validate:"required"`
	}
	if err := decodeAndValidate(w, r, &req); err != nil {
		httpx.WriteError(w, err)
		return
	}

	userID, err := h.service.Register(r.Context(), req.Email, req.Username, req.Password)
	if err != nil {
		if errors.Is(err, ErrUsernameTaken) {
			httpx.WriteError(w, httpx.ConflictError("Username is already taken", nil))
			return
		}
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{
		"user_id":           userID,
		"verification_sent": true,
	})
}

func (h *Handler) verifyEmail(w http.ResponseWriter, r *http.Request) {
	if err := clientKind(r); err != nil {
		httpx.WriteError(w, err)
		return
	}
	var req struct {
		Token string `json:"token" validate:"required"`
	}
	if err := decodeAndValidate(w, r, &req); err != nil {
		httpx.WriteError(w, err)
		return
	}
	if err := h.service.VerifyEmail(r.Context(), req.Token); err != nil {
		if errors.Is(err, ErrInvalidToken) {
			httpx.WriteError(w, httpx.ValidationError("Invalid or expired token", nil))
			return
		}
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusNoContent, nil)
}

func (h *Handler) resendVerification(w http.ResponseWriter, r *http.Request) {
	if err := clientKind(r); err != nil {
		httpx.WriteError(w, err)
		return
	}
	var req struct {
		Email string `json:"email" validate:"required,email,max=254"`
	}
	if err := decodeAndValidate(w, r, &req); err != nil {
		httpx.WriteError(w, err)
		return
	}
	if err := h.service.ResendVerification(r.Context(), req.Email); err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusAccepted, nil)
}

func clientKind(r *http.Request) error {
	switch strings.ToLower(strings.TrimSpace(r.Header.Get("X-Nova-Client"))) {
	case "web", "ios", "android":
		return nil
	default:
		return httpx.ValidationError("X-Nova-Client must be web, ios, or android", nil)
	}
}

func decodeAndValidate(w http.ResponseWriter, r *http.Request, dst any) error {
	if err := httpx.DecodeJSON(w, r, dst, httpx.DefaultMaxBodyBytes); err != nil {
		return err
	}
	if err := requestValidator.Struct(dst); err != nil {
		var invalid *validator.InvalidValidationError
		if errors.As(err, &invalid) {
			return httpx.ValidationError("Invalid request", nil)
		}
		details := make(map[string]string)
		var fieldErrs validator.ValidationErrors
		if errors.As(err, &fieldErrs) {
			for _, fieldErr := range fieldErrs {
				details[strings.ToLower(fieldErr.Field())] = fieldErr.Tag()
			}
		}
		return httpx.ValidationError("Invalid request", details)
	}
	return nil
}
