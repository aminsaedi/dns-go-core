package quic

import (
	"context"
	"crypto/tls"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/aminsaedi/dns-go-core/pkg/protocol"
)

// Server represents a QUIC server that accepts connections
// through DNS tunneling.
type Server struct {
	mu sync.RWMutex

	// Configuration
	config *Config

	// TLS configuration
	tlsConfig *tls.Config

	// Connection tracking
	connections map[string]*ServerConnection
	connMu      sync.RWMutex

	// Congestion control (unlimited for server)
	congestionController CongestionController

	// Callbacks
	callbacks *Callbacks

	// State
	state     serverState
	stateCond *sync.Cond

	// Statistics
	stats ServerStats

	// Slot queue for DNS messages (FIFO)
	slotQueue *protocol.SlotQueue

	// Context
	ctx    context.Context
	cancel context.CancelFunc

	// Done channel
	done chan struct{}
}

type serverState int32

const (
	serverStateInitial serverState = iota
	serverStateStarting
	serverStateRunning
	serverStateStopping
	serverStateStopped
)

// ServerStats holds statistics for the server.
type ServerStats struct {
	// Connection statistics
	ConnectionsAccepted uint64
	ConnectionsActive   uint64
	ConnectionsClosed   uint64

	// Data statistics
	BytesSent       uint64
	BytesReceived   uint64
	PacketsSent     uint64
	PacketsReceived uint64

	// Stream statistics
	StreamsOpened uint64
	StreamsClosed uint64

	// Timing
	StartedAt      time.Time
	LastActivityAt time.Time

	// Errors
	ErrorCount uint64
}

// ServerConnection represents a single client connection to the server.
type ServerConnection struct {
	mu sync.RWMutex

	// Connection identification
	ID           string
	ConnectionID []byte

	// The underlying QUIC connection
	conn Connection

	// Connection context
	ctx *ConnectionContext

	// Upstream connection (TCP connection to target service)
	upstreamConn net.Conn
	upstreamAddr net.Addr

	// Streams
	streams map[int64]*ServerStream

	// State
	state connectionState

	// Statistics
	stats ConnectionStats

	// Parent server
	server *Server

	// Timing
	createdAt    time.Time
	lastActivity time.Time

	// Done channel
	done chan struct{}
}

type connectionState int32

const (
	connectionStateActive connectionState = iota
	connectionStateClosing
	connectionStateClosed
)

// ConnectionStats holds statistics for a single connection.
type ConnectionStats struct {
	BytesSent     uint64
	BytesReceived uint64
	StreamsOpened uint64
	StreamsClosed uint64
}

// ServerStream represents a single stream within a connection.
type ServerStream struct {
	mu sync.RWMutex

	// Stream identification
	ID       int64
	StreamID int64

	// The underlying QUIC stream
	stream Stream

	// Associated upstream pipe
	upstreamReader *PipeReader
	upstreamWriter *PipeWriter

	// Parent connection
	conn *ServerConnection

	// State
	active bool

	// Statistics
	bytesRead    uint64
	bytesWritten uint64
}

// PipeReader and PipeWriter for bidirectional communication
type PipeReader struct {
	ch     chan []byte
	closed bool
	mu     sync.Mutex
}

type PipeWriter struct {
	ch     chan []byte
	closed bool
	mu     sync.Mutex
}

// NewServer creates a new QUIC server with the given configuration.
func NewServer(config *Config) (*Server, error) {
	if config == nil {
		config = DefaultServerConfig()
	}

	if err := config.Validate(); err != nil {
		return nil, err
	}

	// Server requires TLS configuration
	if config.TLSConfig == nil {
		return nil, ErrInvalidConfig{Field: "TLSConfig", Reason: "server requires TLS configuration"}
	}

	s := &Server{
		config:               config.Clone(),
		tlsConfig:            config.TLSConfig,
		connections:          make(map[string]*ServerConnection),
		congestionController: NewUnlimitedCongestionController(),
		slotQueue:            protocol.NewSlotQueue(),
		done:                 make(chan struct{}),
	}
	s.stateCond = sync.NewCond(&s.mu)

	return s, nil
}

