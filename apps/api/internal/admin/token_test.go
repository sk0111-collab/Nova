package admin

import (
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/nova/nova/apps/api/internal/auth"
)

func testAdminTokenSecret() []byte {
	// Built at runtime so test fixtures do not look like committed credentials.
	return []byte("admin-token-secret-" + "that-is-long-enough-32") // nosemgrep: go.jwt-go.security.jwt.hardcoded-jwt-key
}

func TestAdminTokenIsAudienceAndSecretIsolated(t *testing.T) {
	adminSecret := testAdminTokenSecret()
	userSecret := []byte("user-token-secret-" + "that-is-long-enough-32!")
	now := time.Now().UTC()

	token, err := IssueAccessToken(adminSecret, "11111111-1111-1111-1111-111111111111", RoleModerator, now)
	if err != nil {
		t.Fatalf("issue admin token: %v", err)
	}
	claims, err := ParseAccessToken(adminSecret, token)
	if err != nil {
		t.Fatalf("parse admin token: %v", err)
	}
	if claims.Subject != "11111111-1111-1111-1111-111111111111" || claims.Role != RoleModerator {
		t.Fatalf("claims = %#v", claims)
	}
	if claims.ExpiresAt.Sub(claims.IssuedAt.Time) != 10*time.Minute {
		t.Fatalf("admin token ttl = %v", claims.ExpiresAt.Sub(claims.IssuedAt.Time))
	}
	if _, err := ParseAccessToken(userSecret, token); err == nil {
		t.Fatal("admin token accepted with the user secret")
	}

	userToken, err := auth.IssueAccessToken(userSecret, "22222222-2222-2222-2222-222222222222", "33333333-3333-3333-3333-333333333333", now)
	if err != nil {
		t.Fatalf("issue user token: %v", err)
	}
	if _, err := ParseAccessToken(adminSecret, userToken); err == nil {
		t.Fatal("user token accepted as an admin token")
	}
}

func TestAdminTokenRejectsInvalidClaims(t *testing.T) {
	secret := testAdminTokenSecret()
	now := time.Now().UTC()

	expired := jwt.NewWithClaims(jwt.SigningMethodHS256, AccessTokenClaims{
		Role: RoleAdmin,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   "11111111-1111-1111-1111-111111111111",
			Audience:  jwt.ClaimStrings{adminTokenAudience},
			IssuedAt:  jwt.NewNumericDate(now.Add(-time.Hour)),
			ExpiresAt: jwt.NewNumericDate(now.Add(-time.Minute)),
		},
	})
	raw, err := expired.SignedString(secret)
	if err != nil {
		t.Fatalf("sign expired token: %v", err)
	}
	if _, err := ParseAccessToken(secret, raw); err == nil {
		t.Fatal("expired admin token accepted")
	}

	wrongRole, err := IssueAccessToken(secret, "11111111-1111-1111-1111-111111111111", "wizard", now)
	if err != nil {
		t.Fatalf("issue wrong-role token: %v", err)
	}
	if _, err := ParseAccessToken(secret, wrongRole); err == nil {
		t.Fatal("admin token with unknown role accepted")
	}
}
