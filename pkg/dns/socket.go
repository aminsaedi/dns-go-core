package dns

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/aminsaedi/dns-go-core/pkg/protocol"
)

// Common socket errors
var (
	ErrSocketClosed     = errors.New("socket closed")
	ErrWriteTimeout     = errors.New("write timeout")
	ErrReadTimeout      = errors.New("read timeout")
	ErrBufferTooSmall   = errors.New("buffer too small")
	ErrInvalidAddress   = errors.New("invalid address")
	ErrSocketNotReady   = errors.New("socket not ready")
	ErrResolverNotFound = errors.New("resolver not found")
)

// DummyAddr is the dummy source address used for QUIC path management.
// This allows all incoming packets to appear as coming from a single path
// while we track the real addresses separately.
var DummyAddr = &net.UDPAddr{
	IP:   net.ParseIP(protocol.DummyAddress),
	Port: protocol.DummyPort,
}

// SocketConfig holds configuration for UDP sockets
type SocketConfig struct {
	// ReadBufferSize is the size of the read buffer (default: EDNS0UDPSize)
	ReadBufferSize int

	// WriteBufferSize is the size of the write buffer (default: EDNS0UDPSize)
	WriteBufferSize int

	// ReadTimeout is the timeout for read operations
	ReadTimeout time.Duration

	// WriteTimeout is the timeout for write operations
	WriteTimeout time.Duration

	// EnableGSO enables Generic Segmentation Offload if available
	EnableGSO bool
}

// DefaultSocketConfig returns a SocketConfig with sensible defaults
func DefaultSocketConfig() *SocketConfig {
	return &SocketConfig{
		ReadBufferSize:  protocol.EDNS0UDPSize,
		WriteBufferSize: protocol.EDNS0UDPSize,
		ReadTimeout:     2 * time.Second,
		WriteTimeout:    1 * time.Second,
		EnableGSO:       false,
	}
}

// Packet represents a UDP packet with metadata
type Packet struct {
	// Data is the packet payload
	Data []byte

	// PeerAddr is the remote address
	PeerAddr *net.UDPAddr

	// LocalAddr is the local address (for server)
	LocalAddr *net.UDPAddr

	// PathID identifies which path/resolver this packet came from
	PathID int

	// Timestamp is when the packet was received/sent
	Timestamp time.Time
}

// PacketPool manages a pool of reusable Packet objects
type PacketPool struct {
	pool       sync.Pool
	bufferSize int
}

// NewPacketPool creates a new packet pool
func NewPacketPool(bufferSize int) *PacketPool {
	if bufferSize <= 0 {
		bufferSize = protocol.EDNS0UDPSize
	}
	return &PacketPool{
		bufferSize: bufferSize,
		pool: sync.Pool{
			New: func() interface{} {
				return &Packet{
					Data: make([]byte, 0, bufferSize),
				}
			},
		},
	}
}

// Get retrieves a packet from the pool
func (p *PacketPool) Get() *Packet {
	pkt := p.pool.Get().(*Packet)
	pkt.Reset()
	return pkt
}

// Put returns a packet to the pool
func (p *PacketPool) Put(pkt *Packet) {
	if pkt != nil {
		p.pool.Put(pkt)
	}
}

// Reset clears all fields of the packet for reuse
func (pkt *Packet) Reset() {
	pkt.Data = pkt.Data[:0]
	pkt.PeerAddr = nil
	pkt.LocalAddr = nil
	pkt.PathID = 0
	pkt.Timestamp = time.Time{}
}

// SetData sets the packet data, reusing the underlying buffer
func (pkt *Packet) SetData(data []byte) {
	pkt.Data = append(pkt.Data[:0], data...)
}

// UDPListener provides UDP socket listening for the DNS server.
// It handles receiving DNS queries and sending responses.
type UDPListener struct {
	conn   *net.UDPConn
	addr   *net.UDPAddr
	config *SocketConfig

	packetPool *PacketPool

	closed   atomic.Bool
	closedCh chan struct{}

	// Stats
	packetsReceived atomic.Uint64
	packetsSent     atomic.Uint64
	bytesReceived   atomic.Uint64
	bytesSent       atomic.Uint64
	readErrors      atomic.Uint64
	writeErrors     atomic.Uint64
}

