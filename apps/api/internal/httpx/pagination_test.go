package httpx

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"
)

func TestParsePageDefaults(t *testing.T) {
	req := httptest.NewRequestWithContext(context.Background(), "GET", "/v1/items", nil)
	params, err := ParsePage(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if params.Limit != DefaultLimit || params.Cursor != nil {
		t.Fatalf("params = %#v", params)
	}
}

func TestParsePageClampsLimit(t *testing.T) {
	req := httptest.NewRequestWithContext(context.Background(), "GET", "/v1/items?limit=500", nil)
	params, err := ParsePage(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if params.Limit != MaxLimit {
		t.Fatalf("limit = %d", params.Limit)
	}
}

func TestParsePageRejectsBadLimit(t *testing.T) {
	for _, value := range []string{"0", "-1", "abc", "1.5"} {
		req := httptest.NewRequestWithContext(context.Background(), "GET", "/v1/items?limit="+value, nil)
		_, err := ParsePage(req)
		if err == nil || AsHTTPError(err).Code != "validation_failed" {
			t.Fatalf("limit %q: error = %v", value, err)
		}
	}
}

func TestCursorRoundTrip(t *testing.T) {
	created := time.Date(2026, 11, 13, 10, 30, 0, 0, time.UTC)
	raw := EncodeCursor(created, "0f8fad5b-d9cb-469f-a165-70867728950e")

	req := httptest.NewRequestWithContext(context.Background(), "GET", "/v1/items?cursor="+raw, nil)
	params, err := ParsePage(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if params.Cursor == nil {
		t.Fatal("cursor is nil")
	}
	if !params.Cursor.Time.Equal(created) || params.Cursor.ID != "0f8fad5b-d9cb-469f-a165-70867728950e" {
		t.Fatalf("cursor = %#v", params.Cursor)
	}
}

func TestParsePageRejectsBadCursor(t *testing.T) {
	req := httptest.NewRequestWithContext(context.Background(), "GET", "/v1/items?cursor=not-base64!", nil)
	_, err := ParsePage(req)
	if err == nil || AsHTTPError(err).Code != "validation_failed" {
		t.Fatalf("error = %v", err)
	}
}
