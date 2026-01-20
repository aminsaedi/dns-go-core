package client

import (
	"context"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// PollEvent represents an event from the poller
type PollEvent struct {
	// Stream is the stream with data ready
	Stream *Stream

	// Data is the data read from the stream (if any)
	Data []byte

	// Error is any error that occurred
	Error error

	// IsClosed indicates the stream was closed
	IsClosed bool
}

// Poller monitors streams for readability and notifies when data is available
type Poller struct {
	// streams is the stream manager to poll
	streams *StreamManager

	// events is the channel for poll events
	events chan *PollEvent

	// pollInterval is the interval between poll cycles
	pollInterval time.Duration

	// readTimeout is the timeout for read operations
	readTimeout time.Duration

	// bufferSize is the size of read buffers
	bufferSize int

	// ctx is the context for cancellation
	ctx    context.Context
	cancel context.CancelFunc

	// running indicates if the poller is running
	running int32

	// wg waits for goroutines to finish
	wg sync.WaitGroup

	// mu protects configuration changes
	mu sync.RWMutex

	// streamPollers tracks per-stream pollers
	streamPollers map[uint64]context.CancelFunc

	// onDataReady is called when data is ready
	onDataReady func(*Stream, []byte)

	// onStreamClosed is called when a stream closes
	onStreamClosed func(*Stream, error)
}

// PollerConfig holds configuration for the poller
type PollerConfig struct {
	// PollInterval is the interval between poll cycles for idle streams
	PollInterval time.Duration

	// ReadTimeout is the timeout for read operations
	ReadTimeout time.Duration

	// BufferSize is the size of read buffers
	BufferSize int

	// EventBufferSize is the size of the event channel buffer
	EventBufferSize int
}

// DefaultPollerConfig returns default poller configuration
func DefaultPollerConfig() *PollerConfig {
	return &PollerConfig{
		PollInterval:    10 * time.Millisecond,
		ReadTimeout:     100 * time.Millisecond,
		BufferSize:      32 * 1024,
		EventBufferSize: 1000,
	}
}

// NewPoller creates a new poller
func NewPoller(streams *StreamManager, config *PollerConfig) *Poller {
	if config == nil {
		config = DefaultPollerConfig()
	}

	ctx, cancel := context.WithCancel(context.Background())

	return &Poller{
		streams:       streams,
		events:        make(chan *PollEvent, config.EventBufferSize),
		pollInterval:  config.PollInterval,
		readTimeout:   config.ReadTimeout,
		bufferSize:    config.BufferSize,
		ctx:           ctx,
		cancel:        cancel,
		streamPollers: make(map[uint64]context.CancelFunc),
	}
}

// SetCallbacks sets the data ready and stream closed callbacks
func (p *Poller) SetCallbacks(onDataReady func(*Stream, []byte), onStreamClosed func(*Stream, error)) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.onDataReady = onDataReady
	p.onStreamClosed = onStreamClosed
}

// Start starts the poller
func (p *Poller) Start() {
	if !atomic.CompareAndSwapInt32(&p.running, 0, 1) {
		return // Already running
	}

	p.wg.Add(1)
	go p.pollLoop()
}

// Stop stops the poller
func (p *Poller) Stop() {
	if !atomic.CompareAndSwapInt32(&p.running, 1, 0) {
		return // Not running
	}

	p.cancel()
	p.wg.Wait()

	// Cancel all stream pollers
	p.mu.Lock()
	for _, cancel := range p.streamPollers {
		cancel()
	}
	p.streamPollers = make(map[uint64]context.CancelFunc)
	p.mu.Unlock()
}

// Events returns the channel for receiving poll events
func (p *Poller) Events() <-chan *PollEvent {
	return p.events
}

// IsRunning returns true if the poller is running
func (p *Poller) IsRunning() bool {
	return atomic.LoadInt32(&p.running) == 1
}

// pollLoop is the main polling loop
func (p *Poller) pollLoop() {
	defer p.wg.Done()

	ticker := time.NewTicker(p.pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-p.ctx.Done():
			return
		case <-ticker.C:
			p.pollStreams()
		}
	}
}

// pollStreams polls all active and pending streams
func (p *Poller) pollStreams() {
	// Get all active streams
	activeStreams := p.streams.GetAllStreams()
	for _, stream := range activeStreams {
		p.ensureStreamPoller(stream)
	}

	// Get all pending streams
	pendingStreams := p.streams.GetPendingStreams()
	for _, stream := range pendingStreams {
		p.ensureStreamPoller(stream)
	}
}

// ensureStreamPoller ensures a poller goroutine is running for the stream
func (p *Poller) ensureStreamPoller(stream *Stream) {
	p.mu.Lock()
	defer p.mu.Unlock()

	// Check if poller already exists
	if _, exists := p.streamPollers[stream.LocalID]; exists {
		return
	}

	// Create a new poller for this stream
	ctx, cancel := context.WithCancel(p.ctx)
	p.streamPollers[stream.LocalID] = cancel

	p.wg.Add(1)
	go p.pollStream(ctx, stream)
}

