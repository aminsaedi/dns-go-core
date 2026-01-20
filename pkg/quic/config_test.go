package quic

import (
	"crypto/tls"
	"testing"
	"time"

	"github.com/aminsaedi/dns-go-core/pkg/protocol"
)

func TestDefaultClientConfig(t *testing.T) {
	config := DefaultClientConfig()

	if config == nil {
		t.Fatal("DefaultClientConfig() returned nil")
	}

	// Check protocol constants
	if config.ALPN != protocol.ALPN {
		t.Errorf("ALPN = %q, want %q", config.ALPN, protocol.ALPN)
	}
	if config.SNI != protocol.SNI {
		t.Errorf("SNI = %q, want %q", config.SNI, protocol.SNI)
	}

	// Check defaults
	if config.MaxIdleTimeout != 30*time.Second {
		t.Errorf("MaxIdleTimeout = %v, want %v", config.MaxIdleTimeout, 30*time.Second)
	}
	if config.MaxIncomingStreams != 100 {
		t.Errorf("MaxIncomingStreams = %d, want %d", config.MaxIncomingStreams, 100)
	}
	if config.CongestionControl != CongestionControlBBR {
		t.Errorf("CongestionControl = %v, want %v", config.CongestionControl, CongestionControlBBR)
	}
	if !config.EnableMultipath {
		t.Error("EnableMultipath should be true for client")
	}
	if config.MaxPaths != 4 {
		t.Errorf("MaxPaths = %d, want %d", config.MaxPaths, 4)
	}
}

func TestDefaultServerConfig(t *testing.T) {
	config := DefaultServerConfig()

	if config == nil {
		t.Fatal("DefaultServerConfig() returned nil")
	}

	// Check protocol constants
	if config.ALPN != protocol.ALPN {
		t.Errorf("ALPN = %q, want %q", config.ALPN, protocol.ALPN)
	}

	// Check server-specific defaults
	if config.MaxIncomingStreams != 1000 {
		t.Errorf("MaxIncomingStreams = %d, want %d", config.MaxIncomingStreams, 1000)
	}
	if config.CongestionControl != CongestionControlUnlimited {
		t.Errorf("CongestionControl = %v, want %v", config.CongestionControl, CongestionControlUnlimited)
	}
	if config.KeepAlivePeriod != 0 {
		t.Errorf("KeepAlivePeriod = %v, want %v (server shouldn't send keep-alives)", config.KeepAlivePeriod, 0)
	}
	if config.MaxPaths != 16 {
		t.Errorf("MaxPaths = %d, want %d", config.MaxPaths, 16)
	}
}

