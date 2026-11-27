package messaging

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

// Handler exposes the /conversations routes from Section 8.4.
type Handler struct {
	service *Service
}

// NewHandler builds the conversations router. Authentication is supplied by
// the caller.
func NewHandler(service *Service, requireAuth func(http.Handler) http.Handler) http.Handler {
	h := &Handler{service: service}
	r := chi.NewRouter()
	r.Group(func(r chi.Router) {
		r.Use(requireAuth)
		r.Post("/", h.createConversation)
		r.Get("/", h.list)
		r.Get("/{id}", h.get)
		r.Patch("/{id}", h.rename)
		r.Post("/{id}/members", h.addMembers)
		r.Delete("/{id}/members/{user_id}", h.removeMember)
		r.Patch("/{id}/members/{user_id}", h.setRole)
		r.Get("/{id}/meta", h.meta)
	})
	return r
}

// NewMessagesHandler builds the /messages router. It is mounted separately
// from /conversations because the message endpoints live at the API root.
func NewMessagesHandler(service *Service, requireAuth func(http.Handler) http.Handler) http.Handler {
	h := &Handler{service: service}
	r := chi.NewRouter()
	r.Group(func(r chi.Router) {
		r.Use(requireAuth)
		r.Post("/", h.send)
	})
	return r
}

// NewReceiptsHandler builds the /receipts router (Section 8.5).
func NewReceiptsHandler(service *Service, requireAuth func(http.Handler) http.Handler) http.Handler {
	h := &Handler{service: service}
	r := chi.NewRouter()
	r.Group(func(r chi.Router) {
		r.Use(requireAuth)
		r.Post("/read", h.markRead)
	})
	return r
}

type createConversationBody struct {
	Type      string   `json:"type" validate:"required"`
	UserID    string   `json:"user_id"`
	Name      string   `json:"name"`
	MemberIDs []string `json:"member_ids"`
}

// Payload shape is validated inside the service after the group role check,
// so a non-member always receives 404 rather than a validation hint.
type membersBody struct {
	UserIDs []string `json:"user_ids"`
}

type renameBody struct {
	Name string `json:"name"`
}

type roleBody struct {
	Role string `json:"role"`
}

type envelopeBody struct {
	RecipientDeviceID string `json:"recipient_device_id" validate:"required"`
	EnvelopeType      int16  `json:"envelope_type" validate:"required,min=1,max=3"`
	Ciphertext        string `json:"ciphertext" validate:"required,base64"`
}

type sendBody struct {
	ConversationID  string         `json:"conversation_id" validate:"required"`
	SenderDeviceID  string         `json:"sender_device_id" validate:"required"`
	ClientMessageID string         `json:"client_message_id" validate:"required"`
	Envelopes       []envelopeBody `json:"envelopes" validate:"required,min=1,dive"`
}

type markReadBody struct {
	ConversationID string `json:"conversation_id" validate:"required"`
	UpToMessageID  string `json:"up_to_message_id" validate:"required"`
}

func (h *Handler) send(w http.ResponseWriter, r *http.Request) {
	var req sendBody
	if err := decodeAndValidateMax(w, r, &req, httpx.MessageMaxBodyBytes); err != nil {
		httpx.WriteError(w, err)
		return
	}
	envelopes := make([]EnvelopeInput, 0, len(req.Envelopes))
	for _, item := range req.Envelopes {
		ciphertext, err := base64.StdEncoding.DecodeString(item.Ciphertext)
		if err != nil || len(ciphertext) == 0 || len(ciphertext) > MaxCiphertextBytes {
			httpx.WriteError(w, httpx.ValidationError("Invalid envelope ciphertext", nil))
			return
		}
		envelopes = append(envelopes, EnvelopeInput{
			RecipientDeviceID: item.RecipientDeviceID,
			EnvelopeType:      item.EnvelopeType,
			Ciphertext:        ciphertext,
		})
	}
	userID, _ := auth.UserIDFromContext(r.Context())
	sessionID, _ := auth.SessionIDFromContext(r.Context())
	result, err := h.service.Send(r.Context(), userID, sessionID, SendRequest{
		ConversationID:  req.ConversationID,
		SenderDeviceID:  req.SenderDeviceID,
		ClientMessageID: req.ClientMessageID,
		Envelopes:       envelopes,
	})
	if err != nil {
		var mismatch *DeviceMismatchError
		if errors.As(err, &mismatch) {
			httpx.WriteError(w, httpx.NewError(http.StatusConflict, "device_mismatch",
				"Recipient devices do not match conversation membership",
				map[string]any{"missing_devices": mismatch.Missing, "extra_devices": mismatch.Extra}))
			return
		}
		switch {
		case errors.Is(err, ErrNotFound):
			httpx.WriteError(w, httpx.NotFoundError("Not found"))
		case errors.Is(err, ErrConflict):
			httpx.WriteError(w, httpx.ConflictError("Message content differs from the original send", nil))
		case errors.Is(err, ErrMessageInvalid):
			httpx.WriteError(w, httpx.ValidationError("Invalid message request", nil))
		default:
			httpx.WriteError(w, err)
		}
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, result)
}

