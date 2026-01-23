package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/aminsaedi/dns-go-core/pkg/dns"
	"github.com/aminsaedi/dns-go-core/pkg/protocol"
	"github.com/aminsaedi/dns-go-core/pkg/quic"
)

// ClientState represents the state of the client
type ClientState int32

const (
	// ClientStateInitial indicates the client is initialized but not started
	ClientStateInitial ClientState = iota

	// ClientStateConnecting indicates the client is connecting
	ClientStateConnecting

	// ClientStateConnected indicates the client is connected and running
	ClientStateConnected

	// ClientStateClosing indicates the client is closing
	ClientStateClosing

	// ClientStateClosed indicates the client is closed
	ClientStateClosed
)

// String returns the string representation of the client state
func (s ClientState) String() string {
	switch s {
	case ClientStateInitial:
		return "initial"
	case ClientStateConnecting:
		return "connecting"
	case ClientStateConnected:
		return "connected"
	case ClientStateClosing:
		return "closing"
	case ClientStateClosed:
		return "closed"
	default:
		return "unknown"
	}
}

// Client is the DNS tunneling client
type Client struct {
	// config is the client configuration
	config *Config

	// state is the current client state (atomic)
	state int32

	// streams manages TCP streams
	streams *StreamManager

	// paths manages resolver paths
	paths *PathManager

	// dnsCodec encodes/decodes DNS messages
	dnsCodec *dns.ClientCodec

	// quicConfig is the QUIC configuration
	quicConfig *quic.Config

	// tcpAcceptor accepts incoming TCP connections
	tcpAcceptor *TCPAcceptor

	// poller polls TCP streams for data
	poller *Poller

	// dataQueue queues data for sending
	dataQueue *DataQueue

	// callbacks handles client events
	callbacks *CallbackRegistry

	// streamCallbacks handles per-stream events
	streamCallbacks *StreamCallbackRegistry

	// ctx is the client context for cancellation
	ctx    context.Context
	cancel context.CancelFunc

	// wg waits for goroutines to finish
	wg sync.WaitGroup

	// mu protects shared state
	mu sync.RWMutex

	// stats tracks client statistics
	stats ClientStats

	// pollMessageSent tracks if a poll message was sent
	pollMessageSent bool

	// lastPollTime tracks the last poll time
	lastPollTime time.Time
}

// ClientStats holds statistics for the client
type ClientStats struct {
	// Connection stats
	ConnectionAttempts uint64
	ConnectionFailures uint64
	ConnectionTime     time.Time

	// Data stats
	BytesSent         uint64
	BytesReceived     uint64
	QueriesSent       uint64
	ResponsesReceived uint64

	// Stream stats
	StreamsOpened uint64
	StreamsClosed uint64

	// Error stats
	Errors uint64
}

// New creates a new client with the given configuration
func New(config *Config) (*Client, error) {
	if config == nil {
		config = DefaultConfig()
	}

	// Validate configuration
	if err := config.Validate(); err != nil {
		return nil, fmt.Errorf("invalid configuration: %w", err)
	}

	// Create DNS codec
	dnsCodec := dns.NewClientCodec(config.Domain, 0) // 0 uses default EDNS0 size

	// Create QUIC config
	quicConfig := quic.DefaultClientConfig()
	quicConfig.CongestionControl = config.CongestionControl
	quicConfig.KeepAlivePeriod = config.KeepAliveInterval
	quicConfig.EnableGSO = config.EnableGSO

	// Create path scheduler based on config
	var scheduler PathScheduler
	switch config.CongestionControl {
	case CongestionControlBBR:
		scheduler = NewWeightedPathScheduler()
	default:
		scheduler = NewRoundRobinPathScheduler()
	}

	// Create path manager
	pathManagerConfig := &PathManagerConfig{
		MaxPaths:  16,
		Scheduler: scheduler,
	}
	pathManager := NewPathManager(pathManagerConfig)

	// Create stream manager
	streamManager := NewStreamManager(config.MaxStreams)

	// Create data queue
	dataQueue := NewDataQueue(10000)

	ctx, cancel := context.WithCancel(context.Background())

	client := &Client{
		config:          config,
		state:           int32(ClientStateInitial),
		streams:         streamManager,
		paths:           pathManager,
		dnsCodec:        dnsCodec,
		quicConfig:      quicConfig,
		dataQueue:       dataQueue,
		callbacks:       NewCallbackRegistry(),
		streamCallbacks: NewStreamCallbackRegistry(),
		ctx:             ctx,
		cancel:          cancel,
	}

	return client, nil
}