// NewUDPListener creates a new UDP listener on the specified address
func NewUDPListener(address string, config *SocketConfig) (*UDPListener, error) {
	if config == nil {
		config = DefaultSocketConfig()
	}

	addr, err := net.ResolveUDPAddr("udp", address)
	if err != nil {
		return nil, errors.Join(ErrInvalidAddress, err)
	}

	conn, err := net.ListenUDP("udp", addr)
	if err != nil {
		return nil, err
	}

	// Set socket buffer sizes
	if err := conn.SetReadBuffer(config.ReadBufferSize * 100); err != nil {
		// Non-fatal, just log
	}
	if err := conn.SetWriteBuffer(config.WriteBufferSize * 100); err != nil {
		// Non-fatal, just log
	}

	return &UDPListener{
		conn:       conn,
		addr:       addr,
		config:     config,
		packetPool: NewPacketPool(config.ReadBufferSize),
		closedCh:   make(chan struct{}),
	}, nil
}

// LocalAddr returns the local address the listener is bound to
func (l *UDPListener) LocalAddr() net.Addr {
	return l.conn.LocalAddr()
}

// ReadPacket reads a packet from the socket.
// Returns a Packet that should be returned to the pool after use.
func (l *UDPListener) ReadPacket() (*Packet, error) {
	if l.closed.Load() {
		return nil, ErrSocketClosed
	}

	pkt := l.packetPool.Get()
	buf := make([]byte, l.config.ReadBufferSize)

	// Set read deadline if configured
	if l.config.ReadTimeout > 0 {
		_ = l.conn.SetReadDeadline(time.Now().Add(l.config.ReadTimeout))
	}

	n, remoteAddr, err := l.conn.ReadFromUDP(buf)
	if err != nil {
		l.readErrors.Add(1)
		l.packetPool.Put(pkt)
		if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
			return nil, ErrReadTimeout
		}
		return nil, err
	}

	pkt.SetData(buf[:n])
	pkt.PeerAddr = remoteAddr
	pkt.LocalAddr = l.addr
	pkt.Timestamp = time.Now()

	l.packetsReceived.Add(1)
	l.bytesReceived.Add(uint64(n))

	return pkt, nil
}

// WritePacket sends a packet to the specified address
func (l *UDPListener) WritePacket(data []byte, addr *net.UDPAddr) error {
	if l.closed.Load() {
		return ErrSocketClosed
	}

	// Set write deadline if configured
	if l.config.WriteTimeout > 0 {
		_ = l.conn.SetWriteDeadline(time.Now().Add(l.config.WriteTimeout))
	}

	n, err := l.conn.WriteToUDP(data, addr)
	if err != nil {
		l.writeErrors.Add(1)
		if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
			return ErrWriteTimeout
		}
		return err
	}

	l.packetsSent.Add(1)
	l.bytesSent.Add(uint64(n))

	return nil
}

// ReleasePacket returns a packet to the pool
func (l *UDPListener) ReleasePacket(pkt *Packet) {
	l.packetPool.Put(pkt)
}

// Close closes the listener
func (l *UDPListener) Close() error {
	if l.closed.Swap(true) {
		return nil // Already closed
	}
	close(l.closedCh)
	return l.conn.Close()
}

// IsClosed returns whether the listener is closed
func (l *UDPListener) IsClosed() bool {
	return l.closed.Load()
}

// Stats returns socket statistics
func (l *UDPListener) Stats() map[string]uint64 {
	return map[string]uint64{
		"packets_received": l.packetsReceived.Load(),
		"packets_sent":     l.packetsSent.Load(),
		"bytes_received":   l.bytesReceived.Load(),
		"bytes_sent":       l.bytesSent.Load(),
		"read_errors":      l.readErrors.Load(),
		"write_errors":     l.writeErrors.Load(),
	}
}

// UDPClient provides UDP socket client functionality for DNS queries.
// It manages connections to multiple DNS resolvers.
type UDPClient struct {
	resolvers []*ResolverConnection
	config    *SocketConfig

	packetPool *PacketPool

	mu       sync.RWMutex
	closed   atomic.Bool
	closedCh chan struct{}

	// Stats
	queriesSent       atomic.Uint64
	responsesReceived atomic.Uint64
	bytesSent         atomic.Uint64
	bytesReceived     atomic.Uint64
	sendErrors        atomic.Uint64
	receiveErrors     atomic.Uint64
}

