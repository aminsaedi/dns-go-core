package client

import (
	"net"
	"sync"
	"testing"
	"time"
)

// mockConn is a mock net.Conn for testing
type mockConn struct {
	readData   []byte
	readErr    error
	readDelay  time.Duration
	writeData  []byte
	writeErr   error
	writeDelay time.Duration
	closed     bool
	localAddr  net.Addr
	remoteAddr net.Addr
	mu         sync.Mutex
}

func newMockConn() *mockConn {
	return &mockConn{
		localAddr:  &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5201},
		remoteAddr: &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 12345},
	}
}

func (c *mockConn) Read(b []byte) (int, error) {
	if c.readDelay > 0 {
		time.Sleep(c.readDelay)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.readErr != nil {
		return 0, c.readErr
	}
	n := copy(b, c.readData)
	return n, nil
}

func (c *mockConn) Write(b []byte) (int, error) {
	if c.writeDelay > 0 {
		time.Sleep(c.writeDelay)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.writeErr != nil {
		return 0, c.writeErr
	}
	c.writeData = make([]byte, len(b))
	copy(c.writeData, b)
	return len(b), nil
}

func (c *mockConn) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	return nil
}

func (c *mockConn) LocalAddr() net.Addr                { return c.localAddr }
func (c *mockConn) RemoteAddr() net.Addr               { return c.remoteAddr }
func (c *mockConn) SetDeadline(t time.Time) error      { return nil }
func (c *mockConn) SetReadDeadline(t time.Time) error  { return nil }
func (c *mockConn) SetWriteDeadline(t time.Time) error { return nil }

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

func TestNewStream(t *testing.T) {
	conn := newMockConn()
	stream := NewStream(conn, nil)

	if stream == nil {
		t.Fatal("NewStream returned nil")
	}

	if stream.TCPConn != conn {
		t.Error("TCPConn not set correctly")
	}

	if stream.State() != StreamStateNew {
		t.Errorf("Initial state = %v, want new", stream.State())
	}

	if stream.ID != -1 {
		t.Errorf("Initial ID = %d, want -1", stream.ID)
	}
}

func TestStreamActivate(t *testing.T) {
	conn := newMockConn()
	stream := NewStream(conn, nil)

	// Activate the stream
	if !stream.Activate(42) {
		t.Error("Activate() returned false")
	}

	if stream.State() != StreamStateActive {
		t.Errorf("State after activate = %v, want active", stream.State())
	}

	if stream.ID != 42 {
		t.Errorf("ID after activate = %d, want 42", stream.ID)
	}

	// Try to activate again (should fail)
	if stream.Activate(99) {
		t.Error("Second Activate() should return false")
	}
}

func TestStreamIsActive(t *testing.T) {
	conn := newMockConn()
	stream := NewStream(conn, nil)

	if stream.IsActive() {
		t.Error("IsActive() should be false for new stream")
	}

	stream.Activate(1)

	if !stream.IsActive() {
		t.Error("IsActive() should be true after activation")
	}
}

func TestStreamClose(t *testing.T) {
	conn := newMockConn()
	stream := NewStream(conn, nil)
	stream.Activate(1)

	// Set up close callback
	callbackCalled := false
	stream.SetOnClose(func(s *Stream) {
		callbackCalled = true
	})

	// Close the stream
	err := stream.Close()
	if err != nil {
		t.Errorf("Close() error = %v", err)
	}

	if stream.State() != StreamStateClosed {
		t.Errorf("State after close = %v, want closed", stream.State())
	}

	if !stream.IsClosed() {
		t.Error("IsClosed() should be true after close")
	}

	if !callbackCalled {
		t.Error("Close callback was not called")
	}

	// Close again (should be no-op)
	err = stream.Close()
	if err != nil {
		t.Errorf("Second Close() error = %v", err)
	}
}

func TestStreamReadWrite(t *testing.T) {
	conn := newMockConn()
	conn.readData = []byte("hello")
	stream := NewStream(conn, nil)
	stream.Activate(1)

	// Test Read
	buf := make([]byte, 10)
	n, err := stream.Read(buf)
	if err != nil {
		t.Errorf("Read() error = %v", err)
	}
	if n != 5 {
		t.Errorf("Read() n = %d, want 5", n)
	}

	// Test Write
	data := []byte("world")
	n, err = stream.Write(data)
	if err != nil {
		t.Errorf("Write() error = %v", err)
	}
	if n != 5 {
		t.Errorf("Write() n = %d, want 5", n)
	}
	if string(conn.writeData) != "world" {
		t.Errorf("Written data = %s, want world", conn.writeData)
	}
}

func TestStreamActivity(t *testing.T) {
	conn := newMockConn()
	stream := NewStream(conn, nil)

	initial := stream.LastActivity()
	time.Sleep(10 * time.Millisecond)

	conn.readData = []byte("x")
	stream.Read(make([]byte, 1))

	updated := stream.LastActivity()
	if !updated.After(initial) {
		t.Error("LastActivity not updated after Read")
	}
}

func TestStreamIdleDuration(t *testing.T) {
	conn := newMockConn()
	stream := NewStream(conn, nil)

	time.Sleep(10 * time.Millisecond)
	idle := stream.IdleDuration()

	if idle < 10*time.Millisecond {
		t.Errorf("IdleDuration = %v, want >= 10ms", idle)
	}
}

func TestStreamStats(t *testing.T) {
	conn := newMockConn()
	conn.readData = []byte("hello")
	stream := NewStream(conn, nil)
	stream.Activate(42)

	// Read some data
	stream.Read(make([]byte, 10))
	// Write some data
	stream.Write([]byte("world"))

	stats := stream.Stats()

	if stats.ID != 42 {
		t.Errorf("Stats.ID = %d, want 42", stats.ID)
	}
	if stats.State != StreamStateActive {
		t.Errorf("Stats.State = %v, want active", stats.State)
	}
	if stats.BytesReceived != 5 {
		t.Errorf("Stats.BytesReceived = %d, want 5", stats.BytesReceived)
	}
	if stats.BytesSent != 5 {
		t.Errorf("Stats.BytesSent = %d, want 5", stats.BytesSent)
	}
}

func TestStreamAddresses(t *testing.T) {
	conn := newMockConn()
	stream := NewStream(conn, nil)

	local := stream.LocalAddr()
	remote := stream.RemoteAddr()

	if local == nil {
		t.Error("LocalAddr() returned nil")
	}
	if remote == nil {
		t.Error("RemoteAddr() returned nil")
	}
}

func TestStreamManager(t *testing.T) {
	manager := NewStreamManager(10)

	if manager == nil {
		t.Fatal("NewStreamManager returned nil")
	}

	// Add pending stream
	conn := newMockConn()
	stream, err := manager.AddPendingStream(conn, nil)
	if err != nil {
		t.Fatalf("AddPendingStream() error = %v", err)
	}

	if stream.LocalID == 0 {
		t.Error("Stream LocalID should not be 0")
	}

	// Check counts
	active, pending := manager.Count()
	if active != 0 || pending != 1 {
		t.Errorf("Count() = (%d, %d), want (0, 1)", active, pending)
	}

	// Get pending stream
	retrieved := manager.GetPendingStream(stream.LocalID)
	if retrieved != stream {
		t.Error("GetPendingStream() returned wrong stream")
	}

	// Activate stream
	activated, err := manager.ActivateStream(stream.LocalID, 100)
	if err != nil {
		t.Fatalf("ActivateStream() error = %v", err)
	}
	if activated != stream {
		t.Error("ActivateStream() returned wrong stream")
	}

	// Check counts again
	active, pending = manager.Count()
	if active != 1 || pending != 0 {
		t.Errorf("Count() after activate = (%d, %d), want (1, 0)", active, pending)
	}

	// Get stream by ID
	retrieved = manager.GetStream(100)
	if retrieved != stream {
		t.Error("GetStream() returned wrong stream")
	}
}

func TestStreamManagerMaxStreams(t *testing.T) {
	manager := NewStreamManager(2)

	// Add first stream
	conn1 := newMockConn()
	_, err := manager.AddPendingStream(conn1, nil)
	if err != nil {
		t.Fatalf("First AddPendingStream() error = %v", err)
	}

	// Add second stream
	conn2 := newMockConn()
	_, err = manager.AddPendingStream(conn2, nil)
	if err != nil {
		t.Fatalf("Second AddPendingStream() error = %v", err)
	}

	// Third stream should fail
	conn3 := newMockConn()
	_, err = manager.AddPendingStream(conn3, nil)
	if err == nil {
		t.Error("Third AddPendingStream() should fail")
	}
}

func TestStreamManagerClose(t *testing.T) {
	manager := NewStreamManager(10)

	// Add some streams
	for i := 0; i < 3; i++ {
		conn := newMockConn()
		stream, _ := manager.AddPendingStream(conn, nil)
		manager.ActivateStream(stream.LocalID, int64(i+1))
	}

	// Close manager
	err := manager.Close()
	if err != nil {
		t.Errorf("Close() error = %v", err)
	}

	if !manager.IsClosed() {
		t.Error("IsClosed() should be true after close")
	}

	// Adding stream should fail
	conn := newMockConn()
	_, err = manager.AddPendingStream(conn, nil)
	if err != ErrClientClosed {
		t.Errorf("AddPendingStream after close error = %v, want ErrClientClosed", err)
	}
}

func TestStreamManagerForEach(t *testing.T) {
	manager := NewStreamManager(10)

	// Add some streams
	for i := 0; i < 3; i++ {
		conn := newMockConn()
		stream, _ := manager.AddPendingStream(conn, nil)
		manager.ActivateStream(stream.LocalID, int64(i+1))
	}

	// Count streams
	count := 0
	manager.ForEachStream(func(s *Stream) bool {
		count++
		return true
	})

	if count != 3 {
		t.Errorf("ForEachStream count = %d, want 3", count)
	}

	// Early exit
	count = 0
	manager.ForEachStream(func(s *Stream) bool {
		count++
		return false // Stop after first
	})

	if count != 1 {
		t.Errorf("ForEachStream with early exit count = %d, want 1", count)
	}
}

func TestStreamManagerFindIdleStreams(t *testing.T) {
	manager := NewStreamManager(10)

	// Add a stream
	conn := newMockConn()
	stream, _ := manager.AddPendingStream(conn, nil)
	manager.ActivateStream(stream.LocalID, 1)

	// Immediately, no idle streams with 1 hour threshold
	idle := manager.FindIdleStreams(1 * time.Hour)
	if len(idle) != 0 {
		t.Errorf("FindIdleStreams(1h) found %d streams, want 0", len(idle))
	}

	// Wait a tiny bit so the stream becomes idle (idle duration > 0)
	time.Sleep(1 * time.Millisecond)

	// With zero threshold, should find all streams that have been idle > 0
	idle = manager.FindIdleStreams(0)
	if len(idle) != 1 {
		t.Errorf("FindIdleStreams(0) found %d streams, want 1", len(idle))
	}
}

func TestStreamManagerStats(t *testing.T) {
	manager := NewStreamManager(10)

	// Add and activate a stream
	conn := newMockConn()
	stream, _ := manager.AddPendingStream(conn, nil)
	manager.ActivateStream(stream.LocalID, 1)

	stats := manager.Stats()

	if stats.TotalStreams != 1 {
		t.Errorf("Stats.TotalStreams = %d, want 1", stats.TotalStreams)
	}
	if stats.ActiveStreams != 1 {
		t.Errorf("Stats.ActiveStreams = %d, want 1", stats.ActiveStreams)
	}
}

func TestStreamManagerConcurrent(t *testing.T) {
	manager := NewStreamManager(100)

	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			conn := newMockConn()
			stream, err := manager.AddPendingStream(conn, nil)
			if err != nil {
				return
			}
			manager.ActivateStream(stream.LocalID, int64(id))
		}(i)
	}

	wg.Wait()

	active, _ := manager.Count()
	if active != 10 {
		t.Errorf("Concurrent active streams = %d, want 10", active)
	}
}

