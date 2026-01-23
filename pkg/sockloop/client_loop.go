package sockloop

import (
	"context"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/aminsaedi/dns-go-core/pkg/dns"
	"github.com/aminsaedi/dns-go-core/pkg/protocol"
)

// ClientLoopConfig holds configuration for the client packet loop
type ClientLoopConfig struct {
	// BaseConfig is the base loop configuration
	BaseConfig *LoopConfig

	// DNSTimeout is the timeout for DNS queries
	DNSTimeout time.Duration

	// PollInterval is the interval between poll messages
	PollInterval time.Duration

	// MaxRetries is the maximum number of retries for failed queries
	MaxRetries int

	// EnableMultipath enables sending to multiple resolvers
	EnableMultipath bool
}

// DefaultClientLoopConfig returns default client loop configuration
func DefaultClientLoopConfig() *ClientLoopConfig {
	return &ClientLoopConfig{
		BaseConfig:      DefaultLoopConfig(),
		DNSTimeout:      2 * time.Second,
		PollInterval:    50 * time.Millisecond,
		MaxRetries:      3,
		EnableMultipath: true,
	}
}

// ResolverInfo holds information about a DNS resolver
type ResolverInfo struct {
	// ID is the resolver identifier
	ID int

	// Addr is the resolver address
	Addr *net.UDPAddr

	// Conn is the UDP connection to the resolver
	Conn *net.UDPConn

	// RTT is the estimated round-trip time
	RTT time.Duration

	// Available indicates if the resolver is available
	Available bool

	// LastResponse is the time of the last response
	LastResponse time.Time

	// Stats
	QueriesSent   uint64
	ResponsesRecv uint64
	Timeouts      uint64
	Errors        uint64
}

// ClientLoop is the packet processing loop for the client
type ClientLoop struct {
	*BaseLoop

	// config is the client-specific configuration
	config *ClientLoopConfig

	// codec is the DNS client codec
	codec *dns.ClientCodec

	// resolvers holds all resolvers
	resolvers map[int]*ResolverInfo

	// resolverMu protects resolvers
	resolverMu sync.RWMutex

	// pendingQueries tracks queries waiting for responses
	pendingQueries map[uint16]*pendingQuery

	// pendingMu protects pendingQueries
	pendingMu sync.RWMutex

	// currentResolver is the current resolver for round-robin (atomic)
	currentResolver atomic.Int64

	// onResponse is called when a response is received
	onResponse func(pathID int, data []byte)

	// onPollResponse is called when a poll response is received
	onPollResponse func(pathID int, data []byte)

	// onError is called when an error occurs
	onError func(error)
}

// pendingQuery tracks a pending DNS query
type pendingQuery struct {
	MessageID uint16
	PathID    int
	Data      []byte
	SentAt    time.Time
	Retries   int
	Response  chan []byte
	Ctx       context.Context
}

// NewClientLoop creates a new client packet loop
func NewClientLoop(config *ClientLoopConfig, codec *dns.ClientCodec) *ClientLoop {
	if config == nil {
		config = DefaultClientLoopConfig()
	}
	if config.BaseConfig == nil {
		config.BaseConfig = DefaultLoopConfig()
	}

	baseLoop := NewBaseLoop(config.BaseConfig, nil)

	return &ClientLoop{
		BaseLoop:       baseLoop,
		config:         config,
		codec:          codec,
		resolvers:      make(map[int]*ResolverInfo),
		pendingQueries: make(map[uint16]*pendingQuery),
	}
}

// SetCallbacks sets the callback functions
func (l *ClientLoop) SetCallbacks(onResponse, onPollResponse func(int, []byte), onError func(error)) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.onResponse = onResponse
	l.onPollResponse = onPollResponse
	l.onError = onError
}

