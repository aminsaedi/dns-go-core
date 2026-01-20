package server

import (
	"context"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// StreamState represents the current state of a server stream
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
	// StreamStateDraining indicates stream is draining outgoing data before closure
	StreamStateDraining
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
	case StreamStateDraining:
		return "draining"
	default:
		return "unknown"
	}
}

// Stream represents a bidirectional tunnel stream on the server side.
// It bridges data between the QUIC stream (via DNS) and an upstream TCP connection.
type Stream struct {
	// ID is the unique stream identifier (QUIC stream ID)
	ID int64

	// ConnectionID is the ID of the parent connection
	ConnectionID string

	// Upstream is the TCP connection to the upstream service
	Upstream *UpstreamConnection

	// state is the current stream state (atomic)
	state int32

	// createdAt is when the stream was created
	createdAt time.Time

	// lastActivity is the time of the last activity (Unix nano, atomic)
	lastActivity int64

	// bytesFromClient is the number of bytes received from the client (via DNS)
	bytesFromClient uint64

	// bytesToClient is the number of bytes sent to the client (via DNS)
	bytesToClient uint64

	// ctx is the stream context for cancellation
	ctx    context.Context
	cancel context.CancelFunc

	// mu protects non-atomic fields
	mu sync.RWMutex

	// readBuffer for reading from upstream
	readBuffer []byte

	// writeBuffer for writing to upstream
	writeBuffer []byte

	// incomingData channel receives data from DNS queries (client -> server)
	incomingData chan []byte

	// outgoingData channel holds data to send via DNS responses (server -> client)
	outgoingData chan []byte

	// closed indicates if the stream has been closed
	closed bool

	// closeOnce ensures close is called only once
	closeOnce sync.Once

	// onClose is called when the stream is closed
	onClose func(*Stream)

	// bufferSize for the stream
	bufferSize int

	// drainingStarted is when the draining state started
	drainingStarted time.Time

	// drainingTimeout is the maximum time to wait while draining
	drainingTimeout time.Duration
}

// StreamConfig holds configuration for stream creation
type StreamConfig struct {
	// BufferSize is the size of read/write buffers
	BufferSize int

	// IncomingQueueSize is the size of the incoming data queue
	IncomingQueueSize int

	// OutgoingQueueSize is the size of the outgoing data queue
	OutgoingQueueSize int

	// DrainingTimeout is the maximum time to wait while draining outgoing data
	DrainingTimeout time.Duration
}

// DefaultStreamConfig returns default stream configuration
func DefaultStreamConfig() *StreamConfig {
	return &StreamConfig{
		BufferSize:        32 * 1024, // 32KB
		IncomingQueueSize: 100,
		OutgoingQueueSize: 100,
		DrainingTimeout:   5 * time.Second, // Keep stream available for 5s after upstream closes
	}
}

