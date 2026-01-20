// Package quic provides QUIC transport abstractions for DNS tunneling.
// It wraps the quic-go library with custom configurations for multipath
// support and specialized congestion control.
package quic

import (
	"crypto/tls"
	"time"

	"github.com/aminsaedi/dns-go-core/pkg/protocol"
)

// CongestionControlAlgorithm represents the type of congestion control algorithm.
type CongestionControlAlgorithm string

const (
	// CongestionControlBBR uses the BBR algorithm (Bottleneck Bandwidth and RTT).
	CongestionControlBBR CongestionControlAlgorithm = "bbr"

	// CongestionControlDCUBIC uses the DCUBIC algorithm (modified CUBIC).
	CongestionControlDCUBIC CongestionControlAlgorithm = "dcubic"

	// CongestionControlUnlimited uses unlimited congestion window (server-side).
	CongestionControlUnlimited CongestionControlAlgorithm = "unlimited"
)

// Config holds the configuration for QUIC connections.
type Config struct {
	// ALPN is the Application-Layer Protocol Negotiation identifier.
	ALPN string

	// SNI is the Server Name Indication for TLS.
	SNI string

	// MaxIdleTimeout is the maximum duration a connection can be idle
	// before it is closed.
	MaxIdleTimeout time.Duration

	// MaxIncomingStreams is the maximum number of concurrent incoming streams.
	MaxIncomingStreams int64

	// MaxIncomingUniStreams is the maximum number of concurrent incoming
	// unidirectional streams.
	MaxIncomingUniStreams int64

	// InitialStreamReceiveWindow is the initial receive window for streams.
	InitialStreamReceiveWindow uint64

	// MaxStreamReceiveWindow is the maximum receive window for streams.
	MaxStreamReceiveWindow uint64

	// InitialConnectionReceiveWindow is the initial receive window for connections.
	InitialConnectionReceiveWindow uint64

	// MaxConnectionReceiveWindow is the maximum receive window for connections.
	MaxConnectionReceiveWindow uint64

	// KeepAlivePeriod is the period between keep-alive packets.
	// If zero, keep-alive packets are disabled.
	KeepAlivePeriod time.Duration

	// EnableDatagrams enables QUIC datagram support (RFC 9221).
	EnableDatagrams bool

	// DisablePathMTUDiscovery disables path MTU discovery.
	DisablePathMTUDiscovery bool

	// CongestionControl specifies the congestion control algorithm.
	CongestionControl CongestionControlAlgorithm

	// TLSConfig is the TLS configuration.
	// For clients, this may be nil to use default settings.
	// For servers, this must include a certificate.
	TLSConfig *tls.Config

	// EnableMultipath enables multipath QUIC support.
	EnableMultipath bool

	// MaxPaths is the maximum number of paths for multipath connections.
	MaxPaths int

	// EnableGSO enables Generic Segmentation Offload.
	EnableGSO bool
}

// DefaultClientConfig returns the default configuration for QUIC clients.
func DefaultClientConfig() *Config {
	return &Config{
		ALPN:                           protocol.ALPN,
		SNI:                            protocol.SNI,
		MaxIdleTimeout:                 30 * time.Second,
		MaxIncomingStreams:             100,
		MaxIncomingUniStreams:          100,
		InitialStreamReceiveWindow:     512 * 1024,       // 512KB
		MaxStreamReceiveWindow:         6 * 1024 * 1024,  // 6MB
		InitialConnectionReceiveWindow: 1 * 1024 * 1024,  // 1MB
		MaxConnectionReceiveWindow:     15 * 1024 * 1024, // 15MB
		KeepAlivePeriod:                time.Duration(protocol.DefaultKeepAliveInterval) * time.Millisecond,
		EnableDatagrams:                false,
		DisablePathMTUDiscovery:        false,
		CongestionControl:              CongestionControlBBR,
		TLSConfig:                      nil,
		EnableMultipath:                true,
		MaxPaths:                       4,
		EnableGSO:                      false,
	}
}