// AddResolver adds a DNS resolver
func (l *ClientLoop) AddResolver(id int, addr *net.UDPAddr) error {
	l.resolverMu.Lock()
	defer l.resolverMu.Unlock()

	// Check if already exists
	if _, exists := l.resolvers[id]; exists {
		return nil
	}

	// Create UDP connection
	conn, err := net.DialUDP("udp", nil, addr)
	if err != nil {
		return err
	}

	l.resolvers[id] = &ResolverInfo{
		ID:        id,
		Addr:      addr,
		Conn:      conn,
		RTT:       100 * time.Millisecond, // Initial estimate
		Available: true,
	}

	return nil
}

// RemoveResolver removes a DNS resolver
func (l *ClientLoop) RemoveResolver(id int) error {
	l.resolverMu.Lock()
	defer l.resolverMu.Unlock()

	resolver, exists := l.resolvers[id]
	if !exists {
		return nil
	}

	if resolver.Conn != nil {
		resolver.Conn.Close()
	}

	delete(l.resolvers, id)
	return nil
}

// GetResolvers returns all resolvers
func (l *ClientLoop) GetResolvers() []*ResolverInfo {
	l.resolverMu.RLock()
	defer l.resolverMu.RUnlock()

	resolvers := make([]*ResolverInfo, 0, len(l.resolvers))
	for _, r := range l.resolvers {
		resolvers = append(resolvers, r)
	}
	return resolvers
}

// selectResolver selects the next resolver using round-robin
func (l *ClientLoop) selectResolver() *ResolverInfo {
	l.resolverMu.RLock()
	defer l.resolverMu.RUnlock()

	if len(l.resolvers) == 0 {
		return nil
	}

	// Find available resolvers
	var available []*ResolverInfo
	for _, r := range l.resolvers {
		if r.Available {
			available = append(available, r)
		}
	}

	if len(available) == 0 {
		// No available resolvers, try any
		for _, r := range l.resolvers {
			return r
		}
		return nil
	}

	// Round-robin selection (atomic increment)
	idx := int(l.currentResolver.Add(1)) % len(available)
	return available[idx]
}

// Start starts the client loop
func (l *ClientLoop) Start() error {
	if !atomic.CompareAndSwapInt32(&l.state, int32(LoopStateInitial), int32(LoopStateRunning)) {
		return ErrLoopRunning
	}

	// Start receive loops for each resolver
	l.resolverMu.RLock()
	for _, resolver := range l.resolvers {
		l.wg.Add(1)
		go l.receiveLoop(resolver)
	}
	l.resolverMu.RUnlock()

	// Start the send loop
	l.wg.Add(1)
	go l.sendLoop()

	// Start the timeout checker
	l.wg.Add(1)
	go l.timeoutLoop()

	return nil
}

// Stop stops the client loop
func (l *ClientLoop) Stop() {
	l.BaseLoop.Stop()

	// Close all resolver connections
	l.resolverMu.Lock()
	for _, resolver := range l.resolvers {
		if resolver.Conn != nil {
			resolver.Conn.Close()
		}
	}
	l.resolverMu.Unlock()
}

// sendLoop processes the send queue
func (l *ClientLoop) sendLoop() {
	defer l.wg.Done()

	for {
		select {
		case <-l.ctx.Done():
			return

		case pkt := <-l.sendQueue.Items():
			if pkt == nil {
				continue
			}
			l.sendPacket(pkt)
			l.packetPool.Put(pkt)
		}
	}
}

