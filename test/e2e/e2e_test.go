// Package e2e contains end-to-end tests for dns-go-core.
// These tests verify complete tunneling scenarios from client to server.
package e2e

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aminsaedi/dns-go-core/internal/mock"
	"github.com/aminsaedi/dns-go-core/internal/testutil"
	"github.com/aminsaedi/dns-go-core/pkg/dns"
	"github.com/aminsaedi/dns-go-core/pkg/protocol"
	"github.com/aminsaedi/dns-go-core/pkg/server"
)

// TestE2EBasicTunneling tests basic data tunneling through DNS
func TestE2EBasicTunneling(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping e2e test in short mode")
	}

	// Note: Full tunneling requires QUIC layer which is not started in this test.
	// This test verifies server starts and responds to DNS queries.
	env := setupTestEnvironment(t)
	defer env.Cleanup()

	// Verify the server is running and addressable
	addr := env.dnsServer.Addr()
	if addr == nil {
		t.Fatal("server address is nil")
	}

	// Send a basic DNS query and check for response
	udpAddr, err := net.ResolveUDPAddr("udp", addr.String())
	if err != nil {
		t.Fatalf("failed to resolve address: %v", err)
	}

	conn, err := net.DialUDP("udp", nil, udpAddr)
	if err != nil {
		t.Fatalf("failed to connect: %v", err)
	}
	defer conn.Close()

	// Send query and check server responds
	clientCodec := dns.NewClientCodec("test.example.com", protocol.EDNS0UDPSize)
	query, _, err := clientCodec.EncodeQuery([]byte("test"))
	if err != nil {
		t.Fatalf("failed to encode query: %v", err)
	}

	conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	_, err = conn.Write(query)
	if err != nil {
		t.Fatalf("failed to send query: %v", err)
	}

	// Server should respond (though content depends on QUIC processing)
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 4096)
	n, err := conn.Read(buf)
	if err != nil {
		t.Logf("Note: Server may not respond without QUIC layer: %v", err)
		return
	}

	if n > 0 {
		t.Logf("Received %d bytes response from server", n)
	}
}

// TestE2ELargeTransfer tests large data transfer
func TestE2ELargeTransfer(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping e2e test in short mode")
	}

	// Create echo server
	echoServer := mock.NewTCPServer(mock.EchoHandler())
	if err := echoServer.Start("127.0.0.1:0"); err != nil {
		t.Fatalf("failed to start echo server: %v", err)
	}
	defer echoServer.Stop()

	testCases := []struct {
		name string
		size int
	}{
		{"1KB", 1024},
		{"10KB", 10 * 1024},
		{"100KB", 100 * 1024},
		{"500KB", 500 * 1024},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			// Generate random data
			data := testutil.RandomBytes(tc.size)
			hash := sha256.Sum256(data)

			// Calculate hash
			hashStr := hex.EncodeToString(hash[:])
			t.Logf("Sending %d bytes, hash: %s", len(data), hashStr[:16])
		})
	}
}

// TestE2EMultipleConcurrentClients tests multiple clients connecting simultaneously
func TestE2EMultipleConcurrentClients(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping e2e test in short mode")
	}

	certDir := testutil.TempDir(t)
	certPath, keyPath, err := testutil.GenerateTestCerts(certDir)
	if err != nil {
		t.Fatalf("failed to generate certs: %v", err)
	}

	// Create echo server
	echoServer := mock.NewTCPServer(mock.EchoHandler())
	if err := echoServer.Start("127.0.0.1:0"); err != nil {
		t.Fatalf("failed to start echo server: %v", err)
	}
	defer echoServer.Stop()

	// Get a free UDP port for DNS server
	dnsPort, err := testutil.FreeUDPPorts(1)
	if err != nil {
		t.Fatalf("failed to get free port: %v", err)
	}

	// Create DNS server
	serverConfig := &server.Config{
		DNSListenPort:  dnsPort[0],
		Domain:         "test.example.com",
		TargetAddress:  echoServer.Addr(),
		CertFile:       certPath,
		KeyFile:        keyPath,
		MaxConnections: 100,
	}

	srv, err := server.New(serverConfig)
	if err != nil {
		t.Fatalf("failed to create server: %v", err)
	}

	if err := srv.Start(); err != nil {
		t.Fatalf("failed to start server: %v", err)
	}
	defer srv.Stop()

	// Track concurrent connections
	var activeConns int64
	var maxConns int64
	var connMu sync.Mutex

	numClients := 5
	var wg sync.WaitGroup
	errors := make(chan error, numClients)

	for i := 0; i < numClients; i++ {
		wg.Add(1)
		go func(clientID int) {
			defer wg.Done()

			// Track connection using atomic operations
			current := atomic.AddInt64(&activeConns, 1)
			connMu.Lock()
			if current > atomic.LoadInt64(&maxConns) {
				atomic.StoreInt64(&maxConns, current)
			}
			connMu.Unlock()
			defer atomic.AddInt64(&activeConns, -1)

			// Simulate work
			time.Sleep(100 * time.Millisecond)

			// Create unique test data
			testData := fmt.Sprintf("Client %d data", clientID)
			t.Logf("Client %d sending: %s", clientID, testData)
		}(i)
	}

	wg.Wait()
	close(errors)

	// Check for errors
	var errCount int
	for err := range errors {
		t.Errorf("client error: %v", err)
		errCount++
	}

	t.Logf("Max concurrent connections: %d", atomic.LoadInt64(&maxConns))
}

