package server

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestDefaultStreamConfig(t *testing.T) {
	config := DefaultStreamConfig()

	if config.BufferSize != 32*1024 {
		t.Errorf("expected BufferSize=32768, got %d", config.BufferSize)
	}
	if config.IncomingQueueSize != 100 {
		t.Errorf("expected IncomingQueueSize=100, got %d", config.IncomingQueueSize)
	}
	if config.OutgoingQueueSize != 100 {
		t.Errorf("expected OutgoingQueueSize=100, got %d", config.OutgoingQueueSize)
	}
}

func TestNewStream(t *testing.T) {
	stream := NewStream(1, "conn-1", nil)

	if stream.ID != 1 {
		t.Errorf("expected ID=1, got %d", stream.ID)
	}
	if stream.ConnectionID != "conn-1" {
		t.Errorf("expected ConnectionID=conn-1, got %s", stream.ConnectionID)
	}
	if stream.State() != StreamStateNew {
		t.Errorf("expected state=new, got %s", stream.State())
	}
}

func TestStreamStateString(t *testing.T) {
	tests := []struct {
		state StreamState
		want  string
	}{
		{StreamStateNew, "new"},
		{StreamStateActive, "active"},
		{StreamStateClosing, "closing"},
		{StreamStateClosed, "closed"},
		{StreamState(99), "unknown"},
	}

	for _, tt := range tests {
		if got := tt.state.String(); got != tt.want {
			t.Errorf("StreamState(%d).String() = %s, want %s", tt.state, got, tt.want)
		}
	}
}

func TestStreamActivate(t *testing.T) {
	stream := NewStream(1, "conn-1", nil)

	// Create a mock upstream connection
	upstreamConfig := &UpstreamConfig{
		TargetAddress: "127.0.0.1:8080",
	}
	upstream, _ := NewUpstreamConnection(1, "conn-1", upstreamConfig)

	// Activate should succeed
	if !stream.Activate(upstream) {
		t.Error("expected activation to succeed")
	}

	if stream.State() != StreamStateActive {
		t.Errorf("expected state=active, got %s", stream.State())
	}

	if stream.Upstream == nil {
		t.Error("expected upstream to be set")
	}

	// Second activation should fail
	if stream.Activate(upstream) {
		t.Error("expected second activation to fail")
	}
}

func TestStreamClose(t *testing.T) {
	stream := NewStream(1, "conn-1", nil)

	closeCallbackCalled := false
	stream.SetOnClose(func(s *Stream) {
		closeCallbackCalled = true
	})

	err := stream.Close()
	if err != nil {
		t.Errorf("unexpected error: %v", err)
	}

	if stream.State() != StreamStateClosed {
		t.Errorf("expected state=closed, got %s", stream.State())
	}

	if !closeCallbackCalled {
		t.Error("expected close callback to be called")
	}

	// Second close should be no-op
	err = stream.Close()
	if err != nil {
		t.Errorf("unexpected error on second close: %v", err)
	}
}

func TestStreamIncomingData(t *testing.T) {
	stream := NewStream(1, "conn-1", nil)

	// Enqueue data
	data := []byte("test data")
	if !stream.EnqueueIncoming(data) {
		t.Error("expected enqueue to succeed")
	}

	// Dequeue data
	received, ok := stream.DequeueIncoming()
	if !ok {
		t.Error("expected dequeue to succeed")
	}
	if string(received) != "test data" {
		t.Errorf("expected 'test data', got '%s'", string(received))
	}

	// Empty dequeue
	_, ok = stream.DequeueIncoming()
	if ok {
		t.Error("expected empty dequeue to return false")
	}
}

func TestStreamOutgoingData(t *testing.T) {
	stream := NewStream(1, "conn-1", nil)

	// Enqueue data
	data := []byte("response data")
	if !stream.EnqueueOutgoing(data) {
		t.Error("expected enqueue to succeed")
	}

	// Check has data
	if !stream.HasOutgoingData() {
		t.Error("expected HasOutgoingData to return true")
	}

	// Dequeue data
	received, ok := stream.DequeueOutgoing()
	if !ok {
		t.Error("expected dequeue to succeed")
	}
	if string(received) != "response data" {
		t.Errorf("expected 'response data', got '%s'", string(received))
	}

	// Check no data
	if stream.HasOutgoingData() {
		t.Error("expected HasOutgoingData to return false")
	}
}

func TestStreamDataOnClosed(t *testing.T) {
	stream := NewStream(1, "conn-1", nil)
	stream.Close()

	// Enqueue on closed should fail
	if stream.EnqueueIncoming([]byte("data")) {
		t.Error("expected enqueue on closed stream to fail")
	}

	if stream.EnqueueOutgoing([]byte("data")) {
		t.Error("expected enqueue on closed stream to fail")
	}
}

