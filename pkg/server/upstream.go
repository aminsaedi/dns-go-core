package server

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// UpstreamConnection represents a TCP connection to an upstream service.
// It manages the lifecycle and I/O operations for forwarding data.
type UpstreamConnection struct {
	// conn is the underlying TCP connection
	conn net.Conn

	// targetAddr is the address of the upstream service
	targetAddr *net.TCPAddr

	// streamID is the ID of the associated stream
	streamID int64

	// connectionID is the ID of the parent connection
	connectionID string

	// state tracks the connection state
	state int32

	// bytesRead tracks bytes read from upstream
	bytesRead uint64

	// bytesWritten tracks bytes written to upstream
	bytesWritten uint64

	// createdAt is when the connection was established
	createdAt time.Time

	// lastActivity is the time of the last I/O activity
	lastActivity int64

	// ctx is the connection context
	ctx    context.Context
	cancel context.CancelFunc

	// mu protects the connection state
	mu sync.RWMutex

	// closed indicates if connection has been closed
	closed bool

	// closeOnce ensures close is called only once
	closeOnce sync.Once

	// readTimeout for read operations
	readTimeout time.Duration

	// writeTimeout for write operations
	writeTimeout time.Duration
}

// UpstreamConnectionState represents the connection state
type UpstreamConnectionState int32

const (
	UpstreamStateConnecting UpstreamConnectionState = iota
	UpstreamStateConnected
	UpstreamStateClosing
	UpstreamStateClosed
)

// String returns the string representation
func (s UpstreamConnectionState) String() string {
	switch s {
	case UpstreamStateConnecting:
		return "connecting"
	case UpstreamStateConnected:
		return "connected"
	case UpstreamStateClosing:
		return "closing"
	case UpstreamStateClosed:
		return "closed"
	default:
		return "unknown"
	}
}

// UpstreamConfig holds configuration for upstream connections
type UpstreamConfig struct {
	// TargetAddress is the address to connect to
	TargetAddress string

	// ConnectTimeout is the timeout for establishing the connection
	ConnectTimeout time.Duration

	// ReadTimeout is the timeout for read operations
	ReadTimeout time.Duration

	// WriteTimeout is the timeout for write operations
	WriteTimeout time.Duration

	// KeepAlive enables TCP keep-alive
	KeepAlive bool

	// KeepAliveInterval is the keep-alive probe interval
	KeepAliveInterval time.Duration
}

// DefaultUpstreamConfig returns default upstream configuration
func DefaultUpstreamConfig() *UpstreamConfig {
	return &UpstreamConfig{
		ConnectTimeout:    10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		KeepAlive:         true,
		KeepAliveInterval: 30 * time.Second,
	}
}

// NewUpstreamConnection creates a new upstream connection
func NewUpstreamConnection(streamID int64, connectionID string, config *UpstreamConfig) (*UpstreamConnection, error) {
	if config == nil {
		config = DefaultUpstreamConfig()
	}

	targetAddr, err := net.ResolveTCPAddr("tcp", config.TargetAddress)
	if err != nil {
		return nil, errors.Join(ErrUpstreamFailed, err)
	}

	ctx, cancel := context.WithCancel(context.Background())

	return &UpstreamConnection{
		targetAddr:   targetAddr,
		streamID:     streamID,
		connectionID: connectionID,
		state:        int32(UpstreamStateConnecting),
		createdAt:    time.Now(),
		lastActivity: time.Now().UnixNano(),
		ctx:          ctx,
		cancel:       cancel,
		readTimeout:  config.ReadTimeout,
		writeTimeout: config.WriteTimeout,
	}, nil
}

// Connect establishes the TCP connection to the upstream service
func (u *UpstreamConnection) Connect(ctx context.Context, config *UpstreamConfig) error {
	if config == nil {
		config = DefaultUpstreamConfig()
	}

	// Create dialer with timeout
	dialer := &net.Dialer{
		Timeout: config.ConnectTimeout,
	}

	// Connect
	conn, err := dialer.DialContext(ctx, "tcp", u.targetAddr.String())
	if err != nil {
		atomic.StoreInt32(&u.state, int32(UpstreamStateClosed))
		return errors.Join(ErrUpstreamFailed, err)
	}

	// Configure TCP options
	if tcpConn, ok := conn.(*net.TCPConn); ok {
		if config.KeepAlive {
			tcpConn.SetKeepAlive(true)
			tcpConn.SetKeepAlivePeriod(config.KeepAliveInterval)
		}
		tcpConn.SetNoDelay(true)
	}

	u.mu.Lock()
	u.conn = conn
	u.mu.Unlock()

	atomic.StoreInt32(&u.state, int32(UpstreamStateConnected))
	u.updateActivity()

	return nil
}