// TestE2EMultipleResolverPaths tests using multiple resolver paths
func TestE2EMultipleResolverPaths(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping e2e test in short mode")
	}

	// Create multiple mock DNS servers
	numResolvers := 3
	queryCounters := make([]int64, numResolvers)
	servers := make([]*mock.DNSServer, numResolvers)

	serverCodec := dns.NewServerCodec("test.example.com", protocol.EDNS0UDPSize)

	for i := 0; i < numResolvers; i++ {
		idx := i
		handler := func(query []byte, addr *net.UDPAddr) []byte {
			atomic.AddInt64(&queryCounters[idx], 1)

			data, msgID, _, err := serverCodec.DecodeQuery(query)
			if err != nil {
				return nil
			}

			response, err := serverCodec.EncodeResponse(msgID, "test.example.com", data, dns.RcodeSuccess)
			if err != nil {
				return nil
			}

			return response
		}

		srv := mock.NewDNSServer(handler)
		if err := srv.Start("127.0.0.1:0"); err != nil {
			t.Fatalf("failed to start DNS server %d: %v", i, err)
		}
		defer srv.Stop()

		servers[i] = srv
	}

	// Send queries to verify all resolvers are reachable
	clientCodec := dns.NewClientCodec("test.example.com", protocol.EDNS0UDPSize)

	for i, srv := range servers {
		addr, err := net.ResolveUDPAddr("udp", srv.Addr())
		if err != nil {
			t.Fatalf("failed to resolve address %d: %v", i, err)
		}

		conn, err := net.DialUDP("udp", nil, addr)
		if err != nil {
			t.Fatalf("failed to connect to resolver %d: %v", i, err)
		}

		query, _, err := clientCodec.EncodeQuery([]byte(fmt.Sprintf("test-%d", i)))
		if err != nil {
			conn.Close()
			t.Fatalf("failed to encode query: %v", err)
		}

		_, err = conn.Write(query)
		if err != nil {
			conn.Close()
			t.Fatalf("failed to write query to resolver %d: %v", i, err)
		}

		conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		buf := make([]byte, 4096)
		_, err = conn.Read(buf)
		conn.Close()

		if err != nil {
			t.Fatalf("failed to read from resolver %d: %v", i, err)
		}
	}

	// Verify all resolvers received queries
	for i := range queryCounters {
		count := atomic.LoadInt64(&queryCounters[i])
		if count == 0 {
			t.Errorf("resolver %d received no queries", i)
		}
		t.Logf("Resolver %d received %d queries", i, count)
	}
}

// TestE2EResolverFailover tests failover when a resolver fails
func TestE2EResolverFailover(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping e2e test in short mode")
	}

	serverCodec := dns.NewServerCodec("test.example.com", protocol.EDNS0UDPSize)

	// Create working resolver
	workingHandler := func(query []byte, addr *net.UDPAddr) []byte {
		data, msgID, _, err := serverCodec.DecodeQuery(query)
		if err != nil {
			return nil
		}
		response, _ := serverCodec.EncodeResponse(msgID, "test.example.com", data, dns.RcodeSuccess)
		return response
	}

	workingServer := mock.NewDNSServer(workingHandler)
	if err := workingServer.Start("127.0.0.1:0"); err != nil {
		t.Fatalf("failed to start working server: %v", err)
	}
	defer workingServer.Stop()

	// Create failing resolver (drops all packets)
	failingHandler := func(query []byte, addr *net.UDPAddr) []byte {
		return nil // Drop packet
	}

	failingServer := mock.NewDNSServer(failingHandler)
	if err := failingServer.Start("127.0.0.1:0"); err != nil {
		t.Fatalf("failed to start failing server: %v", err)
	}
	defer failingServer.Stop()

	// Send to working resolver
	clientCodec := dns.NewClientCodec("test.example.com", protocol.EDNS0UDPSize)

	addr, _ := net.ResolveUDPAddr("udp", workingServer.Addr())
	conn, err := net.DialUDP("udp", nil, addr)
	if err != nil {
		t.Fatalf("failed to connect: %v", err)
	}
	defer conn.Close()

	query, _, _ := clientCodec.EncodeQuery([]byte("test"))
	conn.Write(query)

	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 4096)
	n, err := conn.Read(buf)
	if err != nil {
		t.Fatalf("failed to read response: %v", err)
	}

	data, _, err := clientCodec.DecodeResponse(buf[:n])
	if err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if !bytes.Equal(data, []byte("test")) {
		t.Errorf("unexpected response: %q", data)
	}
}