// State returns the current client state
func (c *Client) State() ClientState {
	return ClientState(atomic.LoadInt32(&c.state))
}

// setState sets the client state
func (c *Client) setState(state ClientState) {
	atomic.StoreInt32(&c.state, int32(state))
}

// Start starts the client
func (c *Client) Start() error {
	// Transition from Initial to Connecting
	if !atomic.CompareAndSwapInt32(&c.state, int32(ClientStateInitial), int32(ClientStateConnecting)) {
		return ErrClientNotRunning
	}

	// Parse resolver addresses
	resolvers, err := c.config.ParseResolvers()
	if err != nil {
		c.setState(ClientStateInitial)
		return err
	}

	// Add paths for all resolvers
	if err := c.paths.AddPathsFromConfig(resolvers); err != nil {
		c.setState(ClientStateInitial)
		return err
	}

	// Set up path callbacks
	c.paths.SetCallbacks(
		func(pathID int) {
			c.callbacks.Trigger(&CallbackEvent{
				Type:   CallbackTypePathAdded,
				PathID: pathID,
			})
		},
		func(pathID int) {
			c.callbacks.Trigger(&CallbackEvent{
				Type:   CallbackTypePathRemoved,
				PathID: pathID,
			})
		},
		func(pathID int) {
			// Path failed, could trigger reconnection logic
		},
	)

	// Create TCP acceptor
	acceptorConfig := &TCPAcceptorConfig{
		ListenAddr:   c.config.GetListenAddress(),
		StreamConfig: DefaultStreamConfig(),
	}

	tcpAcceptor, err := NewTCPAcceptor(c.streams, acceptorConfig)
	if err != nil {
		c.paths.Close()
		c.setState(ClientStateInitial)
		return err
	}
	c.tcpAcceptor = tcpAcceptor

	// Set up new stream callback
	c.tcpAcceptor.SetOnNewStream(func(stream *Stream) {
		c.handleNewStream(stream)
	})

	// Create poller
	pollerConfig := DefaultPollerConfig()
	pollerConfig.BufferSize = c.config.BufferSize
	c.poller = NewPoller(c.streams, pollerConfig)

	// Set up poller callbacks
	c.poller.SetCallbacks(
		func(stream *Stream, data []byte) {
			c.handleStreamData(stream, data)
		},
		func(stream *Stream, err error) {
			c.handleStreamClosed(stream, err)
		},
	)

	// Start components
	c.tcpAcceptor.Start()
	c.poller.Start()

	// Start the main loop
	c.wg.Add(1)
	go c.mainLoop()

	// Start the poll loop
	c.wg.Add(1)
	go c.pollLoop()

	// Mark as connected
	c.setState(ClientStateConnected)
	c.stats.ConnectionTime = time.Now()

	c.callbacks.Trigger(&CallbackEvent{
		Type:    CallbackTypeConnected,
		Context: c.ctx,
	})

	return nil
}

// Stop stops the client
func (c *Client) Stop() error {
	// Transition to Closing
	if !atomic.CompareAndSwapInt32(&c.state, int32(ClientStateConnected), int32(ClientStateClosing)) {
		// Try from connecting state too
		if !atomic.CompareAndSwapInt32(&c.state, int32(ClientStateConnecting), int32(ClientStateClosing)) {
			return ErrClientNotRunning
		}
	}

	// Cancel context
	c.cancel()

	// Stop components
	if c.tcpAcceptor != nil {
		_ = c.tcpAcceptor.Stop()
	}
	if c.poller != nil {
		c.poller.Stop()
	}
	if c.paths != nil {
		c.paths.Close()
	}
	if c.streams != nil {
		c.streams.Close()
	}
	if c.dataQueue != nil {
		c.dataQueue.Close()
	}

	// Wait for goroutines
	c.wg.Wait()

	// Mark as closed
	c.setState(ClientStateClosed)

	c.callbacks.Trigger(&CallbackEvent{
		Type:    CallbackTypeConnectionClosed,
		Context: c.ctx,
	})

	return nil
}

// Close is an alias for Stop
func (c *Client) Close() error {
	return c.Stop()
}

// mainLoop is the main event loop
func (c *Client) mainLoop() {
	defer c.wg.Done()

	for {
		select {
		case <-c.ctx.Done():
			return

		case item := <-c.dataQueue.Items():
			if item != nil {
				c.sendData(item.Stream, item.Data)
			}

		case event := <-c.poller.Events():
			if event != nil {
				c.handlePollEvent(event)
			}
		}
	}
}

