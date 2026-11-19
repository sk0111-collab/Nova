//go:build integration

package auth_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/protocol/webauthncbor"
	"github.com/go-webauthn/webauthn/protocol/webauthncose"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/nova/nova/apps/api/internal/auth"
	"github.com/nova/nova/apps/api/internal/config"
	"github.com/nova/nova/apps/api/internal/db"
)

func TestPasskeyRegisterAndLogin(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	ctx := context.Background()
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load config: %v (run tests via make test-integration)", err)
	}
	// The virtual authenticator uses the published WebAuthn ES256 test-vector
	// relying-party hash unless it builds its own authenticator data, so pin
	// the relying party to a matching origin for this test.
	cfg.WebOrigin = "https://example.org"
	cfg.WebAuthnRPID = "example.org"
	cfg.WebAuthnRPName = "Nova Test"

	database, err := db.New(ctx, cfg.DBURL)
	if err != nil {
		t.Fatalf("connect database: %v", err)
	}
	defer database.Close()

	redisOptions, err := redis.ParseURL(cfg.RedisURL)
	if err != nil {
		t.Fatalf("parse Redis URL: %v", err)
	}
	rdb := redis.NewClient(redisOptions)
	defer func() { _ = rdb.Close() }()

	service := auth.NewService(database, rdb, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	router := chi.NewRouter()
	router.Mount("/v1/auth", auth.NewHandler(service))

	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	email := "passkey-" + suffix + "@example.test"
	username := "pk_" + suffix[:12]
	password := "CorrectHorse9!"
	userID := seedLoginUser(t, database, email, username, password, true)
	t.Cleanup(func() {
		_, _ = database.Pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, userID)
	})

	accessToken := loginWithPassword(t, router, email, password)
	claims, err := auth.ParseAccessToken(cfg.JWTSecret, accessToken)
	if err != nil {
		t.Fatalf("parse access token: %v", err)
	}
	sessionID, err := uuid.Parse(claims.SID)
	if err != nil {
		t.Fatalf("access token sid is not a UUID: %v", err)
	}
	virtualAuthenticator := newVirtualAuthenticator(t, cfg.WebAuthnRPID, cfg.WebOrigin)

	registerBegin := authenticatedRequest(t, router, http.MethodPost,
		"/v1/auth/passkeys/register/begin", "web", map[string]any{}, accessToken)
	if registerBegin.Code != http.StatusOK {
		t.Fatalf("register begin status = %d (%s)", registerBegin.Code, registerBegin.Body.String())
	}
	var registerOptions struct {
		PublicKey struct {
			Challenge string `json:"challenge"`
		} `json:"publicKey"`
	}
	if err := json.Unmarshal(registerBegin.Body.Bytes(), &registerOptions); err != nil {
		t.Fatalf("decode register options: %v", err)
	}
	if registerOptions.PublicKey.Challenge == "" {
		t.Fatalf("register options have no challenge: %s", registerBegin.Body.String())
	}

	creationResponse := virtualAuthenticator.creationResponse(t, registerOptions.PublicKey.Challenge)
	registerFinish := authenticatedRequest(t, router, http.MethodPost,
		"/v1/auth/passkeys/register/finish", "web", map[string]any{
			"id":    base64.RawURLEncoding.EncodeToString(virtualAuthenticator.credentialID),
			"rawId": base64.RawURLEncoding.EncodeToString(virtualAuthenticator.credentialID),
			"type":  "public-key",
			"response": map[string]any{
				"attestationObject": creationResponse.attestationObject,
				"clientDataJSON":    creationResponse.clientDataJSON,
			},
			"name": "Test passkey",
		}, accessToken)
	if registerFinish.Code != http.StatusCreated {
		t.Fatalf("register finish status = %d (%s)", registerFinish.Code, registerFinish.Body.String())
	}
	var registered struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(registerFinish.Body.Bytes(), &registered); err != nil {
		t.Fatalf("decode register finish: %v", err)
	}
	passkeyID, err := uuid.Parse(registered.ID)
	if err != nil {
		t.Fatalf("passkey id %q is not a UUID: %v", registered.ID, err)
	}
	var storedCredentialID []byte
	var storedName string
	if err := database.Pool.QueryRow(ctx, `
		SELECT credential_id, name FROM passkeys WHERE id = $1 AND user_id = $2`,
		passkeyID, userID).Scan(&storedCredentialID, &storedName); err != nil {
		t.Fatalf("query stored passkey: %v", err)
	}
	if !bytes.Equal(storedCredentialID, virtualAuthenticator.credentialID) {
		t.Fatalf("stored credential id = %x, want %x", storedCredentialID, virtualAuthenticator.credentialID)
	}
	if storedName != "Test passkey" {
		t.Fatalf("stored passkey name = %q", storedName)
	}
	assertSessionState(t, database, sessionID, false)

	loginBegin := doAuthRequest(t, router, http.MethodPost, "/v1/auth/passkeys/login/begin", "web", map[string]string{
		"identifier": email,
	}, nil)
	if loginBegin.Code != http.StatusOK {
		t.Fatalf("login begin status = %d (%s)", loginBegin.Code, loginBegin.Body.String())
	}
	var loginOptions struct {
		SessionRef string `json:"session_ref"`
		Options    struct {
			PublicKey struct {
				Challenge        string `json:"challenge"`
				AllowCredentials []struct {
					ID string `json:"id"`
				} `json:"allowCredentials"`
			} `json:"publicKey"`
		} `json:"options"`
	}
	if err := json.Unmarshal(loginBegin.Body.Bytes(), &loginOptions); err != nil {
		t.Fatalf("decode login options: %v", err)
	}
	if loginOptions.SessionRef == "" || loginOptions.Options.PublicKey.Challenge == "" {
		t.Fatalf("login begin body = %s", loginBegin.Body.String())
	}
	if len(loginOptions.Options.PublicKey.AllowCredentials) != 1 ||
		loginOptions.Options.PublicKey.AllowCredentials[0].ID != base64.RawURLEncoding.EncodeToString(virtualAuthenticator.credentialID) {
		t.Fatalf("allowed credentials = %#v", loginOptions.Options.PublicKey.AllowCredentials)
	}

	assertion := virtualAuthenticator.assertionResponse(t, loginOptions.Options.PublicKey.Challenge, &userID)
	loginFinish := doAuthRequest(t, router, http.MethodPost, "/v1/auth/passkeys/login/finish", "web", map[string]any{
		"session_ref": loginOptions.SessionRef,
		"assertion":   assertion,
	}, nil)
	if loginFinish.Code != http.StatusOK {
		t.Fatalf("login finish status = %d (%s)", loginFinish.Code, loginFinish.Body.String())
	}
	var passkeyTokens loginResponse
	if err := json.Unmarshal(loginFinish.Body.Bytes(), &passkeyTokens); err != nil {
		t.Fatalf("decode passkey login: %v", err)
	}
	if passkeyTokens.AccessToken == "" || passkeyTokens.ExpiresIn != 900 {
		t.Fatalf("passkey tokens = %#v", passkeyTokens)
	}
	if passkeyTokens.User.ID != userID.String() {
		t.Fatalf("passkey login user id = %q, want %q", passkeyTokens.User.ID, userID)
	}
	passkeyClaims, err := auth.ParseAccessToken(cfg.JWTSecret, passkeyTokens.AccessToken)
	if err != nil {
		t.Fatalf("parse passkey access token: %v", err)
	}
	passkeySessionID, err := uuid.Parse(passkeyClaims.SID)
	if err != nil {
		t.Fatalf("passkey access token sid is not a UUID: %v", err)
	}
	assertSessionState(t, database, passkeySessionID, false)
	var lastUsedSet bool
	if err := database.Pool.QueryRow(ctx, `
		SELECT last_used_at IS NOT NULL FROM passkeys WHERE id = $1`, passkeyID).Scan(&lastUsedSet); err != nil {
		t.Fatalf("query passkey last_used_at: %v", err)
	}
	if !lastUsedSet {
		t.Fatal("passkey last_used_at was not updated")
	}

	replay := doAuthRequest(t, router, http.MethodPost, "/v1/auth/passkeys/login/finish", "web", map[string]any{
		"session_ref": loginOptions.SessionRef,
		"assertion":   assertion,
	}, nil)
	if replay.Code != http.StatusUnauthorized {
		t.Fatalf("replayed session_ref status = %d (%s)", replay.Code, replay.Body.String())
	}

	// A discoverable passkey login without an identifier resolves the user
	// from the user handle in the assertion.
	discoverableBegin := doAuthRequest(t, router, http.MethodPost, "/v1/auth/passkeys/login/begin", "web", map[string]any{}, nil)
	if discoverableBegin.Code != http.StatusOK {
		t.Fatalf("discoverable begin status = %d (%s)", discoverableBegin.Code, discoverableBegin.Body.String())
	}
	var discoverableOptions struct {
		SessionRef string `json:"session_ref"`
		Options    struct {
			PublicKey struct {
				Challenge string `json:"challenge"`
			} `json:"publicKey"`
		} `json:"options"`
	}
	if err := json.Unmarshal(discoverableBegin.Body.Bytes(), &discoverableOptions); err != nil {
		t.Fatalf("decode discoverable options: %v", err)
	}
	if discoverableOptions.SessionRef == "" || discoverableOptions.Options.PublicKey.Challenge == "" {
		t.Fatalf("discoverable begin body = %s", discoverableBegin.Body.String())
	}
	discoverableAssertion := virtualAuthenticator.assertionResponse(t,
		discoverableOptions.Options.PublicKey.Challenge, &userID)
	discoverableFinish := doAuthRequest(t, router, http.MethodPost, "/v1/auth/passkeys/login/finish", "web", map[string]any{
		"session_ref": discoverableOptions.SessionRef,
		"assertion":   discoverableAssertion,
	}, nil)
	if discoverableFinish.Code != http.StatusOK {
		t.Fatalf("discoverable finish status = %d (%s)", discoverableFinish.Code, discoverableFinish.Body.String())
	}
}

