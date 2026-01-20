// Package server implements the DNS tunneling server.
// It provides DNS listener functionality that accepts QUIC connections
// through DNS queries and forwards traffic to upstream TCP services.
package server

import (
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"os"
	"time"

	"github.com/aminsaedi/dns-go-core/pkg/protocol"
)

// Common errors for server configuration
var (
	ErrInvalidDNSPort     = errors.New("DNS port must be between 1 and 65535")
	ErrInvalidDomain      = errors.New("domain must not be empty")
	ErrInvalidTargetAddr  = errors.New("target address must not be empty")
	ErrMissingCertificate = errors.New("TLS certificate is required")
	ErrMissingPrivateKey  = errors.New("TLS private key is required")
	ErrServerClosed       = errors.New("server is closed")
	ErrServerNotRunning   = errors.New("server is not running")
	ErrConnectionFailed   = errors.New("connection failed")
	ErrUpstreamFailed     = errors.New("upstream connection failed")
	ErrStreamClosed       = errors.New("stream is closed")
)

// Config holds the server configuration
type Config struct {
	// DNSListenPort is the UDP port to listen for DNS queries on
	// Default: 53
	DNSListenPort int

	// DNSListenAddr is the address to bind the DNS listener to
	// Default: "0.0.0.0" (all interfaces)
	DNSListenAddr string

	// ListenIPv6 enables IPv6 listening in addition to IPv4
	// Default: false
	ListenIPv6 bool

	// TargetAddress is the address of the upstream TCP service to forward to
	// Example: "127.0.0.1:8080"
	TargetAddress string

	// Domain is the base domain used for DNS tunneling
	// All DNS queries must be for subdomains of this domain
	Domain string

	// CertFile is the path to the TLS certificate file
	CertFile string

	// KeyFile is the path to the TLS private key file
	KeyFile string

	// TLSConfig is an optional pre-configured TLS configuration
	// If provided, CertFile and KeyFile are ignored
	TLSConfig *tls.Config

	// MaxConnections is the maximum number of concurrent QUIC connections
	// Default: 1000
	MaxConnections int

	// MaxStreamsPerConnection is the maximum number of streams per connection
	// Default: 100
	MaxStreamsPerConnection int

	// IdleTimeout is the connection idle timeout
	// Default: 30s
	IdleTimeout time.Duration

	// ReadTimeout is the timeout for reading from upstream TCP connections
	// Default: 30s
	ReadTimeout time.Duration

	// WriteTimeout is the timeout for writing to upstream TCP connections
	// Default: 30s
	WriteTimeout time.Duration

	// UpstreamConnectTimeout is the timeout for connecting to upstream TCP services
	// Default: 10s
	UpstreamConnectTimeout time.Duration

	// BufferSize is the buffer size for data transfer
	// Default: 32KB
	BufferSize int

	// EnableLogging enables debug logging
	// Default: false
	EnableLogging bool
}

// DefaultConfig returns a Config with sensible defaults
func DefaultConfig() *Config {
	return &Config{
		DNSListenPort:           protocol.DefaultServerPort,
		DNSListenAddr:           "0.0.0.0",
		ListenIPv6:              false,
		TargetAddress:           "",
		Domain:                  "",
		CertFile:                "",
		KeyFile:                 "",
		TLSConfig:               nil,
		MaxConnections:          1000,
		MaxStreamsPerConnection: 100,
		IdleTimeout:             30 * time.Second,
		ReadTimeout:             30 * time.Second,
		WriteTimeout:            30 * time.Second,
		UpstreamConnectTimeout:  10 * time.Second,
		BufferSize:              32 * 1024,
		EnableLogging:           false,
	}
}

// Validate checks if the configuration is valid
func (c *Config) Validate() error {
	if c.DNSListenPort < 1 || c.DNSListenPort > 65535 {
		return ErrInvalidDNSPort
	}
	if c.Domain == "" {
		return ErrInvalidDomain
	}
	if c.TargetAddress == "" {
		return ErrInvalidTargetAddr
	}

	// Validate target address format
	if _, err := parseTargetAddress(c.TargetAddress); err != nil {
		return fmt.Errorf("invalid target address: %w", err)
	}

	// Validate TLS configuration
	if c.TLSConfig == nil {
		if c.CertFile == "" {
			return ErrMissingCertificate
		}
		if c.KeyFile == "" {
			return ErrMissingPrivateKey
		}
		// Check that certificate and key files exist
		if _, err := os.Stat(c.CertFile); os.IsNotExist(err) {
			return fmt.Errorf("certificate file not found: %s", c.CertFile)
		}
		if _, err := os.Stat(c.KeyFile); os.IsNotExist(err) {
			return fmt.Errorf("key file not found: %s", c.KeyFile)
		}
	}

	return nil
}