// pollLoop sends periodic poll messages when idle
func (c *Client) pollLoop() {
	defer c.wg.Done()

	ticker := time.NewTicker(c.config.PollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-c.ctx.Done():
			return

		case <-ticker.C:
			c.sendPollIfNeeded()
		}
	}
}

// handleNewStream handles a new TCP stream
func (c *Client) handleNewStream(stream *Stream) {
	// For now, we immediately activate streams with a local stream ID
	// In a real QUIC implementation, we would request a stream from the QUIC layer
	streamID := int64(stream.LocalID)

	if _, err := c.streams.ActivateStream(stream.LocalID, streamID); err != nil {
		stream.Close()
		return
	}

	atomic.AddUint64(&c.stats.StreamsOpened, 1)

	c.callbacks.Trigger(&CallbackEvent{
		Type:     CallbackTypeStreamOpened,
		StreamID: streamID,
		Context:  c.ctx,
	})
}

// handleStreamData handles data from a TCP stream
func (c *Client) handleStreamData(stream *Stream, data []byte) {
	// Queue data for sending
	if !c.dataQueue.Enqueue(stream, data) {
		// Queue full, data dropped
		atomic.AddUint64(&c.stats.Errors, 1)
	}
}

// handleStreamClosed handles a closed TCP stream
func (c *Client) handleStreamClosed(stream *Stream, err error) {
	// Only process if stream is not already closed
	if stream.IsClosed() {
		return
	}

	atomic.AddUint64(&c.stats.StreamsClosed, 1)

	// Before closing, send a final poll to retrieve any pending data
	// The TCP write side may still be open even if read side got EOF
	c.sendFinalPoll(stream)

	// Close the stream to remove it from the manager and prevent re-polling
	stream.Close()

	c.callbacks.Trigger(&CallbackEvent{
		Type:     CallbackTypeStreamClosed,
		StreamID: stream.ID,
		Error:    err,
		Context:  c.ctx,
	})

	c.streamCallbacks.TriggerClose(stream.ID)
}

// sendFinalPoll drains all remaining data from the server for a closing stream.
// This is critical for echo/bidirectional traffic where data may still be
// queued on the server when the client's TCP read side closes.
func (c *Client) sendFinalPoll(stream *Stream) {
	path := c.paths.SelectPath()
	if path == nil {
		return
	}

	buffer := make([]byte, protocol.EDNS0UDPSize)
	emptyResponses := 0
	const maxEmptyResponses = 10             // Allow some retries for remaining data
	const retryDelay = 50 * time.Millisecond // Short delay between polls

	for {
		// Encode empty data as a poll
		queryData, _, err := c.dnsCodec.EncodeQuery([]byte{})
		if err != nil {
			return
		}

		if err := path.Send(queryData); err != nil {
			return
		}

		// Wait for response with a short timeout
		n, err := path.Receive(buffer, c.config.DNSTimeout)
		if err != nil {
			return
		}

		// Decode response
		data, rcode, err := c.dnsCodec.DecodeResponse(buffer[:n])
		if err != nil {
			return
		}

		// NXDOMAIN means no connection exists on server - stop polling
		if rcode == dns.RcodeNameError {
			return
		}

		// Empty response - might still have more data coming
		if len(data) == 0 {
			emptyResponses++
			if emptyResponses >= maxEmptyResponses {
				return // Give up after too many empty responses
			}
			time.Sleep(retryDelay)
			continue
		}

		// Reset counter when we get data
		emptyResponses = 0

		// Write response data to the stream's TCP connection
		// The write side should still be open even if read side got EOF
		if _, err := stream.WriteToTCP(data); err != nil {
			return // Write side also closed, stop trying
		}
	}
}

// handlePollEvent handles events from the poller
func (c *Client) handlePollEvent(event *PollEvent) {
	if event.IsClosed {
		if event.Stream != nil {
			c.handleStreamClosed(event.Stream, event.Error)
		}
		return
	}

	if event.Error != nil {
		c.streamCallbacks.TriggerError(event.Stream.ID, event.Error)
		return
	}

	if len(event.Data) > 0 {
		c.handleStreamData(event.Stream, event.Data)
	}
}

// sendData sends data over DNS, chunking if necessary
func (c *Client) sendData(stream *Stream, data []byte) {
	// Get max payload size that can fit in a single DNS query
	maxPayload := c.dnsCodec.MaxPayloadSize()
	if maxPayload <= 0 {
		maxPayload = 100 // Fallback to safe default
	}

	// Send data in chunks
	for offset := 0; offset < len(data); offset += maxPayload {
		end := offset + maxPayload
		if end > len(data) {
			end = len(data)
		}
		chunk := data[offset:end]

		c.sendChunk(stream, chunk)
	}
}

