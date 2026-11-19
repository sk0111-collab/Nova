package realtime

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// TicketTTL matches Section 10.1: tickets are valid for 30 seconds.
const TicketTTL = 30 * time.Second

// Ticket errors.
var (
	ErrDeviceNotFound  = errors.New("device not found")
	ErrDeviceInactive  = errors.New("device is not active")
	ErrSessionMismatch = errors.New("device belongs to another session")
	ErrInvalidTicket   = errors.New("invalid or expired ticket")
	ErrInvalidRequest  = errors.New("invalid ticket request")
)

// ticketClaims is the Redis value for a ticket.
type ticketClaims struct {
	UserID    string `json:"user_id"`
	DeviceID  string `json:"device_id"`
	SessionID string `json:"session_id"`
}

// CreateTicket validates the caller's device and returns a single-use ticket
// stored in Redis under the SHA-256 of its random bytes (Section 9.1).
func (s *Server) CreateTicket(ctx context.Context, userID, sessionID, deviceID string) (string, int, error) {
	caller, err := uuid.Parse(userID)
	if err != nil {
		return "", 0, ErrInvalidRequest
	}
	device, err := uuid.Parse(deviceID)
	if err != nil {
		return "", 0, ErrInvalidRequest
	}

	var owner uuid.UUID
	var status string
	var boundSession uuid.UUID
	if err := s.DB.Pool.QueryRow(ctx,
		`SELECT user_id, status, session_id FROM devices WHERE id = $1`, device).
		Scan(&owner, &status, &boundSession); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", 0, ErrDeviceNotFound
		}
		return "", 0, fmt.Errorf("load device: %w", err)
	}
	if owner != caller {
		return "", 0, ErrDeviceNotFound
	}
	if status != "active" {
		return "", 0, ErrDeviceInactive
	}
	if sessionID != "" && boundSession.String() != sessionID {
		return "", 0, ErrSessionMismatch
	}

	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", 0, fmt.Errorf("generate ticket: %w", err)
	}
	ticket := base64.RawURLEncoding.EncodeToString(raw)
	claims := ticketClaims{UserID: caller.String(), DeviceID: device.String(), SessionID: boundSession.String()}
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", 0, fmt.Errorf("encode ticket claims: %w", err)
	}
	key := ticketKey(ticket)
	if err := s.Redis.Set(ctx, key, payload, TicketTTL).Err(); err != nil {
		return "", 0, fmt.Errorf("store ticket: %w", err)
	}
	return ticket, int(TicketTTL.Seconds()), nil
}

// consumeTicket atomically reads and deletes a ticket, enforcing single use.
func (s *Server) consumeTicket(ctx context.Context, ticket string) (*ticketClaims, error) {
	if ticket == "" {
		return nil, ErrInvalidTicket
	}
	payload, err := s.Redis.GetDel(ctx, ticketKey(ticket)).Bytes()
	if err != nil {
		return nil, ErrInvalidTicket
	}
	var claims ticketClaims
	if err := json.Unmarshal(payload, &claims); err != nil {
		return nil, ErrInvalidTicket
	}
	if claims.UserID == "" || claims.DeviceID == "" || claims.SessionID == "" {
		return nil, ErrInvalidTicket
	}
	return &claims, nil
}

func ticketKey(ticket string) string {
	sum := sha256.Sum256([]byte(ticket))
	return "wsticket:" + base64.RawURLEncoding.EncodeToString(sum[:])
}
