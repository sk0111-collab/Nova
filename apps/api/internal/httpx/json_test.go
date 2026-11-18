package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDecodeJSON(t *testing.T) {
	type payload struct {
		Name string `json:"name"`
	}

	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/", strings.NewReader(`{"name":"nova"}`))
	rec := httptest.NewRecorder()

	var got payload
	if err := DecodeJSON(rec, req, &got, DefaultMaxBodyBytes); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Name != "nova" {
		t.Fatalf("name = %q", got.Name)
	}
}

func TestDecodeJSONRejectsMalformed(t *testing.T) {
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/", strings.NewReader(`{`))
	rec := httptest.NewRecorder()

	var got map[string]any
	err := DecodeJSON(rec, req, &got, DefaultMaxBodyBytes)
	httpErr := AsHTTPError(err)
	if httpErr.Status != http.StatusBadRequest || httpErr.Code != "validation_failed" {
		t.Fatalf("error = %#v", httpErr)
	}
}

func TestDecodeJSONRejectsTrailingObject(t *testing.T) {
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/", strings.NewReader(`{"a":1}{"b":2}`))
	rec := httptest.NewRecorder()

	var got map[string]any
	err := DecodeJSON(rec, req, &got, DefaultMaxBodyBytes)
	if AsHTTPError(err).Code != "validation_failed" {
		t.Fatalf("error = %v", err)
	}
}

func TestDecodeJSONRejectsEmptyBody(t *testing.T) {
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/", strings.NewReader(""))
	rec := httptest.NewRecorder()

	var got map[string]any
	err := DecodeJSON(rec, req, &got, DefaultMaxBodyBytes)
	if AsHTTPError(err).Code != "validation_failed" {
		t.Fatalf("error = %v", err)
	}
}

func TestDecodeJSONRejectsUnknownFields(t *testing.T) {
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/", strings.NewReader(`{"name":"nova","extra":1}`))
	rec := httptest.NewRecorder()

	var got struct {
		Name string `json:"name"`
	}
	err := DecodeJSON(rec, req, &got, DefaultMaxBodyBytes)
	if AsHTTPError(err).Code != "validation_failed" {
		t.Fatalf("error = %v", err)
	}
}

func TestDecodeJSONEnforcesLimit(t *testing.T) {
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/", strings.NewReader(`{"a":"`+strings.Repeat("x", 128)+`"}`))
	rec := httptest.NewRecorder()

	var got map[string]any
	err := DecodeJSON(rec, req, &got, 16)
	if AsHTTPError(err).Status != http.StatusRequestEntityTooLarge {
		t.Fatalf("error = %v", err)
	}
}

func TestWriteErrorEnvelope(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteError(rec, ValidationError("bad input", map[string]string{"email": "invalid"}))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d", rec.Code)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q", got)
	}
	var body ErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Error.Code != "validation_failed" || body.Error.Message != "bad input" {
		t.Fatalf("body = %#v", body)
	}
	details, ok := body.Error.Details.(map[string]any)
	if !ok || details["email"] != "invalid" {
		t.Fatalf("details = %#v", body.Error.Details)
	}
}

func TestWriteErrorHidesInternal(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteError(rec, errors.New("database exploded at /secret/path"))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "secret") {
		t.Fatalf("internal detail leaked: %s", rec.Body.String())
	}
	var body ErrorResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if body.Error.Code != "internal" || body.Error.Message != "Internal server error" {
		t.Fatalf("body = %#v", body)
	}
}

func TestRateLimitedSetsRetryAfter(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteError(rec, RateLimitedError(7))

	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d", rec.Code)
	}
	if got := rec.Header().Get("Retry-After"); got != "7" {
		t.Fatalf("Retry-After = %q", got)
	}
}