// sendChunk sends a single chunk of data over DNS and waits for response.
// This is synchronous to avoid race conditions when multiple goroutines
// try to receive from the same UDP socket.
// After receiving a response with data, it polls aggressively to retrieve
// any additional queued data from the server.
func (c *Client) sendChunk(stream *Stream, data []byte) {
	// Encode data into DNS query
	queryData, _, err := c.dnsCodec.EncodeQuery(data)
	if err != nil {
		atomic.AddUint64(&c.stats.Errors, 1)
		return
	}

	// Select a path and send
	path := c.paths.SelectPath()
	if path == nil {
		atomic.AddUint64(&c.stats.Errors, 1)
		return
	}

	start := time.Now()
	if err := path.Send(queryData); err != nil {
		atomic.AddUint64(&c.stats.Errors, 1)
		return
	}

	atomic.AddUint64(&c.stats.QueriesSent, 1)
	atomic.AddUint64(&c.stats.BytesSent, uint64(len(queryData)))

	// Mark that we sent something (not a poll)
	c.mu.Lock()
	c.pollMessageSent = false
	c.lastPollTime = time.Now()
	c.mu.Unlock()

	// Wait for response synchronously
	buffer := make([]byte, protocol.EDNS0UDPSize)
	n, err := path.Receive(buffer, c.config.DNSTimeout)
	if err != nil {
		atomic.AddUint64(&c.stats.Errors, 1)
		return
	}

	// Update RTT
	rtt := time.Since(start)
	path.UpdateRTT(rtt)
	c.paths.scheduler.UpdatePathMetrics(path.ID, rtt, 0)

	// Decode response
	respData, rcode, err := c.dnsCodec.DecodeResponse(buffer[:n])
	if err != nil {
		atomic.AddUint64(&c.stats.Errors, 1)
		return
	}

	// If we received data, write it to the TCP stream
	if len(respData) > 0 && rcode == dns.RcodeSuccess {
		atomic.AddUint64(&c.stats.ResponsesReceived, 1)
		atomic.AddUint64(&c.stats.BytesReceived, uint64(len(respData)))

		if stream != nil {
			if _, err := stream.WriteToTCP(respData); err != nil {
				if !errors.Is(err, io.ErrClosedPipe) {
					atomic.AddUint64(&c.stats.Errors, 1)
				}
			}
		}

		c.callbacks.Trigger(&CallbackEvent{
			Type:     CallbackTypeStreamData,
			StreamID: stream.ID,
			Data:     respData,
			Context:  c.ctx,
		})
	}

	// Always poll to get any additional queued data from the server.
	// This is critical for HTTP downloads where:
	// - The request is small (one DNS query)
	// - The server needs time to get the HTTP response
	// - The initial DNS response may be empty while the HTTP server processes
	// - The HTTP response data gets queued on the server
	// We must poll to retrieve all queued server data.
	c.drainServerQueue(stream, path)
}

// drainServerQueue polls the server until there's no more queued data.
// This ensures large responses (like HTTP downloads) are retrieved promptly
// rather than waiting for periodic polling.
//
// For HTTP downloads, the upstream server may take time to prepare the response.
// We continue polling with retries when receiving empty responses, giving the
// upstream server time to send data back.
func (c *Client) drainServerQueue(stream *Stream, path *ResolverPath) {
	buffer := make([]byte, protocol.EDNS0UDPSize)
	emptyResponses := 0
	const maxEmptyResponses = 20              // Allow up to 20 empty responses before giving up
	const retryDelay = 100 * time.Millisecond // Delay between retries on empty response

	for {
		// Check if stream or client is closing
		if stream.IsClosed() || c.State() != ClientStateConnected {
			return
		}

		// Encode empty poll query
		queryData, _, err := c.dnsCodec.EncodeQuery([]byte{})
		if err != nil {
			return
		}

		// Send poll
		if err := path.Send(queryData); err != nil {
			return
		}

		// Wait for response
		n, err := path.Receive(buffer, c.config.DNSTimeout)
		if err != nil {
			return
		}

		// Decode response
		respData, rcode, err := c.dnsCodec.DecodeResponse(buffer[:n])
		if err != nil {
			return
		}

		// NXDOMAIN means no connection exists - stop polling
		if rcode == dns.RcodeNameError {
			return
		}

		// Empty response - server might still be waiting for upstream data
		if len(respData) == 0 {
			emptyResponses++
			if emptyResponses >= maxEmptyResponses {
				return // Give up after too many consecutive empty responses
			}
			// Small delay before retrying to give upstream server time
			time.Sleep(retryDelay)
			continue
		}

		// Reset empty response counter when we get data
		emptyResponses = 0

		atomic.AddUint64(&c.stats.ResponsesReceived, 1)
		atomic.AddUint64(&c.stats.BytesReceived, uint64(len(respData)))

		// Write data to TCP stream
		if _, err := stream.WriteToTCP(respData); err != nil {
			if !errors.Is(err, io.ErrClosedPipe) {
				atomic.AddUint64(&c.stats.Errors, 1)
			}
			return
		}
	}
}

