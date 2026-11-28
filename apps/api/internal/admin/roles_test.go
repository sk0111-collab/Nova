package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRoleSetsAreExplicit(t *testing.T) {
	cases := []struct {
		role     string
		minimum  string
		expected bool
	}{
		{RoleSupport, MinimumSupport, true},
		{RoleOperations, MinimumSupport, true},
		{RoleModerator, MinimumSupport, false},
		{RoleModerator, MinimumModerator, true},
		{RoleTrustSafety, MinimumModerator, true},
		{RoleTrustSafety, MinimumSecurity, false},
		{RoleSecurity, MinimumSecurity, true},
		{RoleAdmin, MinimumAdmin, true},
		{RoleOperations, MinimumAdmin, false},
		{RoleSuperAdmin, MinimumSuperAdmin, true},
		{RoleAdmin, MinimumSuperAdmin, false},
		{"wizard", MinimumSupport, false},
	}
	for _, tc := range cases {
		if got := RoleAllows(tc.role, tc.minimum); got != tc.expected {
			t.Errorf("RoleAllows(%q, %q) = %v, want %v", tc.role, tc.minimum, got, tc.expected)
		}
	}
}

func TestAllRoleMinimumCombinations(t *testing.T) {
	expected := map[string]map[string]bool{
		MinimumSupport:    {RoleSupport: true, RoleOperations: true, RoleAdmin: true, RoleSuperAdmin: true},
		MinimumModerator:  {RoleModerator: true, RoleTrustSafety: true, RoleAdmin: true, RoleSuperAdmin: true},
		MinimumSecurity:   {RoleSecurity: true, RoleAdmin: true, RoleSuperAdmin: true},
		MinimumAdmin:      {RoleAdmin: true, RoleSuperAdmin: true},
		MinimumSuperAdmin: {RoleSuperAdmin: true},
	}
	for minimum, allowed := range expected {
		for role := range allRoles {
			want := allowed[role]
			if got := RoleAllows(role, minimum); got != want {
				t.Errorf("RoleAllows(%q, %q) = %v, want %v", role, minimum, got, want)
			}
		}
	}
}

func TestRequireRoleDeniesWithoutAdminContext(t *testing.T) {
	called := false
	handler := RequireRole(MinimumModerator)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called = true
		w.WriteHeader(http.StatusNoContent)
	}))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/v1/admin/reports", nil))
	if rec.Code != http.StatusForbidden || called {
		t.Fatalf("status = %d, called = %v", rec.Code, called)
	}
}
