// Package client implements the DNS tunneling client.
// It provides TCP proxy functionality that tunnels traffic through DNS queries
// to multiple resolvers using QUIC multipath.
package client

import (
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/aminsaedi/dns-go-core/pkg/protocol"
	"github.com/aminsaedi/dns-go-core/pkg/quic"
)

// Common errors for client configuration
var (
	ErrNoResolvers          = errors.New("at least one resolver address is required")
	ErrInvalidListenPort    = errors.New("listen port must be between 1 and 65535")
	ErrInvalidDomain        = errors.New("domain must not be empty")
	ErrMixedAddressFamilies = errors.New("cannot mix IPv4 and IPv6 resolver addresses")
	ErrInvalidResolverAddr  = errors.New("invalid resolver address")
	ErrClientClosed         = errors.New("client is closed")
	ErrClientNotRunning     = errors.New("client is not running")
	ErrConnectionFailed     = errors.New("connection failed")
	ErrStreamCreationFailed = errors.New("stream creation failed")
	ErrNoActiveConnection   = errors.New("no active connection")
)

// CongestionControlAlgorithm re-exports the QUIC congestion control type.
type CongestionControlAlgorithm = quic.CongestionControlAlgorithm

// Congestion control algorithm constants
const (
	CongestionControlBBR    = quic.CongestionControlBBR
	CongestionControlDCUBIC = quic.CongestionControlDCUBIC
)

// ResolverAddress represents a DNS resolver endpoint
type ResolverAddress struct {
	// Address is the resolver address (IP:port or hostname:port)
	Address string

	// ParsedAddr is the parsed network address
	ParsedAddr *net.UDPAddr

	// PathID is the unique identifier for this path
	PathID int
}

// Config holds the client configuration
type Config struct {
	// ListenPort is the TCP port to listen on for incoming connections
	// Default: 5201
	ListenPort int

	// ListenAddr is the address to bind the TCP listener to
	// Default: "127.0.0.1" (localhost only)
	ListenAddr string

	// Resolvers is the list of DNS resolver addresses
	// At least one resolver is required
	Resolvers []string

	// Domain is the base domain used for DNS tunneling
	Domain string

	// CongestionControl specifies the congestion control algorithm
	// Default: BBR
	CongestionControl CongestionControlAlgorithm

	// EnableGSO enables Generic Segmentation Offload
	// Default: false
	EnableGSO bool

	// KeepAliveInterval is the interval between keep-alive packets
	// Default: 400ms
	KeepAliveInterval time.Duration

	// ConnectTimeout is the timeout for establishing the QUIC connection
	// Default: 10s
	ConnectTimeout time.Duration

	// MaxStreams is the maximum number of concurrent TCP streams
	// Default: 100
	MaxStreams int

	// BufferSize is the buffer size for TCP connections
	// Default: 32KB
	BufferSize int

	// DNSTimeout is the timeout for DNS queries
	// Default: 2s
	DNSTimeout time.Duration

	// PollInterval is the interval between poll messages when no data
	// Default: 50ms
	PollInterval time.Duration

	// MaxRetries is the maximum number of retries for failed operations
	// Default: 3
	MaxRetries int

	// Debug enables debug logging
	// Default: false
	Debug bool
}

// DefaultConfig returns a Config with sensible defaults
func DefaultConfig() *Config {
	return &Config{
		ListenPort:        protocol.DefaultClientPort,
		ListenAddr:        "127.0.0.1",
		Resolvers:         nil,
		Domain:            "",
		CongestionControl: CongestionControlBBR,
		EnableGSO:         false,
		KeepAliveInterval: time.Duration(protocol.DefaultKeepAliveInterval) * time.Millisecond,
		ConnectTimeout:    10 * time.Second,
		MaxStreams:        100,
		BufferSize:        32 * 1024,
		DNSTimeout:        2 * time.Second,
		PollInterval:      50 * time.Millisecond,
		MaxRetries:        3,
	}
}

