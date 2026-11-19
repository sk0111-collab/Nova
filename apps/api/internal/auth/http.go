package auth

import (
	"encoding/json"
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
	r.Post("/login", h.login)
	r.Post("/refresh", h.refresh)
	r.Post("/password/forgot", h.passwordForgot)
	r.Post("/password/reset", h.passwordReset)
	r.Post("/mfa/verify", h.mfaVerify)
	r.Post("/passkeys/login/begin", h.passkeyLoginBegin)
	r.Post("/passkeys/login/finish", h.passkeyLoginFinish)
	r.Group(func(r chi.Router) {
		r.Use(h.service.RequireAuth)
		r.Post("/logout", h.logout)
		r.Get("/sessions", h.listSessions)
		r.Delete("/sessions/{id}", h.revokeSession)
		r.Post("/password/change", h.passwordChange)
		r.Post("/mfa/totp/setup", h.mfaTOTPSetup)
		r.Post("/mfa/totp/confirm", h.mfaTOTPConfirm)
		r.Post("/mfa/totp/disable", h.mfaTOTPDisable)
		r.Post("/passkeys/register/begin", h.passkeyRegisterBegin)
		r.Post("/passkeys/register/finish", h.passkeyRegisterFinish)
	})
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

func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	if err := clientKind(r); err != nil {
		httpx.WriteError(w, err)
		return
	}
	var req struct {
		Identifier string `json:"identifier" validate:"required"`
		Password   string `json:"password" validate:"required"`
	}
	if err := decodeAndValidate(w, r, &req); err != nil {
		httpx.WriteError(w, err)
		return
	}
	result, err := h.service.Login(r.Context(), req.Identifier, req.Password,
		clientKindValue(r), r.UserAgent(), requestClientIP(r))
	if err != nil {
		if errors.Is(err, ErrInvalidCredentials) {
			httpx.WriteError(w, httpx.UnauthorizedError("Invalid credentials"))
			return
		}
		if errors.Is(err, ErrEmailUnverified) {
			e := httpx.NewError(http.StatusForbidden, "forbidden", "Email is not verified", map[string]string{"reason": "email_unverified"})
			httpx.WriteError(w, e)
			return
		}
		httpx.WriteError(w, err)
		return
	}
	if result.MFARequired {
		httpx.WriteJSON(w, http.StatusOK, map[string]any{
			"mfa_required": true,
			"mfa_ticket":   result.MFATicket,
		})
		return
	}
	h.writeTokenPair(w, r, result.Tokens)
}

func (h *Handler) refresh(w http.ResponseWriter, r *http.Request) {
	if err := clientKind(r); err != nil {
		httpx.WriteError(w, err)
		return
	}
	client := clientKindValue(r)
	rawToken := ""
	if client == "web" {
		if cookie, err := r.Cookie("nova_rt"); err == nil {
			rawToken = cookie.Value
		}
	} else {
		var req struct {
			RefreshToken string `json:"refresh_token" validate:"required"`
		}
		if err := decodeAndValidate(w, r, &req); err != nil {
			httpx.WriteError(w, err)
			return
		}
		rawToken = req.RefreshToken
	}
	if rawToken == "" {
		httpx.WriteError(w, httpx.UnauthorizedError("Refresh token is required"))
		return
	}
	pair, err := h.service.Refresh(r.Context(), rawToken, client, r.UserAgent(), requestClientIP(r))
	if err != nil {
		if errors.Is(err, ErrInvalidRefreshToken) {
			httpx.WriteError(w, httpx.UnauthorizedError("Invalid refresh token"))
			return
		}
		httpx.WriteError(w, err)
		return
	}
	h.writeTokenPair(w, r, &pair)
}

func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	sessionID, ok := SessionIDFromContext(r.Context())
	if !ok {
		httpx.WriteError(w, httpx.UnauthorizedError("Authentication required"))
		return
	}
	if err := h.service.Logout(r.Context(), sessionID); err != nil {
		httpx.WriteError(w, err)
		return
	}
	clearRefreshCookie(w)
	httpx.WriteJSON(w, http.StatusNoContent, nil)
}