// Read reads data from the upstream connection
func (u *UpstreamConnection) Read(p []byte) (int, error) {
	u.mu.RLock()
	conn := u.conn
	u.mu.RUnlock()

	if conn == nil {
		return 0, ErrStreamClosed
	}

	// Set read deadline
	if u.readTimeout > 0 {
		conn.SetReadDeadline(time.Now().Add(u.readTimeout))
	}

	n, err := conn.Read(p)
	if n > 0 {
		atomic.AddUint64(&u.bytesRead, uint64(n))
		u.updateActivity()
	}

	return n, err
}

// Write writes data to the upstream connection
func (u *UpstreamConnection) Write(p []byte) (int, error) {
	u.mu.RLock()
	conn := u.conn
	u.mu.RUnlock()

	if conn == nil {
		return 0, ErrStreamClosed
	}

	// Set write deadline
	if u.writeTimeout > 0 {
		conn.SetWriteDeadline(time.Now().Add(u.writeTimeout))
	}

	n, err := conn.Write(p)
	if n > 0 {
		atomic.AddUint64(&u.bytesWritten, uint64(n))
		u.updateActivity()
	}

	return n, err
}

// Close closes the upstream connection
func (u *UpstreamConnection) Close() error {
	var closeErr error
	u.closeOnce.Do(func() {
		atomic.StoreInt32(&u.state, int32(UpstreamStateClosing))
		u.cancel()

		u.mu.Lock()
		if u.conn != nil {
			closeErr = u.conn.Close()
		}
		u.closed = true
		u.mu.Unlock()

		atomic.StoreInt32(&u.state, int32(UpstreamStateClosed))
	})
	return closeErr
}

// IsClosed returns true if the connection is closed
func (u *UpstreamConnection) IsClosed() bool {
	state := UpstreamConnectionState(atomic.LoadInt32(&u.state))
	return state == UpstreamStateClosed || state == UpstreamStateClosing
}

// State returns the current connection state
func (u *UpstreamConnection) State() UpstreamConnectionState {
	return UpstreamConnectionState(atomic.LoadInt32(&u.state))
}

// LocalAddr returns the local address
func (u *UpstreamConnection) LocalAddr() net.Addr {
	u.mu.RLock()
	defer u.mu.RUnlock()
	if u.conn != nil {
		return u.conn.LocalAddr()
	}
	return nil
}

// RemoteAddr returns the remote address
func (u *UpstreamConnection) RemoteAddr() net.Addr {
	return u.targetAddr
}

// StreamID returns the associated stream ID
func (u *UpstreamConnection) StreamID() int64 {
	return u.streamID
}

// ConnectionID returns the parent connection ID
func (u *UpstreamConnection) ConnectionID() string {
	return u.connectionID
}

// updateActivity updates the last activity timestamp
func (u *UpstreamConnection) updateActivity() {
	atomic.StoreInt64(&u.lastActivity, time.Now().UnixNano())
}

// LastActivity returns the time of the last activity
func (u *UpstreamConnection) LastActivity() time.Time {
	return time.Unix(0, atomic.LoadInt64(&u.lastActivity))
}

// IdleDuration returns how long the connection has been idle
func (u *UpstreamConnection) IdleDuration() time.Duration {
	return time.Since(u.LastActivity())
}

// Stats returns connection statistics
func (u *UpstreamConnection) Stats() UpstreamStats {
	return UpstreamStats{
		StreamID:     u.streamID,
		ConnectionID: u.connectionID,
		TargetAddr:   u.targetAddr.String(),
		State:        u.State(),
		BytesRead:    atomic.LoadUint64(&u.bytesRead),
		BytesWritten: atomic.LoadUint64(&u.bytesWritten),
		CreatedAt:    u.createdAt,
		LastActivity: u.LastActivity(),
	}
}

