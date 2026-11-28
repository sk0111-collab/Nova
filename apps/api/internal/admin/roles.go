package admin

import (
	"net/http"

	"github.com/nova/nova/apps/api/internal/httpx"
)

// Roles stored in admin_users.role (Section 6.5).
const (
	RoleSupport     = "support"
	RoleModerator   = "moderator"
	RoleTrustSafety = "trust_safety"
	RoleSecurity    = "security"
	RoleOperations  = "operations"
	RoleAdmin       = "admin"
	RoleSuperAdmin  = "super_admin"
)

// Minimum roles required by Section 8.11. trust_safety is explicitly included
// in moderator+ routes; operations is explicitly included in support+ routes.
// There is no implicit global ordering between the other named roles.
const (
	MinimumSupport    = RoleSupport
	MinimumModerator  = RoleModerator
	MinimumSecurity   = RoleSecurity
	MinimumAdmin      = RoleAdmin
	MinimumSuperAdmin = RoleSuperAdmin
)

var allRoles = map[string]struct{}{
	RoleSupport: {}, RoleModerator: {}, RoleTrustSafety: {}, RoleSecurity: {},
	RoleOperations: {}, RoleAdmin: {}, RoleSuperAdmin: {},
}

var allowedRoles = map[string]map[string]struct{}{
	MinimumSupport: {
		RoleSupport: {}, RoleOperations: {}, RoleAdmin: {}, RoleSuperAdmin: {},
	},
	MinimumModerator: {
		RoleModerator: {}, RoleTrustSafety: {}, RoleAdmin: {}, RoleSuperAdmin: {},
	},
	MinimumSecurity: {
		RoleSecurity: {}, RoleAdmin: {}, RoleSuperAdmin: {},
	},
	MinimumAdmin: {
		RoleAdmin: {}, RoleSuperAdmin: {},
	},
	MinimumSuperAdmin: {
		RoleSuperAdmin: {},
	},
}

// ValidRole reports whether a stored or claimed role is recognized.
func ValidRole(role string) bool {
	_, ok := allRoles[role]
	return ok
}

// RoleAllows reports whether role satisfies a Section 8.11 minimum role.
func RoleAllows(role, minimum string) bool {
	allowed, ok := allowedRoles[minimum]
	if !ok {
		return false
	}
	_, ok = allowed[role]
	return ok
}

// RequireRole enforces an explicit role set on an authenticated admin route.
func RequireRole(minimum string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			role, ok := AdminRoleFromContext(r.Context())
			if !ok || !RoleAllows(role, minimum) {
				SetAuditReason(r.Context(), "insufficient_role")
				httpx.WriteError(w, httpx.ForbiddenError("Insufficient admin role"))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