// Start starts the server.
func (s *Server) Start(ctx context.Context) error {
	s.mu.Lock()
	if s.state != serverStateInitial && s.state != serverStateStopped {
		s.mu.Unlock()
		return ErrServerClosed
	}
	s.state = serverStateStarting
	s.mu.Unlock()

	// Create server context
	s.ctx, s.cancel = context.WithCancel(ctx)

	s.mu.Lock()
	s.stats.StartedAt = time.Now()
	s.state = serverStateRunning
	s.stateCond.Broadcast()
	s.mu.Unlock()

	// Start the slot processor
	go s.processSlots()

	return nil
}

// Stop stops the server gracefully.
func (s *Server) Stop() error {
	s.mu.Lock()
	if s.state == serverStateStopped || s.state == serverStateStopping {
		s.mu.Unlock()
		return nil
	}
	s.state = serverStateStopping
	s.mu.Unlock()

	// Cancel context
	if s.cancel != nil {
		s.cancel()
	}

	// Close the done channel
	close(s.done)

	// Close all connections
	s.connMu.Lock()
	for _, conn := range s.connections {
		_ = conn.Close()
	}
	s.connMu.Unlock()

	s.mu.Lock()
	s.state = serverStateStopped
	s.stateCond.Broadcast()
	s.mu.Unlock()

	return nil
}

// HandleIncomingPacket processes an incoming DNS query containing QUIC data.
func (s *Server) HandleIncomingPacket(slot *protocol.Slot) error {
	s.mu.RLock()
	if s.state != serverStateRunning {
		s.mu.RUnlock()
		return ErrServerClosed
	}
	s.mu.RUnlock()

	// Update statistics
	atomic.AddUint64(&s.stats.PacketsReceived, 1)
	atomic.AddUint64(&s.stats.BytesReceived, uint64(len(slot.DNSQuery)))

	s.mu.Lock()
	s.stats.LastActivityAt = time.Now()
	s.mu.Unlock()

	// Enqueue the slot for processing
	s.slotQueue.Enqueue(slot)

	return nil
}

// processSlots processes incoming slots from the queue.
func (s *Server) processSlots() {
	for {
		select {
		case <-s.done:
			return
		case <-s.ctx.Done():
			return
		default:
			// Try to dequeue a slot
			slot := s.slotQueue.TryDequeue()
			if slot == nil {
				// No slot available, wait a bit
				time.Sleep(1 * time.Millisecond)
				continue
			}

			// Process the slot
			s.processSlot(slot)
		}
	}
}

// processSlot processes a single DNS slot.
func (s *Server) processSlot(slot *protocol.Slot) {
	// Find or create connection based on connection ID
	connID := string(slot.ConnectionID)

	s.connMu.RLock()
	conn, exists := s.connections[connID]
	s.connMu.RUnlock()

	if !exists {
		// Create new connection
		conn = s.createConnection(slot)
		if conn == nil {
			return
		}
	}

	// Deliver the packet to the connection
	conn.deliverPacket(slot)
}

// createConnection creates a new server connection.
func (s *Server) createConnection(slot *protocol.Slot) *ServerConnection {
	conn := &ServerConnection{
		ID:           string(slot.ConnectionID),
		ConnectionID: slot.ConnectionID,
		ctx:          NewConnectionContext(nil),
		streams:      make(map[int64]*ServerStream),
		state:        connectionStateActive,
		server:       s,
		createdAt:    time.Now(),
		lastActivity: time.Now(),
		done:         make(chan struct{}),
	}

	s.connMu.Lock()
	s.connections[conn.ID] = conn
	s.connMu.Unlock()

	atomic.AddUint64(&s.stats.ConnectionsAccepted, 1)
	atomic.AddUint64(&s.stats.ConnectionsActive, 1)

	// Notify callback
	if s.callbacks != nil && s.callbacks.ConnectionHandler != nil {
		s.callbacks.ConnectionHandler.OnConnectionEstablished(nil)
	}

	return conn
}

// RemoveConnection removes a connection from the server.
func (s *Server) RemoveConnection(connID string) {
	s.connMu.Lock()
	conn, exists := s.connections[connID]
	if exists {
		delete(s.connections, connID)
	}
	s.connMu.Unlock()

	if exists {
		atomic.AddUint64(&s.stats.ConnectionsClosed, 1)
		atomic.AddUint64(&s.stats.ConnectionsActive, ^uint64(0)) // Decrement

		// Notify callback
		if s.callbacks != nil && s.callbacks.ConnectionHandler != nil {
			s.callbacks.ConnectionHandler.OnConnectionClosed(nil, nil)
		}

		_ = conn.Close()
	}
}

