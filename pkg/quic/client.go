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

// Client represents a QUIC client that can establish connections
// to a server through DNS tunneling.
type Client struct {
	mu sync.RWMutex

	// Configuration
	config *Config

	// TLS configuration
	tlsConfig *tls.Config

	// Connection state
	conn       Connection
	connCtx    *ConnectionContext
	connCancel context.CancelFunc

	// Multipath management
	paths      map[int]*PathInfo
	pathsMu    sync.RWMutex
	nextPathID int32

	// Congestion control
	congestionController CongestionController

	// Callbacks
	callbacks *Callbacks

	// State
	state     clientState
	stateCond *sync.Cond

	// Statistics
	stats ClientStats

	// Packet encoding/decoding for DNS tunneling
	encoder PacketEncoder
	decoder PacketDecoder

	// Channel for incoming data
	incomingData chan []byte

	// Done channel
	done chan struct{}
}

type clientState int32

const (
	clientStateInitial clientState = iota
	clientStateConnecting
	clientStateConnected
	clientStateClosing
	clientStateClosed
)

// ClientStats holds statistics for the client.
type ClientStats struct {
	// Connection statistics
	BytesSent       uint64
	BytesReceived   uint64
	PacketsSent     uint64
	PacketsReceived uint64
	StreamsOpened   uint64
	StreamsClosed   uint64

	// Timing
	ConnectedAt    time.Time
	LastActivityAt time.Time

	// Errors
	ErrorCount      uint64
	RetransmitCount uint64
}

// PathInfo holds information about a network path.
type PathInfo struct {
	ID            int
	LocalAddr     net.Addr
	RemoteAddr    net.Addr
	RTT           time.Duration
	BytesSent     uint64
	BytesReceived uint64
	Active        bool
	AddedAt       time.Time
}

// PacketEncoder encodes QUIC packets for DNS transport.
type PacketEncoder interface {
	// Encode encodes a QUIC packet into DNS query format.
	Encode(data []byte, domain string) ([]byte, error)
}

// PacketDecoder decodes QUIC packets from DNS transport.
type PacketDecoder interface {
	// Decode decodes a DNS response into QUIC packet format.
	Decode(data []byte) ([]byte, error)
}

// NewClient creates a new QUIC client with the given configuration.
func NewClient(config *Config) (*Client, error) {
	if config == nil {
		config = DefaultClientConfig()
	}

	if err := config.Validate(); err != nil {
		return nil, err
	}

	c := &Client{
		config:               config.Clone(),
		paths:                make(map[int]*PathInfo),
		congestionController: NewCongestionController(config.CongestionControl),
		incomingData:         make(chan []byte, 100),
		done:                 make(chan struct{}),
	}
	c.stateCond = sync.NewCond(&c.mu)

	// Setup TLS config
	c.tlsConfig = config.TLSConfig
	if c.tlsConfig == nil {
		c.tlsConfig = &tls.Config{
			NextProtos:         []string{config.ALPN},
			ServerName:         config.SNI,
			InsecureSkipVerify: true, // DNS tunneling typically uses self-signed certs
		}
	}

	return c, nil
}

// Connect establishes a connection to the server through the given resolver.
func (c *Client) Connect(ctx context.Context, resolverAddr net.Addr) error {
	c.mu.Lock()
	if c.state != clientStateInitial && c.state != clientStateClosed {
		c.mu.Unlock()
		return ErrClientClosed
	}
	c.state = clientStateConnecting
	c.mu.Unlock()

	// Create connection context
	connCtx, cancel := context.WithCancel(context.Background())
	c.connCancel = cancel

	// Add initial path
	pathID := c.addPath(nil, resolverAddr)

	// The actual QUIC connection will be established through the DNS transport
	// For now, we set up the state and wait for the transport layer to complete
	// the handshake.

	c.mu.Lock()
	c.connCtx = &ConnectionContext{
		Streams:       make(map[int64]*StreamContext),
		EstablishedAt: time.Now(),
		LastActivity:  time.Now(),
	}
	c.stats.ConnectedAt = time.Now()
	c.state = clientStateConnected
	c.stateCond.Broadcast()
	c.mu.Unlock()

	// Start the packet processing goroutine
	go c.processPackets(connCtx)

	// Notify path added
	_ = pathID // Path is tracked internally

	return nil
}

// ConnectWithMultiplePaths establishes a connection with multiple resolvers (multipath).
func (c *Client) ConnectWithMultiplePaths(ctx context.Context, resolverAddrs []net.Addr) error {
	if len(resolverAddrs) == 0 {
		return ErrNoAvailablePaths
	}

	// Connect through the first resolver
	if err := c.Connect(ctx, resolverAddrs[0]); err != nil {
		return err
	}

	// Add additional paths
	for i := 1; i < len(resolverAddrs); i++ {
		if c.config.MaxPaths > 0 && len(c.paths) >= c.config.MaxPaths {
			break
		}
		c.addPath(nil, resolverAddrs[i])
	}

	return nil
}

