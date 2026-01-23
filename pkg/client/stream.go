package client

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// StreamState represents the current state of a stream
type StreamState int32

const (
	// StreamStateNew indicates a newly created stream
	StreamStateNew StreamState = iota
	// StreamStateActive indicates an active, tunneling stream
	StreamStateActive
	// StreamStateClosing indicates a stream that is being closed
	StreamStateClosing
	// StreamStateClosed indicates a fully closed stream
	StreamStateClosed
)

// String returns the string representation of the stream state
func (s StreamState) String() string {
	switch s {
	case StreamStateNew:
		return "new"
	case StreamStateActive:
		return "active"
	case StreamStateClosing:
		return "closing"
	case StreamStateClosed:
		return "closed"
	default:
		return "unknown"
	}
}

// Stream represents a TCP connection being tunneled through QUIC
type Stream struct {
	// ID is the unique stream identifier (assigned by QUIC)
	ID int64

	// LocalID is a local identifier for tracking
	LocalID uint64

	// TCPConn is the local TCP connection from the client
	TCPConn net.Conn

	// state is the current stream state (atomic)
	state int32

	// createdAt is when the stream was created
	createdAt time.Time

	// lastActivity is the time of the last activity
	lastActivity int64 // Unix nano, atomic

	// bytesReceived is the number of bytes received from the server
	bytesReceived uint64

	// bytesSent is the number of bytes sent to the server
	bytesSent uint64

	// ctx is the stream context for cancellation
	ctx    context.Context
	cancel context.CancelFunc

	// mu protects non-atomic fields
	mu sync.RWMutex

	// readBuffer is a buffer for reading from TCP
	readBuffer []byte

	// writeBuffer is a buffer for writing to TCP
	writeBuffer []byte

	// closed indicates if the stream has been closed
	closed bool

	// closeOnce ensures close is called only once
	closeOnce sync.Once

	// onClose is called when the stream is closed
	onClose func(*Stream)
}

// StreamConfig holds configuration for stream creation
type StreamConfig struct {
	// BufferSize is the size of read/write buffers
	BufferSize int

	// ReadTimeout is the timeout for TCP read operations
	ReadTimeout time.Duration

	// WriteTimeout is the timeout for TCP write operations
	WriteTimeout time.Duration
}

// DefaultStreamConfig returns default stream configuration
func DefaultStreamConfig() *StreamConfig {
	return &StreamConfig{
		BufferSize:   32 * 1024, // 32KB
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 30 * time.Second,
	}
}

// NewStream creates a new stream for a TCP connection
func NewStream(tcpConn net.Conn, config *StreamConfig) *Stream {
	if config == nil {
		config = DefaultStreamConfig()
	}

	ctx, cancel := context.WithCancel(context.Background())

	return &Stream{
		ID:           -1, // Will be assigned when activated
		LocalID:      0,
		TCPConn:      tcpConn,
		state:        int32(StreamStateNew),
		createdAt:    time.Now(),
		lastActivity: time.Now().UnixNano(),
		ctx:          ctx,
		cancel:       cancel,
		readBuffer:   make([]byte, config.BufferSize),
		writeBuffer:  make([]byte, config.BufferSize),
	}
}

// State returns the current stream state
func (s *Stream) State() StreamState {
	return StreamState(atomic.LoadInt32(&s.state))
}

// SetState sets the stream state
func (s *Stream) SetState(state StreamState) {
	atomic.StoreInt32(&s.state, int32(state))
}

// CompareAndSwapState atomically updates state if it matches expected
func (s *Stream) CompareAndSwapState(expected, new StreamState) bool {
	return atomic.CompareAndSwapInt32(&s.state, int32(expected), int32(new))
}

// Activate marks the stream as active with the given stream ID
func (s *Stream) Activate(streamID int64) bool {
	if !s.CompareAndSwapState(StreamStateNew, StreamStateActive) {
		return false
	}
	s.mu.Lock()
	s.ID = streamID
	s.mu.Unlock()
	s.updateActivity()
	return true
}

// IsActive returns true if the stream is active
func (s *Stream) IsActive() bool {
	return s.State() == StreamStateActive
}

// IsClosed returns true if the stream is closed
func (s *Stream) IsClosed() bool {
	state := s.State()
	return state == StreamStateClosed || state == StreamStateClosing
}

// Context returns the stream context
func (s *Stream) Context() context.Context {
	return s.ctx
}

// Close closes the stream and associated TCP connection
func (s *Stream) Close() error {
	var closeErr error
	s.closeOnce.Do(func() {
		// Transition to closing state
		s.SetState(StreamStateClosing)

		// Cancel the context
		s.cancel()

		// Close the TCP connection
		if s.TCPConn != nil {
			closeErr = s.TCPConn.Close()
		}

		// Mark as closed
		s.SetState(StreamStateClosed)

		s.mu.Lock()
		s.closed = true
		onClose := s.onClose
		s.mu.Unlock()

		// Call the close callback if set
		if onClose != nil {
			onClose(s)
		}
	})
	return closeErr
}

