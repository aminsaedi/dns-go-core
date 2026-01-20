package dns

import (
	"net"
	"testing"
	"time"

	"github.com/aminsaedi/dns-go-core/pkg/protocol"
)

func TestDefaultSocketConfig(t *testing.T) {
	cfg := DefaultSocketConfig()

	if cfg == nil {
		t.Fatal("DefaultSocketConfig returned nil")
	}

	if cfg.ReadBufferSize != protocol.EDNS0UDPSize {
		t.Errorf("expected ReadBufferSize %d, got %d", protocol.EDNS0UDPSize, cfg.ReadBufferSize)
	}

	if cfg.WriteBufferSize != protocol.EDNS0UDPSize {
		t.Errorf("expected WriteBufferSize %d, got %d", protocol.EDNS0UDPSize, cfg.WriteBufferSize)
	}

	if cfg.ReadTimeout != 2*time.Second {
		t.Errorf("expected ReadTimeout 2s, got %v", cfg.ReadTimeout)
	}

	if cfg.WriteTimeout != 1*time.Second {
		t.Errorf("expected WriteTimeout 1s, got %v", cfg.WriteTimeout)
	}
}

func TestPacketPool(t *testing.T) {
	pool := NewPacketPool(1024)

	// Get a packet
	pkt := pool.Get()
	if pkt == nil {
		t.Fatal("pool.Get() returned nil")
	}

	// Verify it's reset
	if len(pkt.Data) != 0 || pkt.PeerAddr != nil || pkt.LocalAddr != nil || pkt.PathID != 0 {
		t.Error("packet not properly reset")
	}

	// Set some values
	pkt.SetData([]byte("test data"))
	pkt.PeerAddr = &net.UDPAddr{IP: net.ParseIP("1.2.3.4"), Port: 53}
	pkt.PathID = 5

	// Put it back
	pool.Put(pkt)

	// Get another packet
	pkt2 := pool.Get()
	if pkt2 == nil {
		t.Fatal("pool.Get() returned nil")
	}

	// Should be reset
	if len(pkt2.Data) != 0 || pkt2.PeerAddr != nil || pkt2.PathID != 0 {
		t.Error("reused packet not properly reset")
	}
}

func TestPacketSetData(t *testing.T) {
	pkt := &Packet{
		Data: make([]byte, 0, 1024),
	}

	testData := []byte("hello world")
	pkt.SetData(testData)

	if string(pkt.Data) != string(testData) {
		t.Errorf("expected %q, got %q", testData, pkt.Data)
	}

	// Set new data
	newData := []byte("new data")
	pkt.SetData(newData)

	if string(pkt.Data) != string(newData) {
		t.Errorf("expected %q, got %q", newData, pkt.Data)
	}
}

func TestDummyAddr(t *testing.T) {
	if DummyAddr == nil {
		t.Fatal("DummyAddr is nil")
	}

	expectedIP := net.ParseIP(protocol.DummyAddress)
	if !DummyAddr.IP.Equal(expectedIP) {
		t.Errorf("expected IP %v, got %v", expectedIP, DummyAddr.IP)
	}

	if DummyAddr.Port != protocol.DummyPort {
		t.Errorf("expected port %d, got %d", protocol.DummyPort, DummyAddr.Port)
	}
}

func TestGetDummyAddr(t *testing.T) {
	addr := GetDummyAddr()
	if addr == nil {
		t.Fatal("GetDummyAddr returned nil")
	}

	if addr.Port != protocol.DummyPort {
		t.Errorf("expected port %d, got %d", protocol.DummyPort, addr.Port)
	}
}

