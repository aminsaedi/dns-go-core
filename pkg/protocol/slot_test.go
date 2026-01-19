package protocol

import (
	"net"
	"sync"
	"testing"
	"time"
)

func TestSlotReset(t *testing.T) {
	s := &Slot{
		DNSQuery:     []byte("query"),
		DNSResponse:  []byte("response"),
		PeerAddr:     &net.UDPAddr{IP: net.IPv4(1, 2, 3, 4), Port: 1234},
		LocalAddr:    &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 53},
		ConnectionID: []byte{1, 2, 3, 4},
		PathID:       5,
		IsPollPacket: true,
		Timestamp:    12345,
	}

	s.Reset()

	if len(s.DNSQuery) != 0 {
		t.Errorf("DNSQuery not reset: %v", s.DNSQuery)
	}
	if len(s.DNSResponse) != 0 {
		t.Errorf("DNSResponse not reset: %v", s.DNSResponse)
	}
	if s.PeerAddr != nil {
		t.Errorf("PeerAddr not reset: %v", s.PeerAddr)
	}
	if s.LocalAddr != nil {
		t.Errorf("LocalAddr not reset: %v", s.LocalAddr)
	}
	if len(s.ConnectionID) != 0 {
		t.Errorf("ConnectionID not reset: %v", s.ConnectionID)
	}
	if s.PathID != 0 {
		t.Errorf("PathID not reset: %d", s.PathID)
	}
	if s.IsPollPacket {
		t.Error("IsPollPacket not reset")
	}
	if s.Timestamp != 0 {
		t.Errorf("Timestamp not reset: %d", s.Timestamp)
	}
}

func TestSlotSetters(t *testing.T) {
	s := &Slot{}

	// Test SetDNSQuery
	query := []byte("test query")
	s.SetDNSQuery(query)
	if string(s.DNSQuery) != string(query) {
		t.Errorf("SetDNSQuery failed: got %v, want %v", s.DNSQuery, query)
	}

	// Test SetDNSResponse
	response := []byte("test response")
	s.SetDNSResponse(response)
	if string(s.DNSResponse) != string(response) {
		t.Errorf("SetDNSResponse failed: got %v, want %v", s.DNSResponse, response)
	}

	// Test SetConnectionID
	connID := []byte{1, 2, 3, 4, 5}
	s.SetConnectionID(connID)
	if string(s.ConnectionID) != string(connID) {
		t.Errorf("SetConnectionID failed: got %v, want %v", s.ConnectionID, connID)
	}

	// Test that setting again reuses buffer
	query2 := []byte("new query")
	s.SetDNSQuery(query2)
	if string(s.DNSQuery) != string(query2) {
		t.Errorf("SetDNSQuery (second call) failed: got %v, want %v", s.DNSQuery, query2)
	}
}

func TestSlotPool(t *testing.T) {
	pool := NewSlotPool()

	// Get a slot from the pool
	s1 := pool.Get()
	if s1 == nil {
		t.Fatal("Get() returned nil")
	}

	// Modify the slot
	s1.SetDNSQuery([]byte("test"))
	s1.PathID = 42

	// Return it to the pool
	pool.Put(s1)

	// Get another slot
	s2 := pool.Get()
	if s2 == nil {
		t.Fatal("Get() returned nil")
	}

	// Should be reset
	if len(s2.DNSQuery) != 0 {
		t.Errorf("Slot not reset after being returned to pool: DNSQuery = %v", s2.DNSQuery)
	}
	if s2.PathID != 0 {
		t.Errorf("Slot not reset after being returned to pool: PathID = %d", s2.PathID)
	}
}

func TestSlotPoolConcurrent(t *testing.T) {
	pool := NewSlotPool()
	const goroutines = 10
	const iterations = 100

	var wg sync.WaitGroup
	wg.Add(goroutines)

	for i := 0; i < goroutines; i++ {
		go func(id int) {
			defer wg.Done()

			for j := 0; j < iterations; j++ {
				s := pool.Get()
				s.SetDNSQuery([]byte("test"))
				s.PathID = id
				time.Sleep(time.Microsecond)
				pool.Put(s)
			}
		}(i)
	}

	wg.Wait()
}

