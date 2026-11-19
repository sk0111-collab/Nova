package keys

import (
	"encoding/base64"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/go-playground/validator/v10"

	"github.com/nova/nova/apps/api/internal/auth"
	"github.com/nova/nova/apps/api/internal/httpx"
)

var requestValidator = validator.New(validator.WithRequiredStructEnabled())

// Handler exposes the /keys routes from Section 8.3.
type Handler struct {
	service *Service
}

// NewHandler builds the keys router. Authentication is supplied by the caller.
func NewHandler(service *Service, requireAuth func(http.Handler) http.Handler) http.Handler {
	h := &Handler{service: service}
	r := chi.NewRouter()
	r.Group(func(r chi.Router) {
		r.Use(requireAuth)
		r.Put("/signed-prekey", h.updateSignedPreKey)
		r.Post("/prekeys", h.addPreKeys)
		r.Get("/prekey-count", h.preKeyCount)
		r.Post("/bundles", h.bundles)
	})
	return r
}

type preKeyBody struct {
	ID        int64  `json:"id" validate:"required"`
	PublicKey string `json:"public_key" validate:"required,base64"`
}

type signedPreKeyBody struct {
	DeviceID     string `json:"device_id" validate:"required"`
	SignedPreKey struct {
		ID        int64  `json:"id" validate:"required"`
		PublicKey string `json:"public_key" validate:"required,base64"`
		Signature string `json:"signature" validate:"required,base64"`
	} `json:"signed_prekey" validate:"required"`
}

type preKeysBody struct {
	DeviceID       string       `json:"device_id" validate:"required"`
	OneTimePreKeys []preKeyBody `json:"one_time_prekeys" validate:"required,min=1,max=100,dive"`
}

type bundlesBody struct {
	UserID string `json:"user_id" validate:"required"`
}

func (h *Handler) updateSignedPreKey(w http.ResponseWriter, r *http.Request) {
	var req signedPreKeyBody
	if err := decodeAndValidate(w, r, &req); err != nil {
		httpx.WriteError(w, err)
		return
	}
	publicKey, err := decodeKey(req.SignedPreKey.PublicKey)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	signature, err := decodeKey(req.SignedPreKey.Signature)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	userID, _ := auth.UserIDFromContext(r.Context())
	err = h.service.UpdateSignedPreKey(r.Context(), userID, req.DeviceID, SignedPreKey{
		ID:        req.SignedPreKey.ID,
		PublicKey: publicKey,
		Signature: signature,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusNoContent, nil)
}

func (h *Handler) addPreKeys(w http.ResponseWriter, r *http.Request) {
	var req preKeysBody
	if err := decodeAndValidate(w, r, &req); err != nil {
		httpx.WriteError(w, err)
		return
	}
	keys := make([]PreKeyInput, 0, len(req.OneTimePreKeys))
	for _, item := range req.OneTimePreKeys {
		publicKey, err := decodeKey(item.PublicKey)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		keys = append(keys, PreKeyInput{ID: item.ID, PublicKey: publicKey})
	}
	userID, _ := auth.UserIDFromContext(r.Context())
	if err := h.service.AddPreKeys(r.Context(), userID, req.DeviceID, keys); err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusNoContent, nil)
}

func (h *Handler) preKeyCount(w http.ResponseWriter, r *http.Request) {
	deviceID := r.URL.Query().Get("device_id")
	if deviceID == "" {
		httpx.WriteError(w, httpx.ValidationError("device_id is required", nil))
		return
	}
	userID, _ := auth.UserIDFromContext(r.Context())
	count, err := h.service.PreKeyCount(r.Context(), userID, deviceID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]int{"count": count})
}

func (h *Handler) bundles(w http.ResponseWriter, r *http.Request) {
	var req bundlesBody
	if err := decodeAndValidate(w, r, &req); err != nil {
		httpx.WriteError(w, err)
		return
	}
	userID, _ := auth.UserIDFromContext(r.Context())
	response, err := h.service.Bundles(r.Context(), userID, req.UserID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, response)
}

func writeServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrDeviceNotFound), errors.Is(err, ErrUserNotFound):
		httpx.WriteError(w, httpx.NotFoundError("Not found"))
	case errors.Is(err, ErrPreKeyLimit):
		httpx.WriteError(w, httpx.ConflictError("One-time prekey limit reached", nil))
	case errors.Is(err, ErrBlocked):
		httpx.WriteError(w, httpx.ForbiddenError("Bundles are unavailable between blocked users"))
	case errors.Is(err, ErrInvalidKey):
		httpx.WriteError(w, httpx.ValidationError("Invalid key material", nil))
	default:
		httpx.WriteError(w, err)
	}
}

func decodeKey(value string) ([]byte, error) {
	decoded, err := base64.StdEncoding.DecodeString(value)
	if err != nil || len(decoded) == 0 || len(decoded) > maxKeyBytes {
		return nil, ErrInvalidKey
	}
	return decoded, nil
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