// ResolverConnection represents a connection to a single DNS resolver
type ResolverConnection struct {
	// Addr is the resolver address
	Addr *net.UDPAddr

	// PathID is the identifier for this resolver/path
	PathID int

	// conn is the UDP connection (may be nil if using shared socket)
	conn *net.UDPConn

	// Active indicates if this resolver is currently active
	Active bool

	// Stats
	QueriesSent       atomic.Uint64
	ResponsesReceived atomic.Uint64
	LastResponseTime  atomic.Int64
}

// NewUDPClient creates a new UDP client for DNS queries
func NewUDPClient(config *SocketConfig) *UDPClient {
	if config == nil {
		config = DefaultSocketConfig()
	}

	return &UDPClient{
		resolvers:  make([]*ResolverConnection, 0),
		config:     config,
		packetPool: NewPacketPool(config.ReadBufferSize),
		closedCh:   make(chan struct{}),
	}
}

// AddResolver adds a DNS resolver to the client
func (c *UDPClient) AddResolver(address string) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed.Load() {
		return -1, ErrSocketClosed
	}

	addr, err := net.ResolveUDPAddr("udp", address)
	if err != nil {
		return -1, errors.Join(ErrInvalidAddress, err)
	}

	// Create a connection for this resolver
	conn, err := net.DialUDP("udp", nil, addr)
	if err != nil {
		return -1, err
	}

	// Set socket buffer sizes
	_ = conn.SetReadBuffer(c.config.ReadBufferSize * 10)
	_ = conn.SetWriteBuffer(c.config.WriteBufferSize * 10)

	pathID := len(c.resolvers)
	resolver := &ResolverConnection{
		Addr:   addr,
		PathID: pathID,
		conn:   conn,
		Active: true,
	}

	c.resolvers = append(c.resolvers, resolver)
	return pathID, nil
}

// RemoveResolver removes a resolver by path ID
func (c *UDPClient) RemoveResolver(pathID int) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if pathID < 0 || pathID >= len(c.resolvers) {
		return ErrResolverNotFound
	}

	resolver := c.resolvers[pathID]
	if resolver.conn != nil {
		resolver.conn.Close()
	}
	resolver.Active = false

	return nil
}

// SendQuery sends a DNS query to a specific resolver
func (c *UDPClient) SendQuery(data []byte, pathID int) error {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if c.closed.Load() {
		return ErrSocketClosed
	}

	if pathID < 0 || pathID >= len(c.resolvers) {
		return ErrResolverNotFound
	}

	resolver := c.resolvers[pathID]
	if !resolver.Active || resolver.conn == nil {
		return ErrResolverNotFound
	}

	// Set write deadline if configured
	if c.config.WriteTimeout > 0 {
		_ = resolver.conn.SetWriteDeadline(time.Now().Add(c.config.WriteTimeout))
	}

	n, err := resolver.conn.Write(data)
	if err != nil {
		c.sendErrors.Add(1)
		if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
			return ErrWriteTimeout
		}
		return err
	}

	resolver.QueriesSent.Add(1)
	c.queriesSent.Add(1)
	c.bytesSent.Add(uint64(n))

	return nil
}

// SendQueryToAll sends a DNS query to all active resolvers
func (c *UDPClient) SendQueryToAll(data []byte) error {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if c.closed.Load() {
		return ErrSocketClosed
	}

	var lastErr error
	sent := 0
	for _, resolver := range c.resolvers {
		if resolver.Active && resolver.conn != nil {
			if err := c.sendQueryLocked(resolver, data); err != nil {
				lastErr = err
			} else {
				sent++
			}
		}
	}

	if sent == 0 && lastErr != nil {
		return lastErr
	}
	return nil
}

// sendQueryLocked sends a query to a resolver (caller must hold lock)
func (c *UDPClient) sendQueryLocked(resolver *ResolverConnection, data []byte) error {
	if c.config.WriteTimeout > 0 {
		_ = resolver.conn.SetWriteDeadline(time.Now().Add(c.config.WriteTimeout))
	}

	n, err := resolver.conn.Write(data)
	if err != nil {
		c.sendErrors.Add(1)
		return err
	}

	resolver.QueriesSent.Add(1)
	c.queriesSent.Add(1)
	c.bytesSent.Add(uint64(n))

	return nil
}