func TestStreamDequeueIncomingWait(t *testing.T) {
	stream := NewStream(1, "conn-1", nil)

	// Start goroutine to enqueue data
	go func() {
		time.Sleep(50 * time.Millisecond)
		stream.EnqueueIncoming([]byte("async data"))
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	data, ok := stream.DequeueIncomingWait(ctx)
	if !ok {
		t.Error("expected wait dequeue to succeed")
	}
	if string(data) != "async data" {
		t.Errorf("expected 'async data', got '%s'", string(data))
	}
}

func TestStreamDequeueOutgoingWait(t *testing.T) {
	stream := NewStream(1, "conn-1", nil)

	// Start goroutine to enqueue data
	go func() {
		time.Sleep(50 * time.Millisecond)
		stream.EnqueueOutgoing([]byte("async response"))
	}()

	data, ok := stream.DequeueOutgoingWait(500 * time.Millisecond)
	if !ok {
		t.Error("expected wait dequeue to succeed")
	}
	if string(data) != "async response" {
		t.Errorf("expected 'async response', got '%s'", string(data))
	}
}

func TestStreamDequeueWaitTimeout(t *testing.T) {
	stream := NewStream(1, "conn-1", nil)

	// Dequeue with short timeout should return false
	_, ok := stream.DequeueOutgoingWait(10 * time.Millisecond)
	if ok {
		t.Error("expected timeout dequeue to return false")
	}
}

func TestStreamIdleDuration(t *testing.T) {
	stream := NewStream(1, "conn-1", nil)

	time.Sleep(10 * time.Millisecond)

	idle := stream.IdleDuration()
	if idle < 10*time.Millisecond {
		t.Errorf("expected idle duration >= 10ms, got %v", idle)
	}

	// Activity should reset idle
	stream.EnqueueIncoming([]byte("data"))
	idle = stream.IdleDuration()
	if idle > 5*time.Millisecond {
		t.Errorf("expected idle duration to reset, got %v", idle)
	}
}

func TestStreamStats(t *testing.T) {
	stream := NewStream(1, "conn-1", nil)

	// Enqueue some data to update stats
	stream.EnqueueIncoming([]byte("12345"))
	stream.EnqueueOutgoing([]byte("1234567890"))

	stats := stream.Stats()
	if stats.ID != 1 {
		t.Errorf("expected ID=1, got %d", stats.ID)
	}
	if stats.ConnectionID != "conn-1" {
		t.Errorf("expected ConnectionID=conn-1, got %s", stats.ConnectionID)
	}
	if stats.BytesFromClient != 5 {
		t.Errorf("expected BytesFromClient=5, got %d", stats.BytesFromClient)
	}
	if stats.BytesToClient != 10 {
		t.Errorf("expected BytesToClient=10, got %d", stats.BytesToClient)
	}
}

// StreamManager tests

func TestNewStreamManager(t *testing.T) {
	manager := NewStreamManager(50)

	if manager.Count() != 0 {
		t.Errorf("expected 0 streams, got %d", manager.Count())
	}
}

func TestStreamManagerCreateStream(t *testing.T) {
	manager := NewStreamManager(100)

	stream, err := manager.CreateStream("conn-1", nil)
	if err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	if stream == nil {
		t.Fatal("expected stream, got nil")
	}

	if stream.ConnectionID != "conn-1" {
		t.Errorf("expected ConnectionID=conn-1, got %s", stream.ConnectionID)
	}

	if manager.Count() != 1 {
		t.Errorf("expected 1 stream, got %d", manager.Count())
	}
}

func TestStreamManagerMaxStreams(t *testing.T) {
	manager := NewStreamManager(2)

	_, err := manager.CreateStream("conn-1", nil)
	if err != nil {
		t.Errorf("unexpected error: %v", err)
	}

	_, err = manager.CreateStream("conn-1", nil)
	if err != nil {
		t.Errorf("unexpected error: %v", err)
	}

	// Third stream should fail
	_, err = manager.CreateStream("conn-1", nil)
	if err == nil {
		t.Error("expected error when max streams reached")
	}
}

func TestStreamManagerGetStream(t *testing.T) {
	manager := NewStreamManager(100)

	stream, _ := manager.CreateStream("conn-1", nil)

	// Get existing stream
	found := manager.GetStream(stream.ID)
	if found == nil {
		t.Fatal("expected to find stream")
	}
	if found.ID != stream.ID {
		t.Errorf("stream ID mismatch")
	}

	// Get non-existing stream
	found = manager.GetStream(99999)
	if found != nil {
		t.Error("expected nil for non-existing stream")
	}
}

func TestStreamManagerGetStreamsByConnection(t *testing.T) {
	manager := NewStreamManager(100)

	manager.CreateStream("conn-1", nil)
	manager.CreateStream("conn-1", nil)
	manager.CreateStream("conn-2", nil)

	streams := manager.GetStreamsByConnection("conn-1")
	if len(streams) != 2 {
		t.Errorf("expected 2 streams for conn-1, got %d", len(streams))
	}

	streams = manager.GetStreamsByConnection("conn-2")
	if len(streams) != 1 {
		t.Errorf("expected 1 stream for conn-2, got %d", len(streams))
	}

	streams = manager.GetStreamsByConnection("conn-3")
	if len(streams) != 0 {
		t.Errorf("expected 0 streams for conn-3, got %d", len(streams))
	}
}

func TestStreamManagerRemoveStream(t *testing.T) {
	manager := NewStreamManager(100)

	stream, _ := manager.CreateStream("conn-1", nil)
	id := stream.ID

	manager.RemoveStream(id)

	if manager.GetStream(id) != nil {
		t.Error("expected stream to be removed")
	}

	if manager.Count() != 0 {
		t.Errorf("expected 0 streams, got %d", manager.Count())
	}
}

func TestStreamManagerRemoveConnectionStreams(t *testing.T) {
	manager := NewStreamManager(100)

	manager.CreateStream("conn-1", nil)
	manager.CreateStream("conn-1", nil)
	manager.CreateStream("conn-2", nil)

	manager.RemoveConnectionStreams("conn-1")

	streams := manager.GetStreamsByConnection("conn-1")
	if len(streams) != 0 {
		t.Errorf("expected 0 streams for conn-1 after removal, got %d", len(streams))
	}

	streams = manager.GetStreamsByConnection("conn-2")
	if len(streams) != 1 {
		t.Errorf("expected 1 stream for conn-2, got %d", len(streams))
	}
}

func TestStreamManagerClose(t *testing.T) {
	manager := NewStreamManager(100)

	manager.CreateStream("conn-1", nil)
	manager.CreateStream("conn-2", nil)

	err := manager.Close()
	if err != nil {
		t.Errorf("unexpected error: %v", err)
	}

	if !manager.IsClosed() {
		t.Error("expected manager to be closed")
	}

	// Create should fail after close
	_, err = manager.CreateStream("conn-3", nil)
	if err == nil {
		t.Error("expected error creating stream after close")
	}
}

func TestStreamManagerConcurrency(t *testing.T) {
	manager := NewStreamManager(1000)

	var wg sync.WaitGroup
	errCh := make(chan error, 100)

	// Create streams concurrently
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func(connID string) {
			defer wg.Done()
			_, err := manager.CreateStream(connID, nil)
			if err != nil {
				errCh <- err
			}
		}("conn-1")
	}

	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Errorf("unexpected error: %v", err)
	}

	if manager.Count() != 100 {
		t.Errorf("expected 100 streams, got %d", manager.Count())
	}
}