type virtualAuthenticator struct {
	privateKey   *ecdsa.PrivateKey
	credentialID []byte
	rpID         string
	origin       string
}

type virtualCreationResponse struct {
	attestationObject string
	clientDataJSON    string
}

func newVirtualAuthenticator(t *testing.T, rpID, origin string) *virtualAuthenticator {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate ES256 key: %v", err)
	}
	credentialID := make([]byte, 32)
	if _, err := rand.Read(credentialID); err != nil {
		t.Fatalf("generate credential id: %v", err)
	}
	return &virtualAuthenticator{
		privateKey:   key,
		credentialID: credentialID,
		rpID:         rpID,
		origin:       origin,
	}
}

func (v *virtualAuthenticator) cosePublicKey(t *testing.T) []byte {
	t.Helper()
	x := v.privateKey.PublicKey.X.FillBytes(make([]byte, 32))
	y := v.privateKey.PublicKey.Y.FillBytes(make([]byte, 32))
	encoded, err := webauthncbor.Marshal(map[int]any{
		1:  2,
		3:  int(webauthncose.AlgES256),
		-1: int(webauthncose.P256),
		-2: x,
		-3: y,
	})
	if err != nil {
		t.Fatalf("encode COSE public key: %v", err)
	}
	return encoded
}

