package server

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"fmt"
	"log"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/aminsaedi/dns-go-core/pkg/dns"
	"github.com/aminsaedi/dns-go-core/pkg/protocol"
	"github.com/aminsaedi/dns-go-core/pkg/sockloop"
)

// ServerState represents the state of the server
type ServerState int32

const (
	// ServerStateInitial indicates the server is initialized but not started
	ServerStateInitial ServerState = iota

	// ServerStateStarting indicates the server is starting
	ServerStateStarting

	// ServerStateRunning indicates the server is running
	ServerStateRunning

	// ServerStateStopping indicates the server is stopping
	ServerStateStopping

	// ServerStateStopped indicates the server is stopped
	ServerStateStopped
)

// String returns the string representation of the server state
func (s ServerState) String() string {
	switch s {
	case ServerStateInitial:
		return "initial"
	case ServerStateStarting:
		return "starting"
	case ServerStateRunning:
		return "running"
	case ServerStateStopping:
		return "stopping"
	case ServerStateStopped:
		return "stopped"
	default:
		return "unknown"
	}
}

// Server is the DNS tunneling server.
// It listens for DNS queries, decodes QUIC packets from them,
// and forwards traffic to upstream TCP services.
type Server struct {
	// config is the server configuration
	config *Config

	// tlsConfig is the TLS configuration
	tlsConfig *tls.Config

	// state is the current server state (atomic)
	state int32

	// connections tracks active QUIC connections
	connections *ConnectionManager

	// streams manages all streams
	streams *StreamManager

	// upstream manages upstream TCP connections
	upstream *UpstreamManager

	// serverCodec encodes/decodes DNS messages
	serverCodec *dns.ServerCodec

	// serverLoop is the DNS packet loop
	serverLoop *sockloop.ServerLoop

	// callbacks handles server events
	callbacks *CallbackRegistry

	// connCallbacks handles per-connection events
	connCallbacks *ConnectionCallbackRegistry

	// ctx is the server context for cancellation
	ctx    context.Context
	cancel context.CancelFunc

	// wg waits for goroutines to finish
	wg sync.WaitGroup

	// mu protects shared state
	mu sync.RWMutex

	// stats tracks server statistics
	stats ServerStats

	// logger for debug output
	logger *log.Logger
}

// ServerStats holds statistics for the server
type ServerStats struct {
	// Connection stats
	ConnectionsAccepted uint64
	ConnectionsActive   uint64
	ConnectionsClosed   uint64

	// Stream stats
	StreamsOpened uint64
	StreamsClosed uint64

	// Data stats
	QueriesReceived   uint64
	ResponsesSent     uint64
	BytesFromClients  uint64
	BytesToClients    uint64
	BytesFromUpstream uint64
	BytesToUpstream   uint64

	// Error stats
	Errors uint64

	// Timing
	StartedAt      time.Time
	LastActivityAt time.Time
}

// Connection represents a QUIC connection from a client
type Connection struct {
	// ID is the unique connection identifier
	ID string

	// PeerAddr is the client's address
	PeerAddr *net.UDPAddr

	// createdAt is when the connection was established
	createdAt time.Time

	// lastActivity is the last activity time
	lastActivity int64

	// streamCount tracks the number of streams
	streamCount int32

	// state tracks the connection state
	state int32
}

// ConnectionState represents the state of a connection
type ConnectionState int32

const (
	ConnectionStateActive ConnectionState = iota
	ConnectionStateClosing
	ConnectionStateClosed
)

// NewConnection creates a new connection
func NewConnection(id string, peerAddr *net.UDPAddr) *Connection {
	return &Connection{
		ID:           id,
		PeerAddr:     peerAddr,
		createdAt:    time.Now(),
		lastActivity: time.Now().UnixNano(),
		state:        int32(ConnectionStateActive),
	}
}

// UpdateActivity updates the last activity time
func (c *Connection) UpdateActivity() {
	atomic.StoreInt64(&c.lastActivity, time.Now().UnixNano())
}

// LastActivity returns the last activity time
func (c *Connection) LastActivity() time.Time {
	return time.Unix(0, atomic.LoadInt64(&c.lastActivity))
}

// IncrementStreams increments the stream count
func (c *Connection) IncrementStreams() {
	atomic.AddInt32(&c.streamCount, 1)
}

// DecrementStreams decrements the stream count
func (c *Connection) DecrementStreams() {
	atomic.AddInt32(&c.streamCount, -1)
}

// StreamCount returns the number of streams
func (c *Connection) StreamCount() int {
	return int(atomic.LoadInt32(&c.streamCount))
}