func TestStreamManagerStats(t *testing.T) {
	manager := NewStreamManager(100)

	manager.CreateStream("conn-1", nil)
	manager.CreateStream("conn-1", nil)

	stats := manager.Stats()
	if stats.TotalStreams != 2 {
		t.Errorf("expected TotalStreams=2, got %d", stats.TotalStreams)
	}
	if stats.ActiveStreams != 2 {
		t.Errorf("expected ActiveStreams=2, got %d", stats.ActiveStreams)
	}
}

func TestStreamManagerFindIdleStreams(t *testing.T) {
	manager := NewStreamManager(100)

	stream1, _ := manager.CreateStream("conn-1", nil)
	stream2, _ := manager.CreateStream("conn-1", nil)

	// Wait a bit
	time.Sleep(50 * time.Millisecond)

	// Update activity on stream1
	stream1.EnqueueIncoming([]byte("data"))

	// Find idle streams (stream2 should be idle)
	idle := manager.FindIdleStreams(20 * time.Millisecond)
	if len(idle) != 1 {
		t.Errorf("expected 1 idle stream, got %d", len(idle))
	}
	if idle[0].ID != stream2.ID {
		t.Error("expected stream2 to be idle")
	}
}

func TestStreamManagerForEachStream(t *testing.T) {
	manager := NewStreamManager(100)

	manager.CreateStream("conn-1", nil)
	manager.CreateStream("conn-1", nil)
	manager.CreateStream("conn-1", nil)

	count := 0
	manager.ForEachStream(func(s *Stream) bool {
		count++
		return true
	})

	if count != 3 {
		t.Errorf("expected to iterate over 3 streams, got %d", count)
	}

	// Test early termination
	count = 0
	manager.ForEachStream(func(s *Stream) bool {
		count++
		return count < 2 // Stop after 2
	})

	if count != 2 {
		t.Errorf("expected early termination at 2, got %d", count)
	}
}

func TestStreamManagerOnStreamClosed(t *testing.T) {
	manager := NewStreamManager(100)

	closedStreams := make(chan int64, 10)
	manager.SetOnStreamClosed(func(s *Stream) {
		closedStreams <- s.ID
	})

	stream, _ := manager.CreateStream("conn-1", nil)
	id := stream.ID

	// Close the stream
	stream.Close()

	// Verify callback was called
	select {
	case closedID := <-closedStreams:
		if closedID != id {
			t.Errorf("expected stream ID %d, got %d", id, closedID)
		}
	case <-time.After(100 * time.Millisecond):
		t.Error("expected close callback to be called")
	}
}
