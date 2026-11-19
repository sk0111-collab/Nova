// Package httpx holds the JSON, error, and pagination conventions from
// NOVA_BUILD_SPEC.md Section 7.
package httpx

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

// Body size limits from Section 7.2.
const (
	DefaultMaxBodyBytes = 1 << 20 // 1 MiB
	MessageMaxBodyBytes = 4 << 20 // 4 MiB
)

// APIError is the inner object of every non-2xx response body.
type APIError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Details any    `json:"details,omitempty"`
}

// ErrorResponse is the envelope required by Section 7.2.
type ErrorResponse struct {
	Error APIError `json:"error"`
}

// HTTPError carries an HTTP status alongside the public error payload.
type HTTPError struct {
	Status     int
	Code       string
	Message    string
	Details    any
	RetryAfter int // seconds; used for 429
}

// Error implements the error interface.
func (e *HTTPError) Error() string {
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// NewError builds an HTTPError.
func NewError(status int, code, message string, details any) *HTTPError {
	return &HTTPError{Status: status, Code: code, Message: message, Details: details}
}

// ValidationError is a 400 validation_failed response.
func ValidationError(message string, details any) *HTTPError {
	return NewError(http.StatusBadRequest, "validation_failed", message, details)
}

// UnauthorizedError is a 401 unauthorized response.
func UnauthorizedError(message string) *HTTPError {
	return NewError(http.StatusUnauthorized, "unauthorized", message, nil)
}

// ForbiddenError is a 403 forbidden response.
func ForbiddenError(message string) *HTTPError {
	return NewError(http.StatusForbidden, "forbidden", message, nil)
}

// NotFoundError is a 404 not_found response.
func NotFoundError(message string) *HTTPError {
	return NewError(http.StatusNotFound, "not_found", message, nil)
}

// ConflictError is a 409 conflict response.
func ConflictError(message string, details any) *HTTPError {
	return NewError(http.StatusConflict, "conflict", message, details)
}

// TooLargeError is a 413 too_large response.
func TooLargeError(message string) *HTTPError {
	return NewError(http.StatusRequestEntityTooLarge, "too_large", message, nil)
}

// RateLimitedError is a 429 rate_limited response with Retry-After.
func RateLimitedError(retryAfter int) *HTTPError {
	if retryAfter < 1 {
		retryAfter = 1
	}
	e := NewError(http.StatusTooManyRequests, "rate_limited", "Too many requests", nil)
	e.RetryAfter = retryAfter
	return e
}

// DecodeJSON reads exactly one JSON object from the request body. The body is
// limited to maxBytes; use MessageMaxBodyBytes for the messages endpoint and
// DefaultMaxBodyBytes everywhere else.
func DecodeJSON(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64) error {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBodyBytes
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)

	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields() // Section 9.6: reject unknown JSON fields
	if err := decoder.Decode(dst); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return TooLargeError("Request body is too large")
		}
		if errors.Is(err, io.EOF) {
			return ValidationError("Request body is required", nil)
		}
		return ValidationError("Malformed JSON body", nil)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return ValidationError("Request body must contain a single JSON object", nil)
	}
	return nil
}

// DecodeJSONOptional reads a JSON object when a body is present and treats an
// empty body as an omitted optional request.
func DecodeJSONOptional(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64) error {
	if r.Body == nil {
		return nil
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBodyBytes
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxBytes+1))
	if err != nil {
		return ValidationError("Malformed JSON body", nil)
	}
	if int64(len(raw)) > maxBytes {
		return TooLargeError("Request body is too large")
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}

	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return ValidationError("Malformed JSON body", nil)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return ValidationError("Request body must contain a single JSON object", nil)
	}
	return nil
}

// WriteJSON serializes v with the given status code.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if v == nil {
		return
	}
	// The response is already committed; nothing useful can be done if the
	// client disconnects mid-write.
	_ = json.NewEncoder(w).Encode(v)
}

// WriteError writes the Section 7.2 error envelope. Unknown errors become an
// opaque 500 so internals never leak to clients.
func WriteError(w http.ResponseWriter, err error) {
	httpErr := AsHTTPError(err)
	if httpErr.RetryAfter > 0 {
		w.Header().Set("Retry-After", fmt.Sprintf("%d", httpErr.RetryAfter))
	}
	WriteJSON(w, httpErr.Status, ErrorResponse{Error: APIError{
		Code:    httpErr.Code,
		Message: httpErr.Message,
		Details: httpErr.Details,
	}})
}

// AsHTTPError converts any error into the public HTTP error shape.
func AsHTTPError(err error) *HTTPError {
	var httpErr *HTTPError
	if errors.As(err, &httpErr) {
		return httpErr
	}
	return NewError(http.StatusInternalServerError, "internal", "Internal server error", nil)
}
