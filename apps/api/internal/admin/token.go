// Package admin implements the separate admin identity and role boundary from
// NOVA_BUILD_SPEC.md Section 8.11. Admin tokens never use the user JWT secret.
package admin

import (
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	adminTokenAudience = "nova-admin"
	adminTokenTTL      = 10 * time.Minute
	mfaTicketTTL       = 5 * time.Minute
	maxMFAAttempts     = 5
)

// ErrInvalidAdminToken covers wrong secrets, audiences, algorithms, roles,
// and expiry. It is deliberately uniform so callers cannot probe claim state.
var ErrInvalidAdminToken = errors.New("invalid admin token")

// AccessTokenClaims are the claims carried by an admin bearer token. Role is
// reloaded from the database on every request; the claim is informational.
type AccessTokenClaims struct {
	Role string `json:"role"`
	jwt.RegisteredClaims
}

// IssueAccessToken signs a 10-minute HS256 token for an administrator.
func IssueAccessToken(secret []byte, adminID, role string, now time.Time) (string, error) {
	claims := AccessTokenClaims{
		Role: role,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   adminID,
			Audience:  jwt.ClaimStrings{adminTokenAudience},
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(adminTokenTTL)),
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString(secret)
	if err != nil {
		return "", fmt.Errorf("sign admin token: %w", err)
	}
	return signed, nil
}

// ParseAccessToken verifies signature, algorithm, audience, expiry, subject,
// and role. User tokens and tokens signed with NOVA_JWT_SECRET are rejected.
func ParseAccessToken(secret []byte, raw string) (*AccessTokenClaims, error) {
	claims := &AccessTokenClaims{}
	token, err := jwt.ParseWithClaims(raw, claims, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok || t.Method.Alg() != jwt.SigningMethodHS256.Alg() {
			return nil, ErrInvalidAdminToken
		}
		return secret, nil
	},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithAudience(adminTokenAudience),
		jwt.WithExpirationRequired(),
	)
	if err != nil || !token.Valid {
		return nil, ErrInvalidAdminToken
	}
	if claims.Subject == "" || !ValidRole(claims.Role) {
		return nil, ErrInvalidAdminToken
	}
	return claims, nil
}

// AccessTokenExpiresIn is the TTL advertised by admin login responses.
func AccessTokenExpiresIn() int { return int(adminTokenTTL / time.Second) }

// TicketExpiresIn is the lifetime of a first-login or MFA ticket.
func TicketExpiresIn() int { return int(mfaTicketTTL / time.Second) }