// UpstreamStats holds statistics for an upstream connection
type UpstreamStats struct {
	StreamID     int64
	ConnectionID string
	TargetAddr   string
	State        UpstreamConnectionState
	BytesRead    uint64
	BytesWritten uint64
	CreatedAt    time.Time
	LastActivity time.Time
}

// UpstreamManager manages upstream TCP connections
type UpstreamManager struct {
	// targetAddr is the default target address
	targetAddr string

	// config holds the upstream configuration
	config *UpstreamConfig

	// connections holds active upstream connections
	connections map[int64]*UpstreamConnection

	// mu protects the connections map
	mu sync.RWMutex

	// closed indicates if the manager is closed
	closed bool

	// stats tracks overall statistics
	stats UpstreamManagerStats
}

// UpstreamManagerStats holds statistics for the manager
type UpstreamManagerStats struct {
	TotalConnections  uint64
	ActiveConnections uint64
	ClosedConnections uint64
	TotalBytesRead    uint64
	TotalBytesWritten uint64
	ConnectFailures   uint64
}

// NewUpstreamManager creates a new upstream manager
func NewUpstreamManager(targetAddr string, config *UpstreamConfig) *UpstreamManager {
	if config == nil {
		config = DefaultUpstreamConfig()
	}
	config.TargetAddress = targetAddr

	return &UpstreamManager{
		targetAddr:  targetAddr,
		config:      config,
		connections: make(map[int64]*UpstreamConnection),
	}
}

// Connect creates and establishes a new upstream connection
func (m *UpstreamManager) Connect(ctx context.Context, streamID int64, connectionID string) (*UpstreamConnection, error) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, ErrServerClosed
	}
	m.mu.Unlock()

	// Create the connection
	conn, err := NewUpstreamConnection(streamID, connectionID, m.config)
	if err != nil {
		m.mu.Lock()
		m.stats.ConnectFailures++
		m.mu.Unlock()
		return nil, err
	}

	// Establish the connection
	if err := conn.Connect(ctx, m.config); err != nil {
		m.mu.Lock()
		m.stats.ConnectFailures++
		m.mu.Unlock()
		return nil, err
	}

	// Register the connection
	m.mu.Lock()
	m.connections[streamID] = conn
	m.stats.TotalConnections++
	m.stats.ActiveConnections++
	m.mu.Unlock()

	return conn, nil
}

// Get returns an upstream connection by stream ID
func (m *UpstreamManager) Get(streamID int64) *UpstreamConnection {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.connections[streamID]
}

// Remove removes an upstream connection
func (m *UpstreamManager) Remove(streamID int64) {
	m.mu.Lock()
	conn, ok := m.connections[streamID]
	if ok {
		delete(m.connections, streamID)
		m.stats.ActiveConnections--
		m.stats.ClosedConnections++
		if conn != nil {
			stats := conn.Stats()
			m.stats.TotalBytesRead += stats.BytesRead
			m.stats.TotalBytesWritten += stats.BytesWritten
		}
	}
	m.mu.Unlock()

	if ok && conn != nil {
		conn.Close()
	}
}

// CloseAll closes all upstream connections
func (m *UpstreamManager) CloseAll() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true

	conns := make([]*UpstreamConnection, 0, len(m.connections))
	for _, c := range m.connections {
		conns = append(conns, c)
	}
	m.connections = make(map[int64]*UpstreamConnection)
	m.mu.Unlock()

	for _, c := range conns {
		c.Close()
	}
}

// Stats returns the manager statistics
func (m *UpstreamManager) Stats() UpstreamManagerStats {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.stats
}

// Count returns the number of active connections
func (m *UpstreamManager) Count() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.connections)
}

// IOCopier handles bidirectional data copying between a stream and upstream connection
type IOCopier struct {
	// stream is the server stream (QUIC/DNS side)
	stream *Stream

	// config holds copier configuration
	config *IOCopierConfig

	// ctx is the copier context
	ctx    context.Context
	cancel context.CancelFunc

	// wg waits for copy goroutines
	wg sync.WaitGroup

	// done channel signals completion
	done chan struct{}

	// bytesCopiedUp tracks bytes from upstream to client
	bytesCopiedUp uint64

	// bytesCopiedDown tracks bytes from client to upstream
	bytesCopiedDown uint64

	// errors tracks copy errors
	errors chan error
}

