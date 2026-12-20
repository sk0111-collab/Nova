package realtime

import (
	"log/slog"
	"sync"

	"github.com/coder/websocket"
	"github.com/redis/go-redis/v9"

	"github.com/nova/nova/apps/api/internal/db"
	"github.com/nova/nova/apps/api/internal/keys"
	"github.com/nova/nova/apps/api/internal/messaging"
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

// maxConcurrentDrains bounds the database work started by socket connects. A
// connect storm must not be able to consume every pool connection, or ticket
// creation would be starved by the very sockets it is trying to establish.
const maxConcurrentDrains = 16

// Metrics receives WebSocket lifecycle events without exposing device IDs.
type Metrics interface {
	Connected()
	Disconnected()
	Replaced()
}

// Server satisfies the messaging and keys hooks for immediate realtime
// delivery.
var (
	_ messaging.EnvelopeHook = (*Server)(nil)
	_ messaging.ReceiptHook  = (*Server)(nil)
	_ keys.PreKeyHook        = (*Server)(nil)
)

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
	Metrics Metrics

	// pubsub is this node's subscription to dev:* channels. It is installed by
	// Start and released by Stop (Section 10.4 cross-node fan-out).
	pubsub *redis.PubSub

	// drainSlots bounds concurrent backlog drains without delaying the socket
	// read loop or the hello frame. It is initialized by NewServer.
	drainSlots chan struct{}

	mu    sync.RWMutex
	conns map[string]*connection
}

// NewServer constructs a realtime server. Callers must register it with the
// worker/API lifecycle as needed; the in-memory registry needs no goroutines
// until the first connection.
func NewServer(database *db.DB, redisClient *redis.Client, logger *slog.Logger, origins []string) *Server {
	return &Server{
		DB: database, Redis: redisClient, Logger: logger, Origins: origins,
		drainSlots: make(chan struct{}, maxConcurrentDrains),
		conns:      make(map[string]*connection),
	}
}

// acquireDrainSlot reserves one of the bounded drain slots. A nil channel
// preserves compatibility with zero-value servers in tests and means unbounded
// access; production servers are always built with NewServer.
func (s *Server) acquireDrainSlot(done <-chan struct{}) (chan struct{}, bool) {
	slots := s.drainSlots
	if slots == nil {
		return nil, true
	}
	select {
	case <-done:
		return nil, false
	case slots <- struct{}{}:
		return slots, true
	}
}

// SetMetrics installs the optional P13-T1 WebSocket gauge and event counter.
func (s *Server) SetMetrics(metrics Metrics) {
	s.Metrics = metrics
}

// register installs a connection for a device and returns the connection it
// replaced, if any. The replaced socket must be closed with 4001.
func (s *Server) register(c *connection) *connection {
	s.mu.Lock()
	defer s.mu.Unlock()
	old := s.conns[c.deviceID]
	s.conns[c.deviceID] = c
	if s.Metrics != nil {
		s.Metrics.Connected()
		if old != nil {
			s.Metrics.Replaced()
		}
	}
	return old
}

// unregister removes a connection only if it is still the current one for the
// device, so a stale socket cannot evict its replacement.
func (s *Server) unregister(c *connection) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conns[c.deviceID] == c {
		delete(s.conns, c.deviceID)
		if s.Metrics != nil {
			s.Metrics.Disconnected()
		}
	}
}

// deliver sends a frame to the local socket of a device, if one exists. It is
// the final hop for Redis pub/sub messages routed by this node (Section 10.4).
func (s *Server) deliver(deviceID string, f marshaledFrame) {
	s.mu.RLock()
	c := s.conns[deviceID]
	s.mu.RUnlock()
	if c == nil {
		return
	}
	c.enqueue(f)
}
