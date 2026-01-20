package sockloop

import (
	"context"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

func TestLoopStateString(t *testing.T) {
	tests := []struct {
		state LoopState
		want  string
	}{
		{LoopStateInitial, "initial"},
		{LoopStateRunning, "running"},
		{LoopStateStopping, "stopping"},
		{LoopStateStopped, "stopped"},
		{LoopState(99), "unknown"},
	}

	for _, tt := range tests {
		if got := tt.state.String(); got != tt.want {
			t.Errorf("LoopState(%d).String() = %s, want %s", tt.state, got, tt.want)
		}
	}
}

func TestDefaultLoopConfig(t *testing.T) {
	config := DefaultLoopConfig()

	if config == nil {
		t.Fatal("DefaultLoopConfig returned nil")
	}

	if config.BatchSize != 64 {
		t.Errorf("BatchSize = %d, want 64", config.BatchSize)
	}

	if config.ReceiveTimeout != 100*time.Millisecond {
		t.Errorf("ReceiveTimeout = %v, want 100ms", config.ReceiveTimeout)
	}

	if config.SendTimeout != 100*time.Millisecond {
		t.Errorf("SendTimeout = %v, want 100ms", config.SendTimeout)
	}

	if config.BufferSize != 1232 {
		t.Errorf("BufferSize = %d, want 1232", config.BufferSize)
	}
}

func TestNewPacketPool(t *testing.T) {
	pool := NewPacketPool()

	if pool == nil {
		t.Fatal("NewPacketPool returned nil")
	}

	// Get a packet
	pkt := pool.Get()
	if pkt == nil {
		t.Fatal("Get returned nil")
	}

	// Verify packet is reset
	if len(pkt.Data) != 0 {
		t.Error("Packet data should be empty after Get")
	}
	if pkt.PeerAddr != nil {
		t.Error("Packet PeerAddr should be nil after Get")
	}

	// Put packet back
	pool.Put(pkt)

	// Get again (should reuse)
	pkt2 := pool.Get()
	if pkt2 == nil {
		t.Fatal("Second Get returned nil")
	}
}

func TestPacketReset(t *testing.T) {
	pkt := &Packet{
		Data:      []byte("test"),
		PeerAddr:  &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 53},
		LocalAddr: &net.UDPAddr{IP: net.ParseIP("0.0.0.0"), Port: 5353},
		PathID:    1,
		Timestamp: time.Now(),
		IsPoll:    true,
		MessageID: 1234,
	}

	pkt.Reset()

	if len(pkt.Data) != 0 {
		t.Error("Data should be empty after Reset")
	}
	if pkt.PeerAddr != nil {
		t.Error("PeerAddr should be nil after Reset")
	}
	if pkt.LocalAddr != nil {
		t.Error("LocalAddr should be nil after Reset")
	}
	if pkt.PathID != 0 {
		t.Error("PathID should be 0 after Reset")
	}
	if !pkt.Timestamp.IsZero() {
		t.Error("Timestamp should be zero after Reset")
	}
	if pkt.IsPoll {
		t.Error("IsPoll should be false after Reset")
	}
	if pkt.MessageID != 0 {
		t.Error("MessageID should be 0 after Reset")
	}
}

func TestPacketSetData(t *testing.T) {
	pkt := &Packet{
		Data: make([]byte, 0, 100),
	}

	pkt.SetData([]byte("hello"))

	if string(pkt.Data) != "hello" {
		t.Errorf("Data = %s, want hello", pkt.Data)
	}

	// Set different data
	pkt.SetData([]byte("world"))
	if string(pkt.Data) != "world" {
		t.Errorf("Data = %s, want world", pkt.Data)
	}
}

