// Package testutil provides shared test utilities for the dns-go-core project.
package testutil

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// TestConfig holds common test configuration
type TestConfig struct {
	Domain          string
	ClientPort      int
	ServerPort      int
	TargetPort      int
	Timeout         time.Duration
	CertDir         string
	EnableLogging   bool
}

// DefaultTestConfig returns a default test configuration
func DefaultTestConfig() *TestConfig {
	return &TestConfig{
		Domain:        "test.example.com",
		ClientPort:    0, // Let OS assign
		ServerPort:    0, // Let OS assign
		TargetPort:    0, // Let OS assign
		Timeout:       5 * time.Second,
		EnableLogging: false,
	}
}

// FreePorts returns n available TCP ports
func FreePorts(n int) ([]int, error) {
	ports := make([]int, n)
	listeners := make([]net.Listener, n)

	for i := 0; i < n; i++ {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			// Close already opened listeners
			for j := 0; j < i; j++ {
				listeners[j].Close()
			}
			return nil, err
		}
		listeners[i] = l
		ports[i] = l.Addr().(*net.TCPAddr).Port
	}

	// Close all listeners to release ports
	for _, l := range listeners {
		l.Close()
	}

	return ports, nil
}

// FreeUDPPorts returns n available UDP ports
func FreeUDPPorts(n int) ([]int, error) {
	ports := make([]int, n)
	conns := make([]*net.UDPConn, n)

	for i := 0; i < n; i++ {
		addr, err := net.ResolveUDPAddr("udp", "127.0.0.1:0")
		if err != nil {
			for j := 0; j < i; j++ {
				conns[j].Close()
			}
			return nil, err
		}
		conn, err := net.ListenUDP("udp", addr)
		if err != nil {
			for j := 0; j < i; j++ {
				conns[j].Close()
			}
			return nil, err
		}
		conns[i] = conn
		ports[i] = conn.LocalAddr().(*net.UDPAddr).Port
	}

	// Close all connections to release ports
	for _, conn := range conns {
		conn.Close()
	}

	return ports, nil
}

// WaitForTCPPort waits for a TCP port to be available
func WaitForTCPPort(addr string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if err == nil {
			conn.Close()
			return nil
		}
		time.Sleep(10 * time.Millisecond)
	}
	return fmt.Errorf("timeout waiting for TCP port %s", addr)
}

// WaitForUDPPort waits for a UDP port to be reachable
func WaitForUDPPort(addr string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		udpAddr, err := net.ResolveUDPAddr("udp", addr)
		if err == nil {
			conn, err := net.DialUDP("udp", nil, udpAddr)
			if err == nil {
				conn.Close()
				return nil
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	return fmt.Errorf("timeout waiting for UDP port %s", addr)
}

// RandomBytes returns n random bytes
func RandomBytes(n int) []byte {
	b := make([]byte, n)
	rand.Read(b)
	return b
}

// RandomString returns a random string of length n
func RandomString(n int) string {
	const letters = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, n)
	rand.Read(b)
	for i := range b {
		b[i] = letters[int(b[i])%len(letters)]
	}
	return string(b)
}

// TempDir creates a temporary directory for tests
func TempDir(t testing.TB) string {
	dir, err := os.MkdirTemp("", "dns-go-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	t.Cleanup(func() {
		os.RemoveAll(dir)
	})
	return dir
}

// GenerateTestCerts generates test TLS certificates
func GenerateTestCerts(dir string) (certPath, keyPath string, err error) {
	// Generate private key
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return "", "", fmt.Errorf("failed to generate private key: %w", err)
	}

	// Create certificate template
	template := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject: pkix.Name{
			Organization: []string{"DNS-Go-Core Test"},
			CommonName:   "test.example.com",
		},
		NotBefore:             time.Now(),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")},
		DNSNames:              []string{"localhost", "test.example.com"},
	}

	// Create certificate
	certDER, err := x509.CreateCertificate(rand.Reader, &template, &template, &privateKey.PublicKey, privateKey)
	if err != nil {
		return "", "", fmt.Errorf("failed to create certificate: %w", err)
	}

	// Write certificate
	certPath = filepath.Join(dir, "cert.pem")
	certFile, err := os.Create(certPath)
	if err != nil {
		return "", "", fmt.Errorf("failed to create cert file: %w", err)
	}
	defer certFile.Close()

	if err := pem.Encode(certFile, &pem.Block{Type: "CERTIFICATE", Bytes: certDER}); err != nil {
		return "", "", fmt.Errorf("failed to encode certificate: %w", err)
	}

	// Write private key
	keyPath = filepath.Join(dir, "key.pem")
	keyFile, err := os.Create(keyPath)
	if err != nil {
		return "", "", fmt.Errorf("failed to create key file: %w", err)
	}
	defer keyFile.Close()

	privateKeyPEM := &pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(privateKey),
	}
	if err := pem.Encode(keyFile, privateKeyPEM); err != nil {
		return "", "", fmt.Errorf("failed to encode private key: %w", err)
	}

	return certPath, keyPath, nil
}

// LoadTestTLSConfig loads TLS configuration from cert and key files
func LoadTestTLSConfig(certPath, keyPath string) (*tls.Config, error) {
	cert, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return nil, err
	}

	return &tls.Config{
		Certificates:       []tls.Certificate{cert},
		InsecureSkipVerify: true, // For testing only
	}, nil
}

// ContextWithTimeout returns a context with timeout for tests
func ContextWithTimeout(t testing.TB, timeout time.Duration) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	t.Cleanup(cancel)
	return ctx, cancel
}

// AssertEventually asserts that a condition becomes true within timeout
func AssertEventually(t testing.TB, condition func() bool, timeout time.Duration, msg string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Errorf("condition not met within %v: %s", timeout, msg)
}

// AssertNever asserts that a condition never becomes true within timeout
func AssertNever(t testing.TB, condition func() bool, timeout time.Duration, msg string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if condition() {
			t.Errorf("unexpected condition: %s", msg)
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Barrier provides a synchronization point for multiple goroutines
type Barrier struct {
	n     int
	count int
	mu    sync.Mutex
	cond  *sync.Cond
}

// NewBarrier creates a new barrier for n goroutines
func NewBarrier(n int) *Barrier {
	b := &Barrier{n: n}
	b.cond = sync.NewCond(&b.mu)
	return b
}

// Wait blocks until all n goroutines have called Wait
func (b *Barrier) Wait() {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.count++
	if b.count >= b.n {
		b.count = 0
		b.cond.Broadcast()
	} else {
		b.cond.Wait()
	}
}

// DataCollector collects data from multiple sources for verification
type DataCollector struct {
	data [][]byte
	mu   sync.Mutex
}

// NewDataCollector creates a new data collector
func NewDataCollector() *DataCollector {
	return &DataCollector{
		data: make([][]byte, 0),
	}
}

// Collect adds data to the collector
func (c *DataCollector) Collect(data []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.data = append(c.data, append([]byte(nil), data...))
}

// Data returns all collected data
func (c *DataCollector) Data() [][]byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	result := make([][]byte, len(c.data))
	copy(result, c.data)
	return result
}

// Count returns the number of collected items
func (c *DataCollector) Count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.data)
}

// TotalBytes returns the total bytes collected
func (c *DataCollector) TotalBytes() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	total := 0
	for _, d := range c.data {
		total += len(d)
	}
	return total
}

// Reset clears the collected data
func (c *DataCollector) Reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.data = c.data[:0]
}