// State returns the connection state
func (c *Connection) State() ConnectionState {
	return ConnectionState(atomic.LoadInt32(&c.state))
}

// SetState sets the connection state
func (c *Connection) SetState(state ConnectionState) {
	atomic.StoreInt32(&c.state, int32(state))
}

// ConnectionManager manages QUIC connections
type ConnectionManager struct {
	connections map[string]*Connection
	mu          sync.RWMutex
	maxConns    int
}

// NewConnectionManager creates a new connection manager
func NewConnectionManager(maxConns int) *ConnectionManager {
	return &ConnectionManager{
		connections: make(map[string]*Connection),
		maxConns:    maxConns,
	}
}

// Add adds a new connection
func (m *ConnectionManager) Add(conn *Connection) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if len(m.connections) >= m.maxConns {
		return fmt.Errorf("maximum connections reached (%d)", m.maxConns)
	}

	m.connections[conn.ID] = conn
	return nil
}

// Get returns a connection by ID
func (m *ConnectionManager) Get(id string) *Connection {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.connections[id]
}

// Remove removes a connection
func (m *ConnectionManager) Remove(id string) *Connection {
	m.mu.Lock()
	defer m.mu.Unlock()

	conn := m.connections[id]
	delete(m.connections, id)
	return conn
}

// Count returns the number of connections
func (m *ConnectionManager) Count() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.connections)
}

// GetAll returns all connections
func (m *ConnectionManager) GetAll() []*Connection {
	m.mu.RLock()
	defer m.mu.RUnlock()

	conns := make([]*Connection, 0, len(m.connections))
	for _, c := range m.connections {
		conns = append(conns, c)
	}
	return conns
}

// CloseAll closes all connections
func (m *ConnectionManager) CloseAll() {
	m.mu.Lock()
	for _, c := range m.connections {
		c.SetState(ConnectionStateClosed)
	}
	m.connections = make(map[string]*Connection)
	m.mu.Unlock()
}

// New creates a new DNS tunneling server with the given configuration
func New(config *Config) (*Server, error) {
	if config == nil {
		config = DefaultConfig()
	}

	// Validate configuration
	if err := config.Validate(); err != nil {
		return nil, fmt.Errorf("invalid configuration: %w", err)
	}

	// Load TLS configuration
	tlsConfig, err := config.LoadTLSConfig()
	if err != nil {
		return nil, fmt.Errorf("failed to load TLS config: %w", err)
	}

	// Create DNS codec
	serverCodec := dns.NewServerCodec(config.Domain, protocol.EDNS0UDPSize)

	// Create upstream manager
	upstreamConfig := &UpstreamConfig{
		TargetAddress:     config.TargetAddress,
		ConnectTimeout:    config.UpstreamConnectTimeout,
		ReadTimeout:       config.ReadTimeout,
		WriteTimeout:      config.WriteTimeout,
		KeepAlive:         true,
		KeepAliveInterval: 30 * time.Second,
	}
	upstreamManager := NewUpstreamManager(config.TargetAddress, upstreamConfig)

	// Create stream manager
	streamManager := NewStreamManager(config.MaxConnections * config.MaxStreamsPerConnection)

	// Create connection manager
	connManager := NewConnectionManager(config.MaxConnections)

	ctx, cancel := context.WithCancel(context.Background())

	server := &Server{
		config:        config.Clone(),
		tlsConfig:     tlsConfig,
		state:         int32(ServerStateInitial),
		connections:   connManager,
		streams:       streamManager,
		upstream:      upstreamManager,
		serverCodec:   serverCodec,
		callbacks:     NewCallbackRegistry(),
		connCallbacks: NewConnectionCallbackRegistry(),
		ctx:           ctx,
		cancel:        cancel,
	}

	// Set up logging if enabled
	if config.EnableLogging {
		server.logger = log.Default()
	}

	return server, nil
}

// State returns the current server state
func (s *Server) State() ServerState {
	return ServerState(atomic.LoadInt32(&s.state))
}

// setState sets the server state
func (s *Server) setState(state ServerState) {
	atomic.StoreInt32(&s.state, int32(state))
}

