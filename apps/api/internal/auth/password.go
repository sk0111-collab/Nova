// Package auth implements identity primitives: password hashing, the password
// policy, and the timing-equalization path used by login.
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

// Argon2id parameters are fixed by Section 9.2. Do not make them configurable:
// existing PHC strings must remain verifiable.
const (
	ArgonMemoryKiB   = 64 * 1024 // 64 MiB
	ArgonIterations  = 3
	ArgonParallelism = 2
	ArgonSaltBytes   = 16
	ArgonKeyBytes    = 32
)

// Password policy bounds from Section 9.2, counted in Unicode characters.
const (
	MinPasswordRunes = 10
	MaxPasswordRunes = 128
)

const phcPrefix = "$argon2id$v=19$m=65536,t=3,p=2$"

// Policy failures are distinct so handlers can map them to error details.
var (
	ErrPasswordTooShort        = errors.New("password must be at least 10 characters")
	ErrPasswordTooLong         = errors.New("password must be at most 128 characters")
	ErrPasswordMatchesIdentity = errors.New("password must not equal the username or email local part")
	ErrPasswordTooCommon       = errors.New("password is too common")
)

//go:embed common_passwords.txt
var commonPasswordsFile embed.FS

var commonPasswords = loadCommonPasswords()

func loadCommonPasswords() map[string]struct{} {
	contents, err := commonPasswordsFile.ReadFile("common_passwords.txt")
	if err != nil {
		panic(fmt.Sprintf("read embedded common-password list: %v", err))
	}
	list := make(map[string]struct{}, 1000)
	for _, line := range strings.Split(string(contents), "\n") {
		entry := strings.ToLower(strings.TrimSpace(line))
		if entry == "" || strings.HasPrefix(entry, "#") {
			continue
		}
		list[entry] = struct{}{}
	}
	return list
}

// HashPassword returns an Argon2id PHC string with the parameters from Section 9.2.
func HashPassword(password string) (string, error) {
	salt := make([]byte, ArgonSaltBytes)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate password salt: %w", err)
	}
	key := argon2.IDKey([]byte(password), salt, ArgonIterations, ArgonMemoryKiB, ArgonParallelism, ArgonKeyBytes)
	return phcPrefix + base64.RawStdEncoding.EncodeToString(salt) + "$" + base64.RawStdEncoding.EncodeToString(key), nil
}

// VerifyPassword checks password against an Argon2id PHC string. It always
// derives a key before comparing so the comparison is constant-time for a
// given set of parameters.
func VerifyPassword(encoded, password string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" || parts[2] != "v=19" ||
		parts[3] != "m=65536,t=3,p=2" {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) != ArgonSaltBytes {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(want) != ArgonKeyBytes {
		return false
	}
	got := argon2.IDKey([]byte(password), salt, ArgonIterations, ArgonMemoryKiB, ArgonParallelism, ArgonKeyBytes)
	return subtle.ConstantTimeCompare(got, want) == 1
}

var dummyHash = sync.OnceValue(func() string {
	hash, err := HashPassword("timing-equalization-dummy-password")
	if err != nil {
		panic(fmt.Sprintf("create dummy password hash: %v", err))
	}
	return hash
})

// DummyVerifyPassword performs a full Argon2id verification against a fixed
// dummy hash. Login calls it when the identifier does not exist so that a
// missing account costs the same as a wrong password (Section 9.2, T-013).
func DummyVerifyPassword() bool {
	return VerifyPassword(dummyHash(), "not-the-dummy-password")
}

// ValidatePassword enforces the Section 9.2 password policy. username and email
// may be empty when they are not known to the caller.
func ValidatePassword(password, username, email string) error {
	runes := utf8.RuneCountInString(password)
	if runes < MinPasswordRunes {
		return ErrPasswordTooShort
	}
	if runes > MaxPasswordRunes {
		return ErrPasswordTooLong
	}
	lower := strings.ToLower(password)
	if username != "" && lower == strings.ToLower(username) {
		return ErrPasswordMatchesIdentity
	}
	if local, _, ok := strings.Cut(email, "@"); ok && local != "" && lower == strings.ToLower(local) {
		return ErrPasswordMatchesIdentity
	}
	if isCommonPassword(password) {
		return ErrPasswordTooCommon
	}
	return nil
}

func isCommonPassword(password string) bool {
	_, found := commonPasswords[strings.ToLower(password)]
	return found
}

// CommonPasswordCount exposes the bundled list size for tests and diagnostics.
func CommonPasswordCount() int { return len(commonPasswords) }