func TestStreamContext(t *testing.T) {
	conn := newMockConn()
	stream := NewStream(conn, nil)

	ctx := stream.Context()
	if ctx == nil {
		t.Error("Context() should not return nil")
	}

	// Verify context is cancelled after close
	stream.Close()

	select {
	case <-ctx.Done():
		// Expected
	default:
		t.Error("Context should be cancelled after close")
	}
}

func TestStreamAge(t *testing.T) {
	conn := newMockConn()
	stream := NewStream(conn, nil)

	// Age should be small initially
	age := stream.Age()
	if age > time.Second {
		t.Errorf("Age = %v, want < 1s", age)
	}

	// Wait a bit and check again
	time.Sleep(10 * time.Millisecond)
	newAge := stream.Age()
	if newAge <= age {
		t.Error("Age should increase over time")
	}
}

func TestStreamReadFromTCP(t *testing.T) {
	conn := newMockConn()
	stream := NewStream(conn, nil)

	// Read from TCP
	data, n, err := stream.ReadFromTCP()

	// MockConn returns empty data with EOF
	// Just verify the method doesn't panic
	_ = data
	_ = n
	_ = err
}

func TestStreamWriteToTCP(t *testing.T) {
	conn := newMockConn()
	stream := NewStream(conn, nil)

	testData := []byte("hello world")
	n, err := stream.WriteToTCP(testData)

	if err != nil {
		t.Errorf("WriteToTCP error = %v", err)
	}
	if n != len(testData) {
		t.Errorf("WriteToTCP wrote %d bytes, want %d", n, len(testData))
	}

	// Check stats
	stats := stream.Stats()
	if stats.BytesSent != uint64(len(testData)) {
		t.Errorf("BytesSent = %d, want %d", stats.BytesSent, len(testData))
	}
}