func TestConfigValidate(t *testing.T) {
	tests := []struct {
		name    string
		config  *Config
		wantErr bool
	}{
		{
			name:    "valid client config",
			config:  DefaultClientConfig(),
			wantErr: false,
		},
		{
			name: "empty ALPN",
			config: &Config{
				ALPN:                           "",
				MaxIdleTimeout:                 30 * time.Second,
				MaxIncomingStreams:             100,
				InitialStreamReceiveWindow:     512 * 1024,
				MaxStreamReceiveWindow:         1024 * 1024,
				InitialConnectionReceiveWindow: 1024 * 1024,
				MaxConnectionReceiveWindow:     2 * 1024 * 1024,
				CongestionControl:              CongestionControlBBR,
			},
			wantErr: true,
		},
		{
			name: "zero idle timeout",
			config: &Config{
				ALPN:                           "test",
				MaxIdleTimeout:                 0,
				MaxIncomingStreams:             100,
				InitialStreamReceiveWindow:     512 * 1024,
				MaxStreamReceiveWindow:         1024 * 1024,
				InitialConnectionReceiveWindow: 1024 * 1024,
				MaxConnectionReceiveWindow:     2 * 1024 * 1024,
				CongestionControl:              CongestionControlBBR,
			},
			wantErr: true,
		},
		{
			name: "negative streams",
			config: &Config{
				ALPN:                           "test",
				MaxIdleTimeout:                 30 * time.Second,
				MaxIncomingStreams:             -1,
				InitialStreamReceiveWindow:     512 * 1024,
				MaxStreamReceiveWindow:         1024 * 1024,
				InitialConnectionReceiveWindow: 1024 * 1024,
				MaxConnectionReceiveWindow:     2 * 1024 * 1024,
				CongestionControl:              CongestionControlBBR,
			},
			wantErr: true,
		},
		{
			name: "invalid window sizes",
			config: &Config{
				ALPN:                           "test",
				MaxIdleTimeout:                 30 * time.Second,
				MaxIncomingStreams:             100,
				InitialStreamReceiveWindow:     1024 * 1024,
				MaxStreamReceiveWindow:         512 * 1024, // Less than initial
				InitialConnectionReceiveWindow: 1024 * 1024,
				MaxConnectionReceiveWindow:     2 * 1024 * 1024,
				CongestionControl:              CongestionControlBBR,
			},
			wantErr: true,
		},
		{
			name: "unknown congestion control",
			config: &Config{
				ALPN:                           "test",
				MaxIdleTimeout:                 30 * time.Second,
				MaxIncomingStreams:             100,
				InitialStreamReceiveWindow:     512 * 1024,
				MaxStreamReceiveWindow:         1024 * 1024,
				InitialConnectionReceiveWindow: 1024 * 1024,
				MaxConnectionReceiveWindow:     2 * 1024 * 1024,
				CongestionControl:              "unknown",
			},
			wantErr: true,
		},
		{
			name: "empty congestion control",
			config: &Config{
				ALPN:                           "test",
				MaxIdleTimeout:                 30 * time.Second,
				MaxIncomingStreams:             100,
				InitialStreamReceiveWindow:     512 * 1024,
				MaxStreamReceiveWindow:         1024 * 1024,
				InitialConnectionReceiveWindow: 1024 * 1024,
				MaxConnectionReceiveWindow:     2 * 1024 * 1024,
				CongestionControl:              "",
			},
			wantErr: true,
		},
		{
			name: "multipath enabled but no max paths",
			config: &Config{
				ALPN:                           "test",
				MaxIdleTimeout:                 30 * time.Second,
				MaxIncomingStreams:             100,
				InitialStreamReceiveWindow:     512 * 1024,
				MaxStreamReceiveWindow:         1024 * 1024,
				InitialConnectionReceiveWindow: 1024 * 1024,
				MaxConnectionReceiveWindow:     2 * 1024 * 1024,
				CongestionControl:              CongestionControlBBR,
				EnableMultipath:                true,
				MaxPaths:                       0,
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.config.Validate()
			if (err != nil) != tt.wantErr {
				t.Errorf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestConfigClone(t *testing.T) {
	original := DefaultClientConfig()
	original.TLSConfig = &tls.Config{
		ServerName: "test.example.com",
	}

	clone := original.Clone()

	if clone == nil {
		t.Fatal("Clone() returned nil")
	}

	// Verify values are copied
	if clone.ALPN != original.ALPN {
		t.Errorf("Clone ALPN = %q, want %q", clone.ALPN, original.ALPN)
	}
	if clone.MaxIdleTimeout != original.MaxIdleTimeout {
		t.Errorf("Clone MaxIdleTimeout = %v, want %v", clone.MaxIdleTimeout, original.MaxIdleTimeout)
	}

	// Verify TLS config is cloned (not the same pointer)
	if clone.TLSConfig == original.TLSConfig {
		t.Error("TLSConfig should be cloned, not shared")
	}
	if clone.TLSConfig.ServerName != original.TLSConfig.ServerName {
		t.Errorf("Clone TLSConfig.ServerName = %q, want %q", clone.TLSConfig.ServerName, original.TLSConfig.ServerName)
	}

	// Verify modifications don't affect original
	clone.ALPN = "modified"
	if original.ALPN == "modified" {
		t.Error("Modifying clone affected original")
	}
}

func TestConfigCloneNil(t *testing.T) {
	var config *Config
	clone := config.Clone()
	if clone != nil {
		t.Error("Clone of nil should return nil")
	}
}

func TestConfigWithTLSConfig(t *testing.T) {
	config := DefaultClientConfig()
	tlsConfig := &tls.Config{ServerName: "new.example.com"}

	newConfig := config.WithTLSConfig(tlsConfig)

	if newConfig == config {
		t.Error("WithTLSConfig should return a new config")
	}
	if newConfig.TLSConfig != tlsConfig {
		t.Error("WithTLSConfig should set the TLS config")
	}
	if config.TLSConfig == tlsConfig {
		t.Error("Original config should not be modified")
	}
}

func TestConfigWithCongestionControl(t *testing.T) {
	config := DefaultClientConfig()

	newConfig := config.WithCongestionControl(CongestionControlDCUBIC)

	if newConfig == config {
		t.Error("WithCongestionControl should return a new config")
	}
	if newConfig.CongestionControl != CongestionControlDCUBIC {
		t.Errorf("CongestionControl = %v, want %v", newConfig.CongestionControl, CongestionControlDCUBIC)
	}
	if config.CongestionControl == CongestionControlDCUBIC {
		t.Error("Original config should not be modified")
	}
}

func TestConfigWithKeepAlive(t *testing.T) {
	config := DefaultClientConfig()
	newPeriod := 1 * time.Second

	newConfig := config.WithKeepAlive(newPeriod)

	if newConfig == config {
		t.Error("WithKeepAlive should return a new config")
	}
	if newConfig.KeepAlivePeriod != newPeriod {
		t.Errorf("KeepAlivePeriod = %v, want %v", newConfig.KeepAlivePeriod, newPeriod)
	}
}

func TestConfigWithMultipath(t *testing.T) {
	config := DefaultClientConfig()

	newConfig := config.WithMultipath(false, 8)

	if newConfig == config {
		t.Error("WithMultipath should return a new config")
	}
	if newConfig.EnableMultipath != false {
		t.Error("EnableMultipath should be false")
	}
	if newConfig.MaxPaths != 8 {
		t.Errorf("MaxPaths = %d, want %d", newConfig.MaxPaths, 8)
	}
}

func TestCongestionControlAlgorithmConstants(t *testing.T) {
	// Verify the string values are as expected
	if CongestionControlBBR != "bbr" {
		t.Errorf("CongestionControlBBR = %q, want %q", CongestionControlBBR, "bbr")
	}
	if CongestionControlDCUBIC != "dcubic" {
		t.Errorf("CongestionControlDCUBIC = %q, want %q", CongestionControlDCUBIC, "dcubic")
	}
	if CongestionControlUnlimited != "unlimited" {
		t.Errorf("CongestionControlUnlimited = %q, want %q", CongestionControlUnlimited, "unlimited")
	}
}

func TestErrInvalidConfig(t *testing.T) {
	err := ErrInvalidConfig{Field: "ALPN", Reason: "must not be empty"}
	expected := "quic: invalid config for ALPN: must not be empty"

	if err.Error() != expected {
		t.Errorf("Error() = %q, want %q", err.Error(), expected)
	}
}
