package realtime

import (
	"log/slog"
	"sync"

	"github.com/coder/websocket"
	"github.com/redis/go-redis/v9"

	"github.com/nova/nova/apps/api/internal/db"
)

// Close codes from Section 10. Codes in the 4000 range are application-specific.
const (
	closeInvalidTicket websocket.StatusCode = 4401
	closeReplaced      websocket.StatusCode = 4001
	closeHeartbeat     websocket.StatusCode = 4408
	closeBackpressure  websocket.StatusCode = 4429
)

// sendBuffer is the per-socket frame buffer. Exceeding it closes with 4429
// so the client reconnects and drains from the database (Section 10.4).
const sendBuffer = 256

// connection is one authenticated WebSocket bound to a single device.
type connection struct {
	deviceID  string
	userID    string
	sessionID string
	ws        *websocket.Conn
	send      chan marshaledFrame

	done        chan struct{}
	closeOnce   sync.Once
	closeCode   websocket.StatusCode
	closeReason string
}

// close terminates the connection exactly once with the given code.
func (c *connection) close(code websocket.StatusCode, reason string) {
	c.closeOnce.Do(func() {
		c.closeCode = code
		c.closeReason = reason
		close(c.done)
		_ = c.ws.Close(code, reason)
	})
}

// enqueue queues a frame without blocking. A full buffer means the client is
// too slow: close with 4429 per Section 10.4.
func (c *connection) enqueue(f marshaledFrame) {
	select {
	case <-c.done:
		return
	case c.send <- f:
	default:
		c.close(closeBackpressure, "send buffer exceeded")
	}
}

// Server owns the in-memory socket registry and the dependencies needed by
// the WebSocket handlers.
type Server struct {
	DB      *db.DB
	Redis   *redis.Client
	Logger  *slog.Logger
	Origins []string

	mu    sync.RWMutex
	conns map[string]*connection
}

// NewServer constructs a realtime server. Callers must register it with the
// worker/API lifecycle as needed; the in-memory registry needs no goroutines
// until the first connection.
func NewServer(database *db.DB, redisClient *redis.Client, logger *slog.Logger, origins []string) *Server {
	return &Server{DB: database, Redis: redisClient, Logger: logger, Origins: origins, conns: make(map[string]*connection)}
}

// register installs a connection for a device and returns the connection it
// replaced, if any. The replaced socket must be closed with 4001.
func (s *Server) register(c *connection) *connection {
	s.mu.Lock()
	defer s.mu.Unlock()
	old := s.conns[c.deviceID]
	s.conns[c.deviceID] = c
	return old
}

// unregister removes a connection only if it is still the current one for the
// device, so a stale socket cannot evict its replacement.
func (s *Server) unregister(c *connection) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conns[c.deviceID] == c {
		delete(s.conns, c.deviceID)
	}
}

// deliver sends a frame to the local socket of a device, if one exists.
// Cross-node fan-out is added by the outbox publisher in P4-T4.
func (s *Server) deliver(deviceID string, f marshaledFrame) bool {
	s.mu.RLock()
	c := s.conns[deviceID]
	s.mu.RUnlock()
	if c == nil {
		return false
	}
	c.enqueue(f)
	return true
}

// deliverToUser sends a frame to every local socket of a user.
func (s *Server) deliverToUser(userID string, f marshaledFrame) {
	s.mu.RLock()
	targets := make([]*connection, 0)
	for _, c := range s.conns {
		if c.userID == userID {
			targets = append(targets, c)
		}
	}
	s.mu.RUnlock()
	for _, c := range targets {
		c.enqueue(f)
	}
}

// localDevices returns the device IDs of all local sockets of a user.
func (s *Server) localDevices(userID string) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	ids := make([]string, 0)
	for deviceID, c := range s.conns {
		if c.userID == userID {
			ids = append(ids, deviceID)
		}
	}
	return ids
}