func (h *Handler) listSessions(w http.ResponseWriter, r *http.Request) {
	if err := clientKind(r); err != nil {
		httpx.WriteError(w, err)
		return
	}
	userID, ok := UserIDFromContext(r.Context())
	if !ok {
		httpx.WriteError(w, httpx.UnauthorizedError("Authentication required"))
		return
	}
	sessionID, _ := SessionIDFromContext(r.Context())
	items, err := h.service.ListSessions(r.Context(), userID, sessionID)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *Handler) revokeSession(w http.ResponseWriter, r *http.Request) {
	if err := clientKind(r); err != nil {
		httpx.WriteError(w, err)
		return
	}
	userID, ok := UserIDFromContext(r.Context())
	if !ok {
		httpx.WriteError(w, httpx.UnauthorizedError("Authentication required"))
		return
	}
	target := chi.URLParam(r, "id")
	if err := h.service.RevokeSession(r.Context(), userID, target); err != nil {
		if errors.Is(err, ErrSessionNotFound) {
			httpx.WriteError(w, httpx.NotFoundError("Session not found"))
			return
		}
		httpx.WriteError(w, err)
		return
	}
	current, _ := SessionIDFromContext(r.Context())
	if target == current && clientKindValue(r) == "web" {
		clearRefreshCookie(w)
	}
	httpx.WriteJSON(w, http.StatusNoContent, nil)
}

func clearRefreshCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     "nova_rt",
		Value:    "",
		Path:     "/v1/auth",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
	})
}

// writeTokenPair serializes tokens. Web clients receive the refresh token only
// in an HttpOnly cookie; mobile clients receive it in JSON (Section 8.1).
func (h *Handler) writeTokenPair(w http.ResponseWriter, r *http.Request, pair *TokenPair) {
	if clientKindValue(r) == "web" {
		http.SetCookie(w, &http.Cookie{
			Name:     "nova_rt",
			Value:    pair.RefreshToken,
			Path:     "/v1/auth",
			MaxAge:   int(refreshTokenTTL.Seconds()),
			HttpOnly: true,
			Secure:   true,
			SameSite: http.SameSiteStrictMode,
		})
		pair.RefreshToken = ""
	}
	httpx.WriteJSON(w, http.StatusOK, pair)
}

func (h *Handler) passwordForgot(w http.ResponseWriter, r *http.Request) {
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
	if err := h.service.ForgotPassword(r.Context(), req.Email); err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusAccepted, nil)
}

func (h *Handler) passwordReset(w http.ResponseWriter, r *http.Request) {
	if err := clientKind(r); err != nil {
		httpx.WriteError(w, err)
		return
	}
	var req struct {
		Token       string `json:"token" validate:"required"`
		NewPassword string `json:"new_password" validate:"required"`
	}
	if err := decodeAndValidate(w, r, &req); err != nil {
		httpx.WriteError(w, err)
		return
	}
	if err := h.service.ResetPassword(r.Context(), req.Token, req.NewPassword); err != nil {
		if errors.Is(err, ErrInvalidToken) {
			httpx.WriteError(w, httpx.ValidationError("Invalid or expired token", nil))
			return
		}
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusNoContent, nil)
}

func (h *Handler) passwordChange(w http.ResponseWriter, r *http.Request) {
	if err := clientKind(r); err != nil {
		httpx.WriteError(w, err)
		return
	}
	var req struct {
		CurrentPassword string `json:"current_password" validate:"required"`
		NewPassword     string `json:"new_password" validate:"required"`
	}
	if err := decodeAndValidate(w, r, &req); err != nil {
		httpx.WriteError(w, err)
		return
	}
	userID, ok := UserIDFromContext(r.Context())
	if !ok {
		httpx.WriteError(w, httpx.UnauthorizedError("Authentication required"))
		return
	}
	sessionID, _ := SessionIDFromContext(r.Context())
	if err := h.service.ChangePassword(r.Context(), userID, sessionID, req.CurrentPassword, req.NewPassword); err != nil {
		if errors.Is(err, ErrInvalidCredentials) {
			httpx.WriteError(w, httpx.UnauthorizedError("Invalid current password"))
			return
		}
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusNoContent, nil)
}

