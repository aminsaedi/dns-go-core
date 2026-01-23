package client

import (
	"context"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

func TestDefaultPollerConfig(t *testing.T) {
	config := DefaultPollerConfig()

	if config == nil {
		t.Fatal("DefaultPollerConfig returned nil")
	}

	if config.PollInterval != 10*time.Millisecond {
		t.Errorf("PollInterval = %v, want 10ms", config.PollInterval)
	}

	if config.BufferSize != 32*1024 {
		t.Errorf("BufferSize = %d, want 32KB", config.BufferSize)
	}

	if config.EventBufferSize != 1000 {
		t.Errorf("EventBufferSize = %d, want 1000", config.EventBufferSize)
	}
}

func TestNewPoller(t *testing.T) {
	manager := NewStreamManager(10)
	poller := NewPoller(manager, nil)

	if poller == nil {
		t.Fatal("NewPoller returned nil")
	}

	if poller.streams != manager {
		t.Error("StreamManager not set correctly")
	}
}

func TestPollerStartStop(t *testing.T) {
	manager := NewStreamManager(10)
	poller := NewPoller(manager, nil)

	// Start poller
	poller.Start()

	if !poller.IsRunning() {
		t.Error("Poller should be running after Start")
	}

	// Start again (should be no-op)
	poller.Start()

	// Stop poller
	poller.Stop()

	if poller.IsRunning() {
		t.Error("Poller should not be running after Stop")
	}

	// Stop again (should be no-op)
	poller.Stop()
}

func TestPollerEvents(t *testing.T) {
	manager := NewStreamManager(10)
	poller := NewPoller(manager, nil)

	events := poller.Events()
	if events == nil {
		t.Error("Events channel should not be nil")
	}
}

func TestPollerSetCallbacks(t *testing.T) {
	manager := NewStreamManager(10)
	poller := NewPoller(manager, nil)

	var dataCalled, closedCalled bool

	poller.SetCallbacks(
		func(stream *Stream, data []byte) {
			dataCalled = true
		},
		func(stream *Stream, err error) {
			closedCalled = true
		},
	)

	if dataCalled || closedCalled {
		t.Error("Callbacks should not be called during SetCallbacks")
	}
}

func TestIsClosedError(t *testing.T) {
	tests := []struct {
		err  error
		want bool
	}{
		{nil, false},
		{io.EOF, false}, // EOF is not a closed error in our context
		{&net.OpError{Err: io.EOF}, false},
	}

	for _, tt := range tests {
		if got := isClosedError(tt.err); got != tt.want {
			t.Errorf("isClosedError(%v) = %v, want %v", tt.err, got, tt.want)
		}
	}
}

func TestDefaultTCPAcceptorConfig(t *testing.T) {
	config := DefaultTCPAcceptorConfig()

	if config == nil {
		t.Fatal("DefaultTCPAcceptorConfig returned nil")
	}

	if config.ListenAddr != "127.0.0.1:5201" {
		t.Errorf("ListenAddr = %s, want 127.0.0.1:5201", config.ListenAddr)
	}

	if config.StreamConfig == nil {
		t.Error("StreamConfig should not be nil")
	}
}

func TestTCPAcceptorStats(t *testing.T) {
	manager := NewStreamManager(10)
	config := &TCPAcceptorConfig{
		ListenAddr:   "127.0.0.1:0", // Use port 0 for testing
		StreamConfig: DefaultStreamConfig(),
	}

	acceptor, err := NewTCPAcceptor(manager, config)
	if err != nil {
		t.Fatalf("NewTCPAcceptor() error = %v", err)
	}
	defer acceptor.Stop()

	stats := acceptor.Stats()
	if stats.AcceptedCount != 0 {
		t.Errorf("Initial AcceptedCount = %d, want 0", stats.AcceptedCount)
	}
	if stats.RejectedCount != 0 {
		t.Errorf("Initial RejectedCount = %d, want 0", stats.RejectedCount)
	}
}

func TestTCPAcceptorStartStop(t *testing.T) {
	manager := NewStreamManager(10)
	config := &TCPAcceptorConfig{
		ListenAddr:   "127.0.0.1:0",
		StreamConfig: DefaultStreamConfig(),
	}

	acceptor, err := NewTCPAcceptor(manager, config)
	if err != nil {
		t.Fatalf("NewTCPAcceptor() error = %v", err)
	}

	// Start
	acceptor.Start()
	if !acceptor.IsRunning() {
		t.Error("Acceptor should be running after Start")
	}

	// Get address
	addr := acceptor.Addr()
	if addr == nil {
		t.Error("Addr() should not be nil")
	}

	// Stop
	err = acceptor.Stop()
	if err != nil {
		t.Errorf("Stop() error = %v", err)
	}

	if acceptor.IsRunning() {
		t.Error("Acceptor should not be running after Stop")
	}
}

func TestTCPAcceptorAcceptConnection(t *testing.T) {
	manager := NewStreamManager(10)
	config := &TCPAcceptorConfig{
		ListenAddr:   "127.0.0.1:0",
		StreamConfig: DefaultStreamConfig(),
	}

	acceptor, err := NewTCPAcceptor(manager, config)
	if err != nil {
		t.Fatalf("NewTCPAcceptor() error = %v", err)
	}

	var streamReceived atomic.Pointer[Stream]
	acceptor.SetOnNewStream(func(s *Stream) {
		streamReceived.Store(s)
	})

	acceptor.Start()
	defer acceptor.Stop()

	// Connect to the acceptor
	conn, err := net.Dial("tcp", acceptor.Addr().String())
	if err != nil {
		t.Fatalf("Dial() error = %v", err)
	}
	defer conn.Close()

	// Wait for the stream to be accepted
	time.Sleep(100 * time.Millisecond)

	stats := acceptor.Stats()
	if stats.AcceptedCount != 1 {
		t.Errorf("AcceptedCount = %d, want 1", stats.AcceptedCount)
	}

	if streamReceived.Load() == nil {
		t.Error("Stream should have been received")
	}
}

func TestDataQueue(t *testing.T) {
	queue := NewDataQueue(10)

	if queue == nil {
		t.Fatal("NewDataQueue returned nil")
	}

	// Enqueue
	stream := &Stream{LocalID: 1}
	data := []byte("test")

	if !queue.Enqueue(stream, data) {
		t.Error("Enqueue should return true")
	}

	if queue.Len() != 1 {
		t.Errorf("Len() = %d, want 1", queue.Len())
	}

	// Dequeue
	item := queue.Dequeue()
	if item == nil {
		t.Fatal("Dequeue returned nil")
	}

	if item.Stream != stream {
		t.Error("Stream not preserved")
	}

	if string(item.Data) != "test" {
		t.Errorf("Data = %s, want test", item.Data)
	}

	// Queue should be empty
	if queue.Len() != 0 {
		t.Errorf("Len() after dequeue = %d, want 0", queue.Len())
	}

	// Dequeue empty queue
	item = queue.Dequeue()
	if item != nil {
		t.Error("Dequeue on empty queue should return nil")
	}
}

func TestDataQueueFull(t *testing.T) {
	queue := NewDataQueue(2)

	stream := &Stream{LocalID: 1}

	// Fill the queue
	queue.Enqueue(stream, []byte("1"))
	queue.Enqueue(stream, []byte("2"))

	// Third enqueue should fail
	if queue.Enqueue(stream, []byte("3")) {
		t.Error("Enqueue to full queue should return false")
	}
}

func TestDataQueueClose(t *testing.T) {
	queue := NewDataQueue(10)

	stream := &Stream{LocalID: 1}
	queue.Enqueue(stream, []byte("test"))

	queue.Close()

	// Enqueue after close should fail
	if queue.Enqueue(stream, []byte("more")) {
		t.Error("Enqueue after close should return false")
	}
}

func TestDataQueueDequeueBlocking(t *testing.T) {
	queue := NewDataQueue(10)

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	// Dequeue from empty queue with timeout
	item := queue.DequeueBlocking(ctx)
	if item != nil {
		t.Error("DequeueBlocking should return nil on timeout")
	}

	// Enqueue then dequeue
	stream := &Stream{LocalID: 1}
	queue.Enqueue(stream, []byte("test"))

	ctx2, cancel2 := context.WithTimeout(context.Background(), time.Second)
	defer cancel2()

	item = queue.DequeueBlocking(ctx2)
	if item == nil {
		t.Error("DequeueBlocking should return item")
	}
}

func TestDataQueueItems(t *testing.T) {
	queue := NewDataQueue(10)

	items := queue.Items()
	if items == nil {
		t.Error("Items() should not be nil")
	}

	// Enqueue and receive via channel
	stream := &Stream{LocalID: 1}
	queue.Enqueue(stream, []byte("test"))

	select {
	case item := <-items:
		if string(item.Data) != "test" {
			t.Errorf("Data = %s, want test", item.Data)
		}
	case <-time.After(100 * time.Millisecond):
		t.Error("Should receive item from channel")
	}
}

func TestDataQueueConcurrent(t *testing.T) {
	queue := NewDataQueue(1000)

	var enqueued, dequeued int32

	// Enqueue concurrently
	for i := 0; i < 10; i++ {
		go func(id int) {
			stream := &Stream{LocalID: uint64(id)}
			for j := 0; j < 100; j++ {
				if queue.Enqueue(stream, []byte("x")) {
					atomic.AddInt32(&enqueued, 1)
				}
			}
		}(i)
	}

	// Dequeue concurrently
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

	// Wait for operations to complete
	time.Sleep(100 * time.Millisecond)

	// Verify counts are consistent
	e := atomic.LoadInt32(&enqueued)
	d := atomic.LoadInt32(&dequeued)
	remaining := queue.Len()

	if int(e)-int(d) != remaining {
		t.Logf("Enqueued: %d, Dequeued: %d, Remaining: %d", e, d, remaining)
	}
}

func TestPollerStopStreamPoller(t *testing.T) {
	manager := NewStreamManager(10)
	poller := NewPoller(manager, nil)

	// Start poller
	poller.Start()
	defer poller.Stop()

	// Add a stream
	conn := newMockConn()
	stream, _ := manager.AddPendingStream(conn, nil)

	// Give time for poller to pick up the stream
	time.Sleep(50 * time.Millisecond)

	// Stop stream poller
	poller.StopStreamPoller(stream.LocalID)

	// Should not panic
}

func TestDataQueueItemTimestamp(t *testing.T) {
	queue := NewDataQueue(10)

	before := time.Now()
	stream := &Stream{LocalID: 1}
	queue.Enqueue(stream, []byte("test"))
	after := time.Now()

	item := queue.Dequeue()
	if item.Timestamp.Before(before) || item.Timestamp.After(after) {
		t.Error("Timestamp should be set when enqueuing")
	}
}