func TestStreamManagerSetOnStreamClosed(t *testing.T) {
	manager := NewStreamManager(10)

	var closedStreamID int64
	manager.SetOnStreamClosed(func(stream *Stream) {
		closedStreamID = stream.ID
	})

	// Add and activate a stream
	conn := newMockConn()
	stream, _ := manager.AddPendingStream(conn, nil)
	activatedStream, _ := manager.ActivateStream(stream.LocalID, 42)

	// Remove the stream through the manager (triggers callback)
	manager.RemoveStream(activatedStream.ID)

	if closedStreamID != 42 {
		t.Errorf("closedStreamID = %d, want 42", closedStreamID)
	}
}

func TestStreamManagerRemoveStream(t *testing.T) {
	manager := NewStreamManager(10)

	// Add a stream
	conn := newMockConn()
	stream, _ := manager.AddPendingStream(conn, nil)
	localID := stream.LocalID
	activatedStream, _ := manager.ActivateStream(localID, 1)

	// Verify it exists
	active, _ := manager.Count()
	if active != 1 {
		t.Errorf("Active count before remove = %d, want 1", active)
	}

	// Remove it using the stream ID (int64)
	manager.RemoveStream(activatedStream.ID)

	// Verify it's gone
	active, _ = manager.Count()
	if active != 0 {
		t.Errorf("Active count after remove = %d, want 0", active)
	}

	// Get should return nil
	s := manager.GetStream(activatedStream.ID)
	if s != nil {
		t.Error("GetStream after remove should return nil")
	}
}