// GetConnection retrieves a connection by ID.
func (s *Server) GetConnection(connID string) *ServerConnection {
	s.connMu.RLock()
	defer s.connMu.RUnlock()
	return s.connections[connID]
}

// GetConnections returns all active connections.
func (s *Server) GetConnections() []*ServerConnection {
	s.connMu.RLock()
	defer s.connMu.RUnlock()

	conns := make([]*ServerConnection, 0, len(s.connections))
	for _, conn := range s.connections {
		conns = append(conns, conn)
	}
	return conns
}

// Stats returns a copy of the server statistics.
func (s *Server) Stats() ServerStats {
	s.mu.RLock()
	defer s.mu.RUnlock()

	// Use atomic loads for fields that are updated with atomic.AddUint64
	return ServerStats{
		ConnectionsAccepted: atomic.LoadUint64(&s.stats.ConnectionsAccepted),
		ConnectionsActive:   atomic.LoadUint64(&s.stats.ConnectionsActive),
		ConnectionsClosed:   atomic.LoadUint64(&s.stats.ConnectionsClosed),
		BytesSent:           atomic.LoadUint64(&s.stats.BytesSent),
		BytesReceived:       atomic.LoadUint64(&s.stats.BytesReceived),
		PacketsSent:         atomic.LoadUint64(&s.stats.PacketsSent),
		PacketsReceived:     atomic.LoadUint64(&s.stats.PacketsReceived),
		StreamsOpened:       atomic.LoadUint64(&s.stats.StreamsOpened),
		StreamsClosed:       atomic.LoadUint64(&s.stats.StreamsClosed),
		StartedAt:           s.stats.StartedAt,
		LastActivityAt:      s.stats.LastActivityAt,
		ErrorCount:          atomic.LoadUint64(&s.stats.ErrorCount),
	}
}

// State returns the current server state.
func (s *Server) State() string {
	s.mu.RLock()
	defer s.mu.RUnlock()

	switch s.state {
	case serverStateInitial:
		return "initial"
	case serverStateStarting:
		return "starting"
	case serverStateRunning:
		return "running"
	case serverStateStopping:
		return "stopping"
	case serverStateStopped:
		return "stopped"
	default:
		return "unknown"
	}
}

// SetCallbacks sets the callback handlers for the server.
func (s *Server) SetCallbacks(callbacks *Callbacks) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.callbacks = callbacks
}

// PrepareResponse prepares a DNS response for a given slot.
// The response contains QUIC data to be sent to the client.
func (s *Server) PrepareResponse(slot *protocol.Slot, data []byte) {
	slot.SetDNSResponse(data)

	atomic.AddUint64(&s.stats.PacketsSent, 1)
	atomic.AddUint64(&s.stats.BytesSent, uint64(len(data)))

	s.mu.Lock()
	s.stats.LastActivityAt = time.Now()
	s.mu.Unlock()
}

// GetCongestionWindow returns the current congestion window (always max for server).
func (s *Server) GetCongestionWindow() uint64 {
	return s.congestionController.GetCongestionWindow()
}

// ServerConnection methods

// deliverPacket delivers a packet to the connection.
func (c *ServerConnection) deliverPacket(slot *protocol.Slot) {
	c.mu.Lock()
	if c.state != connectionStateActive {
		c.mu.Unlock()
		return
	}
	c.lastActivity = time.Now()
	c.mu.Unlock()

	atomic.AddUint64(&c.stats.BytesReceived, uint64(len(slot.DNSQuery)))

	// Handle poll packets specially
	if slot.IsPollPacket {
		c.handlePoll(slot)
		return
	}

	// Process the QUIC data
	c.processQuicData(slot)
}

// handlePoll handles a poll packet from the client.
func (c *ServerConnection) handlePoll(slot *protocol.Slot) {
	// Poll packets trigger sending any pending data
	// If there's no pending data, we respond with an empty response
	// or let the response timeout

	// For now, just acknowledge the poll
	c.server.PrepareResponse(slot, nil)
}

// processQuicData processes QUIC data from the client.
func (c *ServerConnection) processQuicData(slot *protocol.Slot) {
	// This is where QUIC packet processing would happen
	// The data from slot.DNSQuery contains encoded QUIC packets
	// that need to be decoded and processed

	// For now, we just update statistics
	// The actual implementation will integrate with the QUIC layer
}

