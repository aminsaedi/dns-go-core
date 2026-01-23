package quic

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/aminsaedi/dns-go-core/pkg/protocol"
)

// generateTestTLSConfig generates a self-signed TLS configuration for testing.
func generateTestTLSConfig() *tls.Config {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)

	template := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject: pkix.Name{
			Organization: []string{"Test"},
		},
		NotBefore:             time.Now(),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}

	certDER, _ := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)

	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})

	cert, _ := tls.X509KeyPair(certPEM, keyPEM)
	return &tls.Config{
		Certificates: []tls.Certificate{cert},
		NextProtos:   []string{protocol.ALPN},
	}
}

func TestNewServer(t *testing.T) {
	t.Run("with TLS config", func(t *testing.T) {
		config := DefaultServerConfig()
		config.TLSConfig = generateTestTLSConfig()

		server, err := NewServer(config)
		if err != nil {
			t.Fatalf("NewServer failed: %v", err)
		}
		if server == nil {
			t.Fatal("NewServer returned nil")
		}
		if server.State() != "initial" {
			t.Errorf("Initial state = %q, want %q", server.State(), "initial")
		}
	})

	t.Run("without TLS config", func(t *testing.T) {
		config := DefaultServerConfig()
		config.TLSConfig = nil

		_, err := NewServer(config)
		if err == nil {
			t.Error("NewServer should fail without TLS config")
		}
	})

	t.Run("nil config", func(t *testing.T) {
		_, err := NewServer(nil)
		if err == nil {
			t.Error("NewServer(nil) should fail (no TLS)")
		}
	})

	t.Run("invalid config", func(t *testing.T) {
		config := &Config{
			ALPN:      "", // Invalid
			TLSConfig: generateTestTLSConfig(),
		}
		_, err := NewServer(config)
		if err == nil {
			t.Error("NewServer should fail with invalid config")
		}
	})
}

func TestServerStartStop(t *testing.T) {
	config := DefaultServerConfig()
	config.TLSConfig = generateTestTLSConfig()
	server, _ := NewServer(config)

	t.Run("start", func(t *testing.T) {
		ctx := context.Background()
		err := server.Start(ctx)
		if err != nil {
			t.Fatalf("Start failed: %v", err)
		}

		if server.State() != "running" {
			t.Errorf("State after start = %q, want %q", server.State(), "running")
		}

		stats := server.Stats()
		if stats.StartedAt.IsZero() {
			t.Error("StartedAt should be set")
		}
	})

	t.Run("double start", func(t *testing.T) {
		ctx := context.Background()
		err := server.Start(ctx)
		if err != ErrServerClosed {
			t.Logf("Second start returned: %v", err)
		}
	})

	t.Run("stop", func(t *testing.T) {
		err := server.Stop()
		if err != nil {
			t.Fatalf("Stop failed: %v", err)
		}

		if server.State() != "stopped" {
			t.Errorf("State after stop = %q, want %q", server.State(), "stopped")
		}
	})

	t.Run("double stop", func(t *testing.T) {
		err := server.Stop()
		if err != nil {
			t.Fatalf("Second stop failed: %v", err)
		}
	})
}

func TestServerHandleIncomingPacket(t *testing.T) {
	config := DefaultServerConfig()
	config.TLSConfig = generateTestTLSConfig()
	server, _ := NewServer(config)
	_ = server.Start(context.Background())

	t.Run("handle packet", func(t *testing.T) {
		slot := &protocol.Slot{
			DNSQuery:     []byte("test query data"),
			PeerAddr:     &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 12345},
			ConnectionID: []byte("test-conn-id"),
		}

		err := server.HandleIncomingPacket(slot)
		if err != nil {
			t.Fatalf("HandleIncomingPacket failed: %v", err)
		}

		stats := server.Stats()
		if stats.PacketsReceived != 1 {
			t.Errorf("PacketsReceived = %d, want 1", stats.PacketsReceived)
		}
		if stats.BytesReceived != uint64(len(slot.DNSQuery)) {
			t.Errorf("BytesReceived = %d, want %d", stats.BytesReceived, len(slot.DNSQuery))
		}
	})

	server.Stop()

	t.Run("handle packet when stopped", func(t *testing.T) {
		slot := &protocol.Slot{
			DNSQuery: []byte("test"),
		}

		err := server.HandleIncomingPacket(slot)
		if err != ErrServerClosed {
			t.Errorf("Expected ErrServerClosed, got %v", err)
		}
	})
}