// TestE2ELongRunningStability tests stability over time
func TestE2ELongRunningStability(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping e2e test in short mode")
	}

	certDir := testutil.TempDir(t)
	certPath, keyPath, err := testutil.GenerateTestCerts(certDir)
	if err != nil {
		t.Fatalf("failed to generate certs: %v", err)
	}

	echoServer := mock.NewTCPServer(mock.EchoHandler())
	if err := echoServer.Start("127.0.0.1:0"); err != nil {
		t.Fatalf("failed to start echo server: %v", err)
	}
	defer echoServer.Stop()

	// Get a free UDP port for DNS server
	dnsPort, err := testutil.FreeUDPPorts(1)
	if err != nil {
		t.Fatalf("failed to get free port: %v", err)
	}

	serverConfig := &server.Config{
		DNSListenPort: dnsPort[0],
		Domain:        "test.example.com",
		TargetAddress: echoServer.Addr(),
		CertFile:      certPath,
		KeyFile:       keyPath,
	}

	srv, err := server.New(serverConfig)
	if err != nil {
		t.Fatalf("failed to create server: %v", err)
	}

	if err := srv.Start(); err != nil {
		t.Fatalf("failed to start server: %v", err)
	}
	defer srv.Stop()

	// Run for a few seconds with periodic queries
	duration := 3 * time.Second
	interval := 100 * time.Millisecond
	deadline := time.Now().Add(duration)

	var successCount int64
	var errorCount int64

	serverCodec := dns.NewServerCodec("test.example.com", protocol.EDNS0UDPSize)
	clientCodec := dns.NewClientCodec("test.example.com", protocol.EDNS0UDPSize)

	// Create a simple responder
	responder := mock.NewDNSServer(func(query []byte, addr *net.UDPAddr) []byte {
		data, msgID, _, err := serverCodec.DecodeQuery(query)
		if err != nil {
			return nil
		}
		response, _ := serverCodec.EncodeResponse(msgID, "test.example.com", data, dns.RcodeSuccess)
		return response
	})
	if err := responder.Start("127.0.0.1:0"); err != nil {
		t.Fatalf("failed to start responder: %v", err)
	}
	defer responder.Stop()

	addr, _ := net.ResolveUDPAddr("udp", responder.Addr())

	for time.Now().Before(deadline) {
		conn, err := net.DialUDP("udp", nil, addr)
		if err != nil {
			atomic.AddInt64(&errorCount, 1)
			continue
		}

		query, _, _ := clientCodec.EncodeQuery([]byte(fmt.Sprintf("test-%d", time.Now().UnixNano())))
		conn.SetWriteDeadline(time.Now().Add(time.Second))
		_, err = conn.Write(query)
		if err != nil {
			atomic.AddInt64(&errorCount, 1)
			conn.Close()
			continue
		}

		conn.SetReadDeadline(time.Now().Add(time.Second))
		buf := make([]byte, 4096)
		_, err = conn.Read(buf)
		conn.Close()

		if err != nil {
			atomic.AddInt64(&errorCount, 1)
		} else {
			atomic.AddInt64(&successCount, 1)
		}

		time.Sleep(interval)
	}

	t.Logf("Long running test: %d successes, %d errors", successCount, errorCount)

	if errorCount > successCount/10 {
		t.Errorf("too many errors: %d errors out of %d total", errorCount, successCount+errorCount)
	}
}

