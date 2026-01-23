package server

import (
	"context"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

func TestDefaultUpstreamConfig(t *testing.T) {
	config := DefaultUpstreamConfig()

	if config.ConnectTimeout != 10*time.Second {
		t.Errorf("expected ConnectTimeout=10s, got %v", config.ConnectTimeout)
	}
	if config.ReadTimeout != 30*time.Second {
		t.Errorf("expected ReadTimeout=30s, got %v", config.ReadTimeout)
	}
	if config.WriteTimeout != 30*time.Second {
		t.Errorf("expected WriteTimeout=30s, got %v", config.WriteTimeout)
	}
	if !config.KeepAlive {
		t.Error("expected KeepAlive=true")
	}
}

func TestNewUpstreamConnection(t *testing.T) {
	config := &UpstreamConfig{
		TargetAddress: "127.0.0.1:8080",
	}

	conn, err := NewUpstreamConnection(1, "conn-1", config)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if conn.StreamID() != 1 {
		t.Errorf("expected StreamID=1, got %d", conn.StreamID())
	}
	if conn.ConnectionID() != "conn-1" {
		t.Errorf("expected ConnectionID=conn-1, got %s", conn.ConnectionID())
	}
	if conn.State() != UpstreamStateConnecting {
		t.Errorf("expected state=connecting, got %s", conn.State())
	}
}

func TestNewUpstreamConnectionInvalidAddress(t *testing.T) {
	config := &UpstreamConfig{
		TargetAddress: "invalid:address:port",
	}

	_, err := NewUpstreamConnection(1, "conn-1", config)
	if err == nil {
		t.Error("expected error for invalid address")
	}
}

func TestUpstreamConnectionStateString(t *testing.T) {
	tests := []struct {
		state UpstreamConnectionState
		want  string
	}{
		{UpstreamStateConnecting, "connecting"},
		{UpstreamStateConnected, "connected"},
		{UpstreamStateClosing, "closing"},
		{UpstreamStateClosed, "closed"},
		{UpstreamConnectionState(99), "unknown"},
	}

	for _, tt := range tests {
		if got := tt.state.String(); got != tt.want {
			t.Errorf("UpstreamConnectionState(%d).String() = %s, want %s", tt.state, got, tt.want)
		}
	}
}

func TestUpstreamConnectionConnectFail(t *testing.T) {
	config := &UpstreamConfig{
		TargetAddress:  "127.0.0.1:1", // Port 1 is unlikely to be open
		ConnectTimeout: 100 * time.Millisecond,
	}

	conn, _ := NewUpstreamConnection(1, "conn-1", config)

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	err := conn.Connect(ctx, config)
	if err == nil {
		t.Error("expected connection error")
		conn.Close()
	}

	if conn.State() != UpstreamStateClosed {
		t.Errorf("expected state=closed after failed connect, got %s", conn.State())
	}
}

func TestUpstreamConnectionClose(t *testing.T) {
	config := &UpstreamConfig{
		TargetAddress: "127.0.0.1:8080",
	}

	conn, _ := NewUpstreamConnection(1, "conn-1", config)

	err := conn.Close()
	if err != nil {
		t.Errorf("unexpected error: %v", err)
	}

	if conn.State() != UpstreamStateClosed {
		t.Errorf("expected state=closed, got %s", conn.State())
	}

	if !conn.IsClosed() {
		t.Error("expected IsClosed to return true")
	}

	// Second close should be no-op
	err = conn.Close()
	if err != nil {
		t.Errorf("unexpected error on second close: %v", err)
	}
}

func TestUpstreamConnectionIdleDuration(t *testing.T) {
	config := &UpstreamConfig{
		TargetAddress: "127.0.0.1:8080",
	}

	conn, _ := NewUpstreamConnection(1, "conn-1", config)

	time.Sleep(10 * time.Millisecond)

	idle := conn.IdleDuration()
	if idle < 10*time.Millisecond {
		t.Errorf("expected idle >= 10ms, got %v", idle)
	}
}

func TestUpstreamConnectionStats(t *testing.T) {
	config := &UpstreamConfig{
		TargetAddress: "127.0.0.1:8080",
	}

	conn, _ := NewUpstreamConnection(1, "conn-1", config)

	stats := conn.Stats()
	if stats.StreamID != 1 {
		t.Errorf("expected StreamID=1, got %d", stats.StreamID)
	}
	if stats.ConnectionID != "conn-1" {
		t.Errorf("expected ConnectionID=conn-1, got %s", stats.ConnectionID)
	}
	if stats.TargetAddr != "127.0.0.1:8080" {
		t.Errorf("expected TargetAddr=127.0.0.1:8080, got %s", stats.TargetAddr)
	}
}

// UpstreamManager tests

func TestNewUpstreamManager(t *testing.T) {
	manager := NewUpstreamManager("127.0.0.1:8080", nil)

	if manager.Count() != 0 {
		t.Errorf("expected 0 connections, got %d", manager.Count())
	}
}

func TestUpstreamManagerConnectFail(t *testing.T) {
	manager := NewUpstreamManager("127.0.0.1:1", &UpstreamConfig{
		TargetAddress:  "127.0.0.1:1",
		ConnectTimeout: 100 * time.Millisecond,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	_, err := manager.Connect(ctx, 1, "conn-1")
	if err == nil {
		t.Error("expected connection error")
	}

	stats := manager.Stats()
	if stats.ConnectFailures != 1 {
		t.Errorf("expected ConnectFailures=1, got %d", stats.ConnectFailures)
	}
}

func TestUpstreamManagerRemove(t *testing.T) {
	// We can't easily test with a real connection, so test remove of non-existent
	manager := NewUpstreamManager("127.0.0.1:8080", nil)

	// Remove non-existent should not panic
	manager.Remove(999)

	if manager.Count() != 0 {
		t.Errorf("expected 0 connections, got %d", manager.Count())
	}
}

func TestUpstreamManagerCloseAll(t *testing.T) {
	manager := NewUpstreamManager("127.0.0.1:8080", nil)

	// CloseAll on empty manager should not panic
	manager.CloseAll()

	stats := manager.Stats()
	if stats.ActiveConnections != 0 {
		t.Errorf("expected 0 active connections, got %d", stats.ActiveConnections)
	}
}

func TestUpstreamManagerGet(t *testing.T) {
	manager := NewUpstreamManager("127.0.0.1:8080", nil)

	// Get non-existent
	conn := manager.Get(999)
	if conn != nil {
		t.Error("expected nil for non-existent connection")
	}
}

// IOCopier tests

func TestDefaultIOCopierConfig(t *testing.T) {
	config := DefaultIOCopierConfig()

	// BufferSize must fit in a single DNS response (EDNS0 size 1232 bytes minus overhead)
	if config.BufferSize != 900 {
		t.Errorf("expected BufferSize=900, got %d", config.BufferSize)
	}
	if config.FlushInterval != 10*time.Millisecond {
		t.Errorf("expected FlushInterval=10ms, got %v", config.FlushInterval)
	}
}

func TestNewIOCopier(t *testing.T) {
	stream := NewStream(1, "conn-1", nil)

	copier := NewIOCopier(stream, nil)
	if copier == nil {
		t.Fatal("expected copier, got nil")
	}
}

func TestIOCopierStats(t *testing.T) {
	stream := NewStream(1, "conn-1", nil)
	copier := NewIOCopier(stream, nil)

	stats := copier.Stats()
	if stats.BytesCopiedUp != 0 {
		t.Errorf("expected BytesCopiedUp=0, got %d", stats.BytesCopiedUp)
	}
	if stats.BytesCopiedDown != 0 {
		t.Errorf("expected BytesCopiedDown=0, got %d", stats.BytesCopiedDown)
	}
}

func TestIOCopierStop(t *testing.T) {
	// Create a mock upstream using a pipe
	serverReader, clientWriter := io.Pipe()
	clientReader, serverWriter := io.Pipe()

	mockConn := &mockUpstreamConn{
		reader: serverReader,
		writer: serverWriter,
	}
	upstream := &UpstreamConnection{
		conn: mockConn,
	}

	stream := NewStream(1, "conn-1", nil)
	stream.Upstream = upstream
	copier := NewIOCopier(stream, nil)

	copier.Start()
	copier.Stop()

	// Close the pipes to unblock any reads/writes
	clientWriter.Close()
	clientReader.Close()

	// Should complete quickly
	select {
	case <-copier.Done():
		// Good
	case <-time.After(500 * time.Millisecond):
		t.Error("copier did not stop in time")
	}
}

// mockUpstreamConn implements net.Conn for testing
type mockUpstreamConn struct {
	reader io.Reader
	writer io.Writer
}

func (m *mockUpstreamConn) Read(b []byte) (int, error)         { return m.reader.Read(b) }
func (m *mockUpstreamConn) Write(b []byte) (int, error)        { return m.writer.Write(b) }
func (m *mockUpstreamConn) Close() error                       { return nil }
func (m *mockUpstreamConn) LocalAddr() net.Addr                { return nil }
func (m *mockUpstreamConn) RemoteAddr() net.Addr               { return nil }
func (m *mockUpstreamConn) SetDeadline(t time.Time) error      { return nil }
func (m *mockUpstreamConn) SetReadDeadline(t time.Time) error  { return nil }
func (m *mockUpstreamConn) SetWriteDeadline(t time.Time) error { return nil }

// Integration test with real listener

func TestUpstreamConnectionIntegration(t *testing.T) {
	// Start a simple echo server
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to start listener: %v", err)
	}
	defer listener.Close()

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()

		// Echo back
		buf := make([]byte, 1024)
		for {
			n, err := conn.Read(buf)
			if err != nil {
				return
			}
			conn.Write(buf[:n])
		}
	}()

	// Create upstream connection
	config := &UpstreamConfig{
		TargetAddress:  listener.Addr().String(),
		ConnectTimeout: 1 * time.Second,
		ReadTimeout:    1 * time.Second,
		WriteTimeout:   1 * time.Second,
	}

	upstream, err := NewUpstreamConnection(1, "conn-1", config)
	if err != nil {
		t.Fatalf("failed to create upstream: %v", err)
	}

	ctx := context.Background()
	if err := upstream.Connect(ctx, config); err != nil {
		t.Fatalf("failed to connect: %v", err)
	}

	if upstream.State() != UpstreamStateConnected {
		t.Errorf("expected state=connected, got %s", upstream.State())
	}

	// Write and read
	testData := []byte("hello world")
	n, err := upstream.Write(testData)
	if err != nil {
		t.Fatalf("write failed: %v", err)
	}
	if n != len(testData) {
		t.Errorf("expected to write %d bytes, wrote %d", len(testData), n)
	}

	buf := make([]byte, 1024)
	n, err = upstream.Read(buf)
	if err != nil {
		t.Fatalf("read failed: %v", err)
	}
	if string(buf[:n]) != "hello world" {
		t.Errorf("expected 'hello world', got '%s'", string(buf[:n]))
	}

	// Check stats
	stats := upstream.Stats()
	if stats.BytesWritten != uint64(len(testData)) {
		t.Errorf("expected BytesWritten=%d, got %d", len(testData), stats.BytesWritten)
	}
	if stats.BytesRead != uint64(n) {
		t.Errorf("expected BytesRead=%d, got %d", n, stats.BytesRead)
	}

	// Close
	upstream.Close()
	listener.Close()
	wg.Wait()
}

func TestUpstreamManagerIntegration(t *testing.T) {
	// Start a simple echo server
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to start listener: %v", err)
	}
	defer listener.Close()

	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				buf := make([]byte, 1024)
				for {
					n, err := c.Read(buf)
					if err != nil {
						return
					}
					c.Write(buf[:n])
				}
			}(conn)
		}
	}()

	// Create manager
	manager := NewUpstreamManager(listener.Addr().String(), &UpstreamConfig{
		TargetAddress:  listener.Addr().String(),
		ConnectTimeout: 1 * time.Second,
	})

	ctx := context.Background()

	// Connect multiple
	for i := int64(1); i <= 3; i++ {
		conn, err := manager.Connect(ctx, i, "conn-1")
		if err != nil {
			t.Fatalf("failed to connect stream %d: %v", i, err)
		}
		if conn == nil {
			t.Fatalf("expected connection for stream %d", i)
		}
	}

	if manager.Count() != 3 {
		t.Errorf("expected 3 connections, got %d", manager.Count())
	}

	// Get connection
	conn := manager.Get(1)
	if conn == nil {
		t.Error("expected to get connection for stream 1")
	}

	// Remove one
	manager.Remove(1)
	if manager.Count() != 2 {
		t.Errorf("expected 2 connections after remove, got %d", manager.Count())
	}

	// Close all
	manager.CloseAll()
	if manager.Count() != 0 {
		t.Errorf("expected 0 connections after close all, got %d", manager.Count())
	}
}