func TestServerConnectionManagement(t *testing.T) {
	config := DefaultServerConfig()
	config.TLSConfig = generateTestTLSConfig()
	server, _ := NewServer(config)
	_ = server.Start(context.Background())

	t.Run("connection created on packet", func(t *testing.T) {
		slot := &protocol.Slot{
			DNSQuery:     []byte("test"),
			ConnectionID: []byte("conn-1"),
		}

		_ = server.HandleIncomingPacket(slot)

		// Wait for connection to be created with timeout
		var conn *ServerConnection
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			conn = server.GetConnection("conn-1")
			if conn != nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}

		if conn == nil {
			t.Error("Connection should be created")
		}

		conns := server.GetConnections()
		if len(conns) < 1 {
			t.Errorf("GetConnections returned %d connections", len(conns))
		}

		stats := server.Stats()
		if stats.ConnectionsAccepted < 1 {
			t.Errorf("ConnectionsAccepted = %d, want >= 1", stats.ConnectionsAccepted)
		}
	})

	t.Run("remove connection", func(t *testing.T) {
		server.RemoveConnection("conn-1")

		conn := server.GetConnection("conn-1")
		if conn != nil {
			t.Error("Connection should be removed")
		}
	})

	t.Run("remove nonexistent connection", func(t *testing.T) {
		// Should not panic
		server.RemoveConnection("nonexistent")
	})

	server.Stop()
}

func TestServerPrepareResponse(t *testing.T) {
	config := DefaultServerConfig()
	config.TLSConfig = generateTestTLSConfig()
	server, _ := NewServer(config)
	_ = server.Start(context.Background())

	slot := &protocol.Slot{}
	server.PrepareResponse(slot, []byte("response data"))

	if len(slot.DNSResponse) == 0 {
		t.Error("DNSResponse should be set")
	}
	if string(slot.DNSResponse) != "response data" {
		t.Errorf("DNSResponse = %q, want %q", string(slot.DNSResponse), "response data")
	}

	stats := server.Stats()
	if stats.PacketsSent != 1 {
		t.Errorf("PacketsSent = %d, want 1", stats.PacketsSent)
	}

	server.Stop()
}

func TestServerCongestionControl(t *testing.T) {
	config := DefaultServerConfig()
	config.TLSConfig = generateTestTLSConfig()
	server, _ := NewServer(config)

	// Server should use unlimited congestion window
	cwnd := server.GetCongestionWindow()
	if cwnd == 0 {
		t.Error("Congestion window should not be 0")
	}
	// Should be max uint64 for unlimited
	if cwnd < 1<<60 {
		t.Errorf("Server cwnd should be very large (unlimited), got %d", cwnd)
	}
}

func TestServerCallbacks(t *testing.T) {
	config := DefaultServerConfig()
	config.TLSConfig = generateTestTLSConfig()
	server, _ := NewServer(config)

	var connEstablished, connClosed bool
	var mu sync.Mutex

	callbacks := &Callbacks{
		ConnectionHandler: &testConnectionHandler{
			onEstablished: func(conn Connection) {
				mu.Lock()
				connEstablished = true
				mu.Unlock()
			},
			onClosed: func(conn Connection, err error) {
				mu.Lock()
				connClosed = true
				mu.Unlock()
			},
		},
	}
	server.SetCallbacks(callbacks)

	_ = server.Start(context.Background())

	// Trigger a connection
	slot := &protocol.Slot{
		DNSQuery:     []byte("test"),
		ConnectionID: []byte("callback-conn"),
	}
	_ = server.HandleIncomingPacket(slot)

	// Wait for processing
	time.Sleep(20 * time.Millisecond)

	mu.Lock()
	if !connEstablished {
		t.Error("OnConnectionEstablished should have been called")
	}
	mu.Unlock()

	// Remove connection to trigger closed callback
	server.RemoveConnection("callback-conn")

	mu.Lock()
	if !connClosed {
		t.Error("OnConnectionClosed should have been called")
	}
	mu.Unlock()

	server.Stop()
}

// testConnectionHandler implements ConnectionHandler for testing
type testConnectionHandler struct {
	onEstablished func(conn Connection)
	onClosed      func(conn Connection, err error)
}

func (h *testConnectionHandler) OnConnectionEstablished(conn Connection) {
	if h.onEstablished != nil {
		h.onEstablished(conn)
	}
}

func (h *testConnectionHandler) OnConnectionClosed(conn Connection, err error) {
	if h.onClosed != nil {
		h.onClosed(conn, err)
	}
}