// pollStream polls a single stream for data
func (p *Poller) pollStream(ctx context.Context, stream *Stream) {
	defer p.wg.Done()
	defer p.removeStreamPoller(stream.LocalID)

	buffer := make([]byte, p.bufferSize)

	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		// Check if stream is closed
		if stream.IsClosed() {
			p.sendEvent(&PollEvent{
				Stream:   stream,
				IsClosed: true,
			})
			return
		}

		// Set read deadline
		if stream.TCPConn != nil {
			stream.TCPConn.SetReadDeadline(time.Now().Add(p.readTimeout))
		}

		// Try to read data
		n, err := stream.Read(buffer)

		if err != nil {
			if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
				// Timeout is expected, continue polling
				continue
			}

			if err == io.EOF || isClosedError(err) {
				// Stream closed
				p.handleStreamClosed(stream, err)
				return
			}

			// Other error
			p.sendEvent(&PollEvent{
				Stream: stream,
				Error:  err,
			})
			continue
		}

		if n > 0 {
			// Data is ready
			data := make([]byte, n)
			copy(data, buffer[:n])

			p.sendEvent(&PollEvent{
				Stream: stream,
				Data:   data,
			})

			// Call callback if set
			p.mu.RLock()
			callback := p.onDataReady
			p.mu.RUnlock()

			if callback != nil {
				callback(stream, data)
			}
		}
	}
}

// handleStreamClosed handles a closed stream
func (p *Poller) handleStreamClosed(stream *Stream, err error) {
	p.sendEvent(&PollEvent{
		Stream:   stream,
		IsClosed: true,
		Error:    err,
	})

	// Call callback if set
	p.mu.RLock()
	callback := p.onStreamClosed
	p.mu.RUnlock()

	if callback != nil {
		callback(stream, err)
	}
}

// sendEvent sends an event to the events channel
func (p *Poller) sendEvent(event *PollEvent) {
	select {
	case p.events <- event:
	default:
		// Channel full, drop event
	}
}

// removeStreamPoller removes a stream poller
func (p *Poller) removeStreamPoller(localID uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if cancel, exists := p.streamPollers[localID]; exists {
		cancel()
		delete(p.streamPollers, localID)
	}
}

// StopStreamPoller stops polling a specific stream
func (p *Poller) StopStreamPoller(localID uint64) {
	p.removeStreamPoller(localID)
}

// isClosedError checks if an error indicates a closed connection
func isClosedError(err error) bool {
	if err == nil {
		return false
	}

	// Check for common closed connection errors
	errStr := err.Error()
	return errStr == "use of closed network connection" ||
		errStr == "connection reset by peer" ||
		errStr == "broken pipe"
}

// TCPAcceptor accepts incoming TCP connections and adds them to the stream manager
type TCPAcceptor struct {
	// listener is the TCP listener
	listener net.Listener

	// streams is the stream manager
	streams *StreamManager

	// streamConfig is the configuration for new streams
	streamConfig *StreamConfig

	// onNewStream is called when a new stream is accepted
	onNewStream func(*Stream)

	// ctx is the context for cancellation
	ctx    context.Context
	cancel context.CancelFunc

	// running indicates if the acceptor is running
	running int32

	// wg waits for goroutines to finish
	wg sync.WaitGroup

	// mu protects configuration
	mu sync.RWMutex

	// stats
	acceptedCount uint64
	rejectedCount uint64
}

// TCPAcceptorConfig holds configuration for the TCP acceptor
type TCPAcceptorConfig struct {
	// ListenAddr is the address to listen on
	ListenAddr string

	// StreamConfig is the configuration for new streams
	StreamConfig *StreamConfig

	// AcceptTimeout is the timeout for accepting connections
	AcceptTimeout time.Duration
}

// DefaultTCPAcceptorConfig returns default TCP acceptor configuration
func DefaultTCPAcceptorConfig() *TCPAcceptorConfig {
	return &TCPAcceptorConfig{
		ListenAddr:    "127.0.0.1:5201",
		StreamConfig:  DefaultStreamConfig(),
		AcceptTimeout: 5 * time.Second,
	}
}

// NewTCPAcceptor creates a new TCP acceptor
func NewTCPAcceptor(streams *StreamManager, config *TCPAcceptorConfig) (*TCPAcceptor, error) {
	if config == nil {
		config = DefaultTCPAcceptorConfig()
	}

	listener, err := net.Listen("tcp", config.ListenAddr)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithCancel(context.Background())

	return &TCPAcceptor{
		listener:     listener,
		streams:      streams,
		streamConfig: config.StreamConfig,
		ctx:          ctx,
		cancel:       cancel,
	}, nil
}

