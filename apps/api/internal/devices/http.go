package devices

import (
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/go-playground/validator/v10"

	"github.com/nova/nova/apps/api/internal/auth"
	"github.com/nova/nova/apps/api/internal/httpx"
)

var requestValidator = validator.New(validator.WithRequiredStructEnabled())

// Handler exposes the /devices routes from Section 8.3.
type Handler struct {
	service *Service
}

// NewHandler builds the devices router. Authentication is supplied by the
// caller so the same service can be mounted in tests and in the API.
func NewHandler(service *Service, requireAuth func(http.Handler) http.Handler) http.Handler {
	h := &Handler{service: service}
	r := chi.NewRouter()
	r.Group(func(r chi.Router) {
		r.Use(requireAuth)
		r.Post("/", h.register)
		r.Get("/", h.list)
		r.Delete("/{id}", h.revoke)
	})
	return r
}

type signedPreKeyBody struct {
	ID        int64  `json:"id" validate:"required"`
	PublicKey string `json:"public_key" validate:"required,base64"`
	Signature string `json:"signature" validate:"required,base64"`
}

type preKeyBody struct {
	ID        int64  `json:"id" validate:"required"`
	PublicKey string `json:"public_key" validate:"required,base64"`
}

type registerBody struct {
	Name           string           `json:"name" validate:"required,max=100"`
	Platform       string           `json:"platform" validate:"required,oneof=ios android web"`
	RegistrationID int64            `json:"registration_id" validate:"required"`
	IdentityKey    string           `json:"identity_key" validate:"required,base64"`
	SignedPreKey   signedPreKeyBody `json:"signed_prekey" validate:"required"`
	OneTimePreKeys []preKeyBody     `json:"one_time_prekeys" validate:"required,min=1,max=100,dive"`
}

func (h *Handler) register(w http.ResponseWriter, r *http.Request) {
	var req registerBody
	if err := decodeAndValidate(w, r, &req); err != nil {
		httpx.WriteError(w, err)
		return
	}

	identityKey, err := DecodeKey(req.IdentityKey)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	signedKey, err := DecodeKey(req.SignedPreKey.PublicKey)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	signature, err := DecodeSignature(req.SignedPreKey.Signature)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	oneTime := make([]PreKeyInput, 0, len(req.OneTimePreKeys))
	for _, item := range req.OneTimePreKeys {
		key, err := DecodeKey(item.PublicKey)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		oneTime = append(oneTime, PreKeyInput{ID: item.ID, PublicKey: key})
	}

	userID, _ := auth.UserIDFromContext(r.Context())
	sessionID, _ := auth.SessionIDFromContext(r.Context())
	deviceID, err := h.service.Register(r.Context(), userID, sessionID, RegisterRequest{
		Name:            req.Name,
		Platform:        req.Platform,
		RegistrationID:  req.RegistrationID,
		IdentityKey:     identityKey,
		SignedPreKeyID:  req.SignedPreKey.ID,
		SignedPreKey:    signedKey,
		SignedPreKeySig: signature,
		OneTimePreKeys:  oneTime,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, map[string]string{"device_id": deviceID})
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFromContext(r.Context())
	sessionID, _ := auth.SessionIDFromContext(r.Context())
	items, err := h.service.List(r.Context(), userID, sessionID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *Handler) revoke(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFromContext(r.Context())
	sessionID, _ := auth.SessionIDFromContext(r.Context())
	if err := h.service.Revoke(r.Context(), userID, chi.URLParam(r, "id"), sessionID); err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusNoContent, nil)
}

func writeServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrDeviceLimit):
		httpx.WriteError(w, httpx.ConflictError("Active device limit reached", nil))
	case errors.Is(err, ErrDeviceNotFound):
		httpx.WriteError(w, httpx.NotFoundError("Device not found"))
	case errors.Is(err, ErrSessionMismatch):
		httpx.WriteError(w, httpx.UnauthorizedError("Device must be registered from its own session"))
	case errors.Is(err, ErrInvalidDevice):
		httpx.WriteError(w, httpx.ValidationError("Invalid device", nil))
	default:
		httpx.WriteError(w, err)
	}
}

func decodeAndValidate(w http.ResponseWriter, r *http.Request, dst any) error {
	if err := httpx.DecodeJSON(w, r, dst, httpx.DefaultMaxBodyBytes); err != nil {
		return err
	}
	if err := requestValidator.Struct(dst); err != nil {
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
