package admin

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-playground/validator/v10"

	"github.com/nova/nova/apps/api/internal/httpx"
)

var requestValidator = validator.New(validator.WithRequiredStructEnabled())

// Handler exposes the unauthenticated admin credential routes from
// Section 8.11. All protected admin routes are mounted by later phases behind
// RequireAdmin and RequireRole.
type Handler struct {
	service *Service
}

// NewHandler builds the admin router mounted at /v1/admin.
func NewHandler(service *Service) http.Handler {
	h := &Handler{service: service}
	r := chi.NewRouter()
	r.Post("/auth/login", h.login)
	r.Post("/auth/mfa/verify", h.mfaVerify)
	// First-login setup is an approved bootstrap extension: the operator-seeded
	// admin has no TOTP secret until this exchange completes.
	r.Post("/auth/totp/confirm", h.totpConfirm)

	// Every protected admin route passes through authentication and the audit
	// recorder before its role check, so denials are audited too.
	r.Group(func(r chi.Router) {
		r.Use(h.service.RequireAdmin)
		r.Use(h.service.Audit)
		r.Get("/dashboard", guarded(MinimumSupport, h.dashboard))
		r.Get("/users", guarded(MinimumSupport, h.listUsers))
		r.Get("/users/{id}", guarded(MinimumSupport, h.getUser))
		r.Post("/users/{id}/suspend", guarded(MinimumModerator, h.suspendUser))
		r.Post("/users/{id}/reinstate", guarded(MinimumModerator, h.reinstateUser))
		r.Post("/users/{id}/revoke-sessions", guarded(MinimumSecurity, h.revokeSessions))
		r.Get("/reports", guarded(MinimumModerator, h.listReports))
		r.Get("/reports/{id}", guarded(MinimumModerator, h.getReport))
		r.Post("/reports/{id}/resolve", guarded(MinimumModerator, h.resolveReport))
		r.Delete("/posts/{id}", guarded(MinimumModerator, h.deletePost))
		r.Delete("/comments/{id}", guarded(MinimumModerator, h.deleteComment))
		r.Get("/security/events", guarded(MinimumSecurity, h.securityEvents))
		r.Get("/audit-logs", guarded(MinimumAdmin, h.listAuditLogs))
		r.Post("/admins", guarded(MinimumSuperAdmin, h.createAdmin))
	})
	return r
}

// guarded adapts a role-check middleware to chi's http.HandlerFunc route API.
func guarded(minimum string, next http.HandlerFunc) http.HandlerFunc {
	return http.HandlerFunc(RequireRole(minimum)(next).ServeHTTP)
}

func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email    string `json:"email" validate:"required,email,max=254"`
		Password string `json:"password" validate:"required"`
	}
	if err := decodeAndValidate(w, r, &req); err != nil {
		httpx.WriteError(w, err)
		return
	}
	result, err := h.service.Login(r.Context(), req.Email, req.Password,
		requestClientIP(r), r.UserAgent())
	if err != nil {
		writeAuthError(w, err)
		return
	}
	if result.SetupTicket != "" {
		httpx.WriteJSON(w, http.StatusOK, map[string]any{
			"setup_required": true,
			"setup_ticket":   result.SetupTicket,
			"otpauth_uri":    result.Setup.OTPAuthURI,
			"secret":         result.Setup.Secret,
			"expires_in":     TicketExpiresIn(),
		})
		return
	}
	// The enrolled-login response is intentionally exactly {mfa_ticket}.
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"mfa_ticket": result.MFATicket})
}

func (h *Handler) mfaVerify(w http.ResponseWriter, r *http.Request) {
	var req struct {
		MFATicket string `json:"mfa_ticket" validate:"required"`
		Code      string `json:"code" validate:"required,len=6"`
	}
	if err := decodeAndValidate(w, r, &req); err != nil {
		httpx.WriteError(w, err)
		return
	}
	result, err := h.service.VerifyMFA(r.Context(), req.MFATicket, req.Code)
	if err != nil {
		writeAuthError(w, err)
		return
	}
	writeAdminToken(w, result)
}

func (h *Handler) totpConfirm(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SetupTicket string `json:"setup_ticket" validate:"required"`
		Code        string `json:"code" validate:"required,len=6"`
	}
	if err := decodeAndValidate(w, r, &req); err != nil {
		httpx.WriteError(w, err)
		return
	}
	result, err := h.service.ConfirmTOTP(r.Context(), req.SetupTicket, req.Code)
	if err != nil {
		writeAuthError(w, err)
		return
	}
	writeAdminToken(w, result)
}

func writeAdminToken(w http.ResponseWriter, result *LoginResult) {
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"access_token": result.AccessToken,
		"expires_in":   AccessTokenExpiresIn(),
		"role":         result.Role,
	})
}

func writeAuthError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrInvalidCredentials),
		errors.Is(err, ErrInvalidAdminTicket),
		errors.Is(err, ErrInvalidMFACode),
		errors.Is(err, ErrInvalidAdminToken):
		httpx.WriteError(w, httpx.UnauthorizedError("Invalid credentials"))
	case errors.Is(err, ErrTOTPUnavailable):
		httpx.WriteError(w, httpx.ConflictError("TOTP is not enrolled", nil))
	default:
		httpx.WriteError(w, err)
	}
}

func decodeAndValidate(w http.ResponseWriter, r *http.Request, dst any) error {
	if err := httpx.DecodeJSON(w, r, dst, httpx.DefaultMaxBodyBytes); err != nil {
		return err
	}
	if err := requestValidator.Struct(dst); err != nil {
		return httpx.ValidationError("Invalid request", nil)
	}
	return nil
}