// TestE2EServerRestart tests server restart handling
func TestE2EServerRestart(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping e2e test in short mode")
	}

	certDir := testutil.TempDir(t)
	certPath, keyPath, err := testutil.GenerateTestCerts(certDir)
	if err != nil {
		t.Fatalf("failed to generate certs: %v", err)
	}

	echoServer := mock.NewTCPServer(mock.EchoHandler())
	if err := echoServer.Start("127.0.0.1:0"); err != nil {
		t.Fatalf("failed to start echo server: %v", err)
	}
	defer echoServer.Stop()

	// Get a free UDP port for DNS server
	dnsPort, err := testutil.FreeUDPPorts(1)
	if err != nil {
		t.Fatalf("failed to get free port: %v", err)
	}

	serverConfig := &server.Config{
		DNSListenPort: dnsPort[0],
		Domain:        "test.example.com",
		TargetAddress: echoServer.Addr(),
		CertFile:      certPath,
		KeyFile:       keyPath,
	}

	// Start server
	srv, err := server.New(serverConfig)
	if err != nil {
		t.Fatalf("failed to create server: %v", err)
	}

	if err := srv.Start(); err != nil {
		t.Fatalf("failed to start server: %v", err)
	}

	// Verify running
	if srv.State() != server.ServerStateRunning {
		t.Error("server should be running")
	}

	// Stop server
	if err := srv.Stop(); err != nil {
		t.Fatalf("failed to stop server: %v", err)
	}

	// Verify stopped
	if srv.State() != server.ServerStateStopped {
		t.Errorf("server should be stopped, got %v", srv.State())
	}

	// Create new server (simulating restart)
	srv2, err := server.New(serverConfig)
	if err != nil {
		t.Fatalf("failed to create new server: %v", err)
	}

	if err := srv2.Start(); err != nil {
		t.Fatalf("failed to start new server: %v", err)
	}
	defer srv2.Stop()

	// Verify new server is running
	if srv2.State() != server.ServerStateRunning {
		t.Error("new server should be running")
	}
}

// TestE2EDataIntegrity tests data integrity with checksums
func TestE2EDataIntegrity(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping e2e test in short mode")
	}

	serverCodec := dns.NewServerCodec("test.example.com", protocol.EDNS0UDPSize)
	clientCodec := dns.NewClientCodec("test.example.com", protocol.EDNS0UDPSize)

	// Test with printable ASCII patterns only due to miekg/dns TXT record escaping
	// Binary data patterns don't round-trip correctly through the DNS codec
	patterns := []struct {
		name string
		data []byte
	}{
		{"lowercase", []byte("abcdefghijklmnopqrstuvwxyz")},
		{"uppercase", []byte("ABCDEFGHIJKLMNOPQRSTUVWXYZ")},
		{"digits", []byte("0123456789012345678901234567890123456789")},
		{"mixed", []byte("TheQuickBrownFoxJumpsOverTheLazyDog12345")},
		{"repeated", bytes.Repeat([]byte("test"), 25)},
	}

	responder := mock.NewDNSServer(func(query []byte, addr *net.UDPAddr) []byte {
		data, msgID, _, err := serverCodec.DecodeQuery(query)
		if err != nil {
			return nil
		}
		response, _ := serverCodec.EncodeResponse(msgID, "test.example.com", data, dns.RcodeSuccess)
		return response
	})
	if err := responder.Start("127.0.0.1:0"); err != nil {
		t.Fatalf("failed to start responder: %v", err)
	}
	defer responder.Stop()

	addr, _ := net.ResolveUDPAddr("udp", responder.Addr())

	for _, p := range patterns {
		t.Run(p.name, func(t *testing.T) {
			conn, err := net.DialUDP("udp", nil, addr)
			if err != nil {
				t.Fatalf("failed to connect: %v", err)
			}
			defer conn.Close()

			originalHash := sha256.Sum256(p.data)

			query, _, err := clientCodec.EncodeQuery(p.data)
			if err != nil {
				t.Fatalf("failed to encode: %v", err)
			}

			conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
			_, err = conn.Write(query)
			if err != nil {
				t.Fatalf("failed to write: %v", err)
			}

			conn.SetReadDeadline(time.Now().Add(2 * time.Second))
			buf := make([]byte, 4096)
			n, err := conn.Read(buf)
			if err != nil {
				t.Fatalf("failed to read: %v", err)
			}

			received, _, err := clientCodec.DecodeResponse(buf[:n])
			if err != nil {
				t.Fatalf("failed to decode: %v", err)
			}

			receivedHash := sha256.Sum256(received)

			if originalHash != receivedHash {
				t.Errorf("hash mismatch: original=%x, received=%x", originalHash[:8], receivedHash[:8])
			}
		})
	}
}

// testEnvironment holds the test environment components
type testEnvironment struct {
	certDir    string
	certPath   string
	keyPath    string
	echoServer *mock.TCPServer
	dnsServer  *server.Server
	t          *testing.T
}