func (h *Handler) createConversation(w http.ResponseWriter, r *http.Request) {
	var req createConversationBody
	if err := decodeAndValidate(w, r, &req); err != nil {
		httpx.WriteError(w, err)
		return
	}
	userID, _ := auth.UserIDFromContext(r.Context())
	switch req.Type {
	case "direct":
		if req.UserID == "" || req.Name != "" || len(req.MemberIDs) != 0 {
			httpx.WriteError(w, httpx.ValidationError("Invalid direct conversation request", nil))
			return
		}
		conversation, err := h.service.CreateDirect(r.Context(), userID, req.UserID)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, conversation)
	case "group":
		if req.UserID != "" || strings.TrimSpace(req.Name) == "" ||
			len(req.MemberIDs) < 1 || len(req.MemberIDs) > MaxGroupMembers-1 {
			httpx.WriteError(w, httpx.ValidationError("Invalid group conversation request", nil))
			return
		}
		conversation, err := h.service.CreateGroup(r.Context(), userID, req.Name, req.MemberIDs)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusCreated, conversation)
	default:
		httpx.WriteError(w, httpx.ValidationError("Invalid conversation type", nil))
	}
}

func (h *Handler) addMembers(w http.ResponseWriter, r *http.Request) {
	var req membersBody
	if err := decodeAndValidate(w, r, &req); err != nil {
		httpx.WriteError(w, err)
		return
	}
	userID, _ := auth.UserIDFromContext(r.Context())
	conversation, err := h.service.AddMembers(r.Context(), userID, chi.URLParam(r, "id"), req.UserIDs)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, conversation)
}

func (h *Handler) removeMember(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFromContext(r.Context())
	if err := h.service.RemoveMember(r.Context(), userID, chi.URLParam(r, "id"),
		chi.URLParam(r, "user_id")); err != nil {
		writeServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) rename(w http.ResponseWriter, r *http.Request) {
	var req renameBody
	if err := decodeAndValidate(w, r, &req); err != nil {
		httpx.WriteError(w, err)
		return
	}
	userID, _ := auth.UserIDFromContext(r.Context())
	conversation, err := h.service.RenameGroup(r.Context(), userID, chi.URLParam(r, "id"), req.Name)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, conversation)
}

func (h *Handler) setRole(w http.ResponseWriter, r *http.Request) {
	var req roleBody
	if err := decodeAndValidate(w, r, &req); err != nil {
		httpx.WriteError(w, err)
		return
	}
	userID, _ := auth.UserIDFromContext(r.Context())
	conversation, err := h.service.SetMemberRole(r.Context(), userID, chi.URLParam(r, "id"),
		chi.URLParam(r, "user_id"), req.Role)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, conversation)
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	page, err := httpx.ParsePage(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	userID, _ := auth.UserIDFromContext(r.Context())
	items, next, err := h.service.List(r.Context(), userID, page)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, httpx.Page{Items: items, NextCursor: next})
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFromContext(r.Context())
	conversation, err := h.service.Get(r.Context(), userID, chi.URLParam(r, "id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, conversation)
}

func (h *Handler) markRead(w http.ResponseWriter, r *http.Request) {
	var req markReadBody
	if err := decodeAndValidate(w, r, &req); err != nil {
		httpx.WriteError(w, err)
		return
	}
	userID, _ := auth.UserIDFromContext(r.Context())
	if err := h.service.MarkRead(r.Context(), userID, req.ConversationID, req.UpToMessageID); err != nil {
		writeServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) meta(w http.ResponseWriter, r *http.Request) {
	page, err := httpx.ParsePage(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	userID, _ := auth.UserIDFromContext(r.Context())
	items, next, err := h.service.ConversationMeta(r.Context(), userID, chi.URLParam(r, "id"), page)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, httpx.Page{Items: items, NextCursor: next})
}

func writeServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrNotFound), errors.Is(err, ErrUserNotFound):
		httpx.WriteError(w, httpx.NotFoundError("Not found"))
	case errors.Is(err, ErrSelfDirect):
		httpx.WriteError(w, httpx.ValidationError("Cannot direct-message yourself", nil))
	case errors.Is(err, ErrBlocked):
		httpx.WriteError(w, httpx.NotFoundError("Not found"))
	case errors.Is(err, ErrInactive):
		httpx.WriteError(w, httpx.NotFoundError("Not found"))
	case errors.Is(err, ErrForbidden):
		httpx.WriteError(w, httpx.ForbiddenError("Insufficient conversation role"))
	case errors.Is(err, ErrInvalidRequest):
		httpx.WriteError(w, httpx.ValidationError("Invalid request", nil))
	default:
		httpx.WriteError(w, err)
	}
}

func decodeAndValidate(w http.ResponseWriter, r *http.Request, dst any) error {
	return decodeAndValidateMax(w, r, dst, httpx.DefaultMaxBodyBytes)
}

func decodeAndValidateMax(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64) error {
	if err := httpx.DecodeJSON(w, r, dst, maxBytes); err != nil {
		return err
	}
	if err := requestValidator.Struct(dst); err != nil {
		details := make(map[string]string)
		var fieldErrs validator.ValidationErrors
		if errors.As(err, &fieldErrs) {
			for _, fieldErr := range fieldErrs {
				details[fieldErr.Field()] = fieldErr.Tag()
			}
		}
		return httpx.ValidationError("Invalid request", details)
	}
	return nil
}
