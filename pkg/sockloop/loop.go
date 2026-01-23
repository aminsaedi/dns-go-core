// Package sockloop provides packet processing loops for DNS tunneling.
// It manages the sending and receiving of DNS packets with support for
// batched operations and multipath routing.
package sockloop

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/aminsaedi/dns-go-core/pkg/protocol"
)

// Common errors
var (
	ErrLoopClosed     = errors.New("packet loop is closed")
	ErrLoopRunning    = errors.New("packet loop is already running")
	ErrLoopNotRunning = errors.New("packet loop is not running")
	ErrEncodeFailed   = errors.New("packet encoding failed")
	ErrDecodeFailed   = errors.New("packet decoding failed")
	ErrSendFailed     = errors.New("packet send failed")
	ErrReceiveFailed  = errors.New("packet receive failed")
)

// LoopState represents the state of the packet loop
type LoopState int32

const (
	// LoopStateInitial indicates the loop is initialized but not started
	LoopStateInitial LoopState = iota

	// LoopStateRunning indicates the loop is running
	LoopStateRunning

	// LoopStateStopping indicates the loop is stopping
	LoopStateStopping

	// LoopStateStopped indicates the loop is stopped
	LoopStateStopped
)

// String returns the string representation of the loop state
func (s LoopState) String() string {
	switch s {
	case LoopStateInitial:
		return "initial"
	case LoopStateRunning:
		return "running"
	case LoopStateStopping:
		return "stopping"
	case LoopStateStopped:
		return "stopped"
	default:
		return "unknown"
	}
}

// Packet represents a network packet with metadata
type Packet struct {
	// Data is the packet data
	Data []byte

	// PeerAddr is the remote address
	PeerAddr *net.UDPAddr

	// LocalAddr is the local address (for server)
	LocalAddr *net.UDPAddr

	// PathID identifies the path for multipath
	PathID int

	// Timestamp is when the packet was received/created
	Timestamp time.Time

	// IsPoll indicates if this is a poll packet
	IsPoll bool

	// MessageID is the DNS message ID
	MessageID uint16
}

// PacketPool manages a pool of reusable packets
type PacketPool struct {
	pool sync.Pool
}