// Start starts the server
func (s *Server) Start() error {
	// Transition from Initial to Starting
	if !atomic.CompareAndSwapInt32(&s.state, int32(ServerStateInitial), int32(ServerStateStarting)) {
		return ErrServerNotRunning
	}

	s.log("Starting server on %s", s.config.GetDNSListenAddress())

	// Create server loop config
	loopConfig := &sockloop.ServerLoopConfig{
		BaseConfig: sockloop.DefaultLoopConfig(),
		ListenAddr: s.config.GetDNSListenAddress(),
		Domain:     s.config.Domain,
	}

	// Create server loop
	s.serverLoop = sockloop.NewServerLoop(loopConfig, s.serverCodec)

	// Set up query handler
	s.serverLoop.SetCallbacks(s.handleQuery, s.handleError)

	// Start the server loop
	if err := s.serverLoop.Start(); err != nil {
		s.setState(ServerStateInitial)
		return fmt.Errorf("failed to start DNS listener: %w", err)
	}

	// Mark as running
	s.setState(ServerStateRunning)
	s.mu.Lock()
	s.stats.StartedAt = time.Now()
	s.mu.Unlock()

	// Trigger started callback
	s.callbacks.Trigger(&CallbackEvent{
		Type:    CallbackTypeServerStarted,
		Context: s.ctx,
	})

	s.log("Server started successfully")
	return nil
}

// Stop stops the server gracefully
func (s *Server) Stop() error {
	// Transition to Stopping
	if !atomic.CompareAndSwapInt32(&s.state, int32(ServerStateRunning), int32(ServerStateStopping)) {
		return nil
	}

	s.log("Stopping server")

	// Cancel context
	s.cancel()

	// Stop the server loop
	if s.serverLoop != nil {
		s.serverLoop.Stop()
	}

	// Close all upstream connections
	s.upstream.CloseAll()

	// Close all streams
	s.streams.Close()

	// Close all connections
	s.connections.CloseAll()

	// Wait for goroutines
	s.wg.Wait()

	// Mark as stopped
	s.setState(ServerStateStopped)

	// Trigger stopped callback
	s.callbacks.Trigger(&CallbackEvent{
		Type:    CallbackTypeServerStopped,
		Context: s.ctx,
	})

	s.log("Server stopped")
	return nil
}

// Close is an alias for Stop
func (s *Server) Close() error {
	return s.Stop()
}

// handleQuery handles an incoming DNS query
func (s *Server) handleQuery(peerAddr *net.UDPAddr, payload []byte) ([]byte, error) {
	atomic.AddUint64(&s.stats.QueriesReceived, 1)
	atomic.AddUint64(&s.stats.BytesFromClients, uint64(len(payload)))
	s.updateActivity()

	// Trigger query received callback
	s.callbacks.TriggerAsync(&CallbackEvent{
		Type:      CallbackTypeQueryReceived,
		PeerAddr:  peerAddr,
		ByteCount: len(payload),
		Context:   s.ctx,
	})

	// Empty payload is a poll packet
	if len(payload) == 0 {
		return s.handlePoll(peerAddr)
	}

	// Process the QUIC data
	return s.processQuicData(peerAddr, payload)
}

// handlePoll handles a poll packet (empty query)
func (s *Server) handlePoll(peerAddr *net.UDPAddr) ([]byte, error) {
	// Generate connection ID from peer address
	connID := generateConnectionID(peerAddr)

	// Get or create connection
	conn := s.connections.Get(connID)
	if conn == nil {
		// No existing connection for this peer
		// Return nil to trigger NXDOMAIN - tells client to stop polling
		return nil, nil
	}

	conn.UpdateActivity()

	// Check if any streams have outgoing data
	streams := s.streams.GetStreamsByConnection(connID)
	for _, stream := range streams {
		if data, ok := stream.DequeueOutgoing(); ok {
			atomic.AddUint64(&s.stats.BytesToClients, uint64(len(data)))
			return data, nil
		}
	}

	// Connection exists but no data yet
	// Return empty slice to send SUCCESS with empty response
	// This tells the client to continue polling (vs NXDOMAIN which means stop)
	return []byte{}, nil
}