func TestIsDummyAddr(t *testing.T) {
	tests := []struct {
		name string
		addr net.Addr
		want bool
	}{
		{
			name: "dummy address",
			addr: &net.UDPAddr{
				IP:   net.ParseIP(protocol.DummyAddress),
				Port: protocol.DummyPort,
			},
			want: true,
		},
		{
			name: "different IP",
			addr: &net.UDPAddr{
				IP:   net.ParseIP("1.2.3.4"),
				Port: protocol.DummyPort,
			},
			want: false,
		},
		{
			name: "different port",
			addr: &net.UDPAddr{
				IP:   net.ParseIP(protocol.DummyAddress),
				Port: 53,
			},
			want: false,
		},
		{
			name: "nil address",
			addr: nil,
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := IsDummyAddr(tt.addr)
			if got != tt.want {
				t.Errorf("IsDummyAddr() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestAddressToKey(t *testing.T) {
	tests := []struct {
		name string
		addr *net.UDPAddr
		want string
	}{
		{
			name: "valid address",
			addr: &net.UDPAddr{IP: net.ParseIP("192.168.1.1"), Port: 53},
			want: "192.168.1.1:53",
		},
		{
			name: "IPv6 address",
			addr: &net.UDPAddr{IP: net.ParseIP("::1"), Port: 53},
			want: "::1:53",
		},
		{
			name: "nil address",
			addr: nil,
			want: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := AddressToKey(tt.addr)
			if got != tt.want {
				t.Errorf("AddressToKey() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestNewUDPListener(t *testing.T) {
	// Use a random available port
	listener, err := NewUDPListener("127.0.0.1:0", nil)
	if err != nil {
		t.Fatalf("NewUDPListener failed: %v", err)
	}
	defer listener.Close()

	if listener.LocalAddr() == nil {
		t.Error("LocalAddr() returned nil")
	}

	if listener.IsClosed() {
		t.Error("new listener should not be closed")
	}
}

func TestNewUDPListenerInvalidAddress(t *testing.T) {
	_, err := NewUDPListener("invalid:address:format", nil)
	if err == nil {
		t.Error("expected error for invalid address")
	}
}

func TestUDPListenerClose(t *testing.T) {
	listener, err := NewUDPListener("127.0.0.1:0", nil)
	if err != nil {
		t.Fatalf("NewUDPListener failed: %v", err)
	}

	// Close once
	err = listener.Close()
	if err != nil {
		t.Errorf("first Close() failed: %v", err)
	}

	if !listener.IsClosed() {
		t.Error("listener should be closed after Close()")
	}

	// Close again (should be idempotent)
	err = listener.Close()
	if err != nil {
		t.Errorf("second Close() failed: %v", err)
	}
}

func TestUDPListenerStats(t *testing.T) {
	listener, err := NewUDPListener("127.0.0.1:0", nil)
	if err != nil {
		t.Fatalf("NewUDPListener failed: %v", err)
	}
	defer listener.Close()

	stats := listener.Stats()
	if stats == nil {
		t.Fatal("Stats() returned nil")
	}

	// Initial stats should be zero
	expectedKeys := []string{
		"packets_received", "packets_sent",
		"bytes_received", "bytes_sent",
		"read_errors", "write_errors",
	}
	for _, key := range expectedKeys {
		if _, ok := stats[key]; !ok {
			t.Errorf("expected stat key %q not found", key)
		}
	}
}

func TestNewUDPClient(t *testing.T) {
	client := NewUDPClient(nil)
	if client == nil {
		t.Fatal("NewUDPClient returned nil")
	}
	defer client.Close()

	if client.IsClosed() {
		t.Error("new client should not be closed")
	}
}

func TestUDPClientAddResolver(t *testing.T) {
	client := NewUDPClient(nil)
	defer client.Close()

	// Add a resolver
	pathID, err := client.AddResolver("8.8.8.8:53")
	if err != nil {
		t.Fatalf("AddResolver failed: %v", err)
	}

	if pathID != 0 {
		t.Errorf("expected pathID 0, got %d", pathID)
	}

	// Add another resolver
	pathID2, err := client.AddResolver("1.1.1.1:53")
	if err != nil {
		t.Fatalf("AddResolver failed: %v", err)
	}

	if pathID2 != 1 {
		t.Errorf("expected pathID 1, got %d", pathID2)
	}

	// Check resolvers
	resolvers := client.GetResolvers()
	if len(resolvers) != 2 {
		t.Errorf("expected 2 resolvers, got %d", len(resolvers))
	}
}

func TestUDPClientAddResolverInvalidAddress(t *testing.T) {
	client := NewUDPClient(nil)
	defer client.Close()

	_, err := client.AddResolver("invalid:address:format")
	if err == nil {
		t.Error("expected error for invalid address")
	}
}

func TestUDPClientRemoveResolver(t *testing.T) {
	client := NewUDPClient(nil)
	defer client.Close()

	pathID, err := client.AddResolver("8.8.8.8:53")
	if err != nil {
		t.Fatalf("AddResolver failed: %v", err)
	}

	err = client.RemoveResolver(pathID)
	if err != nil {
		t.Errorf("RemoveResolver failed: %v", err)
	}

	// Check that resolver is inactive
	resolvers := client.GetResolvers()
	if resolvers[0].Active {
		t.Error("removed resolver should be inactive")
	}
}

func TestUDPClientRemoveResolverInvalidID(t *testing.T) {
	client := NewUDPClient(nil)
	defer client.Close()

	err := client.RemoveResolver(-1)
	if err == nil {
		t.Error("expected error for invalid pathID")
	}

	err = client.RemoveResolver(999)
	if err == nil {
		t.Error("expected error for non-existent pathID")
	}
}

func TestUDPClientClose(t *testing.T) {
	client := NewUDPClient(nil)

	_, err := client.AddResolver("8.8.8.8:53")
	if err != nil {
		t.Fatalf("AddResolver failed: %v", err)
	}

	err = client.Close()
	if err != nil {
		t.Errorf("Close() failed: %v", err)
	}

	if !client.IsClosed() {
		t.Error("client should be closed after Close()")
	}

	// Operations should fail after close
	_, err = client.AddResolver("1.1.1.1:53")
	if err == nil {
		t.Error("expected error when adding resolver to closed client")
	}
}

func TestUDPClientStats(t *testing.T) {
	client := NewUDPClient(nil)
	defer client.Close()

	stats := client.Stats()
	if stats == nil {
		t.Fatal("Stats() returned nil")
	}

	expectedKeys := []string{
		"queries_sent", "responses_received",
		"bytes_sent", "bytes_received",
		"send_errors", "receive_errors",
	}
	for _, key := range expectedKeys {
		if _, ok := stats[key]; !ok {
			t.Errorf("expected stat key %q not found", key)
		}
	}
}

func TestUDPClientSendQueryInvalidPathID(t *testing.T) {
	client := NewUDPClient(nil)
	defer client.Close()

	err := client.SendQuery([]byte("test"), -1)
	if err == nil {
		t.Error("expected error for invalid pathID")
	}

	err = client.SendQuery([]byte("test"), 999)
	if err == nil {
		t.Error("expected error for non-existent pathID")
	}
}

func TestUDPClientReceiveResponseInvalidPathID(t *testing.T) {
	client := NewUDPClient(nil)
	defer client.Close()

	_, err := client.ReceiveResponse(-1)
	if err == nil {
		t.Error("expected error for invalid pathID")
	}

	_, err = client.ReceiveResponse(999)
	if err == nil {
		t.Error("expected error for non-existent pathID")
	}
}

func TestUDPListenerReadWritePacket(t *testing.T) {
	// Create server listener
	server, err := NewUDPListener("127.0.0.1:0", &SocketConfig{
		ReadBufferSize:  1024,
		WriteBufferSize: 1024,
		ReadTimeout:     100 * time.Millisecond,
		WriteTimeout:    100 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewUDPListener failed: %v", err)
	}
	defer server.Close()

	serverAddr := server.LocalAddr().(*net.UDPAddr)

	// Create client
	clientConn, err := net.DialUDP("udp", nil, serverAddr)
	if err != nil {
		t.Fatalf("DialUDP failed: %v", err)
	}
	defer clientConn.Close()

	// Send data from client
	testData := []byte("hello server")
	_, err = clientConn.Write(testData)
	if err != nil {
		t.Fatalf("Write failed: %v", err)
	}

	// Read on server
	pkt, err := server.ReadPacket()
	if err != nil {
		t.Fatalf("ReadPacket failed: %v", err)
	}
	defer server.ReleasePacket(pkt)

	if string(pkt.Data) != string(testData) {
		t.Errorf("data mismatch: got %q, expected %q", pkt.Data, testData)
	}

	if pkt.PeerAddr == nil {
		t.Error("PeerAddr is nil")
	}

	// Send response back
	responseData := []byte("hello client")
	err = server.WritePacket(responseData, pkt.PeerAddr)
	if err != nil {
		t.Fatalf("WritePacket failed: %v", err)
	}

	// Read on client
	buf := make([]byte, 1024)
	n, err := clientConn.Read(buf)
	if err != nil {
		t.Fatalf("client Read failed: %v", err)
	}

	if string(buf[:n]) != string(responseData) {
		t.Errorf("response mismatch: got %q, expected %q", buf[:n], responseData)
	}

	// Check stats
	stats := server.Stats()
	if stats["packets_received"] != 1 {
		t.Errorf("expected 1 packet received, got %d", stats["packets_received"])
	}
	if stats["packets_sent"] != 1 {
		t.Errorf("expected 1 packet sent, got %d", stats["packets_sent"])
	}
}

func TestUDPClientSendReceive(t *testing.T) {
	// Create a mock DNS server
	server, err := NewUDPListener("127.0.0.1:0", &SocketConfig{
		ReadBufferSize:  1024,
		WriteBufferSize: 1024,
		ReadTimeout:     500 * time.Millisecond,
		WriteTimeout:    100 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewUDPListener failed: %v", err)
	}
	defer server.Close()

	serverAddr := server.LocalAddr().String()

	// Start server goroutine
	go func() {
		pkt, err := server.ReadPacket()
		if err != nil {
			return
		}
		defer server.ReleasePacket(pkt)

		// Echo back with "response:" prefix
		response := append([]byte("response:"), pkt.Data...)
		server.WritePacket(response, pkt.PeerAddr)
	}()

	// Create client
	client := NewUDPClient(&SocketConfig{
		ReadBufferSize:  1024,
		WriteBufferSize: 1024,
		ReadTimeout:     500 * time.Millisecond,
		WriteTimeout:    100 * time.Millisecond,
	})
	defer client.Close()

	pathID, err := client.AddResolver(serverAddr)
	if err != nil {
		t.Fatalf("AddResolver failed: %v", err)
	}

	// Send query
	queryData := []byte("test query")
	err = client.SendQuery(queryData, pathID)
	if err != nil {
		t.Fatalf("SendQuery failed: %v", err)
	}

	// Receive response
	pkt, err := client.ReceiveResponse(pathID)
	if err != nil {
		t.Fatalf("ReceiveResponse failed: %v", err)
	}
	defer client.ReleasePacket(pkt)

	expectedResponse := "response:test query"
	if string(pkt.Data) != expectedResponse {
		t.Errorf("response mismatch: got %q, expected %q", pkt.Data, expectedResponse)
	}

	if pkt.PathID != pathID {
		t.Errorf("pathID mismatch: got %d, expected %d", pkt.PathID, pathID)
	}

	// Check stats
	stats := client.Stats()
	if stats["queries_sent"] != 1 {
		t.Errorf("expected 1 query sent, got %d", stats["queries_sent"])
	}
	if stats["responses_received"] != 1 {
		t.Errorf("expected 1 response received, got %d", stats["responses_received"])
	}
}

func TestResolverInfo(t *testing.T) {
	client := NewUDPClient(nil)
	defer client.Close()

	_, err := client.AddResolver("8.8.8.8:53")
	if err != nil {
		t.Fatalf("AddResolver failed: %v", err)
	}

	resolvers := client.GetResolvers()
	if len(resolvers) != 1 {
		t.Fatalf("expected 1 resolver, got %d", len(resolvers))
	}

	info := resolvers[0]
	if info.Address != "8.8.8.8:53" {
		t.Errorf("expected address '8.8.8.8:53', got %q", info.Address)
	}
	if info.PathID != 0 {
		t.Errorf("expected pathID 0, got %d", info.PathID)
	}
	if !info.Active {
		t.Error("expected resolver to be active")
	}
	if info.QueriesSent != 0 {
		t.Errorf("expected 0 queries sent, got %d", info.QueriesSent)
	}
}

func BenchmarkPacketPool(b *testing.B) {
	pool := NewPacketPool(1024)
	testData := []byte("benchmark data")

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		pkt := pool.Get()
		pkt.SetData(testData)
		pool.Put(pkt)
	}
}

func BenchmarkUDPListenerReadWrite(b *testing.B) {
	server, err := NewUDPListener("127.0.0.1:0", nil)
	if err != nil {
		b.Fatal(err)
	}
	defer server.Close()

	serverAddr := server.LocalAddr().(*net.UDPAddr)

	clientConn, err := net.DialUDP("udp", nil, serverAddr)
	if err != nil {
		b.Fatal(err)
	}
	defer clientConn.Close()

	testData := []byte("benchmark data for UDP throughput testing")

	// Start echo server
	go func() {
		for {
			pkt, err := server.ReadPacket()
			if err != nil {
				return
			}
			server.WritePacket(pkt.Data, pkt.PeerAddr)
			server.ReleasePacket(pkt)
		}
	}()

	buf := make([]byte, 1024)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		clientConn.Write(testData)
		clientConn.Read(buf)
	}
}