func TestServerConnection(t *testing.T) {
	config := DefaultServerConfig()
	config.TLSConfig = generateTestTLSConfig()
	server, _ := NewServer(config)
	_ = server.Start(context.Background())

	// Create a connection
	slot := &protocol.Slot{
		DNSQuery:     []byte("test"),
		ConnectionID: []byte("stream-conn"),
	}
	_ = server.HandleIncomingPacket(slot)
	time.Sleep(10 * time.Millisecond)

	conn := server.GetConnection("stream-conn")
	if conn == nil {
		t.Fatal("Connection not found")
	}

	t.Run("open stream", func(t *testing.T) {
		stream, err := conn.OpenStream()
		if err != nil {
			t.Fatalf("OpenStream failed: %v", err)
		}
		if stream == nil {
			t.Fatal("OpenStream returned nil")
		}
	})

	t.Run("get stream", func(t *testing.T) {
		stream := conn.GetStream(0)
		if stream == nil {
			t.Error("Stream 0 should exist")
		}
	})

	t.Run("stream write", func(t *testing.T) {
		stream, _ := conn.OpenStream()
		n, err := stream.Write([]byte("test data"))
		if err != nil {
			t.Fatalf("Write failed: %v", err)
		}
		if n != 9 {
			t.Errorf("Write returned %d, want 9", n)
		}
	})

	t.Run("stream close", func(t *testing.T) {
		stream, _ := conn.OpenStream()
		err := stream.Close()
		if err != nil {
			t.Fatalf("Close failed: %v", err)
		}

		// Write after close should fail
		_, err = stream.Write([]byte("test"))
		if err != ErrStreamClosed {
			t.Errorf("Write after close should fail with ErrStreamClosed, got %v", err)
		}
	})

	t.Run("connection stats", func(t *testing.T) {
		stats := conn.Stats()
		if stats.StreamsOpened == 0 {
			t.Error("StreamsOpened should be > 0")
		}
	})

	t.Run("set upstream", func(t *testing.T) {
		upstreamAddr := &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5201}
		conn.SetUpstream(nil, upstreamAddr)
		// Should not panic
	})

	t.Run("connection close", func(t *testing.T) {
		err := conn.Close()
		if err != nil {
			t.Fatalf("Close failed: %v", err)
		}

		// Open stream after close should fail
		_, err = conn.OpenStream()
		if err != ErrConnectionClosed {
			t.Errorf("OpenStream after close should fail with ErrConnectionClosed, got %v", err)
		}
	})

	server.Stop()
}

func TestPipe(t *testing.T) {
	reader, writer := NewPipe()

	t.Run("write and read", func(t *testing.T) {
		go func() {
			writer.Write([]byte("hello"))
		}()

		buf := make([]byte, 10)
		n, err := reader.Read(buf)
		if err != nil {
			t.Fatalf("Read failed: %v", err)
		}
		if n != 5 {
			t.Errorf("Read returned %d bytes, want 5", n)
		}
		if string(buf[:n]) != "hello" {
			t.Errorf("Read data = %q, want %q", string(buf[:n]), "hello")
		}
	})

	t.Run("close writer", func(t *testing.T) {
		err := writer.Close()
		if err != nil {
			t.Fatalf("Close failed: %v", err)
		}

		// Write after close should fail
		_, err = writer.Write([]byte("test"))
		if err != ErrStreamClosed {
			t.Errorf("Write after close should fail with ErrStreamClosed, got %v", err)
		}
	})

	t.Run("read after writer closed", func(t *testing.T) {
		_, err := reader.Read(make([]byte, 10))
		if err != ErrStreamClosed {
			t.Errorf("Read after writer close should fail with ErrStreamClosed, got %v", err)
		}
	})

	t.Run("close reader", func(t *testing.T) {
		err := reader.Close()
		if err != nil {
			t.Fatalf("Reader close failed: %v", err)
		}
	})
}

func TestServerConcurrency(t *testing.T) {
	config := DefaultServerConfig()
	config.TLSConfig = generateTestTLSConfig()
	server, _ := NewServer(config)
	_ = server.Start(context.Background())

	var wg sync.WaitGroup

	// Concurrent packet handling
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				slot := &protocol.Slot{
					DNSQuery:     []byte("test"),
					ConnectionID: []byte("concurrent-conn"),
				}
				_ = server.HandleIncomingPacket(slot)
				_ = server.Stats()
				_ = server.State()
				_ = server.GetConnections()
			}
		}(i)
	}

	wg.Wait()
	server.Stop()
}

func BenchmarkServerHandlePacket(b *testing.B) {
	config := DefaultServerConfig()
	config.TLSConfig = generateTestTLSConfig()
	server, _ := NewServer(config)
	_ = server.Start(context.Background())

	slot := &protocol.Slot{
		DNSQuery:     []byte("benchmark test data for packet handling"),
		ConnectionID: []byte("bench-conn"),
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		server.HandleIncomingPacket(slot)
	}

	b.StopTimer()
	server.Stop()
}

func BenchmarkServerStats(b *testing.B) {
	config := DefaultServerConfig()
	config.TLSConfig = generateTestTLSConfig()
	server, _ := NewServer(config)
	_ = server.Start(context.Background())

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = server.Stats()
	}

	b.StopTimer()
	server.Stop()
}
