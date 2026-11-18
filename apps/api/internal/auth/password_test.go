package auth

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestHashPasswordUsesArgon2idPHC(t *testing.T) {
	hash, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	if !strings.HasPrefix(hash, phcPrefix) {
		t.Fatalf("hash prefix = %q", hash[:min(len(hash), 40)])
	}
	parts := strings.Split(hash, "$")
	if len(parts) != 6 {
		t.Fatalf("PHC parts = %d", len(parts))
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) != ArgonSaltBytes {
		t.Fatalf("salt length = %d, err = %v", len(salt), err)
	}
	key, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(key) != ArgonKeyBytes {
		t.Fatalf("key length = %d, err = %v", len(key), err)
	}
	if !VerifyPassword(hash, "correct horse battery staple") {
		t.Fatal("correct password did not verify")
	}
}

func TestHashPasswordUsesRandomSalt(t *testing.T) {
	first, err := HashPassword("same password value")
	if err != nil {
		t.Fatalf("first hash: %v", err)
	}
	second, err := HashPassword("same password value")
	if err != nil {
		t.Fatalf("second hash: %v", err)
	}
	if first == second {
		t.Fatal("two hashes of the same password are identical")
	}
}

func TestVerifyPasswordRejectsWrongAndMalformed(t *testing.T) {
	hash, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	if VerifyPassword(hash, "wrong password value") {
		t.Fatal("wrong password verified")
	}
	for _, malformed := range []string{
		"",
		"not-a-phc-string",
		"$argon2i$v=19$m=65536,t=3,p=2$c2FsdA$a2V5",
		"$argon2id$v=19$m=65536,t=3,p=2$!!!!$a2V5",
		hash + "$extra",
	} {
		if VerifyPassword(malformed, "correct horse battery staple") {
			t.Fatalf("malformed hash verified: %q", malformed)
		}
	}
}

func TestValidatePasswordPolicy(t *testing.T) {
	tests := []struct {
		name     string
		password string
		username string
		email    string
		want     error
	}{
		{"valid", "Tr0ub4dor&3club", "nova_user_123", "novauser123@example.com", nil},
		{"too short", "short", "nova_user_123", "novauser123@example.com", ErrPasswordTooShort},
		{"too short counts runes not bytes", strings.Repeat("🔒", 9), "nova_user_123", "novauser123@example.com", ErrPasswordTooShort},
		{"too long", strings.Repeat("x", 129), "nova_user_123", "novauser123@example.com", ErrPasswordTooLong},
		{"multibyte valid", "日本語のパスワード１２３", "nova_user_123", "novauser123@example.com", nil},
		{"128 bytes but 64 runes is valid", strings.Repeat("é", 64), "nova_user_123", "novauser123@example.com", nil},
		{"128 runes is valid", strings.Repeat("é", 128), "nova_user_123", "novauser123@example.com", nil},
		{"equals username", "nova_user_123", "nova_user_123", "novauser123@example.com", ErrPasswordMatchesIdentity},
		{"equals email local part", "NOVAUSER123", "nova_user_123", "novauser123@example.com", ErrPasswordMatchesIdentity},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidatePassword(tc.password, tc.username, tc.email)
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestCommonPasswordListIsBundled(t *testing.T) {
	if got := CommonPasswordCount(); got != 1000 {
		t.Fatalf("common password count = %d, want 1000", got)
	}
	if !isCommonPassword("password") {
		t.Fatal("top common password is not in the bundled list")
	}
	if isCommonPassword("Tr0ub4dor&3club") {
		t.Fatal("strong password is in the bundled list")
	}
}

func TestT013DummyVerifyTimingEqualization(t *testing.T) {
	hash, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}

	// Warm the lazy dummy hash so the measurement covers verification only.
	if DummyVerifyPassword() {
		t.Fatal("dummy verification unexpectedly matched")
	}

	start := time.Now()
	if VerifyPassword(hash, "wrong password value") {
		t.Fatal("wrong password verified")
	}
	realElapsed := time.Since(start)

	start = time.Now()
	if DummyVerifyPassword() {
		t.Fatal("dummy verification unexpectedly matched")
	}
	dummyElapsed := time.Since(start)

	if dummyElapsed < 10*time.Millisecond {
		t.Fatalf("dummy verification did no meaningful work: %s", dummyElapsed)
	}
	// Generous bounds: this unit test proves the dummy path performs full
	// Argon2id work; T-013 at the login layer checks response-time tolerance.
	if dummyElapsed < realElapsed/4 || dummyElapsed > realElapsed*4 {
		t.Fatalf("timing differs too much: real = %s, dummy = %s", realElapsed, dummyElapsed)
	}
}