// IOCopierConfig holds configuration for the I/O copier
type IOCopierConfig struct {
	// BufferSize is the copy buffer size
	BufferSize int

	// FlushInterval is how often to flush pending data
	FlushInterval time.Duration
}

// DefaultIOCopierConfig returns default copier configuration
func DefaultIOCopierConfig() *IOCopierConfig {
	return &IOCopierConfig{
		// BufferSize must be small enough to fit in a single DNS response.
		// EDNS0 size is 1232 bytes, minus DNS headers/question/TXT overhead (~200 bytes).
		// Using 900 bytes to leave room for DNS packet structure.
		BufferSize:    900,
		FlushInterval: 10 * time.Millisecond,
	}
}

// NewIOCopier creates a new I/O copier for bidirectional data transfer
func NewIOCopier(stream *Stream, config *IOCopierConfig) *IOCopier {
	if config == nil {
		config = DefaultIOCopierConfig()
	}

	ctx, cancel := context.WithCancel(stream.Context())

	return &IOCopier{
		stream: stream,
		config: config,
		ctx:    ctx,
		cancel: cancel,
		done:   make(chan struct{}),
		errors: make(chan error, 2),
	}
}

// Start starts the bidirectional copy
func (c *IOCopier) Start() {
	// Copy from upstream to client (server -> client via DNS response)
	c.wg.Add(1)
	go c.copyUpstreamToClient()

	// Copy from client to upstream (client -> server via DNS query)
	c.wg.Add(1)
	go c.copyClientToUpstream()

	// Wait for completion in background
	go func() {
		c.wg.Wait()
		close(c.done)
	}()
}

// copyUpstreamToClient copies data from upstream TCP to the client via DNS
func (c *IOCopier) copyUpstreamToClient() {
	defer c.wg.Done()
	defer c.cancel() // Cancel context when upstream read finishes to stop client-to-upstream copy

	buf := make([]byte, c.config.BufferSize)

	for {
		select {
		case <-c.ctx.Done():
			return
		default:
		}

		// Read from upstream
		n, err := c.stream.Upstream.Read(buf)
		if n > 0 {
			atomic.AddUint64(&c.bytesCopiedUp, uint64(n))
			// Queue data to send to client
			c.stream.EnqueueOutgoing(buf[:n])
		}
		if err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) {
				select {
				case c.errors <- err:
				default:
				}
			}
			return
		}
	}
}

// copyClientToUpstream copies data from client DNS queries to upstream TCP
func (c *IOCopier) copyClientToUpstream() {
	defer c.wg.Done()

	for {
		select {
		case <-c.ctx.Done():
			return
		default:
		}

		// Get data from incoming queue
		data, ok := c.stream.DequeueIncomingWait(c.ctx)
		if !ok {
			return
		}

		if len(data) > 0 {
			// Write all data to upstream, handling partial writes
			written := 0
			for written < len(data) {
				n, err := c.stream.WriteToUpstream(data[written:])
				if err != nil {
					if !errors.Is(err, net.ErrClosed) {
						select {
						case c.errors <- err:
						default:
						}
					}
					return
				}
				if n == 0 {
					// No progress made, exit to avoid infinite loop
					return
				}
				written += n
			}
			atomic.AddUint64(&c.bytesCopiedDown, uint64(written))
		}
	}
}

// Stop stops the I/O copier
func (c *IOCopier) Stop() {
	c.cancel()
}

// Wait waits for the copier to finish
func (c *IOCopier) Wait() {
	<-c.done
}

// Done returns a channel that's closed when copying is done
func (c *IOCopier) Done() <-chan struct{} {
	return c.done
}

// Errors returns the error channel
func (c *IOCopier) Errors() <-chan error {
	return c.errors
}

// Stats returns copier statistics
func (c *IOCopier) Stats() IOCopierStats {
	return IOCopierStats{
		BytesCopiedUp:   atomic.LoadUint64(&c.bytesCopiedUp),
		BytesCopiedDown: atomic.LoadUint64(&c.bytesCopiedDown),
	}
}

// IOCopierStats holds statistics for the I/O copier
type IOCopierStats struct {
	BytesCopiedUp   uint64
	BytesCopiedDown uint64
}