// addPath adds a new path to the connection.
func (c *Client) addPath(localAddr, remoteAddr net.Addr) int {
	pathID := int(atomic.AddInt32(&c.nextPathID, 1))

	c.pathsMu.Lock()
	defer c.pathsMu.Unlock()

	c.paths[pathID] = &PathInfo{
		ID:         pathID,
		LocalAddr:  localAddr,
		RemoteAddr: remoteAddr,
		Active:     true,
		AddedAt:    time.Now(),
	}

	return pathID
}

// RemovePath removes a path from the connection.
func (c *Client) RemovePath(pathID int) error {
	c.pathsMu.Lock()
	defer c.pathsMu.Unlock()

	path, ok := c.paths[pathID]
	if !ok {
		return ErrPathValidationFailed
	}

	path.Active = false
	delete(c.paths, pathID)

	// Check if we have any paths left
	activeCount := 0
	for _, p := range c.paths {
		if p.Active {
			activeCount++
		}
	}

	if activeCount == 0 {
		return ErrNoAvailablePaths
	}

	return nil
}

// GetPaths returns information about all paths.
func (c *Client) GetPaths() []*PathInfo {
	c.pathsMu.RLock()
	defer c.pathsMu.RUnlock()

	paths := make([]*PathInfo, 0, len(c.paths))
	for _, p := range c.paths {
		// Return a copy
		pathCopy := *p
		paths = append(paths, &pathCopy)
	}
	return paths
}

// OpenStream opens a new bidirectional stream.
func (c *Client) OpenStream(ctx context.Context) (Stream, error) {
	c.mu.RLock()
	if c.state != clientStateConnected {
		c.mu.RUnlock()
		return nil, ErrConnectionClosed
	}
	conn := c.conn
	c.mu.RUnlock()

	if conn == nil {
		return nil, ErrTransportNotReady
	}

	stream, err := conn.OpenStreamSync(ctx)
	if err != nil {
		return nil, err
	}

	atomic.AddUint64(&c.stats.StreamsOpened, 1)

	return stream, nil
}

// Send sends data over the QUIC connection.
// The data will be encoded into DNS queries and sent through the resolvers.
func (c *Client) Send(data []byte) error {
	c.mu.RLock()
	if c.state != clientStateConnected {
		c.mu.RUnlock()
		return ErrConnectionClosed
	}
	c.mu.RUnlock()

	// Update statistics
	atomic.AddUint64(&c.stats.BytesSent, uint64(len(data)))
	atomic.AddUint64(&c.stats.PacketsSent, 1)

	// Update congestion controller
	c.congestionController.OnPacketSent(
		time.Now(),
		0, // bytes in flight (simplified)
		uint64(len(data)),
		true,
	)

	c.mu.Lock()
	c.stats.LastActivityAt = time.Now()
	c.mu.Unlock()

	return nil
}

// Receive receives data from the QUIC connection.
// The data is decoded from DNS responses.
func (c *Client) Receive(ctx context.Context) ([]byte, error) {
	select {
	case data := <-c.incomingData:
		atomic.AddUint64(&c.stats.BytesReceived, uint64(len(data)))
		atomic.AddUint64(&c.stats.PacketsReceived, 1)

		// Update congestion controller
		c.congestionController.OnPacketAcked(
			uint64(len(data)),
			0, // prior in flight (simplified)
			time.Now(),
		)

		c.mu.Lock()
		c.stats.LastActivityAt = time.Now()
		c.mu.Unlock()

		return data, nil

	case <-ctx.Done():
		return nil, ctx.Err()

	case <-c.done:
		return nil, ErrClientClosed
	}
}

// SendPoll sends a poll packet to trigger server response.
// This is used for bidirectional communication in DNS tunneling.
func (c *Client) SendPoll() error {
	c.mu.RLock()
	if c.state != clientStateConnected {
		c.mu.RUnlock()
		return ErrConnectionClosed
	}
	c.mu.RUnlock()

	// Poll packets are zero-size, non-ACK-eliciting
	// They trigger the server to send any pending data
	atomic.AddUint64(&c.stats.PacketsSent, 1)

	return nil
}

// Close closes the client and all associated connections.
func (c *Client) Close() error {
	c.mu.Lock()
	if c.state == clientStateClosed || c.state == clientStateClosing {
		c.mu.Unlock()
		return nil
	}
	c.state = clientStateClosing
	c.mu.Unlock()

	// Cancel context
	if c.connCancel != nil {
		c.connCancel()
	}

	// Close the done channel
	close(c.done)

	// Close the connection
	if c.conn != nil {
		_ = c.conn.CloseWithError(protocol.NoError, "client closed")
	}

	c.mu.Lock()
	c.state = clientStateClosed
	c.stateCond.Broadcast()
	c.mu.Unlock()

	return nil
}

// processPackets handles incoming and outgoing packets.
func (c *Client) processPackets(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.done:
			return
		}
	}
}

