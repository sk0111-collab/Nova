package auth

import (
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	accessTokenTTL = 15 * time.Minute
	accessAudience = "nova-api"
)

// ErrInvalidAccessToken is returned when an access token fails verification or
// belongs to a session that can no longer be used.
var ErrInvalidAccessToken = errors.New("invalid access token")

// AccessClaims are the JWT claims defined in Section 9.1. SID binds the token
// to a single session so revocation can be enforced.
type AccessClaims struct {
	SID string `json:"sid"`
	jwt.RegisteredClaims
}

// IssueAccessToken signs a 15-minute HS256 access token for a user/session.
func IssueAccessToken(secret []byte, userID, sessionID string, now time.Time) (string, error) {
	claims := AccessClaims{
		SID: sessionID,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   userID,
			Audience:  jwt.ClaimStrings{accessAudience},
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(accessTokenTTL)),
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString(secret)
	if err != nil {
		return "", fmt.Errorf("sign access token: %w", err)
	}
	return signed, nil
}

// ParseAccessToken verifies signature, algorithm, audience, and expiry. An
// external caller must still check the session state (Section 8.1).
func ParseAccessToken(secret []byte, raw string) (*AccessClaims, error) {
	claims := &AccessClaims{}
	token, err := jwt.ParseWithClaims(raw, claims, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok || t.Method.Alg() != jwt.SigningMethodHS256.Alg() {
			return nil, ErrInvalidAccessToken
		}
		return secret, nil
	},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithAudience(accessAudience),
		jwt.WithExpirationRequired(),
	)
	if err != nil || !token.Valid {
		return nil, ErrInvalidAccessToken
	}
	if claims.Subject == "" || claims.SID == "" {
		return nil, ErrInvalidAccessToken
	}
	return claims, nil
}

// AccessTokenExpiresIn is the TTL advertised in login/refresh responses.
func AccessTokenExpiresIn() int { return int(accessTokenTTL / time.Second) }