func TestStreamManagerRemoveNonExistentStream(t *testing.T) {
	manager := NewStreamManager(10)

	// Remove non-existent stream (should not panic)
	manager.RemoveStream(9999)

	// Verify no crash and stats are correct
	active, pending := manager.Count()
	if active != 0 || pending != 0 {
		t.Errorf("Count = (%d, %d), want (0, 0)", active, pending)
	}
}

func TestStreamSetOnClose(t *testing.T) {
	conn := newMockConn()
	stream := NewStream(conn, nil)

	var closeCalled bool
	stream.SetOnClose(func(s *Stream) {
		closeCalled = true
	})

	// Close the stream
	stream.Close()

	// Give callback time to run
	time.Sleep(10 * time.Millisecond)

	if !closeCalled {
		t.Error("OnClose callback was not called")
	}
}

func TestStreamStateBoundary(t *testing.T) {
	conn := newMockConn()
	stream := NewStream(conn, nil)

	// Test initial state
	if stream.State() != StreamStateNew {
		t.Errorf("Initial state = %v, want New", stream.State())
	}

	// Test Activate from New state
	if !stream.Activate(1) {
		t.Error("Activate from New should succeed")
	}

	// Test state after activation
	if stream.State() != StreamStateActive {
		t.Errorf("State after Activate = %v, want Active", stream.State())
	}

	// Test CompareAndSwapState
	success := stream.CompareAndSwapState(StreamStateActive, StreamStateClosing)
	if !success {
		t.Error("CompareAndSwapState should succeed")
	}
	if stream.State() != StreamStateClosing {
		t.Errorf("State after CAS = %v, want Closing", stream.State())
	}
}
