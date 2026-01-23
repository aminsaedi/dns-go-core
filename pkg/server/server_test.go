package server

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Helper to create self-signed certificate for testing
func createTestCertificates(t *testing.T) (certFile, keyFile string, cleanup func()) {
	t.Helper()

	tempDir := t.TempDir()
	certFile = filepath.Join(tempDir, "cert.pem")
	keyFile = filepath.Join(tempDir, "key.pem")

	// Generate key
	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("failed to generate key: %v", err)
	}

	// Create certificate template
	template := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject: pkix.Name{
			Organization: []string{"Test"},
		},
		NotBefore:             time.Now(),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
		DNSNames:              []string{"localhost", "test.example.com"},
	}

	// Create certificate
	certDER, err := x509.CreateCertificate(rand.Reader, &template, &template, &privateKey.PublicKey, privateKey)
	if err != nil {
		t.Fatalf("failed to create certificate: %v", err)
	}

	// Write certificate
	certOut, err := os.Create(certFile)
	if err != nil {
		t.Fatalf("failed to create cert file: %v", err)
	}
	pem.Encode(certOut, &pem.Block{Type: "CERTIFICATE", Bytes: certDER})
	certOut.Close()

	// Write key
	keyOut, err := os.Create(keyFile)
	if err != nil {
		t.Fatalf("failed to create key file: %v", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(privateKey)
	if err != nil {
		t.Fatalf("failed to marshal key: %v", err)
	}
	pem.Encode(keyOut, &pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	keyOut.Close()

	cleanup = func() {
		os.Remove(certFile)
		os.Remove(keyFile)
	}

	return
}

func TestServerStateString(t *testing.T) {
	tests := []struct {
		state ServerState
		want  string
	}{
		{ServerStateInitial, "initial"},
		{ServerStateStarting, "starting"},
		{ServerStateRunning, "running"},
		{ServerStateStopping, "stopping"},
		{ServerStateStopped, "stopped"},
		{ServerState(99), "unknown"},
	}

	for _, tt := range tests {
		if got := tt.state.String(); got != tt.want {
			t.Errorf("ServerState(%d).String() = %s, want %s", tt.state, got, tt.want)
		}
	}
}

func TestNewServer(t *testing.T) {
	certFile, keyFile, cleanup := createTestCertificates(t)
	defer cleanup()

	config := &Config{
		DNSListenPort: 5353,
		DNSListenAddr: "127.0.0.1",
		TargetAddress: "127.0.0.1:8080",
		Domain:        "test.example.com",
		CertFile:      certFile,
		KeyFile:       keyFile,
	}

	srv, err := New(config)
	if err != nil {
		t.Fatalf("failed to create server: %v", err)
	}

	if srv.State() != ServerStateInitial {
		t.Errorf("expected state=initial, got %s", srv.State())
	}
}

func TestNewServerNilConfig(t *testing.T) {
	// Should fail because default config has no certificates
	_, err := New(nil)
	if err == nil {
		t.Error("expected error for nil config")
	}
}

func TestNewServerInvalidConfig(t *testing.T) {
	config := &Config{
		DNSListenPort: 0, // Invalid
		TargetAddress: "127.0.0.1:8080",
		Domain:        "test.example.com",
	}

	_, err := New(config)
	if err == nil {
		t.Error("expected error for invalid config")
	}
}

func TestNewConnection(t *testing.T) {
	addr := &net.UDPAddr{IP: net.ParseIP("192.168.1.1"), Port: 12345}
	conn := NewConnection("conn-1", addr)

	if conn.ID != "conn-1" {
		t.Errorf("expected ID=conn-1, got %s", conn.ID)
	}
	if conn.PeerAddr != addr {
		t.Error("PeerAddr mismatch")
	}
	if conn.State() != ConnectionStateActive {
		t.Errorf("expected state=active, got %d", conn.State())
	}
}

func TestConnectionStreamCount(t *testing.T) {
	addr := &net.UDPAddr{IP: net.ParseIP("192.168.1.1"), Port: 12345}
	conn := NewConnection("conn-1", addr)

	if conn.StreamCount() != 0 {
		t.Errorf("expected 0 streams, got %d", conn.StreamCount())
	}

	conn.IncrementStreams()
	conn.IncrementStreams()
	if conn.StreamCount() != 2 {
		t.Errorf("expected 2 streams, got %d", conn.StreamCount())
	}

	conn.DecrementStreams()
	if conn.StreamCount() != 1 {
		t.Errorf("expected 1 stream, got %d", conn.StreamCount())
	}
}

func TestConnectionUpdateActivity(t *testing.T) {
	addr := &net.UDPAddr{IP: net.ParseIP("192.168.1.1"), Port: 12345}
	conn := NewConnection("conn-1", addr)

	time.Sleep(10 * time.Millisecond)
	before := conn.LastActivity()

	conn.UpdateActivity()
	after := conn.LastActivity()

	if !after.After(before) {
		t.Error("expected activity time to be updated")
	}
}

func TestConnectionManager(t *testing.T) {
	manager := NewConnectionManager(10)

	if manager.Count() != 0 {
		t.Errorf("expected 0 connections, got %d", manager.Count())
	}

	// Add connection
	addr := &net.UDPAddr{IP: net.ParseIP("192.168.1.1"), Port: 12345}
	conn := NewConnection("conn-1", addr)
	err := manager.Add(conn)
	if err != nil {
		t.Errorf("unexpected error: %v", err)
	}

	if manager.Count() != 1 {
		t.Errorf("expected 1 connection, got %d", manager.Count())
	}

	// Get connection
	found := manager.Get("conn-1")
	if found == nil || found.ID != "conn-1" {
		t.Error("failed to get connection")
	}

	// Get non-existent
	notFound := manager.Get("nonexistent")
	if notFound != nil {
		t.Error("expected nil for non-existent connection")
	}

	// Remove connection
	removed := manager.Remove("conn-1")
	if removed == nil || removed.ID != "conn-1" {
		t.Error("failed to remove connection")
	}

	if manager.Count() != 0 {
		t.Errorf("expected 0 connections after remove, got %d", manager.Count())
	}
}

func TestConnectionManagerMaxConnections(t *testing.T) {
	manager := NewConnectionManager(2)

	for i := 0; i < 2; i++ {
		addr := &net.UDPAddr{IP: net.ParseIP("192.168.1.1"), Port: 12345 + i}
		conn := NewConnection("conn-"+string(rune('0'+i)), addr)
		err := manager.Add(conn)
		if err != nil {
			t.Errorf("unexpected error adding connection %d: %v", i, err)
		}
	}

	// Third connection should fail
	addr := &net.UDPAddr{IP: net.ParseIP("192.168.1.1"), Port: 99999}
	conn := NewConnection("conn-2", addr)
	err := manager.Add(conn)
	if err == nil {
		t.Error("expected error when max connections reached")
	}
}

func TestConnectionManagerGetAll(t *testing.T) {
	manager := NewConnectionManager(10)

	for i := 0; i < 3; i++ {
		addr := &net.UDPAddr{IP: net.ParseIP("192.168.1.1"), Port: 12345 + i}
		conn := NewConnection("conn-"+string(rune('a'+i)), addr)
		manager.Add(conn)
	}

	all := manager.GetAll()
	if len(all) != 3 {
		t.Errorf("expected 3 connections, got %d", len(all))
	}
}

func TestConnectionManagerCloseAll(t *testing.T) {
	manager := NewConnectionManager(10)

	for i := 0; i < 3; i++ {
		addr := &net.UDPAddr{IP: net.ParseIP("192.168.1.1"), Port: 12345 + i}
		conn := NewConnection("conn-"+string(rune('a'+i)), addr)
		manager.Add(conn)
	}

	manager.CloseAll()

	if manager.Count() != 0 {
		t.Errorf("expected 0 connections after close all, got %d", manager.Count())
	}
}

func TestServerStartStop(t *testing.T) {
	certFile, keyFile, cleanup := createTestCertificates(t)
	defer cleanup()

	config := &Config{
		DNSListenPort:           0, // Use any available port
		DNSListenAddr:           "127.0.0.1",
		TargetAddress:           "127.0.0.1:8080",
		Domain:                  "test.example.com",
		CertFile:                certFile,
		KeyFile:                 keyFile,
		MaxConnections:          10,
		MaxStreamsPerConnection: 10,
	}

	// Use a high unprivileged port for the test (avoiding 5353 which is mDNS)
	config.DNSListenPort = 15353

	srv, err := New(config)
	if err != nil {
		t.Fatalf("failed to create server: %v", err)
	}

	// Start server
	err = srv.Start()
	if err != nil {
		t.Fatalf("failed to start server: %v", err)
	}

	if srv.State() != ServerStateRunning {
		t.Errorf("expected state=running, got %s", srv.State())
	}

	if !srv.IsRunning() {
		t.Error("expected IsRunning to return true")
	}

	// Check address
	addr := srv.Addr()
	if addr == nil {
		t.Error("expected address, got nil")
	}

	// Stop server
	err = srv.Stop()
	if err != nil {
		t.Errorf("unexpected error stopping server: %v", err)
	}

	if srv.State() != ServerStateStopped {
		t.Errorf("expected state=stopped, got %s", srv.State())
	}

	if srv.IsRunning() {
		t.Error("expected IsRunning to return false after stop")
	}
}

func TestServerDoubleStart(t *testing.T) {
	certFile, keyFile, cleanup := createTestCertificates(t)
	defer cleanup()

	config := &Config{
		DNSListenPort:           5354, // Different port
		DNSListenAddr:           "127.0.0.1",
		TargetAddress:           "127.0.0.1:8080",
		Domain:                  "test.example.com",
		CertFile:                certFile,
		KeyFile:                 keyFile,
		MaxConnections:          10,
		MaxStreamsPerConnection: 10,
	}

	srv, _ := New(config)
	srv.Start()
	defer srv.Stop()

	// Second start should fail
	err := srv.Start()
	if err == nil {
		t.Error("expected error on double start")
	}
}

func TestServerRegisterCallback(t *testing.T) {
	certFile, keyFile, cleanup := createTestCertificates(t)
	defer cleanup()

	config := &Config{
		DNSListenPort:           15355, // High port to avoid Windows reserved ports
		DNSListenAddr:           "127.0.0.1",
		TargetAddress:           "127.0.0.1:8080",
		Domain:                  "test.example.com",
		CertFile:                certFile,
		KeyFile:                 keyFile,
		MaxConnections:          10,
		MaxStreamsPerConnection: 10,
	}

	srv, err := New(config)
	if err != nil {
		t.Fatalf("failed to create server: %v", err)
	}

	startedCalled := false
	srv.RegisterCallback(CallbackTypeServerStarted, func(event *CallbackEvent) {
		startedCalled = true
	})

	// Start() triggers the callback synchronously before returning
	if err := srv.Start(); err != nil {
		t.Fatalf("failed to start server: %v", err)
	}
	defer srv.Stop()

	// The callback should have been called synchronously during Start()
	if !startedCalled {
		t.Error("expected server started callback to be called")
	}
}

func TestServerSetCallbacks(t *testing.T) {
	certFile, keyFile, cleanup := createTestCertificates(t)
	defer cleanup()

	config := &Config{
		DNSListenPort:           5356,
		DNSListenAddr:           "127.0.0.1",
		TargetAddress:           "127.0.0.1:8080",
		Domain:                  "test.example.com",
		CertFile:                certFile,
		KeyFile:                 keyFile,
		MaxConnections:          10,
		MaxStreamsPerConnection: 10,
	}

	srv, _ := New(config)

	startedCalled := false
	srv.SetCallbacks(&ServerCallbacks{
		OnServerStarted: func() {
			startedCalled = true
		},
	})

	srv.Start()
	defer srv.Stop()

	time.Sleep(50 * time.Millisecond)

	if !startedCalled {
		t.Error("expected OnServerStarted to be called")
	}
}

func TestServerStats(t *testing.T) {
	certFile, keyFile, cleanup := createTestCertificates(t)
	defer cleanup()

	config := &Config{
		DNSListenPort:           5357,
		DNSListenAddr:           "127.0.0.1",
		TargetAddress:           "127.0.0.1:8080",
		Domain:                  "test.example.com",
		CertFile:                certFile,
		KeyFile:                 keyFile,
		MaxConnections:          10,
		MaxStreamsPerConnection: 10,
	}

	srv, _ := New(config)
	srv.Start()
	defer srv.Stop()

	stats := srv.Stats()
	if stats.StartedAt.IsZero() {
		t.Error("expected StartedAt to be set")
	}
}

func TestServerConfig(t *testing.T) {
	certFile, keyFile, cleanup := createTestCertificates(t)
	defer cleanup()

	config := &Config{
		DNSListenPort:           5358,
		DNSListenAddr:           "127.0.0.1",
		TargetAddress:           "127.0.0.1:8080",
		Domain:                  "test.example.com",
		CertFile:                certFile,
		KeyFile:                 keyFile,
		MaxConnections:          10,
		MaxStreamsPerConnection: 10,
	}

	srv, _ := New(config)

	configCopy := srv.Config()
	if configCopy.DNSListenPort != 5358 {
		t.Errorf("expected port=5358, got %d", configCopy.DNSListenPort)
	}
	if configCopy.Domain != "test.example.com" {
		t.Errorf("expected domain=test.example.com, got %s", configCopy.Domain)
	}
}

func TestServerContext(t *testing.T) {
	certFile, keyFile, cleanup := createTestCertificates(t)
	defer cleanup()

	config := &Config{
		DNSListenPort:           5359,
		DNSListenAddr:           "127.0.0.1",
		TargetAddress:           "127.0.0.1:8080",
		Domain:                  "test.example.com",
		CertFile:                certFile,
		KeyFile:                 keyFile,
		MaxConnections:          10,
		MaxStreamsPerConnection: 10,
	}

	srv, _ := New(config)
	srv.Start()
	defer srv.Stop()

	ctx := srv.Context()
	if ctx == nil {
		t.Error("expected context, got nil")
	}
}

func TestGenerateConnectionID(t *testing.T) {
	addr := &net.UDPAddr{
		IP:   net.ParseIP("192.168.1.100"),
		Port: 54321,
	}

	id := generateConnectionID(addr)
	expected := "192.168.1.100:54321"
	if id != expected {
		t.Errorf("expected %s, got %s", expected, id)
	}
}

func TestGenerateRandomConnectionID(t *testing.T) {
	id1 := generateRandomConnectionID()
	id2 := generateRandomConnectionID()

	if id1 == "" || id2 == "" {
		t.Error("expected non-empty IDs")
	}

	if id1 == id2 {
		t.Error("expected different random IDs")
	}

	// Check length (8 bytes = 16 hex chars)
	if len(id1) != 16 {
		t.Errorf("expected 16 char ID, got %d", len(id1))
	}
}

func TestServerWithTLSConfig(t *testing.T) {
	certFile, keyFile, cleanup := createTestCertificates(t)
	defer cleanup()

	// Load TLS config manually
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		t.Fatalf("failed to load cert: %v", err)
	}

	tlsConfig := &tls.Config{
		Certificates: []tls.Certificate{cert},
	}

	config := &Config{
		DNSListenPort:           5360,
		DNSListenAddr:           "127.0.0.1",
		TargetAddress:           "127.0.0.1:8080",
		Domain:                  "test.example.com",
		TLSConfig:               tlsConfig,
		MaxConnections:          10,
		MaxStreamsPerConnection: 10,
	}

	srv, err := New(config)
	if err != nil {
		t.Fatalf("failed to create server with TLS config: %v", err)
	}

	err = srv.Start()
	if err != nil {
		t.Fatalf("failed to start server: %v", err)
	}
	defer srv.Stop()

	if srv.State() != ServerStateRunning {
		t.Error("expected server to be running")
	}
}

func TestServerClose(t *testing.T) {
	certFile, keyFile, cleanup := createTestCertificates(t)
	defer cleanup()

	config := &Config{
		DNSListenPort:           5361,
		DNSListenAddr:           "127.0.0.1",
		TargetAddress:           "127.0.0.1:8080",
		Domain:                  "test.example.com",
		CertFile:                certFile,
		KeyFile:                 keyFile,
		MaxConnections:          10,
		MaxStreamsPerConnection: 10,
	}

	srv, _ := New(config)
	srv.Start()

	// Close is alias for Stop
	err := srv.Close()
	if err != nil {
		t.Errorf("unexpected error: %v", err)
	}

	if srv.State() != ServerStateStopped {
		t.Errorf("expected state=stopped, got %s", srv.State())
	}
}