// SetOnClose sets a callback to be called when the stream is closed
func (s *Stream) SetOnClose(callback func(*Stream)) {
	s.mu.Lock()
	s.onClose = callback
	s.mu.Unlock()
}

// Read reads data from the TCP connection
func (s *Stream) Read(p []byte) (int, error) {
	if s.IsClosed() {
		return 0, io.EOF
	}

	s.updateActivity()
	n, err := s.TCPConn.Read(p)
	if n > 0 {
		atomic.AddUint64(&s.bytesReceived, uint64(n))
	}
	return n, err
}

// Write writes data to the TCP connection
func (s *Stream) Write(p []byte) (int, error) {
	if s.IsClosed() {
		return 0, io.ErrClosedPipe
	}

	s.updateActivity()
	n, err := s.TCPConn.Write(p)
	if n > 0 {
		atomic.AddUint64(&s.bytesSent, uint64(n))
	}
	return n, err
}

// ReadFromTCP reads data from the TCP connection into the read buffer
func (s *Stream) ReadFromTCP() ([]byte, int, error) {
	if s.IsClosed() {
		return nil, 0, io.EOF
	}

	s.mu.Lock()
	buf := s.readBuffer
	s.mu.Unlock()

	n, err := s.TCPConn.Read(buf)
	if n > 0 {
		s.updateActivity()
		atomic.AddUint64(&s.bytesReceived, uint64(n))
		return buf[:n], n, err
	}
	return nil, 0, err
}

// WriteToTCP writes data to the TCP connection, handling partial writes
func (s *Stream) WriteToTCP(data []byte) (int, error) {
	if s.IsClosed() {
		return 0, io.ErrClosedPipe
	}

	s.updateActivity()

	// Handle partial writes by looping until all data is written
	written := 0
	for written < len(data) {
		n, err := s.TCPConn.Write(data[written:])
		if n > 0 {
			atomic.AddUint64(&s.bytesSent, uint64(n))
			written += n
		}
		if err != nil {
			return written, err
		}
		if n == 0 {
			// No progress made, avoid infinite loop
			break
		}
	}
	return written, nil
}

// updateActivity updates the last activity timestamp
func (s *Stream) updateActivity() {
	atomic.StoreInt64(&s.lastActivity, time.Now().UnixNano())
}

// LastActivity returns the time of the last activity
func (s *Stream) LastActivity() time.Time {
	return time.Unix(0, atomic.LoadInt64(&s.lastActivity))
}

// IdleDuration returns how long the stream has been idle
func (s *Stream) IdleDuration() time.Duration {
	return time.Since(s.LastActivity())
}

// Age returns the age of the stream
func (s *Stream) Age() time.Duration {
	return time.Since(s.createdAt)
}

// Stats returns stream statistics
func (s *Stream) Stats() StreamStats {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return StreamStats{
		ID:            s.ID,
		LocalID:       s.LocalID,
		State:         s.State(),
		CreatedAt:     s.createdAt,
		LastActivity:  s.LastActivity(),
		BytesReceived: atomic.LoadUint64(&s.bytesReceived),
		BytesSent:     atomic.LoadUint64(&s.bytesSent),
	}
}

// StreamStats holds statistics for a stream
type StreamStats struct {
	ID            int64
	LocalID       uint64
	State         StreamState
	CreatedAt     time.Time
	LastActivity  time.Time
	BytesReceived uint64
	BytesSent     uint64
}

// RemoteAddr returns the remote address of the TCP connection
func (s *Stream) RemoteAddr() net.Addr {
	if s.TCPConn != nil {
		return s.TCPConn.RemoteAddr()
	}
	return nil
}

// LocalAddr returns the local address of the TCP connection
func (s *Stream) LocalAddr() net.Addr {
	if s.TCPConn != nil {
		return s.TCPConn.LocalAddr()
	}
	return nil
}

// StreamManager manages multiple streams
type StreamManager struct {
	// streams holds active streams indexed by stream ID
	streams map[int64]*Stream

	// pendingStreams holds streams waiting to be activated
	pendingStreams map[uint64]*Stream

	// localIDCounter generates local IDs for new streams
	localIDCounter uint64

	// maxStreams is the maximum number of concurrent streams
	maxStreams int

	// mu protects all fields
	mu sync.RWMutex

	// closed indicates if the manager is closed
	closed bool

	// onStreamClosed is called when a stream is closed
	onStreamClosed func(*Stream)

	// stats tracks stream statistics
	stats StreamManagerStats
}

// StreamManagerStats holds statistics for the stream manager
type StreamManagerStats struct {
	TotalStreams   uint64
	ActiveStreams  uint64
	ClosedStreams  uint64
	TotalBytesSent uint64
	TotalBytesRecv uint64
}

// NewStreamManager creates a new stream manager
func NewStreamManager(maxStreams int) *StreamManager {
	if maxStreams <= 0 {
		maxStreams = 100
	}

	return &StreamManager{
		streams:        make(map[int64]*Stream),
		pendingStreams: make(map[uint64]*Stream),
		maxStreams:     maxStreams,
	}
}