func (h *Handler) mfaTOTPSetup(w http.ResponseWriter, r *http.Request) {
	if err := clientKind(r); err != nil {
		httpx.WriteError(w, err)
		return
	}
	userID, ok := UserIDFromContext(r.Context())
	if !ok {
		httpx.WriteError(w, httpx.UnauthorizedError("Authentication required"))
		return
	}
	setup, err := h.service.TOTPSetup(r.Context(), userID)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, setup)
}

func (h *Handler) mfaTOTPConfirm(w http.ResponseWriter, r *http.Request) {
	if err := clientKind(r); err != nil {
		httpx.WriteError(w, err)
		return
	}
	var req struct {
		Code string `json:"code" validate:"required"`
	}
	if err := decodeAndValidate(w, r, &req); err != nil {
		httpx.WriteError(w, err)
		return
	}
	userID, ok := UserIDFromContext(r.Context())
	if !ok {
		httpx.WriteError(w, httpx.UnauthorizedError("Authentication required"))
		return
	}
	codes, err := h.service.TOTPConfirm(r.Context(), userID, req.Code)
	if err != nil {
		writeMFAError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"recovery_codes": codes})
}

func (h *Handler) mfaTOTPDisable(w http.ResponseWriter, r *http.Request) {
	if err := clientKind(r); err != nil {
		httpx.WriteError(w, err)
		return
	}
	var req struct {
		Password string `json:"password" validate:"required"`
		Code     string `json:"code" validate:"required"`
	}
	if err := decodeAndValidate(w, r, &req); err != nil {
		httpx.WriteError(w, err)
		return
	}
	userID, ok := UserIDFromContext(r.Context())
	if !ok {
		httpx.WriteError(w, httpx.UnauthorizedError("Authentication required"))
		return
	}
	if err := h.service.TOTPDisable(r.Context(), userID, req.Password, req.Code); err != nil {
		writeMFAError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusNoContent, nil)
}

func (h *Handler) mfaVerify(w http.ResponseWriter, r *http.Request) {
	if err := clientKind(r); err != nil {
		httpx.WriteError(w, err)
		return
	}
	var req struct {
		MFATicket string `json:"mfa_ticket" validate:"required"`
		Code      string `json:"code" validate:"required"`
	}
	if err := decodeAndValidate(w, r, &req); err != nil {
		httpx.WriteError(w, err)
		return
	}
	result, err := h.service.VerifyMFA(r.Context(), req.MFATicket, req.Code)
	if err != nil {
		writeMFAError(w, err)
		return
	}
	h.writeTokenPair(w, r, result.Tokens)
}

func writeMFAError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrInvalidMFATicket):
		httpx.WriteError(w, httpx.UnauthorizedError("Invalid or expired MFA ticket"))
	case errors.Is(err, ErrInvalidMFACode), errors.Is(err, ErrInvalidToken), errors.Is(err, ErrMFAUnavailable):
		httpx.WriteError(w, httpx.ValidationError("Invalid MFA code", nil))
	case errors.Is(err, ErrInvalidCredentials):
		httpx.WriteError(w, httpx.UnauthorizedError("Invalid password"))
	default:
		httpx.WriteError(w, err)
	}
}

func (h *Handler) passkeyRegisterBegin(w http.ResponseWriter, r *http.Request) {
	if err := clientKind(r); err != nil {
		httpx.WriteError(w, err)
		return
	}
	userID, ok := UserIDFromContext(r.Context())
	if !ok {
		httpx.WriteError(w, httpx.UnauthorizedError("Authentication required"))
		return
	}
	sessionID, _ := SessionIDFromContext(r.Context())
	options, err := h.service.PasskeyRegisterBegin(r.Context(), userID, sessionID)
	if err != nil {
		writePasskeyError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, options)
}