// DefaultServerConfig returns the default configuration for QUIC servers.
func DefaultServerConfig() *Config {
	return &Config{
		ALPN:                           protocol.ALPN,
		SNI:                            protocol.SNI,
		MaxIdleTimeout:                 30 * time.Second,
		MaxIncomingStreams:             1000,
		MaxIncomingUniStreams:          1000,
		InitialStreamReceiveWindow:     512 * 1024,       // 512KB
		MaxStreamReceiveWindow:         6 * 1024 * 1024,  // 6MB
		InitialConnectionReceiveWindow: 1 * 1024 * 1024,  // 1MB
		MaxConnectionReceiveWindow:     15 * 1024 * 1024, // 15MB
		KeepAlivePeriod:                0,                // Server doesn't send keep-alives
		EnableDatagrams:                false,
		DisablePathMTUDiscovery:        false,
		CongestionControl:              CongestionControlUnlimited,
		TLSConfig:                      nil,
		EnableMultipath:                true,
		MaxPaths:                       16,
		EnableGSO:                      false,
	}
}

// Clone returns a deep copy of the configuration.
func (c *Config) Clone() *Config {
	if c == nil {
		return nil
	}
	clone := *c
	if c.TLSConfig != nil {
		clone.TLSConfig = c.TLSConfig.Clone()
	}
	return &clone
}

// Validate checks if the configuration is valid.
func (c *Config) Validate() error {
	if c.ALPN == "" {
		return ErrInvalidConfig{Field: "ALPN", Reason: "must not be empty"}
	}
	if c.MaxIdleTimeout <= 0 {
		return ErrInvalidConfig{Field: "MaxIdleTimeout", Reason: "must be positive"}
	}
	if c.MaxIncomingStreams <= 0 {
		return ErrInvalidConfig{Field: "MaxIncomingStreams", Reason: "must be positive"}
	}
	if c.InitialStreamReceiveWindow <= 0 {
		return ErrInvalidConfig{Field: "InitialStreamReceiveWindow", Reason: "must be positive"}
	}
	if c.MaxStreamReceiveWindow < c.InitialStreamReceiveWindow {
		return ErrInvalidConfig{Field: "MaxStreamReceiveWindow", Reason: "must be >= InitialStreamReceiveWindow"}
	}
	if c.InitialConnectionReceiveWindow <= 0 {
		return ErrInvalidConfig{Field: "InitialConnectionReceiveWindow", Reason: "must be positive"}
	}
	if c.MaxConnectionReceiveWindow < c.InitialConnectionReceiveWindow {
		return ErrInvalidConfig{Field: "MaxConnectionReceiveWindow", Reason: "must be >= InitialConnectionReceiveWindow"}
	}
	if c.EnableMultipath && c.MaxPaths <= 0 {
		return ErrInvalidConfig{Field: "MaxPaths", Reason: "must be positive when multipath is enabled"}
	}
	switch c.CongestionControl {
	case CongestionControlBBR, CongestionControlDCUBIC, CongestionControlUnlimited:
		// Valid
	case "":
		return ErrInvalidConfig{Field: "CongestionControl", Reason: "must not be empty"}
	default:
		return ErrInvalidConfig{Field: "CongestionControl", Reason: "unknown algorithm: " + string(c.CongestionControl)}
	}
	return nil
}

// WithTLSConfig returns a new Config with the given TLS configuration.
func (c *Config) WithTLSConfig(tlsConfig *tls.Config) *Config {
	clone := c.Clone()
	clone.TLSConfig = tlsConfig
	return clone
}

// WithCongestionControl returns a new Config with the given congestion control algorithm.
func (c *Config) WithCongestionControl(cc CongestionControlAlgorithm) *Config {
	clone := c.Clone()
	clone.CongestionControl = cc
	return clone
}

// WithKeepAlive returns a new Config with the given keep-alive period.
func (c *Config) WithKeepAlive(period time.Duration) *Config {
	clone := c.Clone()
	clone.KeepAlivePeriod = period
	return clone
}

// WithMultipath returns a new Config with multipath enabled or disabled.
func (c *Config) WithMultipath(enable bool, maxPaths int) *Config {
	clone := c.Clone()
	clone.EnableMultipath = enable
	clone.MaxPaths = maxPaths
	return clone
}