// NewPacketPool creates a new packet pool
func NewPacketPool() *PacketPool {
	return &PacketPool{
		pool: sync.Pool{
			New: func() interface{} {
				return &Packet{
					Data: make([]byte, 0, protocol.EDNS0UDPSize),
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

// Reset clears all fields of the packet
func (p *Packet) Reset() {
	p.Data = p.Data[:0]
	p.PeerAddr = nil
	p.LocalAddr = nil
	p.PathID = 0
	p.Timestamp = time.Time{}
	p.IsPoll = false
	p.MessageID = 0
}

// SetData sets the packet data, reusing the underlying buffer
func (p *Packet) SetData(data []byte) {
	p.Data = append(p.Data[:0], data...)
}

// Clone creates a copy of the packet
func (p *Packet) Clone() *Packet {
	clone := &Packet{
		Data:      make([]byte, len(p.Data)),
		PeerAddr:  p.PeerAddr,
		LocalAddr: p.LocalAddr,
		PathID:    p.PathID,
		Timestamp: p.Timestamp,
		IsPoll:    p.IsPoll,
		MessageID: p.MessageID,
	}
	copy(clone.Data, p.Data)
	return clone
}

// PacketEncoder encodes data into DNS packets
type PacketEncoder interface {
	// Encode encodes data into a DNS packet
	Encode(data []byte) ([]byte, uint16, error)
}

// PacketDecoder decodes DNS packets into data
type PacketDecoder interface {
	// Decode decodes a DNS packet into data
	Decode(packet []byte) ([]byte, error)
}

// PacketHandler handles received packets
type PacketHandler interface {
	// HandlePacket processes a received packet
	// Returns response data to send, or nil if no response
	HandlePacket(ctx context.Context, packet *Packet) ([]byte, error)
}

// PacketHandlerFunc is a function that implements PacketHandler
type PacketHandlerFunc func(ctx context.Context, packet *Packet) ([]byte, error)

// HandlePacket implements PacketHandler
func (f PacketHandlerFunc) HandlePacket(ctx context.Context, packet *Packet) ([]byte, error) {
	return f(ctx, packet)
}

// LoopConfig holds configuration for the packet loop
type LoopConfig struct {
	// BatchSize is the maximum number of packets to process in a batch
	BatchSize int

	// ReceiveTimeout is the timeout for receive operations
	ReceiveTimeout time.Duration

	// SendTimeout is the timeout for send operations
	SendTimeout time.Duration

	// BufferSize is the size of packet buffers
	BufferSize int

	// EnableGSO enables Generic Segmentation Offload
	EnableGSO bool

	// MaxGSOSegments is the maximum number of GSO segments
	MaxGSOSegments int
}

// DefaultLoopConfig returns default loop configuration
func DefaultLoopConfig() *LoopConfig {
	return &LoopConfig{
		BatchSize:      64,
		ReceiveTimeout: 100 * time.Millisecond,
		SendTimeout:    100 * time.Millisecond,
		BufferSize:     protocol.EDNS0UDPSize,
		EnableGSO:      false,
		MaxGSOSegments: 16,
	}
}

// LoopStats holds statistics for the packet loop
type LoopStats struct {
	// Packets received
	PacketsReceived uint64

	// Packets sent
	PacketsSent uint64

	// Bytes received
	BytesReceived uint64

	// Bytes sent
	BytesSent uint64

	// Receive errors
	ReceiveErrors uint64

	// Send errors
	SendErrors uint64

	// Encode errors
	EncodeErrors uint64

	// Decode errors
	DecodeErrors uint64

	// Handler errors
	HandlerErrors uint64
}

// PacketQueue is a bounded queue for packets
type PacketQueue struct {
	items  chan *Packet
	pool   *PacketPool
	mu     sync.RWMutex
	closed bool
}

// NewPacketQueue creates a new packet queue
func NewPacketQueue(size int, pool *PacketPool) *PacketQueue {
	if size <= 0 {
		size = 1000
	}
	if pool == nil {
		pool = NewPacketPool()
	}

	return &PacketQueue{
		items: make(chan *Packet, size),
		pool:  pool,
	}
}

// Enqueue adds a packet to the queue
func (q *PacketQueue) Enqueue(pkt *Packet) bool {
	q.mu.RLock()
	if q.closed {
		q.mu.RUnlock()
		return false
	}
	q.mu.RUnlock()

	select {
	case q.items <- pkt:
		return true
	default:
		return false // Queue full
	}
}

// Dequeue removes and returns the next packet
func (q *PacketQueue) Dequeue() *Packet {
	select {
	case pkt := <-q.items:
		return pkt
	default:
		return nil
	}
}

// DequeueBlocking blocks until a packet is available
func (q *PacketQueue) DequeueBlocking(ctx context.Context) *Packet {
	select {
	case pkt := <-q.items:
		return pkt
	case <-ctx.Done():
		return nil
	}
}

// DequeueBatch dequeues up to n packets
func (q *PacketQueue) DequeueBatch(n int) []*Packet {
	batch := make([]*Packet, 0, n)
	for i := 0; i < n; i++ {
		pkt := q.Dequeue()
		if pkt == nil {
			break
		}
		batch = append(batch, pkt)
	}
	return batch
}

// Len returns the current queue length
func (q *PacketQueue) Len() int {
	return len(q.items)
}

// Close closes the queue
func (q *PacketQueue) Close() {
	q.mu.Lock()
	defer q.mu.Unlock()

	if !q.closed {
		q.closed = true
		close(q.items)
	}
}

// Items returns the channel for receiving packets
func (q *PacketQueue) Items() <-chan *Packet {
	return q.items
}

// BaseLoop provides common loop functionality
type BaseLoop struct {
	// config is the loop configuration
	config *LoopConfig

	// state is the current loop state (atomic)
	state int32

	// packetPool is the packet pool
	packetPool *PacketPool

	// receiveQueue is the queue for received packets
	receiveQueue *PacketQueue

	// sendQueue is the queue for packets to send
	sendQueue *PacketQueue

	// handler processes received packets
	handler PacketHandler

	// ctx is the loop context
	ctx    context.Context
	cancel context.CancelFunc

	// wg waits for goroutines to finish
	wg sync.WaitGroup

	// stats tracks loop statistics
	stats LoopStats

	// mu protects shared state
	mu sync.RWMutex
}

// NewBaseLoop creates a new base loop
func NewBaseLoop(config *LoopConfig, handler PacketHandler) *BaseLoop {
	if config == nil {
		config = DefaultLoopConfig()
	}

	packetPool := NewPacketPool()
	ctx, cancel := context.WithCancel(context.Background())

	return &BaseLoop{
		config:       config,
		state:        int32(LoopStateInitial),
		packetPool:   packetPool,
		receiveQueue: NewPacketQueue(1000, packetPool),
		sendQueue:    NewPacketQueue(1000, packetPool),
		handler:      handler,
		ctx:          ctx,
		cancel:       cancel,
	}
}

// State returns the current loop state
func (l *BaseLoop) State() LoopState {
	return LoopState(atomic.LoadInt32(&l.state))
}

// setState sets the loop state
func (l *BaseLoop) setState(state LoopState) {
	atomic.StoreInt32(&l.state, int32(state))
}

// IsRunning returns true if the loop is running
func (l *BaseLoop) IsRunning() bool {
	return l.State() == LoopStateRunning
}

// Stats returns the loop statistics
func (l *BaseLoop) Stats() LoopStats {
	return LoopStats{
		PacketsReceived: atomic.LoadUint64(&l.stats.PacketsReceived),
		PacketsSent:     atomic.LoadUint64(&l.stats.PacketsSent),
		BytesReceived:   atomic.LoadUint64(&l.stats.BytesReceived),
		BytesSent:       atomic.LoadUint64(&l.stats.BytesSent),
		ReceiveErrors:   atomic.LoadUint64(&l.stats.ReceiveErrors),
		SendErrors:      atomic.LoadUint64(&l.stats.SendErrors),
		EncodeErrors:    atomic.LoadUint64(&l.stats.EncodeErrors),
		DecodeErrors:    atomic.LoadUint64(&l.stats.DecodeErrors),
		HandlerErrors:   atomic.LoadUint64(&l.stats.HandlerErrors),
	}
}

// QueueSend queues a packet for sending
func (l *BaseLoop) QueueSend(pkt *Packet) bool {
	return l.sendQueue.Enqueue(pkt)
}

// QueueSendData creates a packet and queues it for sending
func (l *BaseLoop) QueueSendData(data []byte, peerAddr *net.UDPAddr, pathID int) bool {
	pkt := l.packetPool.Get()
	pkt.SetData(data)
	pkt.PeerAddr = peerAddr
	pkt.PathID = pathID
	pkt.Timestamp = time.Now()

	if !l.sendQueue.Enqueue(pkt) {
		l.packetPool.Put(pkt)
		return false
	}
	return true
}

// Context returns the loop context
func (l *BaseLoop) Context() context.Context {
	return l.ctx
}

// Stop stops the base loop
func (l *BaseLoop) Stop() {
	if !atomic.CompareAndSwapInt32(&l.state, int32(LoopStateRunning), int32(LoopStateStopping)) {
		return
	}

	l.cancel()
	l.wg.Wait()

	l.receiveQueue.Close()
	l.sendQueue.Close()

	l.setState(LoopStateStopped)
}

// GetPacket gets a packet from the pool
func (l *BaseLoop) GetPacket() *Packet {
	return l.packetPool.Get()
}

// PutPacket returns a packet to the pool
func (l *BaseLoop) PutPacket(pkt *Packet) {
	l.packetPool.Put(pkt)
}

// RecordReceive records a received packet
func (l *BaseLoop) RecordReceive(bytes int) {
	atomic.AddUint64(&l.stats.PacketsReceived, 1)
	atomic.AddUint64(&l.stats.BytesReceived, uint64(bytes))
}

// RecordSend records a sent packet
func (l *BaseLoop) RecordSend(bytes int) {
	atomic.AddUint64(&l.stats.PacketsSent, 1)
	atomic.AddUint64(&l.stats.BytesSent, uint64(bytes))
}

// RecordReceiveError records a receive error
func (l *BaseLoop) RecordReceiveError() {
	atomic.AddUint64(&l.stats.ReceiveErrors, 1)
}

// RecordSendError records a send error
func (l *BaseLoop) RecordSendError() {
	atomic.AddUint64(&l.stats.SendErrors, 1)
}

// RecordEncodeError records an encode error
func (l *BaseLoop) RecordEncodeError() {
	atomic.AddUint64(&l.stats.EncodeErrors, 1)
}

// RecordDecodeError records a decode error
func (l *BaseLoop) RecordDecodeError() {
	atomic.AddUint64(&l.stats.DecodeErrors, 1)
}

// RecordHandlerError records a handler error
func (l *BaseLoop) RecordHandlerError() {
	atomic.AddUint64(&l.stats.HandlerErrors, 1)
}