func (h *Handler) passkeyRegisterFinish(w http.ResponseWriter, r *http.Request) {
	if err := clientKind(r); err != nil {
		httpx.WriteError(w, err)
		return
	}
	userID, ok := UserIDFromContext(r.Context())
	if !ok {
		httpx.WriteError(w, httpx.UnauthorizedError("Authentication required"))
		return
	}
	sessionID, _ := SessionIDFromContext(r.Context())
	body, fields, err := splitCeremonyBody(r)
	if err != nil {
		httpx.WriteError(w, err)
		return
	}
	id, err := h.service.PasskeyRegisterFinish(r.Context(), userID, sessionID, fields.name, body)
	if err != nil {
		writePasskeyError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, map[string]string{"id": id.String()})
}

func (h *Handler) passkeyLoginBegin(w http.ResponseWriter, r *http.Request) {
	if err := clientKind(r); err != nil {
		httpx.WriteError(w, err)
		return
	}
	var req struct {
		Identifier string `json:"identifier"`
	}
	// An empty body is valid for a discoverable passkey login.
	if err := httpx.DecodeJSONOptional(w, r, &req, httpx.DefaultMaxBodyBytes); err != nil {
		httpx.WriteError(w, err)
		return
	}
	options, ref, err := h.service.PasskeyLoginBegin(r.Context(), req.Identifier,
		clientKindValue(r), r.UserAgent(), requestClientIP(r))
	if err != nil {
		writePasskeyError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"options":     options,
		"session_ref": ref,
	})
}

func (h *Handler) passkeyLoginFinish(w http.ResponseWriter, r *http.Request) {
	if err := clientKind(r); err != nil {
		httpx.WriteError(w, err)
		return
	}
	var req struct {
		SessionRef string          `json:"session_ref" validate:"required"`
		Assertion  json.RawMessage `json:"assertion" validate:"required"`
	}
	if err := decodeAndValidate(w, r, &req); err != nil {
		httpx.WriteError(w, err)
		return
	}
	result, err := h.service.PasskeyLoginFinish(r.Context(), req.SessionRef, req.Assertion,
		clientKindValue(r), r.UserAgent(), requestClientIP(r))
	if err != nil {
		writePasskeyError(w, err)
		return
	}
	h.writeTokenPair(w, r, result.Tokens)
}

type ceremonyFields struct {
	name string
}

func splitCeremonyBody(r *http.Request) ([]byte, ceremonyFields, error) {
	raw, err := readCeremonyBody(r.Body)
	if err != nil {
		return nil, ceremonyFields{}, httpx.ValidationError("Invalid passkey response", nil)
	}
	if len(raw) > httpx.DefaultMaxBodyBytes {
		return nil, ceremonyFields{}, httpx.ValidationError("Invalid passkey response", nil)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, ceremonyFields{}, httpx.ValidationError("Invalid passkey response", nil)
	}
	result := ceremonyFields{}
	if value, ok := fields["name"]; ok {
		if len(value) > 0 && string(value) != "null" {
			if err := json.Unmarshal(value, &result.name); err != nil {
				return nil, ceremonyFields{}, httpx.ValidationError("Invalid passkey name", nil)
			}
		}
		delete(fields, "name")
	}
	body, err := json.Marshal(fields)
	if err != nil {
		return nil, ceremonyFields{}, httpx.ValidationError("Invalid passkey response", nil)
	}
	return body, result, nil
}

func writePasskeyError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrPasskeyUnavailable):
		httpx.WriteError(w, httpx.NewError(http.StatusServiceUnavailable, "internal", "Passkeys are unavailable", nil))
	case errors.Is(err, ErrPasskeySession), errors.Is(err, ErrInvalidToken):
		httpx.WriteError(w, httpx.UnauthorizedError("Invalid or expired passkey ceremony"))
	case errors.Is(err, ErrInvalidCredentials):
		httpx.WriteError(w, httpx.UnauthorizedError("Invalid credentials"))
	default:
		httpx.WriteError(w, err)
	}
}

func clientKind(r *http.Request) error {
	switch strings.ToLower(strings.TrimSpace(r.Header.Get("X-Nova-Client"))) {
	case "web", "ios", "android":
		return nil
	default:
		return httpx.ValidationError("X-Nova-Client must be web, ios, or android", nil)
	}
}

func clientKindValue(r *http.Request) string {
	return strings.ToLower(strings.TrimSpace(r.Header.Get("X-Nova-Client")))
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