// sendPollIfNeeded sends a poll message if we haven't sent anything recently
func (c *Client) sendPollIfNeeded() {
	c.mu.RLock()
	sinceLastPoll := time.Since(c.lastPollTime)
	c.mu.RUnlock()

	// Don't poll too frequently
	if sinceLastPoll < c.config.PollInterval {
		return
	}

	// Send poll to each path
	paths := c.paths.GetAvailablePaths()
	for _, path := range paths {
		c.sendPoll(path)
	}
}

// sendPoll sends a poll message on a path
func (c *Client) sendPoll(path *ResolverPath) {
	// Encode empty data as a poll
	queryData, _, err := c.dnsCodec.EncodeQuery([]byte{})
	if err != nil {
		return
	}

	if err := path.Send(queryData); err != nil {
		return
	}

	c.mu.Lock()
	c.pollMessageSent = true
	c.lastPollTime = time.Now()
	c.mu.Unlock()

	// Wait for response asynchronously
	c.wg.Add(1)
	go c.waitForPollResponse(path)
}

// waitForPollResponse waits for a poll response
func (c *Client) waitForPollResponse(path *ResolverPath) {
	defer c.wg.Done()

	buffer := make([]byte, protocol.EDNS0UDPSize)

	n, err := path.Receive(buffer, c.config.DNSTimeout)
	if err != nil {
		return
	}

	// Decode response
	data, rcode, err := c.dnsCodec.DecodeResponse(buffer[:n])
	if err != nil || rcode != dns.RcodeSuccess {
		return
	}

	if len(data) > 0 {
		atomic.AddUint64(&c.stats.ResponsesReceived, 1)
		atomic.AddUint64(&c.stats.BytesReceived, uint64(len(data)))

		// Write poll response data to the TCP connection of all active streams
		// (In a full QUIC implementation, the data would be tagged with stream ID)
		streams := c.streams.GetAllStreams()
		for _, stream := range streams {
			if !stream.IsClosed() {
				// Write to TCP connection (downstream to the client like curl)
				// not to the stream's internal buffer (which is for upstream data)
				if _, err := stream.WriteToTCP(data); err != nil {
					if !errors.Is(err, io.ErrClosedPipe) {
						atomic.AddUint64(&c.stats.Errors, 1)
					}
				}
			}
		}

		c.callbacks.Trigger(&CallbackEvent{
			Type:   CallbackTypePollResponse,
			PathID: path.ID,
			Data:   data,
		})
	}
}

// RegisterCallback registers a callback handler
func (c *Client) RegisterCallback(callbackType CallbackType, handler CallbackHandler) {
	c.callbacks.Register(callbackType, handler)
}

// Stats returns the client statistics
func (c *Client) Stats() ClientStats {
	c.mu.RLock()
	defer c.mu.RUnlock()

	stats := c.stats
	return stats
}

// StreamStats returns the stream manager statistics
func (c *Client) StreamStats() StreamManagerStats {
	return c.streams.Stats()
}

// PathStats returns all path statistics
func (c *Client) PathStats() []ResolverPathStats {
	return c.paths.Stats()
}

// AcceptorStats returns the TCP acceptor statistics
func (c *Client) AcceptorStats() TCPAcceptorStats {
	if c.tcpAcceptor != nil {
		return c.tcpAcceptor.Stats()
	}
	return TCPAcceptorStats{}
}

// Config returns a copy of the client configuration
func (c *Client) Config() *Config {
	return c.config.Clone()
}

// ListenAddr returns the TCP listen address
func (c *Client) ListenAddr() string {
	if c.tcpAcceptor != nil {
		return c.tcpAcceptor.Addr().String()
	}
	return c.config.GetListenAddress()
}

// IsRunning returns true if the client is running
func (c *Client) IsRunning() bool {
	state := c.State()
	return state == ClientStateConnecting || state == ClientStateConnected
}

// WaitForShutdown waits for the client to shut down
func (c *Client) WaitForShutdown() {
	c.wg.Wait()
}

// Context returns the client context
func (c *Client) Context() context.Context {
	return c.ctx
}