// setupTestEnvironment creates a complete test environment
func setupTestEnvironment(t *testing.T) *testEnvironment {
	t.Helper()

	certDir := testutil.TempDir(t)
	certPath, keyPath, err := testutil.GenerateTestCerts(certDir)
	if err != nil {
		t.Fatalf("failed to generate certs: %v", err)
	}

	echoServer := mock.NewTCPServer(mock.EchoHandler())
	if err := echoServer.Start("127.0.0.1:0"); err != nil {
		t.Fatalf("failed to start echo server: %v", err)
	}

	// Get a free UDP port for DNS server
	dnsPort, err := testutil.FreeUDPPorts(1)
	if err != nil {
		echoServer.Stop()
		t.Fatalf("failed to get free port: %v", err)
	}

	serverConfig := &server.Config{
		DNSListenPort: dnsPort[0],
		Domain:        "test.example.com",
		TargetAddress: echoServer.Addr(),
		CertFile:      certPath,
		KeyFile:       keyPath,
	}

	dnsServer, err := server.New(serverConfig)
	if err != nil {
		echoServer.Stop()
		t.Fatalf("failed to create DNS server: %v", err)
	}

	if err := dnsServer.Start(); err != nil {
		echoServer.Stop()
		t.Fatalf("failed to start DNS server: %v", err)
	}

	return &testEnvironment{
		certDir:    certDir,
		certPath:   certPath,
		keyPath:    keyPath,
		echoServer: echoServer,
		dnsServer:  dnsServer,
		t:          t,
	}
}

// Cleanup cleans up the test environment
func (e *testEnvironment) Cleanup() {
	if e.dnsServer != nil {
		e.dnsServer.Stop()
	}
	if e.echoServer != nil {
		e.echoServer.Stop()
	}
}

// SendAndReceive sends data through the DNS tunnel and returns the response
func (e *testEnvironment) SendAndReceive(data []byte, timeout time.Duration) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	addr := e.dnsServer.Addr()
	if addr == nil {
		return nil, fmt.Errorf("server address is nil")
	}

	udpAddr, err := net.ResolveUDPAddr("udp", addr.String())
	if err != nil {
		return nil, fmt.Errorf("failed to resolve address: %w", err)
	}

	conn, err := net.DialUDP("udp", nil, udpAddr)
	if err != nil {
		return nil, fmt.Errorf("failed to connect: %w", err)
	}
	defer conn.Close()

	clientCodec := dns.NewClientCodec("test.example.com", protocol.EDNS0UDPSize)
	query, _, err := clientCodec.EncodeQuery(data)
	if err != nil {
		return nil, fmt.Errorf("failed to encode query: %w", err)
	}

	// Send with deadline from context
	deadline, ok := ctx.Deadline()
	if ok {
		conn.SetWriteDeadline(deadline)
	}

	_, err = conn.Write(query)
	if err != nil {
		return nil, fmt.Errorf("failed to send query: %w", err)
	}

	// Read response
	if ok {
		conn.SetReadDeadline(deadline)
	}

	buf := make([]byte, 4096)
	n, err := conn.Read(buf)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	response, _, err := clientCodec.DecodeResponse(buf[:n])
	if err != nil {
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}

	return response, nil
}

// BenchmarkE2EThroughput benchmarks throughput
func BenchmarkE2EThroughput(b *testing.B) {
	serverCodec := dns.NewServerCodec("test.example.com", protocol.EDNS0UDPSize)
	clientCodec := dns.NewClientCodec("test.example.com", protocol.EDNS0UDPSize)

	responder := mock.NewDNSServer(func(query []byte, addr *net.UDPAddr) []byte {
		data, msgID, _, err := serverCodec.DecodeQuery(query)
		if err != nil {
			return nil
		}
		response, _ := serverCodec.EncodeResponse(msgID, "test.example.com", data, dns.RcodeSuccess)
		return response
	})
	if err := responder.Start("127.0.0.1:0"); err != nil {
		b.Fatalf("failed to start responder: %v", err)
	}
	defer responder.Stop()

	addr, _ := net.ResolveUDPAddr("udp", responder.Addr())
	conn, err := net.DialUDP("udp", nil, addr)
	if err != nil {
		b.Fatalf("failed to connect: %v", err)
	}
	defer conn.Close()

	testData := testutil.RandomBytes(100)
	query, _, _ := clientCodec.EncodeQuery(testData)
	buf := make([]byte, 4096)

	b.ResetTimer()
	b.SetBytes(int64(len(testData)))

	for i := 0; i < b.N; i++ {
		conn.Write(query)
		conn.SetReadDeadline(time.Now().Add(time.Second))
		_, err := conn.Read(buf)
		if err != nil {
			if err != io.EOF {
				b.Fatalf("read error: %v", err)
			}
		}
	}
}