func TestSlotQueue(t *testing.T) {
	q := NewSlotQueue()

	if q.Len() != 0 {
		t.Errorf("New queue should be empty, got length %d", q.Len())
	}

	// Enqueue some slots
	s1 := &Slot{PathID: 1}
	s2 := &Slot{PathID: 2}
	s3 := &Slot{PathID: 3}

	q.Enqueue(s1)
	q.Enqueue(s2)
	q.Enqueue(s3)

	if q.Len() != 3 {
		t.Errorf("Queue length = %d, want 3", q.Len())
	}

	// Dequeue and verify FIFO order
	d1 := q.TryDequeue()
	if d1 == nil || d1.PathID != 1 {
		t.Errorf("First dequeue = %v, want PathID=1", d1)
	}

	d2 := q.TryDequeue()
	if d2 == nil || d2.PathID != 2 {
		t.Errorf("Second dequeue = %v, want PathID=2", d2)
	}

	d3 := q.TryDequeue()
	if d3 == nil || d3.PathID != 3 {
		t.Errorf("Third dequeue = %v, want PathID=3", d3)
	}

	if q.Len() != 0 {
		t.Errorf("Queue should be empty, got length %d", q.Len())
	}

	// TryDequeue on empty queue should return nil
	d4 := q.TryDequeue()
	if d4 != nil {
		t.Errorf("TryDequeue on empty queue = %v, want nil", d4)
	}
}

func TestSlotQueueBlocking(t *testing.T) {
	q := NewSlotQueue()

	// Start a goroutine that will dequeue (and block)
	resultChan := make(chan *Slot)
	go func() {
		s := q.Dequeue()
		resultChan <- s
	}()

	// Give the goroutine time to start and block
	time.Sleep(10 * time.Millisecond)

	// Enqueue a slot
	testSlot := &Slot{PathID: 42}
	q.Enqueue(testSlot)

	// The goroutine should unblock and send the slot
	select {
	case s := <-resultChan:
		if s == nil || s.PathID != 42 {
			t.Errorf("Dequeue() = %v, want PathID=42", s)
		}
	case <-time.After(100 * time.Millisecond):
		t.Error("Dequeue() did not unblock")
	}
}

func TestSlotQueueConcurrent(t *testing.T) {
	q := NewSlotQueue()
	const producers = 5
	const consumers = 5
	const itemsPerProducer = 100

	var wg sync.WaitGroup
	wg.Add(producers + consumers)

	// Producers
	for i := 0; i < producers; i++ {
		go func(id int) {
			defer wg.Done()
			for j := 0; j < itemsPerProducer; j++ {
				s := &Slot{PathID: id*itemsPerProducer + j}
				q.Enqueue(s)
			}
		}(i)
	}

	// Consumers
	consumed := make([]int, consumers)
	for i := 0; i < consumers; i++ {
		go func(id int) {
			defer wg.Done()
			for j := 0; j < itemsPerProducer; j++ {
				s := q.Dequeue()
				if s != nil {
					consumed[id]++
				}
			}
		}(i)
	}

	wg.Wait()

	// Verify all items were consumed
	totalConsumed := 0
	for _, c := range consumed {
		totalConsumed += c
	}

	expected := producers * itemsPerProducer
	if totalConsumed != expected {
		t.Errorf("Consumed %d items, want %d", totalConsumed, expected)
	}

	if q.Len() != 0 {
		t.Errorf("Queue should be empty, got length %d", q.Len())
	}
}

func TestSlotQueueClear(t *testing.T) {
	q := NewSlotQueue()

	// Enqueue some slots
	for i := 0; i < 10; i++ {
		q.Enqueue(&Slot{PathID: i})
	}

	if q.Len() != 10 {
		t.Errorf("Queue length = %d, want 10", q.Len())
	}

	// Clear the queue
	q.Clear()

	if q.Len() != 0 {
		t.Errorf("Queue should be empty after Clear(), got length %d", q.Len())
	}
}

// Benchmarks
func BenchmarkSlotPool(b *testing.B) {
	pool := NewSlotPool()
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		s := pool.Get()
		s.SetDNSQuery([]byte("test query"))
		pool.Put(s)
	}
}

func BenchmarkSlotQueue(b *testing.B) {
	q := NewSlotQueue()
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		s := &Slot{PathID: i}
		q.Enqueue(s)
		q.TryDequeue()
	}
}