// sendPacket sends a packet to a resolver
func (l *ClientLoop) sendPacket(pkt *Packet) {
	// Encode the data into a DNS query
	queryData, msgID, err := l.codec.EncodeQuery(pkt.Data)
	if err != nil {
		l.RecordEncodeError()
		return
	}

	// Select resolver(s)
	var resolvers []*ResolverInfo
	if l.config.EnableMultipath && pkt.PathID < 0 {
		// Send to all resolvers
		resolvers = l.GetResolvers()
	} else if pkt.PathID >= 0 {
		// Send to specific resolver
		l.resolverMu.RLock()
		if r, ok := l.resolvers[pkt.PathID]; ok {
			resolvers = []*ResolverInfo{r}
		}
		l.resolverMu.RUnlock()
	} else {
		// Select single resolver
		resolver := l.selectResolver()
		if resolver != nil {
			resolvers = []*ResolverInfo{resolver}
		}
	}

	if len(resolvers) == 0 {
		l.RecordSendError()
		return
	}

	// Track pending query (only for first resolver)
	pending := &pendingQuery{
		MessageID: msgID,
		PathID:    resolvers[0].ID,
		Data:      pkt.Data,
		SentAt:    time.Now(),
		Retries:   0,
		Response:  make(chan []byte, 1),
		Ctx:       l.ctx,
	}

	l.pendingMu.Lock()
	l.pendingQueries[msgID] = pending
	l.pendingMu.Unlock()

	// Send to resolver(s)
	for _, resolver := range resolvers {
		if resolver.Conn != nil {
			n, err := resolver.Conn.Write(queryData)
			if err != nil {
				l.RecordSendError()
				atomic.AddUint64(&resolver.Errors, 1)
				continue
			}
			l.RecordSend(n)
			atomic.AddUint64(&resolver.QueriesSent, 1)
		}
	}
}

// receiveLoop receives packets from a resolver
func (l *ClientLoop) receiveLoop(resolver *ResolverInfo) {
	defer l.wg.Done()

	buffer := make([]byte, protocol.EDNS0UDPSize)

	for {
		select {
		case <-l.ctx.Done():
			return
		default:
		}

		// Set read deadline
		if resolver.Conn != nil {
			_ = resolver.Conn.SetReadDeadline(time.Now().Add(l.config.BaseConfig.ReceiveTimeout))
		}

		n, err := resolver.Conn.Read(buffer)
		if err != nil {
			if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
				continue
			}
			// Check if we're shutting down
			select {
			case <-l.ctx.Done():
				return
			default:
				l.RecordReceiveError()
				continue
			}
		}

		l.RecordReceive(n)
		atomic.AddUint64(&resolver.ResponsesRecv, 1)
		resolver.LastResponse = time.Now()

		// Process the response
		l.processResponse(resolver, buffer[:n])
	}
}

// processResponse processes a DNS response
func (l *ClientLoop) processResponse(resolver *ResolverInfo, data []byte) {
	// Decode the response
	payload, rcode, err := l.codec.DecodeResponse(data)
	if err != nil {
		l.RecordDecodeError()
		return
	}

	// NXDOMAIN means no data (poll response)
	if rcode == dns.RcodeNameError || len(payload) == 0 {
		if l.onPollResponse != nil {
			l.onPollResponse(resolver.ID, nil)
		}
		return
	}

	// Extract message ID from DNS response to match pending query
	if len(data) >= 2 {
		msgID := uint16(data[0])<<8 | uint16(data[1])

		l.pendingMu.Lock()
		pending, ok := l.pendingQueries[msgID]
		if ok {
			delete(l.pendingQueries, msgID)

			// Update RTT
			rtt := time.Since(pending.SentAt)
			resolver.RTT = rtt
		}
		l.pendingMu.Unlock()

		if ok && pending.Response != nil {
			select {
			case pending.Response <- payload:
			default:
			}
		}
	}

	// Call response callback
	if l.onResponse != nil && len(payload) > 0 {
		l.onResponse(resolver.ID, payload)
	}
}

// timeoutLoop checks for timed out queries
func (l *ClientLoop) timeoutLoop() {
	defer l.wg.Done()

	ticker := time.NewTicker(l.config.DNSTimeout / 2)
	defer ticker.Stop()

	for {
		select {
		case <-l.ctx.Done():
			return
		case <-ticker.C:
			l.checkTimeouts()
		}
	}
}