// Clone returns a deep copy of the configuration
func (c *Config) Clone() *Config {
	if c == nil {
		return nil
	}
	clone := *c
	// Note: TLSConfig is not deep cloned as it's typically shared
	return &clone
}

// WithDNSPort returns a new Config with the given DNS port
func (c *Config) WithDNSPort(port int) *Config {
	clone := c.Clone()
	clone.DNSListenPort = port
	return clone
}

// WithDNSAddr returns a new Config with the given DNS listen address
func (c *Config) WithDNSAddr(addr string) *Config {
	clone := c.Clone()
	clone.DNSListenAddr = addr
	return clone
}

// WithIPv6 returns a new Config with IPv6 enabled or disabled
func (c *Config) WithIPv6(enable bool) *Config {
	clone := c.Clone()
	clone.ListenIPv6 = enable
	return clone
}

// WithTarget returns a new Config with the given target address
func (c *Config) WithTarget(addr string) *Config {
	clone := c.Clone()
	clone.TargetAddress = addr
	return clone
}

// WithDomain returns a new Config with the given domain
func (c *Config) WithDomain(domain string) *Config {
	clone := c.Clone()
	clone.Domain = domain
	return clone
}

// WithCertificates returns a new Config with the given certificate and key files
func (c *Config) WithCertificates(certFile, keyFile string) *Config {
	clone := c.Clone()
	clone.CertFile = certFile
	clone.KeyFile = keyFile
	return clone
}

// WithTLSConfig returns a new Config with the given TLS configuration
func (c *Config) WithTLSConfig(tlsConfig *tls.Config) *Config {
	clone := c.Clone()
	clone.TLSConfig = tlsConfig
	return clone
}

// WithMaxConnections returns a new Config with the given max connections
func (c *Config) WithMaxConnections(max int) *Config {
	clone := c.Clone()
	clone.MaxConnections = max
	return clone
}

// WithTimeouts returns a new Config with the given timeouts
func (c *Config) WithTimeouts(idle, read, write time.Duration) *Config {
	clone := c.Clone()
	clone.IdleTimeout = idle
	clone.ReadTimeout = read
	clone.WriteTimeout = write
	return clone
}

// GetDNSListenAddress returns the full DNS listen address
func (c *Config) GetDNSListenAddress() string {
	return fmt.Sprintf("%s:%d", c.DNSListenAddr, c.DNSListenPort)
}

// GetDNSListenAddressIPv6 returns the IPv6 DNS listen address
func (c *Config) GetDNSListenAddressIPv6() string {
	return fmt.Sprintf("[::]:%d", c.DNSListenPort)
}

// LoadTLSConfig loads the TLS configuration from certificate and key files
func (c *Config) LoadTLSConfig() (*tls.Config, error) {
	if c.TLSConfig != nil {
		return c.TLSConfig, nil
	}

	cert, err := tls.LoadX509KeyPair(c.CertFile, c.KeyFile)
	if err != nil {
		return nil, fmt.Errorf("failed to load TLS certificate: %w", err)
	}

	return &tls.Config{
		Certificates: []tls.Certificate{cert},
		NextProtos:   []string{protocol.ALPN},
		ServerName:   protocol.SNI,
		MinVersion:   tls.VersionTLS13,
	}, nil
}

// parseTargetAddress parses and validates a target address string
func parseTargetAddress(addr string) (*net.TCPAddr, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("invalid address format: %w", err)
	}

	tcpAddr, err := net.ResolveTCPAddr("tcp", net.JoinHostPort(host, port))
	if err != nil {
		return nil, fmt.Errorf("failed to resolve address: %w", err)
	}

	return tcpAddr, nil
}

// ParseTargetAddress parses the target address from configuration
func (c *Config) ParseTargetAddress() (*net.TCPAddr, error) {
	return parseTargetAddress(c.TargetAddress)
}