func TestPacketClone(t *testing.T) {
	addr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 53}
	ts := time.Now()

	pkt := &Packet{
		Data:      []byte("test"),
		PeerAddr:  addr,
		PathID:    1,
		Timestamp: ts,
		IsPoll:    true,
		MessageID: 1234,
	}

	clone := pkt.Clone()

	// Verify values are copied
	if string(clone.Data) != "test" {
		t.Errorf("Clone.Data = %s, want test", clone.Data)
	}
	if clone.PeerAddr != addr {
		t.Error("Clone.PeerAddr not copied")
	}
	if clone.PathID != 1 {
		t.Errorf("Clone.PathID = %d, want 1", clone.PathID)
	}
	if clone.IsPoll != true {
		t.Error("Clone.IsPoll should be true")
	}
	if clone.MessageID != 1234 {
		t.Errorf("Clone.MessageID = %d, want 1234", clone.MessageID)
	}

	// Modifying clone should not affect original
	clone.Data[0] = 'x'
	if pkt.Data[0] == 'x' {
		t.Error("Modifying clone affected original")
	}
}

func TestPacketHandlerFunc(t *testing.T) {
	var called bool
	var receivedData []byte

	handler := PacketHandlerFunc(func(ctx context.Context, packet *Packet) ([]byte, error) {
		called = true
		receivedData = packet.Data
		return []byte("response"), nil
	})

	pkt := &Packet{Data: []byte("request")}
	response, err := handler.HandlePacket(context.Background(), pkt)

	if err != nil {
		t.Errorf("HandlePacket error = %v", err)
	}
	if !called {
		t.Error("Handler was not called")
	}
	if string(receivedData) != "request" {
		t.Errorf("Received data = %s, want request", receivedData)
	}
	if string(response) != "response" {
		t.Errorf("Response = %s, want response", response)
	}
}

func TestNewPacketQueue(t *testing.T) {
	pool := NewPacketPool()
	queue := NewPacketQueue(10, pool)

	if queue == nil {
		t.Fatal("NewPacketQueue returned nil")
	}

	if queue.Len() != 0 {
		t.Errorf("Initial Len = %d, want 0", queue.Len())
	}
}

func TestPacketQueueEnqueueDequeue(t *testing.T) {
	queue := NewPacketQueue(10, nil)

	pkt := &Packet{Data: []byte("test")}

	// Enqueue
	if !queue.Enqueue(pkt) {
		t.Error("Enqueue should return true")
	}

	if queue.Len() != 1 {
		t.Errorf("Len after enqueue = %d, want 1", queue.Len())
	}

	// Dequeue
	dequeued := queue.Dequeue()
	if dequeued == nil {
		t.Fatal("Dequeue returned nil")
	}

	if string(dequeued.Data) != "test" {
		t.Errorf("Dequeued data = %s, want test", dequeued.Data)
	}

	if queue.Len() != 0 {
		t.Errorf("Len after dequeue = %d, want 0", queue.Len())
	}
}

func TestPacketQueueDequeueEmpty(t *testing.T) {
	queue := NewPacketQueue(10, nil)

	pkt := queue.Dequeue()
	if pkt != nil {
		t.Error("Dequeue on empty queue should return nil")
	}
}

func TestPacketQueueDequeueBlocking(t *testing.T) {
	queue := NewPacketQueue(10, nil)

	// Test timeout
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	pkt := queue.DequeueBlocking(ctx)
	if pkt != nil {
		t.Error("DequeueBlocking should return nil on timeout")
	}

	// Test with data
	pkt2 := &Packet{Data: []byte("test")}
	queue.Enqueue(pkt2)

	ctx2, cancel2 := context.WithTimeout(context.Background(), time.Second)
	defer cancel2()

	result := queue.DequeueBlocking(ctx2)
	if result == nil {
		t.Error("DequeueBlocking should return packet")
	}
}

func TestPacketQueueDequeueBatch(t *testing.T) {
	queue := NewPacketQueue(10, nil)

	// Enqueue 5 packets
	for i := 0; i < 5; i++ {
		queue.Enqueue(&Packet{Data: []byte{byte(i)}})
	}

	// Dequeue batch of 3
	batch := queue.DequeueBatch(3)
	if len(batch) != 3 {
		t.Errorf("DequeueBatch len = %d, want 3", len(batch))
	}

	// Remaining should be 2
	if queue.Len() != 2 {
		t.Errorf("Remaining = %d, want 2", queue.Len())
	}

	// Dequeue more than available
	batch = queue.DequeueBatch(10)
	if len(batch) != 2 {
		t.Errorf("DequeueBatch len = %d, want 2", len(batch))
	}
}