// processQuicData processes QUIC data from a DNS query
func (s *Server) processQuicData(peerAddr *net.UDPAddr, data []byte) ([]byte, error) {
	// Generate connection ID from peer address
	connID := generateConnectionID(peerAddr)

	// Get or create connection
	conn := s.connections.Get(connID)
	if conn == nil {
		conn = NewConnection(connID, peerAddr)
		if err := s.connections.Add(conn); err != nil {
			s.log("Failed to add connection: %v", err)
			return nil, err
		}

		atomic.AddUint64(&s.stats.ConnectionsAccepted, 1)
		atomic.AddUint64(&s.stats.ConnectionsActive, 1)

		// Trigger connection accepted callback
		s.callbacks.TriggerAsync(&CallbackEvent{
			Type:         CallbackTypeConnectionAccepted,
			ConnectionID: connID,
			PeerAddr:     peerAddr,
			Context:      s.ctx,
		})

		s.log("New connection from %s", peerAddr.String())
	}

	conn.UpdateActivity()

	// Get or create a stream for this data
	// Find an active stream for this connection, or create a new one
	// Streams in DRAINING/CLOSING/CLOSED states cannot accept new data
	streams := s.streams.GetStreamsByConnection(connID)
	var stream *Stream
	for _, st := range streams {
		if st.IsActive() {
			stream = st
			break
		}
	}
	if stream == nil {
		// No active stream found, create a new one
		var err error
		stream, err = s.createStream(connID)
		if err != nil {
			s.log("Failed to create stream: %v", err)
			return nil, err
		}
	}

	// Enqueue the incoming data
	if !stream.EnqueueIncoming(data) {
		s.log("Failed to enqueue data for stream %d", stream.ID)
	}

	// Trigger stream data callback
	s.callbacks.TriggerAsync(&CallbackEvent{
		Type:         CallbackTypeStreamData,
		ConnectionID: connID,
		StreamID:     stream.ID,
		Data:         data,
		Context:      s.ctx,
	})

	// Check if stream has outgoing data to return
	if responseData, ok := stream.DequeueOutgoing(); ok {
		atomic.AddUint64(&s.stats.BytesToClients, uint64(len(responseData)))
		atomic.AddUint64(&s.stats.ResponsesSent, 1)
		return responseData, nil
	}

	// Stream exists but no data to return yet
	// Return empty slice to send SUCCESS with empty response
	// This tells the client to continue polling (vs NXDOMAIN which means stop)
	return []byte{}, nil
}

// createStream creates a new stream for a connection
func (s *Server) createStream(connID string) (*Stream, error) {
	// Create the stream
	streamConfig := DefaultStreamConfig()
	streamConfig.BufferSize = s.config.BufferSize

	stream, err := s.streams.CreateStream(connID, streamConfig)
	if err != nil {
		return nil, err
	}

	atomic.AddUint64(&s.stats.StreamsOpened, 1)

	// Increment connection stream count
	if conn := s.connections.Get(connID); conn != nil {
		conn.IncrementStreams()
	}

	// Create upstream connection
	upstreamConn, err := s.upstream.Connect(s.ctx, stream.ID, connID)
	if err != nil {
		s.log("Failed to connect upstream: %v", err)
		stream.Close()
		return nil, err
	}

	// Activate stream with upstream connection
	if !stream.Activate(upstreamConn) {
		upstreamConn.Close()
		stream.Close()
		return nil, fmt.Errorf("failed to activate stream")
	}

	// Set up stream close handler
	stream.SetOnClose(func(st *Stream) {
		s.handleStreamClosed(st)
	})

	// Trigger stream opened callback
	s.callbacks.TriggerAsync(&CallbackEvent{
		Type:         CallbackTypeStreamOpened,
		ConnectionID: connID,
		StreamID:     stream.ID,
		Context:      s.ctx,
	})

	// Trigger upstream connected callback
	s.callbacks.TriggerAsync(&CallbackEvent{
		Type:         CallbackTypeUpstreamConnected,
		ConnectionID: connID,
		StreamID:     stream.ID,
		UpstreamAddr: upstreamConn.RemoteAddr(),
		Context:      s.ctx,
	})

	s.log("Created stream %d for connection %s", stream.ID, connID)

	// Start I/O copier for this stream
	s.wg.Add(1)
	go s.runIOCopier(stream)

	return stream, nil
}

// runIOCopier runs the I/O copier for a stream
func (s *Server) runIOCopier(stream *Stream) {
	defer s.wg.Done()

	copier := NewIOCopier(stream, nil)
	copier.Start()

	// Wait for copier to finish or context cancellation
	select {
	case <-copier.Done():
	case <-s.ctx.Done():
		copier.Stop()
	}

	// Check for errors
	select {
	case err := <-copier.Errors():
		if err != nil {
			s.log("IO copier error for stream %d: %v", stream.ID, err)
		}
	default:
	}

	// Start draining instead of closing immediately to allow client to poll pending data
	if !stream.IsClosed() {
		if stream.StartDraining() {
			s.log("Stream %d entering draining state", stream.ID)
			// Start a goroutine to close the stream after drain timeout
			s.wg.Add(1)
			go s.drainStream(stream)
		} else {
			// If draining failed (already closed), just close
			stream.Close()
		}
	}
}