// ReceiveResponse receives a response from a specific resolver
func (c *UDPClient) ReceiveResponse(pathID int) (*Packet, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if c.closed.Load() {
		return nil, ErrSocketClosed
	}

	if pathID < 0 || pathID >= len(c.resolvers) {
		return nil, ErrResolverNotFound
	}

	resolver := c.resolvers[pathID]
	if !resolver.Active || resolver.conn == nil {
		return nil, ErrResolverNotFound
	}

	pkt := c.packetPool.Get()
	buf := make([]byte, c.config.ReadBufferSize)

	// Set read deadline if configured
	if c.config.ReadTimeout > 0 {
		_ = resolver.conn.SetReadDeadline(time.Now().Add(c.config.ReadTimeout))
	}

	n, err := resolver.conn.Read(buf)
	if err != nil {
		c.receiveErrors.Add(1)
		c.packetPool.Put(pkt)
		if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
			return nil, ErrReadTimeout
		}
		return nil, err
	}

	pkt.SetData(buf[:n])
	pkt.PeerAddr = resolver.Addr
	pkt.PathID = pathID
	pkt.Timestamp = time.Now()

	resolver.ResponsesReceived.Add(1)
	resolver.LastResponseTime.Store(time.Now().UnixNano())
	c.responsesReceived.Add(1)
	c.bytesReceived.Add(uint64(n))

	return pkt, nil
}

// ReceiveResponseWithContext receives a response with context cancellation
func (c *UDPClient) ReceiveResponseWithContext(ctx context.Context, pathID int) (*Packet, error) {
	// Create a channel for the result
	type result struct {
		pkt *Packet
		err error
	}
	resultCh := make(chan result, 1)

	go func() {
		pkt, err := c.ReceiveResponse(pathID)
		resultCh <- result{pkt, err}
	}()

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case r := <-resultCh:
		return r.pkt, r.err
	}
}

// ReleasePacket returns a packet to the pool
func (c *UDPClient) ReleasePacket(pkt *Packet) {
	c.packetPool.Put(pkt)
}

// GetResolvers returns information about all resolvers
func (c *UDPClient) GetResolvers() []*ResolverInfo {
	c.mu.RLock()
	defer c.mu.RUnlock()

	infos := make([]*ResolverInfo, len(c.resolvers))
	for i, r := range c.resolvers {
		infos[i] = &ResolverInfo{
			Address:           r.Addr.String(),
			PathID:            r.PathID,
			Active:            r.Active,
			QueriesSent:       r.QueriesSent.Load(),
			ResponsesReceived: r.ResponsesReceived.Load(),
		}
		if lastResp := r.LastResponseTime.Load(); lastResp > 0 {
			infos[i].LastResponseTime = time.Unix(0, lastResp)
		}
	}
	return infos
}

// ResolverInfo contains information about a resolver
type ResolverInfo struct {
	Address           string
	PathID            int
	Active            bool
	QueriesSent       uint64
	ResponsesReceived uint64
	LastResponseTime  time.Time
}

// Close closes all resolver connections
func (c *UDPClient) Close() error {
	if c.closed.Swap(true) {
		return nil // Already closed
	}
	close(c.closedCh)

	c.mu.Lock()
	defer c.mu.Unlock()

	for _, resolver := range c.resolvers {
		if resolver.conn != nil {
			resolver.conn.Close()
		}
	}

	return nil
}

// IsClosed returns whether the client is closed
func (c *UDPClient) IsClosed() bool {
	return c.closed.Load()
}

// Stats returns client statistics
func (c *UDPClient) Stats() map[string]uint64 {
	return map[string]uint64{
		"queries_sent":       c.queriesSent.Load(),
		"responses_received": c.responsesReceived.Load(),
		"bytes_sent":         c.bytesSent.Load(),
		"bytes_received":     c.bytesReceived.Load(),
		"send_errors":        c.sendErrors.Load(),
		"receive_errors":     c.receiveErrors.Load(),
	}
}

// GetDummyAddr returns the dummy address used for path management
func GetDummyAddr() *net.UDPAddr {
	return &net.UDPAddr{
		IP:   net.ParseIP(protocol.DummyAddress),
		Port: protocol.DummyPort,
	}
}

// IsDummyAddr checks if an address is the dummy address
func IsDummyAddr(addr net.Addr) bool {
	if udpAddr, ok := addr.(*net.UDPAddr); ok {
		return udpAddr.IP.Equal(DummyAddr.IP) && udpAddr.Port == DummyAddr.Port
	}
	return false
}

// AddressToKey converts a UDP address to a string key for maps
func AddressToKey(addr *net.UDPAddr) string {
	if addr == nil {
		return ""
	}
	return fmt.Sprintf("%s:%d", addr.IP.String(), addr.Port)
}