// Validate checks if the configuration is valid
func (c *Config) Validate() error {
	if c.ListenPort < 1 || c.ListenPort > 65535 {
		return ErrInvalidListenPort
	}
	if len(c.Resolvers) == 0 {
		return ErrNoResolvers
	}
	if c.Domain == "" {
		return ErrInvalidDomain
	}

	// Parse and validate resolver addresses
	var isIPv6 *bool
	for i, resolver := range c.Resolvers {
		addr, err := parseResolverAddress(resolver)
		if err != nil {
			return fmt.Errorf("resolver %d (%s): %w", i, resolver, err)
		}

		// Check for mixed address families
		addrIsIPv6 := addr.IP.To4() == nil
		if isIPv6 == nil {
			isIPv6 = &addrIsIPv6
		} else if *isIPv6 != addrIsIPv6 {
			return ErrMixedAddressFamilies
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
	if c.Resolvers != nil {
		clone.Resolvers = make([]string, len(c.Resolvers))
		copy(clone.Resolvers, c.Resolvers)
	}
	return &clone
}

// WithResolvers returns a new Config with the given resolvers
func (c *Config) WithResolvers(resolvers ...string) *Config {
	clone := c.Clone()
	clone.Resolvers = resolvers
	return clone
}

// WithDomain returns a new Config with the given domain
func (c *Config) WithDomain(domain string) *Config {
	clone := c.Clone()
	clone.Domain = domain
	return clone
}

// WithCongestionControl returns a new Config with the given congestion control
func (c *Config) WithCongestionControl(cc CongestionControlAlgorithm) *Config {
	clone := c.Clone()
	clone.CongestionControl = cc
	return clone
}

// WithListenPort returns a new Config with the given listen port
func (c *Config) WithListenPort(port int) *Config {
	clone := c.Clone()
	clone.ListenPort = port
	return clone
}

// WithListenAddr returns a new Config with the given listen address
func (c *Config) WithListenAddr(addr string) *Config {
	clone := c.Clone()
	clone.ListenAddr = addr
	return clone
}

// WithKeepAlive returns a new Config with the given keep-alive interval
func (c *Config) WithKeepAlive(interval time.Duration) *Config {
	clone := c.Clone()
	clone.KeepAliveInterval = interval
	return clone
}

// WithGSO returns a new Config with GSO enabled or disabled
func (c *Config) WithGSO(enable bool) *Config {
	clone := c.Clone()
	clone.EnableGSO = enable
	return clone
}

// GetListenAddress returns the full TCP listen address
func (c *Config) GetListenAddress() string {
	return fmt.Sprintf("%s:%d", c.ListenAddr, c.ListenPort)
}

// ParseResolvers parses all resolver addresses and returns ResolverAddress structs
func (c *Config) ParseResolvers() ([]ResolverAddress, error) {
	resolvers := make([]ResolverAddress, len(c.Resolvers))
	for i, resolver := range c.Resolvers {
		addr, err := parseResolverAddress(resolver)
		if err != nil {
			return nil, fmt.Errorf("resolver %d (%s): %w", i, resolver, err)
		}
		resolvers[i] = ResolverAddress{
			Address:    resolver,
			ParsedAddr: addr,
			PathID:     i,
		}
	}
	return resolvers, nil
}

// parseResolverAddress parses a resolver address string into a UDP address
func parseResolverAddress(addr string) (*net.UDPAddr, error) {
	// Try to parse as host:port first
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		// If no port specified, assume default DNS port
		host = addr
		port = "53"
	}

	// Resolve the address
	udpAddr, err := net.ResolveUDPAddr("udp", net.JoinHostPort(host, port))
	if err != nil {
		return nil, errors.Join(ErrInvalidResolverAddr, err)
	}

	return udpAddr, nil
}

// IsIPv6 returns true if the resolvers use IPv6 addresses
func (c *Config) IsIPv6() (bool, error) {
	resolvers, err := c.ParseResolvers()
	if err != nil {
		return false, err
	}
	if len(resolvers) == 0 {
		return false, ErrNoResolvers
	}
	return resolvers[0].ParsedAddr.IP.To4() == nil, nil
}