func TestPacketQueueClose(t *testing.T) {
	queue := NewPacketQueue(10, nil)

	queue.Close()

	// Enqueue after close should fail
	if queue.Enqueue(&Packet{}) {
		t.Error("Enqueue after close should return false")
	}
}

func TestPacketQueueItems(t *testing.T) {
	queue := NewPacketQueue(10, nil)

	ch := queue.Items()
	if ch == nil {
		t.Error("Items() should not be nil")
	}

	// Enqueue and receive via channel
	pkt := &Packet{Data: []byte("test")}
	queue.Enqueue(pkt)

	select {
	case received := <-ch:
		if string(received.Data) != "test" {
			t.Errorf("Received data = %s, want test", received.Data)
		}
	case <-time.After(100 * time.Millisecond):
		t.Error("Timeout waiting for packet from channel")
	}
}

func TestNewBaseLoop(t *testing.T) {
	handler := PacketHandlerFunc(func(ctx context.Context, packet *Packet) ([]byte, error) {
		return nil, nil
	})

	loop := NewBaseLoop(nil, handler)

	if loop == nil {
		t.Fatal("NewBaseLoop returned nil")
	}

	if loop.State() != LoopStateInitial {
		t.Errorf("Initial state = %v, want initial", loop.State())
	}

	if !loop.IsRunning() == (loop.State() == LoopStateRunning) {
		t.Error("IsRunning inconsistent with state")
	}
}

func TestBaseLoopStats(t *testing.T) {
	loop := NewBaseLoop(nil, nil)

	// Record some stats
	loop.RecordReceive(100)
	loop.RecordSend(200)
	loop.RecordReceiveError()
	loop.RecordSendError()
	loop.RecordEncodeError()
	loop.RecordDecodeError()
	loop.RecordHandlerError()

	stats := loop.Stats()

	if stats.PacketsReceived != 1 {
		t.Errorf("PacketsReceived = %d, want 1", stats.PacketsReceived)
	}
	if stats.BytesReceived != 100 {
		t.Errorf("BytesReceived = %d, want 100", stats.BytesReceived)
	}
	if stats.PacketsSent != 1 {
		t.Errorf("PacketsSent = %d, want 1", stats.PacketsSent)
	}
	if stats.BytesSent != 200 {
		t.Errorf("BytesSent = %d, want 200", stats.BytesSent)
	}
	if stats.ReceiveErrors != 1 {
		t.Errorf("ReceiveErrors = %d, want 1", stats.ReceiveErrors)
	}
	if stats.SendErrors != 1 {
		t.Errorf("SendErrors = %d, want 1", stats.SendErrors)
	}
	if stats.EncodeErrors != 1 {
		t.Errorf("EncodeErrors = %d, want 1", stats.EncodeErrors)
	}
	if stats.DecodeErrors != 1 {
		t.Errorf("DecodeErrors = %d, want 1", stats.DecodeErrors)
	}
	if stats.HandlerErrors != 1 {
		t.Errorf("HandlerErrors = %d, want 1", stats.HandlerErrors)
	}
}

func TestBaseLoopQueueSend(t *testing.T) {
	loop := NewBaseLoop(nil, nil)

	pkt := loop.GetPacket()
	pkt.SetData([]byte("test"))

	if !loop.QueueSend(pkt) {
		t.Error("QueueSend should return true")
	}

	// Verify packet is in queue
	dequeued := loop.sendQueue.Dequeue()
	if dequeued == nil {
		t.Error("Packet should be in send queue")
	}
}