// drainStream waits for the stream to drain or timeout, then closes it
func (s *Server) drainStream(stream *Stream) {
	defer s.wg.Done()

	// Poll interval for checking drain status
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-s.ctx.Done():
			stream.Close()
			return
		case <-ticker.C:
			// Only close when draining timeout has expired.
			// Don't close early based on empty queue - there's a race condition
			// where the client might poll and dequeue data before we check,
			// causing premature closure before the client receives the response.
			if stream.IsDrainingExpired() {
				s.log("Stream %d finished draining, closing", stream.ID)
				stream.Close()
				return
			}
		}
	}
}

// handleStreamClosed handles stream closure
func (s *Server) handleStreamClosed(stream *Stream) {
	atomic.AddUint64(&s.stats.StreamsClosed, 1)

	// Decrement connection stream count
	if conn := s.connections.Get(stream.ConnectionID); conn != nil {
		conn.DecrementStreams()
	}

	// Remove upstream connection
	s.upstream.Remove(stream.ID)

	// Trigger callbacks
	s.callbacks.TriggerAsync(&CallbackEvent{
		Type:         CallbackTypeStreamClosed,
		ConnectionID: stream.ConnectionID,
		StreamID:     stream.ID,
		Context:      s.ctx,
	})

	s.callbacks.TriggerAsync(&CallbackEvent{
		Type:         CallbackTypeUpstreamDisconnected,
		ConnectionID: stream.ConnectionID,
		StreamID:     stream.ID,
		Context:      s.ctx,
	})

	s.log("Stream %d closed for connection %s", stream.ID, stream.ConnectionID)
}

// handleError handles errors from the server loop
func (s *Server) handleError(err error) {
	atomic.AddUint64(&s.stats.Errors, 1)
	s.log("Server error: %v", err)

	s.callbacks.TriggerAsync(&CallbackEvent{
		Type:    CallbackTypeError,
		Error:   err,
		Context: s.ctx,
	})
}

// updateActivity updates the last activity timestamp
func (s *Server) updateActivity() {
	s.mu.Lock()
	s.stats.LastActivityAt = time.Now()
	s.mu.Unlock()
}

// RegisterCallback registers a callback handler
func (s *Server) RegisterCallback(callbackType CallbackType, handler CallbackHandler) {
	s.callbacks.Register(callbackType, handler)
}

// SetCallbacks sets all callback handlers from a ServerCallbacks struct
func (s *Server) SetCallbacks(callbacks *ServerCallbacks) {
	if callbacks == nil {
		return
	}
	s.callbacks = callbacks.ToRegistry()
}

// Stats returns a copy of the server statistics
func (s *Server) Stats() ServerStats {
	// Use atomic operations to read stats since they're updated atomically
	stats := ServerStats{
		StartedAt:           s.stats.StartedAt, // Set at start, not modified concurrently
		QueriesReceived:     atomic.LoadUint64(&s.stats.QueriesReceived),
		ResponsesSent:       atomic.LoadUint64(&s.stats.ResponsesSent),
		BytesFromClients:    atomic.LoadUint64(&s.stats.BytesFromClients),
		BytesToClients:      atomic.LoadUint64(&s.stats.BytesToClients),
		ConnectionsAccepted: atomic.LoadUint64(&s.stats.ConnectionsAccepted),
		ConnectionsActive:   uint64(s.connections.Count()),
		StreamsOpened:       atomic.LoadUint64(&s.stats.StreamsOpened),
		StreamsClosed:       atomic.LoadUint64(&s.stats.StreamsClosed),
		Errors:              atomic.LoadUint64(&s.stats.Errors),
	}
	return stats
}

// Config returns a copy of the server configuration
func (s *Server) Config() *Config {
	return s.config.Clone()
}

// Addr returns the server listen address
func (s *Server) Addr() net.Addr {
	if s.serverLoop != nil {
		return s.serverLoop.Addr()
	}
	return nil
}

// IsRunning returns true if the server is running
func (s *Server) IsRunning() bool {
	state := s.State()
	return state == ServerStateStarting || state == ServerStateRunning
}

// WaitForShutdown waits for the server to shut down
func (s *Server) WaitForShutdown() {
	s.wg.Wait()
}

// Context returns the server context
func (s *Server) Context() context.Context {
	return s.ctx
}

// log logs a message if logging is enabled
func (s *Server) log(format string, args ...interface{}) {
	if s.logger != nil {
		s.logger.Printf("[dns-go-server] "+format, args...)
	}
}

// generateConnectionID generates a connection ID from a peer address
func generateConnectionID(addr *net.UDPAddr) string {
	// In a real implementation, this would be derived from the QUIC connection ID
	// For now, we use address-based identification
	return fmt.Sprintf("%s:%d", addr.IP.String(), addr.Port)
}

// generateRandomConnectionID generates a random connection ID
func generateRandomConnectionID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