// NewStream creates a new server stream
func NewStream(id int64, connectionID string, config *StreamConfig) *Stream {
	if config == nil {
		config = DefaultStreamConfig()
	}

	ctx, cancel := context.WithCancel(context.Background())

	return &Stream{
		ID:              id,
		ConnectionID:    connectionID,
		state:           int32(StreamStateNew),
		createdAt:       time.Now(),
		lastActivity:    time.Now().UnixNano(),
		ctx:             ctx,
		cancel:          cancel,
		readBuffer:      make([]byte, config.BufferSize),
		writeBuffer:     make([]byte, config.BufferSize),
		incomingData:    make(chan []byte, config.IncomingQueueSize),
		outgoingData:    make(chan []byte, config.OutgoingQueueSize),
		bufferSize:      config.BufferSize,
		drainingTimeout: config.DrainingTimeout,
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

// Activate marks the stream as active with an upstream connection
func (s *Stream) Activate(upstream *UpstreamConnection) bool {
	if !s.CompareAndSwapState(StreamStateNew, StreamStateActive) {
		return false
	}
	s.mu.Lock()
	s.Upstream = upstream
	s.mu.Unlock()
	s.updateActivity()
	return true
}

// IsActive returns true if the stream is active
func (s *Stream) IsActive() bool {
	return s.State() == StreamStateActive
}

// IsDraining returns true if the stream is draining
func (s *Stream) IsDraining() bool {
	return s.State() == StreamStateDraining
}

// IsClosed returns true if the stream is closed (not including draining state)
func (s *Stream) IsClosed() bool {
	state := s.State()
	return state == StreamStateClosed || state == StreamStateClosing
}

// StartDraining transitions the stream to draining state to allow pending data to be consumed.
// It closes the upstream connection but keeps the stream available for polling.
// Returns true if draining was started, false if stream was already closed.
func (s *Stream) StartDraining() bool {
	// Try to transition from Active to Draining
	if !s.CompareAndSwapState(StreamStateActive, StreamStateDraining) {
		// If not active, check if already draining
		if s.State() == StreamStateDraining {
			return true // Already draining
		}
		return false // Already closed
	}

	s.mu.Lock()
	s.drainingStarted = time.Now()
	// Close the upstream connection but keep the stream
	if s.Upstream != nil {
		s.Upstream.Close()
	}
	s.mu.Unlock()

	s.updateActivity()
	return true
}

// IsDrainingExpired returns true if the draining timeout has expired
func (s *Stream) IsDrainingExpired() bool {
	if s.State() != StreamStateDraining {
		return false
	}
	s.mu.RLock()
	started := s.drainingStarted
	timeout := s.drainingTimeout
	s.mu.RUnlock()
	return time.Since(started) > timeout
}

// CanPoll returns true if the stream can be polled for outgoing data
func (s *Stream) CanPoll() bool {
	state := s.State()
	return state == StreamStateActive || state == StreamStateDraining
}

// Context returns the stream context
func (s *Stream) Context() context.Context {
	return s.ctx
}

// Close closes the stream and associated upstream connection
func (s *Stream) Close() error {
	var closeErr error
	s.closeOnce.Do(func() {
		// Transition to closing state
		s.SetState(StreamStateClosing)

		// Cancel the context
		s.cancel()

		// Close channels
		s.mu.Lock()
		if !s.closed {
			s.closed = true
			close(s.incomingData)
			close(s.outgoingData)
		}

		// Close upstream connection
		if s.Upstream != nil {
			closeErr = s.Upstream.Close()
		}

		onClose := s.onClose
		s.mu.Unlock()

		// Mark as closed
		s.SetState(StreamStateClosed)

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

// EnqueueIncoming enqueues data received from the client via DNS
func (s *Stream) EnqueueIncoming(data []byte) bool {
	if s.IsClosed() {
		return false
	}

	s.updateActivity()

	// Make a copy of the data
	dataCopy := make([]byte, len(data))
	copy(dataCopy, data)

	select {
	case s.incomingData <- dataCopy:
		atomic.AddUint64(&s.bytesFromClient, uint64(len(data)))
		return true
	default:
		// Queue full
		return false
	}
}

// DequeueIncoming dequeues data received from the client
func (s *Stream) DequeueIncoming() ([]byte, bool) {
	select {
	case data, ok := <-s.incomingData:
		if ok {
			s.updateActivity()
		}
		return data, ok
	default:
		return nil, false
	}
}

// DequeueIncomingWait dequeues data with a wait
func (s *Stream) DequeueIncomingWait(ctx context.Context) ([]byte, bool) {
	select {
	case data, ok := <-s.incomingData:
		if ok {
			s.updateActivity()
		}
		return data, ok
	case <-ctx.Done():
		return nil, false
	case <-s.ctx.Done():
		return nil, false
	}
}

// EnqueueOutgoing enqueues data to send to the client via DNS
func (s *Stream) EnqueueOutgoing(data []byte) bool {
	if s.IsClosed() {
		return false
	}

	s.updateActivity()

	// Make a copy of the data
	dataCopy := make([]byte, len(data))
	copy(dataCopy, data)

	select {
	case s.outgoingData <- dataCopy:
		atomic.AddUint64(&s.bytesToClient, uint64(len(data)))
		return true
	default:
		// Queue full
		return false
	}
}

// DequeueOutgoing dequeues data to send to the client
func (s *Stream) DequeueOutgoing() ([]byte, bool) {
	select {
	case data, ok := <-s.outgoingData:
		if ok {
			s.updateActivity()
		}
		return data, ok
	default:
		return nil, false
	}
}

// DequeueOutgoingWait dequeues data with a wait and timeout
func (s *Stream) DequeueOutgoingWait(timeout time.Duration) ([]byte, bool) {
	select {
	case data, ok := <-s.outgoingData:
		if ok {
			s.updateActivity()
		}
		return data, ok
	case <-time.After(timeout):
		return nil, false
	case <-s.ctx.Done():
		return nil, false
	}
}

// HasOutgoingData returns true if there is data ready to send
func (s *Stream) HasOutgoingData() bool {
	return len(s.outgoingData) > 0
}

// WriteToUpstream writes data to the upstream TCP connection
func (s *Stream) WriteToUpstream(data []byte) (int, error) {
	s.mu.RLock()
	upstream := s.Upstream
	s.mu.RUnlock()

	if upstream == nil {
		return 0, ErrStreamClosed
	}

	if s.IsClosed() {
		return 0, ErrStreamClosed
	}

	s.updateActivity()
	return upstream.Write(data)
}

// ReadFromUpstream reads data from the upstream TCP connection
func (s *Stream) ReadFromUpstream() ([]byte, int, error) {
	s.mu.RLock()
	upstream := s.Upstream
	buf := s.readBuffer
	s.mu.RUnlock()

	if upstream == nil {
		return nil, 0, ErrStreamClosed
	}

	if s.IsClosed() {
		return nil, 0, io.EOF
	}

	n, err := upstream.Read(buf)
	if n > 0 {
		s.updateActivity()
		return buf[:n], n, err
	}
	return nil, 0, err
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
	return StreamStats{
		ID:              s.ID,
		ConnectionID:    s.ConnectionID,
		State:           s.State(),
		CreatedAt:       s.createdAt,
		LastActivity:    s.LastActivity(),
		BytesFromClient: atomic.LoadUint64(&s.bytesFromClient),
		BytesToClient:   atomic.LoadUint64(&s.bytesToClient),
	}
}

// StreamStats holds statistics for a stream
type StreamStats struct {
	ID              int64
	ConnectionID    string
	State           StreamState
	CreatedAt       time.Time
	LastActivity    time.Time
	BytesFromClient uint64
	BytesToClient   uint64
}

// StreamManager manages multiple server streams
type StreamManager struct {
	// streams holds active streams indexed by stream ID
	streams map[int64]*Stream

	// streamsByConn indexes streams by connection ID
	streamsByConn map[string]map[int64]*Stream

	// nextStreamID generates unique stream IDs
	nextStreamID int64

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
	TotalStreams      uint64
	ActiveStreams     uint64
	ClosedStreams     uint64
	TotalBytesIn      uint64
	TotalBytesOut     uint64
	StreamsByConnSize int
}

// NewStreamManager creates a new stream manager
func NewStreamManager(maxStreams int) *StreamManager {
	if maxStreams <= 0 {
		maxStreams = 100
	}

	return &StreamManager{
		streams:       make(map[int64]*Stream),
		streamsByConn: make(map[string]map[int64]*Stream),
		maxStreams:    maxStreams,
	}
}

// SetOnStreamClosed sets a callback for when streams are closed
func (m *StreamManager) SetOnStreamClosed(callback func(*Stream)) {
	m.mu.Lock()
	m.onStreamClosed = callback
	m.mu.Unlock()
}

// CreateStream creates a new stream for a connection
func (m *StreamManager) CreateStream(connectionID string, config *StreamConfig) (*Stream, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.closed {
		return nil, ErrServerClosed
	}

	if len(m.streams) >= m.maxStreams {
		return nil, ErrConnectionFailed
	}

	m.nextStreamID++
	streamID := m.nextStreamID

	stream := NewStream(streamID, connectionID, config)
	stream.SetOnClose(func(s *Stream) {
		m.removeStream(s)
	})

	m.streams[streamID] = stream

	// Add to connection index
	if m.streamsByConn[connectionID] == nil {
		m.streamsByConn[connectionID] = make(map[int64]*Stream)
	}
	m.streamsByConn[connectionID][streamID] = stream

	m.stats.TotalStreams++
	m.stats.ActiveStreams++

	return stream, nil
}

// GetStream returns a stream by its ID
func (m *StreamManager) GetStream(streamID int64) *Stream {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.streams[streamID]
}

// GetStreamsByConnection returns all streams for a connection
func (m *StreamManager) GetStreamsByConnection(connectionID string) []*Stream {
	m.mu.RLock()
	defer m.mu.RUnlock()

	connStreams := m.streamsByConn[connectionID]
	if connStreams == nil {
		return nil
	}

	streams := make([]*Stream, 0, len(connStreams))
	for _, s := range connStreams {
		streams = append(streams, s)
	}
	return streams
}

// RemoveStream removes a stream by its ID
func (m *StreamManager) RemoveStream(streamID int64) {
	m.mu.Lock()
	stream, ok := m.streams[streamID]
	if ok {
		delete(m.streams, streamID)
		if connStreams, exists := m.streamsByConn[stream.ConnectionID]; exists {
			delete(connStreams, streamID)
			if len(connStreams) == 0 {
				delete(m.streamsByConn, stream.ConnectionID)
			}
		}
		m.stats.ActiveStreams--
		m.stats.ClosedStreams++

		stats := stream.Stats()
		m.stats.TotalBytesIn += stats.BytesFromClient
		m.stats.TotalBytesOut += stats.BytesToClient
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
	found := false
	if _, ok := m.streams[stream.ID]; ok {
		found = true
		delete(m.streams, stream.ID)
		if connStreams, exists := m.streamsByConn[stream.ConnectionID]; exists {
			delete(connStreams, stream.ID)
			if len(connStreams) == 0 {
				delete(m.streamsByConn, stream.ConnectionID)
			}
		}
		m.stats.ActiveStreams--
		m.stats.ClosedStreams++

		stats := stream.Stats()
		m.stats.TotalBytesIn += stats.BytesFromClient
		m.stats.TotalBytesOut += stats.BytesToClient
	}
	callback := m.onStreamClosed
	m.mu.Unlock()

	// Call the callback outside the lock
	if found && callback != nil {
		callback(stream)
	}
}

// RemoveConnectionStreams removes all streams for a connection
func (m *StreamManager) RemoveConnectionStreams(connectionID string) {
	m.mu.Lock()
	connStreams := m.streamsByConn[connectionID]
	var streamsToClose []*Stream
	if connStreams != nil {
		for _, s := range connStreams {
			streamsToClose = append(streamsToClose, s)
			delete(m.streams, s.ID)
			m.stats.ActiveStreams--
			m.stats.ClosedStreams++
		}
		delete(m.streamsByConn, connectionID)
	}
	m.mu.Unlock()

	// Close streams outside lock
	for _, s := range streamsToClose {
		s.Close()
	}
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

// Count returns the number of active streams
func (m *StreamManager) Count() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.streams)
}

// CountByConnection returns the number of streams for a connection
func (m *StreamManager) CountByConnection(connectionID string) int {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if connStreams := m.streamsByConn[connectionID]; connStreams != nil {
		return len(connStreams)
	}
	return 0
}

// Stats returns the stream manager statistics
func (m *StreamManager) Stats() StreamManagerStats {
	m.mu.RLock()
	defer m.mu.RUnlock()
	stats := m.stats
	stats.StreamsByConnSize = len(m.streamsByConn)
	return stats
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
	allStreams := make([]*Stream, 0, len(m.streams))
	for _, s := range m.streams {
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

// GetUpstreamAddr returns the upstream address for a stream if available
func (s *Stream) GetUpstreamAddr() net.Addr {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.Upstream != nil {
		return s.Upstream.RemoteAddr()
	}
	return nil
}