func TestBaseLoopQueueSendData(t *testing.T) {
	loop := NewBaseLoop(nil, nil)

	addr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 53}

	if !loop.QueueSendData([]byte("test"), addr, 1) {
		t.Error("QueueSendData should return true")
	}

	// Verify packet is in queue
	dequeued := loop.sendQueue.Dequeue()
	if dequeued == nil {
		t.Fatal("Packet should be in send queue")
	}

	if string(dequeued.Data) != "test" {
		t.Errorf("Data = %s, want test", dequeued.Data)
	}
	if dequeued.PeerAddr != addr {
		t.Error("PeerAddr not set correctly")
	}
	if dequeued.PathID != 1 {
		t.Errorf("PathID = %d, want 1", dequeued.PathID)
	}
}

func TestBaseLoopContext(t *testing.T) {
	loop := NewBaseLoop(nil, nil)

	ctx := loop.Context()
	if ctx == nil {
		t.Error("Context() should not be nil")
	}

	// Context should not be done initially
	select {
	case <-ctx.Done():
		t.Error("Context should not be done initially")
	default:
		// OK
	}
}

func TestBaseLoopGetPutPacket(t *testing.T) {
	loop := NewBaseLoop(nil, nil)

	pkt := loop.GetPacket()
	if pkt == nil {
		t.Fatal("GetPacket returned nil")
	}

	// Modify packet
	pkt.SetData([]byte("test"))
	pkt.PathID = 1

	// Put packet back
	loop.PutPacket(pkt)

	// Get another packet (should be reused and reset)
	pkt2 := loop.GetPacket()
	if pkt2 == nil {
		t.Fatal("Second GetPacket returned nil")
	}

	if len(pkt2.Data) != 0 {
		t.Error("Reused packet should have empty data")
	}
	if pkt2.PathID != 0 {
		t.Error("Reused packet should have PathID 0")
	}
}

func TestBaseLoopStop(t *testing.T) {
	loop := NewBaseLoop(nil, nil)

	// Set to running state
	loop.setState(LoopStateRunning)

	// Stop
	loop.Stop()

	if loop.State() != LoopStateStopped {
		t.Errorf("State after stop = %v, want stopped", loop.State())
	}

	// Context should be done
	select {
	case <-loop.Context().Done():
		// OK
	default:
		t.Error("Context should be done after stop")
	}
}

func TestPacketQueueConcurrent(t *testing.T) {
	queue := NewPacketQueue(1000, nil)

	var enqueued, dequeued int32

	// Concurrent enqueue
	for i := 0; i < 10; i++ {
		go func() {
			for j := 0; j < 100; j++ {
				if queue.Enqueue(&Packet{Data: []byte{byte(j)}}) {
					atomic.AddInt32(&enqueued, 1)
				}
			}
		}()
	}

	// Concurrent dequeue
	for i := 0; i < 5; i++ {
		go func() {
			for j := 0; j < 200; j++ {
				if queue.Dequeue() != nil {
					atomic.AddInt32(&dequeued, 1)
				}
				time.Sleep(time.Microsecond)
			}
		}()
	}

	time.Sleep(100 * time.Millisecond)

	e := atomic.LoadInt32(&enqueued)
	d := atomic.LoadInt32(&dequeued)
	remaining := queue.Len()

	// Verify consistency
	if int(e)-int(d) != remaining {
		t.Logf("Enqueued: %d, Dequeued: %d, Remaining: %d", e, d, remaining)
	}
}

func TestLoopStatsConcurrent(t *testing.T) {
	loop := NewBaseLoop(nil, nil)

	// Concurrent stats recording
	var wg int32 = 100

	for i := 0; i < 100; i++ {
		go func() {
			for j := 0; j < 100; j++ {
				loop.RecordReceive(1)
				loop.RecordSend(1)
			}
			atomic.AddInt32(&wg, -1)
		}()
	}

	// Wait for completion
	for atomic.LoadInt32(&wg) > 0 {
		time.Sleep(time.Millisecond)
	}

	stats := loop.Stats()

	if stats.PacketsReceived != 10000 {
		t.Errorf("PacketsReceived = %d, want 10000", stats.PacketsReceived)
	}
	if stats.PacketsSent != 10000 {
		t.Errorf("PacketsSent = %d, want 10000", stats.PacketsSent)
	}
}