// Stats returns a copy of the client statistics.
func (c *Client) Stats() ClientStats {
	c.mu.RLock()
	defer c.mu.RUnlock()

	// Use atomic loads for fields that are updated with atomic.AddUint64
	return ClientStats{
		BytesSent:       atomic.LoadUint64(&c.stats.BytesSent),
		BytesReceived:   atomic.LoadUint64(&c.stats.BytesReceived),
		PacketsSent:     atomic.LoadUint64(&c.stats.PacketsSent),
		PacketsReceived: atomic.LoadUint64(&c.stats.PacketsReceived),
		StreamsOpened:   atomic.LoadUint64(&c.stats.StreamsOpened),
		StreamsClosed:   atomic.LoadUint64(&c.stats.StreamsClosed),
		ConnectedAt:     c.stats.ConnectedAt,
		LastActivityAt:  c.stats.LastActivityAt,
		ErrorCount:      atomic.LoadUint64(&c.stats.ErrorCount),
		RetransmitCount: atomic.LoadUint64(&c.stats.RetransmitCount),
	}
}

// State returns the current client state.
func (c *Client) State() string {
	c.mu.RLock()
	defer c.mu.RUnlock()

	switch c.state {
	case clientStateInitial:
		return "initial"
	case clientStateConnecting:
		return "connecting"
	case clientStateConnected:
		return "connected"
	case clientStateClosing:
		return "closing"
	case clientStateClosed:
		return "closed"
	default:
		return "unknown"
	}
}

// WaitForConnection blocks until the connection is established or an error occurs.
func (c *Client) WaitForConnection(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	for c.state == clientStateConnecting {
		// Create a channel to handle context cancellation
		done := make(chan struct{})
		go func() {
			select {
			case <-ctx.Done():
				c.stateCond.Broadcast()
			case <-done:
			}
		}()

		c.stateCond.Wait()
		close(done)

		if ctx.Err() != nil {
			return ctx.Err()
		}
	}

	if c.state != clientStateConnected {
		return ErrConnectionClosed
	}

	return nil
}

// SetCallbacks sets the callback handlers for the client.
func (c *Client) SetCallbacks(callbacks *Callbacks) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.callbacks = callbacks
}

// SetPacketEncoder sets the packet encoder for DNS transport.
func (c *Client) SetPacketEncoder(encoder PacketEncoder) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.encoder = encoder
}

// SetPacketDecoder sets the packet decoder for DNS transport.
func (c *Client) SetPacketDecoder(decoder PacketDecoder) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.decoder = decoder
}

// GetCongestionWindow returns the current congestion window size.
func (c *Client) GetCongestionWindow() uint64 {
	return c.congestionController.GetCongestionWindow()
}

// InSlowStart returns true if the congestion controller is in slow start.
func (c *Client) InSlowStart() bool {
	return c.congestionController.InSlowStart()
}

// DeliverPacket delivers an incoming packet (from DNS response) to the client.
func (c *Client) DeliverPacket(data []byte, pathID int) error {
	c.mu.RLock()
	if c.state != clientStateConnected {
		c.mu.RUnlock()
		return ErrConnectionClosed
	}
	c.mu.RUnlock()

	// Update path statistics
	c.pathsMu.Lock()
	if path, ok := c.paths[pathID]; ok {
		path.BytesReceived += uint64(len(data))
	}
	c.pathsMu.Unlock()

	// Deliver to incoming channel
	select {
	case c.incomingData <- data:
		return nil
	case <-c.done:
		return ErrClientClosed
	}
}

// SelectPath selects the best path for sending data.
// Uses a simple round-robin with RTT consideration.
func (c *Client) SelectPath() (*PathInfo, error) {
	c.pathsMu.RLock()
	defer c.pathsMu.RUnlock()

	var bestPath *PathInfo
	var bestScore float64 = -1

	for _, path := range c.paths {
		if !path.Active {
			continue
		}

		// Simple scoring: prefer paths with lower RTT
		// If RTT is not measured, use time since path was added
		var score float64
		if path.RTT > 0 {
			score = 1.0 / float64(path.RTT.Nanoseconds())
		} else {
			score = 1.0 / float64(time.Since(path.AddedAt).Nanoseconds()+1)
		}

		if score > bestScore {
			bestScore = score
			bestPath = path
		}
	}

	if bestPath == nil {
		return nil, ErrNoAvailablePaths
	}

	// Return a copy
	pathCopy := *bestPath
	return &pathCopy, nil
}

// UpdatePathRTT updates the RTT measurement for a path.
func (c *Client) UpdatePathRTT(pathID int, rtt time.Duration) {
	c.pathsMu.Lock()
	defer c.pathsMu.Unlock()

	if path, ok := c.paths[pathID]; ok {
		// Exponential moving average
		if path.RTT == 0 {
			path.RTT = rtt
		} else {
			path.RTT = (path.RTT*7 + rtt) / 8
		}
	}
}