func (v *virtualAuthenticator) authenticatorData(t *testing.T, flags protocol.AuthenticatorFlags) []byte {
	t.Helper()
	rpIDHash := sha256.Sum256([]byte(v.rpID))
	var data bytes.Buffer
	data.Write(rpIDHash[:])
	data.WriteByte(byte(flags))
	if err := binary.Write(&data, binary.BigEndian, uint32(1)); err != nil {
		t.Fatalf("write sign count: %v", err)
	}
	if flags.HasAttestedCredentialData() {
		data.Write(make([]byte, 16)) // aaguid
		if err := binary.Write(&data, binary.BigEndian, uint16(len(v.credentialID))); err != nil {
			t.Fatalf("write credential id length: %v", err)
		}
		data.Write(v.credentialID)
		data.Write(v.cosePublicKey(t))
	}
	return data.Bytes()
}

func (v *virtualAuthenticator) clientDataJSON(t *testing.T, ceremonyType, challenge string) []byte {
	t.Helper()
	data, err := json.Marshal(map[string]any{
		"type":        ceremonyType,
		"challenge":   challenge,
		"origin":      v.origin,
		"crossOrigin": false,
	})
	if err != nil {
		t.Fatalf("encode client data: %v", err)
	}
	return data
}

func (v *virtualAuthenticator) creationResponse(t *testing.T, challenge string) virtualCreationResponse {
	t.Helper()
	authData := v.authenticatorData(t,
		protocol.FlagUserPresent|protocol.FlagUserVerified|protocol.FlagAttestedCredentialData)
	attestationObject, err := webauthncbor.Marshal(map[string]any{
		"fmt":      "none",
		"attStmt":  map[string]any{},
		"authData": authData,
	})
	if err != nil {
		t.Fatalf("encode attestation object: %v", err)
	}
	return virtualCreationResponse{
		attestationObject: base64.RawURLEncoding.EncodeToString(attestationObject),
		clientDataJSON:    base64.RawURLEncoding.EncodeToString(v.clientDataJSON(t, "webauthn.create", challenge)),
	}
}

func (v *virtualAuthenticator) assertionResponse(t *testing.T, challenge string, userID *uuid.UUID) map[string]any {
	t.Helper()
	authData := v.authenticatorData(t, protocol.FlagUserPresent|protocol.FlagUserVerified)
	clientData := v.clientDataJSON(t, "webauthn.get", challenge)
	clientDataHash := sha256.Sum256(clientData)
	signedData := make([]byte, 0, len(authData)+len(clientDataHash))
	signedData = append(signedData, authData...)
	signedData = append(signedData, clientDataHash[:]...)
	digest := sha256.Sum256(signedData)
	signature, err := ecdsa.SignASN1(rand.Reader, v.privateKey, digest[:])
	if err != nil {
		t.Fatalf("sign assertion: %v", err)
	}
	response := map[string]any{
		"authenticatorData": base64.RawURLEncoding.EncodeToString(authData),
		"clientDataJSON":    base64.RawURLEncoding.EncodeToString(clientData),
		"signature":         base64.RawURLEncoding.EncodeToString(signature),
	}
	id := base64.RawURLEncoding.EncodeToString(v.credentialID)
	if userID != nil {
		idBytes := userID[:]
		response["userHandle"] = base64.RawURLEncoding.EncodeToString(idBytes[:])
	}
	return map[string]any{
		"id":       id,
		"rawId":    id,
		"type":     "public-key",
		"response": response,
	}
}
