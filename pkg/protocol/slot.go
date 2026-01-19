package protocol

import (
	"net"
	"sync"
)

// Slot represents a DNS request/response pair with associated metadata.
// It tracks the connection, addresses, and whether this is a poll packet.
type Slot struct {
	// DNSQuery is the raw DNS query data
	DNSQuery []byte

	// DNSResponse is the raw DNS response data (if any)
	DNSResponse []byte

	// PeerAddr is the address of the DNS client making the request
	PeerAddr net.Addr

	// LocalAddr is the local address that received the request
	LocalAddr net.Addr

	// ConnectionID is the QUIC connection ID associated with this slot
	ConnectionID []byte

	// PathID identifies which path this packet came from (for multipath)
	PathID int

	// IsPollPacket indicates if this is a poll packet (size 0, non-ACK-eliciting)
	IsPollPacket bool

	// Error indicates any error that occurred while processing
	Error error

	// Timestamp records when this slot was created
	Timestamp int64
}

// SlotPool manages a pool of reusable slots to reduce allocations.
type SlotPool struct {
	pool sync.Pool
}

// NewSlotPool creates a new slot pool.
func NewSlotPool() *SlotPool {
	return &SlotPool{
		pool: sync.Pool{
			New: func() interface{} {
				return &Slot{
					DNSQuery:     make([]byte, 0, 512),    // Pre-allocate reasonable size
					DNSResponse:  make([]byte, 0, 512),
					ConnectionID: make([]byte, 0, 20),
				}
			},
		},
	}
}

// Get retrieves a slot from the pool.
func (p *SlotPool) Get() *Slot {
	s := p.pool.Get().(*Slot)
	s.Reset()
	return s
}

// Put returns a slot to the pool.
func (p *SlotPool) Put(s *Slot) {
	if s != nil {
		p.pool.Put(s)
	}
}

// Reset clears all fields of the slot for reuse.
func (s *Slot) Reset() {
	s.DNSQuery = s.DNSQuery[:0]
	s.DNSResponse = s.DNSResponse[:0]
	s.PeerAddr = nil
	s.LocalAddr = nil
	s.ConnectionID = s.ConnectionID[:0]
	s.PathID = 0
	s.IsPollPacket = false
	s.Error = nil
	s.Timestamp = 0
}

// SetDNSQuery sets the DNS query data, reusing the underlying buffer if possible.
func (s *Slot) SetDNSQuery(data []byte) {
	s.DNSQuery = append(s.DNSQuery[:0], data...)
}

// SetDNSResponse sets the DNS response data, reusing the underlying buffer if possible.
func (s *Slot) SetDNSResponse(data []byte) {
	s.DNSResponse = append(s.DNSResponse[:0], data...)
}

// SetConnectionID sets the connection ID, reusing the underlying buffer if possible.
func (s *Slot) SetConnectionID(id []byte) {
	s.ConnectionID = append(s.ConnectionID[:0], id...)
}

// SlotQueue is a FIFO queue for managing slots.
// Used by the server to queue DNS messages for processing.
type SlotQueue struct {
	mu    sync.Mutex
	slots []*Slot
	cond  *sync.Cond
}

// NewSlotQueue creates a new slot queue.
func NewSlotQueue() *SlotQueue {
	sq := &SlotQueue{
		slots: make([]*Slot, 0, 16),
	}
	sq.cond = sync.NewCond(&sq.mu)
	return sq
}

// Enqueue adds a slot to the queue.
func (q *SlotQueue) Enqueue(s *Slot) {
	q.mu.Lock()
	defer q.mu.Unlock()

	q.slots = append(q.slots, s)
	q.cond.Signal()
}

// Dequeue removes and returns the first slot from the queue.
// Blocks if the queue is empty.
func (q *SlotQueue) Dequeue() *Slot {
	q.mu.Lock()
	defer q.mu.Unlock()

	for len(q.slots) == 0 {
		q.cond.Wait()
	}

	slot := q.slots[0]
	q.slots = q.slots[1:]
	return slot
}

// TryDequeue attempts to dequeue a slot without blocking.
// Returns nil if the queue is empty.
func (q *SlotQueue) TryDequeue() *Slot {
	q.mu.Lock()
	defer q.mu.Unlock()

	if len(q.slots) == 0 {
		return nil
	}

	slot := q.slots[0]
	q.slots = q.slots[1:]
	return slot
}

// Len returns the current length of the queue.
func (q *SlotQueue) Len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.slots)
}

// Clear removes all slots from the queue.
func (q *SlotQueue) Clear() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.slots = q.slots[:0]
}
