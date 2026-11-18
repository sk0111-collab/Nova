package httpx

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"
)

// Pagination defaults from Section 7.3.
const (
	DefaultLimit = 20
	MaxLimit     = 50
)

// Cursor is the opaque pagination position.
type Cursor struct {
	Time time.Time `json:"t"`
	ID   string    `json:"id"`
}

// PageParams are the parsed query parameters for a cursor-paginated endpoint.
type PageParams struct {
	Limit  int
	Cursor *Cursor
}

// Page is the response envelope for cursor-paginated endpoints.
type Page struct {
	Items      any     `json:"items"`
	NextCursor *string `json:"next_cursor"`
}

// ParsePage reads ?limit= and ?cursor=. Invalid values return a validation
// error; callers write it with WriteError.
func ParsePage(r *http.Request) (PageParams, error) {
	params := PageParams{Limit: DefaultLimit}

	query := r.URL.Query()
	if raw := query.Get("limit"); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil || limit < 1 {
			return params, ValidationError("limit must be a positive integer", map[string]string{"limit": "invalid"})
		}
		if limit > MaxLimit {
			limit = MaxLimit
		}
		params.Limit = limit
	}

	if raw := query.Get("cursor"); raw != "" {
		cursor, err := DecodeCursor(raw)
		if err != nil {
			return params, ValidationError("cursor is invalid", map[string]string{"cursor": "invalid"})
		}
		params.Cursor = &cursor
	}

	return params, nil
}

// EncodeCursor serializes a cursor as unpadded base64url JSON.
func EncodeCursor(createdAt time.Time, id string) string {
	payload, err := json.Marshal(Cursor{Time: createdAt.UTC(), ID: id})
	if err != nil {
		// Cursor only contains a time.Time and a string, so this cannot fail.
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(payload)
}

// DecodeCursor parses the opaque cursor returned by EncodeCursor.
func DecodeCursor(raw string) (Cursor, error) {
	var cursor Cursor
	payload, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return cursor, fmt.Errorf("decode cursor: %w", err)
	}
	if err := json.Unmarshal(payload, &cursor); err != nil {
		return cursor, fmt.Errorf("parse cursor: %w", err)
	}
	if cursor.Time.IsZero() || cursor.ID == "" {
		return cursor, fmt.Errorf("cursor is incomplete")
	}
	return cursor, nil
}
