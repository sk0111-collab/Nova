//go:build integration

package media_test

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nova/nova/apps/api/internal/config"
	"github.com/nova/nova/apps/api/internal/platform"
)

// TestMinIOStoresCiphertextOnly proves the P7-T4 confidentiality invariant:
// the private bucket contains exactly the AES-GCM blob the client uploaded,
// and no byte sequence from the original plaintext.
func TestMinIOStoresCiphertextOnly(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	ctx := context.Background()
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load config: %v (run tests via make test-integration)", err)
	}
	blob, err := platform.NewS3Blob(cfg.S3)
	if err != nil {
		t.Fatalf("create S3 blob: %v", err)
	}

	key := "p7-inspect/" + uuid.NewString()
	t.Cleanup(func() { _ = blob.Delete(ctx, key) })

	plaintext := []byte("NOVA_P7_PRIVATE_PLAINTEXT_" + uuid.NewString())
	mediaKey := make([]byte, 32)
	nonce := make([]byte, 12)
	if _, err := rand.Read(mediaKey); err != nil {
		t.Fatalf("generate media key: %v", err)
	}
	if _, err := rand.Read(nonce); err != nil {
		t.Fatalf("generate nonce: %v", err)
	}
	block, err := aes.NewCipher(mediaKey)
	if err != nil {
		t.Fatalf("create AES cipher: %v", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatalf("create GCM: %v", err)
	}
	// Same wire layout as packages/crypto: iv || ct || tag. The key is never
	// sent to the API or stored in the object.
	ciphertext := gcm.Seal(nonce, nonce, plaintext, nil)

	putURL, err := blob.PresignPut(ctx, key, time.Minute)
	if err != nil {
		t.Fatalf("presign PUT: %v", err)
	}
	client := &http.Client{Timeout: 15 * time.Second}
	putReq, err := http.NewRequestWithContext(ctx, http.MethodPut, putURL, bytes.NewReader(ciphertext))
	if err != nil {
		t.Fatalf("build PUT request: %v", err)
	}
	putReq.Header.Set("Content-Type", "application/octet-stream")
	putRes, err := client.Do(putReq)
	if err != nil {
		t.Fatalf("upload ciphertext: %v", err)
	}
	_, _ = io.Copy(io.Discard, putRes.Body)
	_ = putRes.Body.Close()
	if putRes.StatusCode != http.StatusOK {
		t.Fatalf("upload status = %d", putRes.StatusCode)
	}

	getURL, err := blob.PresignGet(ctx, key, time.Minute)
	if err != nil {
		t.Fatalf("presign GET: %v", err)
	}
	getReq, err := http.NewRequestWithContext(ctx, http.MethodGet, getURL, nil)
	if err != nil {
		t.Fatalf("build GET request: %v", err)
	}
	getRes, err := client.Do(getReq)
	if err != nil {
		t.Fatalf("download object: %v", err)
	}
	defer getRes.Body.Close()
	if getRes.StatusCode != http.StatusOK {
		t.Fatalf("download status = %d", getRes.StatusCode)
	}
	stored, err := io.ReadAll(getRes.Body)
	if err != nil {
		t.Fatalf("read object: %v", err)
	}

	// Positive control: the inspection is reading the real stored object.
	if !bytes.Equal(stored, ciphertext) {
		t.Fatal("stored object does not match the uploaded ciphertext")
	}
	if bytes.Equal(stored, plaintext) {
		t.Fatal("private bucket stored plaintext")
	}
	if bytes.Contains(stored, plaintext) {
		t.Fatal("private bucket object contains the plaintext byte sequence")
	}
}