// SetOnNewStream sets the callback for new streams
func (a *TCPAcceptor) SetOnNewStream(callback func(*Stream)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.onNewStream = callback
}

// Start starts the TCP acceptor
func (a *TCPAcceptor) Start() {
	if !atomic.CompareAndSwapInt32(&a.running, 0, 1) {
		return // Already running
	}

	a.wg.Add(1)
	go a.acceptLoop()
}

// Stop stops the TCP acceptor
func (a *TCPAcceptor) Stop() error {
	if !atomic.CompareAndSwapInt32(&a.running, 1, 0) {
		return nil // Not running
	}

	a.cancel()
	err := a.listener.Close()
	a.wg.Wait()
	return err
}

// IsRunning returns true if the acceptor is running
func (a *TCPAcceptor) IsRunning() bool {
	return atomic.LoadInt32(&a.running) == 1
}

// Addr returns the listener address
func (a *TCPAcceptor) Addr() net.Addr {
	return a.listener.Addr()
}

// acceptLoop is the main accept loop
func (a *TCPAcceptor) acceptLoop() {
	defer a.wg.Done()

	for {
		select {
		case <-a.ctx.Done():
			return
		default:
		}

		// Accept with timeout by setting deadline
		if tcpListener, ok := a.listener.(*net.TCPListener); ok {
			tcpListener.SetDeadline(time.Now().Add(1 * time.Second))
		}

		conn, err := a.listener.Accept()
		if err != nil {
			if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
				continue
			}
			// Check if we're shutting down
			select {
			case <-a.ctx.Done():
				return
			default:
				continue
			}
		}

		// Add to stream manager
		stream, err := a.streams.AddPendingStream(conn, a.streamConfig)
		if err != nil {
			conn.Close()
			atomic.AddUint64(&a.rejectedCount, 1)
			continue
		}

		atomic.AddUint64(&a.acceptedCount, 1)

		// Call callback if set
		a.mu.RLock()
		callback := a.onNewStream
		a.mu.RUnlock()

		if callback != nil {
			go callback(stream)
		}
	}
}

// Stats returns acceptor statistics
func (a *TCPAcceptor) Stats() TCPAcceptorStats {
	return TCPAcceptorStats{
		AcceptedCount: atomic.LoadUint64(&a.acceptedCount),
		RejectedCount: atomic.LoadUint64(&a.rejectedCount),
		ListenAddr:    a.listener.Addr().String(),
	}
}

// TCPAcceptorStats holds statistics for the TCP acceptor
type TCPAcceptorStats struct {
	AcceptedCount uint64
	RejectedCount uint64
	ListenAddr    string
}

// DataQueue manages outgoing data from TCP streams to be sent over DNS
type DataQueue struct {
	// items is the queue of data items
	items chan *DataQueueItem

	// mu protects configuration
	mu sync.RWMutex

	// closed indicates if the queue is closed
	closed bool
}

// DataQueueItem represents an item in the data queue
type DataQueueItem struct {
	// Stream is the source stream
	Stream *Stream

	// Data is the data to send
	Data []byte

	// Timestamp is when the item was queued
	Timestamp time.Time
}

// NewDataQueue creates a new data queue
func NewDataQueue(size int) *DataQueue {
	if size <= 0 {
		size = 1000
	}

	return &DataQueue{
		items: make(chan *DataQueueItem, size),
	}
}

// Enqueue adds data to the queue
func (q *DataQueue) Enqueue(stream *Stream, data []byte) bool {
	q.mu.RLock()
	if q.closed {
		q.mu.RUnlock()
		return false
	}
	q.mu.RUnlock()

	item := &DataQueueItem{
		Stream:    stream,
		Data:      data,
		Timestamp: time.Now(),
	}

	select {
	case q.items <- item:
		return true
	default:
		return false // Queue full
	}
}

// Dequeue removes and returns the next item from the queue
func (q *DataQueue) Dequeue() *DataQueueItem {
	select {
	case item := <-q.items:
		return item
	default:
		return nil
	}
}

// DequeueBlocking blocks until an item is available
func (q *DataQueue) DequeueBlocking(ctx context.Context) *DataQueueItem {
	select {
	case item := <-q.items:
		return item
	case <-ctx.Done():
		return nil
	}
}

// Len returns the current queue length
func (q *DataQueue) Len() int {
	return len(q.items)
}

// Close closes the queue
func (q *DataQueue) Close() {
	q.mu.Lock()
	defer q.mu.Unlock()

	if !q.closed {
		q.closed = true
		close(q.items)
	}
}

// Items returns the channel for receiving items (for select)
func (q *DataQueue) Items() <-chan *DataQueueItem {
	return q.items
}