// OpenStream opens a new stream on the connection.
func (c *ServerConnection) OpenStream() (*ServerStream, error) {
	c.mu.Lock()
	if c.state != connectionStateActive {
		c.mu.Unlock()
		return nil, ErrConnectionClosed
	}

	streamID := int64(len(c.streams))
	stream := &ServerStream{
		ID:       streamID,
		StreamID: streamID,
		conn:     c,
		active:   true,
	}

	c.streams[streamID] = stream
	c.mu.Unlock()

	atomic.AddUint64(&c.stats.StreamsOpened, 1)
	atomic.AddUint64(&c.server.stats.StreamsOpened, 1)

	return stream, nil
}

// GetStream retrieves a stream by ID.
func (c *ServerConnection) GetStream(streamID int64) *ServerStream {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.streams[streamID]
}

// Close closes the connection.
func (c *ServerConnection) Close() error {
	c.mu.Lock()
	if c.state == connectionStateClosed {
		c.mu.Unlock()
		return nil
	}
	c.state = connectionStateClosing
	c.mu.Unlock()

	// Close the done channel
	close(c.done)

	// Close all streams
	c.mu.Lock()
	for _, stream := range c.streams {
		stream.Close()
	}
	c.state = connectionStateClosed
	c.mu.Unlock()

	// Close upstream connection
	if c.upstreamConn != nil {
		_ = c.upstreamConn.Close()
	}

	return nil
}

// SetUpstream sets the upstream connection for this connection.
func (c *ServerConnection) SetUpstream(conn net.Conn, addr net.Addr) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.upstreamConn = conn
	c.upstreamAddr = addr
}

// Stats returns the connection statistics.
func (c *ServerConnection) Stats() ConnectionStats {
	return ConnectionStats{
		BytesSent:     atomic.LoadUint64(&c.stats.BytesSent),
		BytesReceived: atomic.LoadUint64(&c.stats.BytesReceived),
		StreamsOpened: atomic.LoadUint64(&c.stats.StreamsOpened),
		StreamsClosed: atomic.LoadUint64(&c.stats.StreamsClosed),
	}
}

// ServerStream methods

// Write writes data to the stream.
func (s *ServerStream) Write(data []byte) (int, error) {
	s.mu.RLock()
	if !s.active {
		s.mu.RUnlock()
		return 0, ErrStreamClosed
	}
	s.mu.RUnlock()

	atomic.AddUint64(&s.bytesWritten, uint64(len(data)))
	atomic.AddUint64(&s.conn.stats.BytesSent, uint64(len(data)))

	return len(data), nil
}

// Read reads data from the stream.
func (s *ServerStream) Read(buf []byte) (int, error) {
	s.mu.RLock()
	if !s.active {
		s.mu.RUnlock()
		return 0, ErrStreamClosed
	}
	s.mu.RUnlock()

	// This is a placeholder - actual implementation would read from the stream
	return 0, nil
}

// Close closes the stream.
func (s *ServerStream) Close() error {
	s.mu.Lock()
	if !s.active {
		s.mu.Unlock()
		return nil
	}
	s.active = false
	s.mu.Unlock()

	atomic.AddUint64(&s.conn.stats.StreamsClosed, 1)
	atomic.AddUint64(&s.conn.server.stats.StreamsClosed, 1)

	return nil
}

// ID returns the stream ID.
func (s *ServerStream) ID64() int64 {
	return s.StreamID
}

// PipeReader methods

// NewPipe creates a new pipe for bidirectional communication.
func NewPipe() (*PipeReader, *PipeWriter) {
	ch := make(chan []byte, 16)
	return &PipeReader{ch: ch}, &PipeWriter{ch: ch}
}

// Read reads from the pipe.
func (r *PipeReader) Read(p []byte) (int, error) {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return 0, ErrStreamClosed
	}
	r.mu.Unlock()

	data, ok := <-r.ch
	if !ok {
		return 0, ErrStreamClosed
	}

	n := copy(p, data)
	return n, nil
}

// Close closes the reader.
func (r *PipeReader) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	return nil
}

// PipeWriter methods

// Write writes to the pipe.
func (w *PipeWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return 0, ErrStreamClosed
	}
	w.mu.Unlock()

	data := make([]byte, len(p))
	copy(data, p)

	select {
	case w.ch <- data:
		return len(p), nil
	default:
		return 0, ErrStreamClosed
	}
}

// Close closes the writer.
func (w *PipeWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.closed {
		w.closed = true
		close(w.ch)
	}
	return nil
}