// SetOnStreamClosed sets a callback for when streams are closed
func (m *StreamManager) SetOnStreamClosed(callback func(*Stream)) {
	m.mu.Lock()
	m.onStreamClosed = callback
	m.mu.Unlock()
}

// AddPendingStream adds a new pending stream and returns its local ID
func (m *StreamManager) AddPendingStream(tcpConn net.Conn, config *StreamConfig) (*Stream, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.closed {
		return nil, ErrClientClosed
	}

	totalActive := len(m.streams) + len(m.pendingStreams)
	if totalActive >= m.maxStreams {
		return nil, errors.New("maximum streams reached")
	}

	stream := NewStream(tcpConn, config)

	m.localIDCounter++
	stream.LocalID = m.localIDCounter

	// Set up close callback
	stream.SetOnClose(func(s *Stream) {
		m.removeStream(s)
	})

	m.pendingStreams[stream.LocalID] = stream
	m.stats.TotalStreams++

	return stream, nil
}

// ActivateStream activates a pending stream with the given QUIC stream ID
func (m *StreamManager) ActivateStream(localID uint64, streamID int64) (*Stream, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	stream, ok := m.pendingStreams[localID]
	if !ok {
		return nil, errors.New("stream not found")
	}

	if !stream.Activate(streamID) {
		return nil, errors.New("stream activation failed")
	}

	delete(m.pendingStreams, localID)
	m.streams[streamID] = stream
	m.stats.ActiveStreams++

	return stream, nil
}

// GetStream returns a stream by its QUIC stream ID
func (m *StreamManager) GetStream(streamID int64) *Stream {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.streams[streamID]
}

// GetPendingStream returns a pending stream by its local ID
func (m *StreamManager) GetPendingStream(localID uint64) *Stream {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.pendingStreams[localID]
}

// RemoveStream removes a stream by its QUIC stream ID
func (m *StreamManager) RemoveStream(streamID int64) {
	m.mu.Lock()
	stream, ok := m.streams[streamID]
	if ok {
		delete(m.streams, streamID)
		m.stats.ActiveStreams--
		m.stats.ClosedStreams++

		stats := stream.Stats()
		m.stats.TotalBytesSent += stats.BytesSent
		m.stats.TotalBytesRecv += stats.BytesReceived
	}
	callback := m.onStreamClosed
	m.mu.Unlock()

	if ok && callback != nil {
		callback(stream)
	}
}

// removeStream is called by stream close callback
func (m *StreamManager) removeStream(stream *Stream) {
	m.mu.Lock()
	defer m.mu.Unlock()

	// Remove from active streams
	if _, ok := m.streams[stream.ID]; ok {
		delete(m.streams, stream.ID)
		m.stats.ActiveStreams--
		m.stats.ClosedStreams++

		stats := stream.Stats()
		m.stats.TotalBytesSent += stats.BytesSent
		m.stats.TotalBytesRecv += stats.BytesReceived
	}

	// Remove from pending streams
	delete(m.pendingStreams, stream.LocalID)
}

// GetAllStreams returns all active streams
func (m *StreamManager) GetAllStreams() []*Stream {
	m.mu.RLock()
	defer m.mu.RUnlock()

	streams := make([]*Stream, 0, len(m.streams))
	for _, s := range m.streams {
		streams = append(streams, s)
	}
	return streams
}

// GetPendingStreams returns all pending streams
func (m *StreamManager) GetPendingStreams() []*Stream {
	m.mu.RLock()
	defer m.mu.RUnlock()

	streams := make([]*Stream, 0, len(m.pendingStreams))
	for _, s := range m.pendingStreams {
		streams = append(streams, s)
	}
	return streams
}

// Count returns the number of active and pending streams
func (m *StreamManager) Count() (active, pending int) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.streams), len(m.pendingStreams)
}

// Stats returns the stream manager statistics
func (m *StreamManager) Stats() StreamManagerStats {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.stats
}

// Close closes all streams and the manager
func (m *StreamManager) Close() error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true

	// Collect all streams to close
	allStreams := make([]*Stream, 0, len(m.streams)+len(m.pendingStreams))
	for _, s := range m.streams {
		allStreams = append(allStreams, s)
	}
	for _, s := range m.pendingStreams {
		allStreams = append(allStreams, s)
	}
	m.mu.Unlock()

	// Close all streams
	var lastErr error
	for _, s := range allStreams {
		if err := s.Close(); err != nil {
			lastErr = err
		}
	}

	return lastErr
}

// IsClosed returns true if the manager is closed
func (m *StreamManager) IsClosed() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.closed
}

// ForEachStream calls the given function for each active stream
func (m *StreamManager) ForEachStream(fn func(*Stream) bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	for _, s := range m.streams {
		if !fn(s) {
			break
		}
	}
}

// FindIdleStreams returns streams that have been idle longer than the given duration
func (m *StreamManager) FindIdleStreams(maxIdle time.Duration) []*Stream {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var idle []*Stream
	for _, s := range m.streams {
		if s.IdleDuration() > maxIdle {
			idle = append(idle, s)
		}
	}
	return idle
}