// checkTimeouts checks for and handles timed out queries
func (l *ClientLoop) checkTimeouts() {
	now := time.Now()
	var timedOut []*pendingQuery

	l.pendingMu.Lock()
	for msgID, pending := range l.pendingQueries {
		if now.Sub(pending.SentAt) > l.config.DNSTimeout {
			timedOut = append(timedOut, pending)
			delete(l.pendingQueries, msgID)
		}
	}
	l.pendingMu.Unlock()

	// Handle timed out queries
	for _, pending := range timedOut {
		if pending.Retries < l.config.MaxRetries {
			// Retry
			pending.Retries++
			pending.SentAt = time.Now()

			// Re-queue for sending
			pkt := l.packetPool.Get()
			pkt.SetData(pending.Data)
			pkt.PathID = -1 // Use different resolver
			pkt.Timestamp = time.Now()
			l.sendQueue.Enqueue(pkt)
		} else {
			// Mark resolver as potentially unavailable
			l.resolverMu.Lock()
			if resolver, ok := l.resolvers[pending.PathID]; ok {
				atomic.AddUint64(&resolver.Timeouts, 1)
			}
			l.resolverMu.Unlock()
		}
	}
}

// SendData sends data to the server
func (l *ClientLoop) SendData(data []byte, pathID int) bool {
	return l.QueueSendData(data, nil, pathID)
}

// SendDataToAll sends data to all resolvers
func (l *ClientLoop) SendDataToAll(data []byte) bool {
	return l.QueueSendData(data, nil, -1)
}

// SendPoll sends a poll message
func (l *ClientLoop) SendPoll(pathID int) bool {
	pkt := l.packetPool.Get()
	pkt.Data = nil // Empty data = poll
	pkt.PathID = pathID
	pkt.IsPoll = true
	pkt.Timestamp = time.Now()

	return l.sendQueue.Enqueue(pkt)
}

// SendPollToAll sends a poll message to all resolvers
func (l *ClientLoop) SendPollToAll() {
	l.resolverMu.RLock()
	defer l.resolverMu.RUnlock()

	for id := range l.resolvers {
		l.SendPoll(id)
	}
}

// ClientLoopStats holds statistics for the client loop
type ClientLoopStats struct {
	// Base stats
	LoopStats

	// Query stats
	QueriesSent       uint64
	ResponsesReceived uint64
	Timeouts          uint64
	Retries           uint64

	// Resolver stats
	ResolverCount int
}

// Stats returns the client loop statistics
func (l *ClientLoop) Stats() ClientLoopStats {
	baseStats := l.BaseLoop.Stats()

	l.resolverMu.RLock()
	resolverCount := len(l.resolvers)
	l.resolverMu.RUnlock()

	l.pendingMu.RLock()
	pendingCount := len(l.pendingQueries)
	l.pendingMu.RUnlock()

	return ClientLoopStats{
		LoopStats:         baseStats,
		QueriesSent:       baseStats.PacketsSent,
		ResponsesReceived: baseStats.PacketsReceived,
		Timeouts:          uint64(pendingCount), // Approximate
		ResolverCount:     resolverCount,
	}
}

// ResolverStats returns statistics for all resolvers
func (l *ClientLoop) ResolverStats() []ResolverInfo {
	l.resolverMu.RLock()
	defer l.resolverMu.RUnlock()

	stats := make([]ResolverInfo, 0, len(l.resolvers))
	for _, r := range l.resolvers {
		stats = append(stats, ResolverInfo{
			ID:            r.ID,
			Addr:          r.Addr,
			RTT:           r.RTT,
			Available:     r.Available,
			LastResponse:  r.LastResponse,
			QueriesSent:   atomic.LoadUint64(&r.QueriesSent),
			ResponsesRecv: atomic.LoadUint64(&r.ResponsesRecv),
			Timeouts:      atomic.LoadUint64(&r.Timeouts),
			Errors:        atomic.LoadUint64(&r.Errors),
		})
	}
	return stats
}
