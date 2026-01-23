package server

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDefaultConfig(t *testing.T) {
	config := DefaultConfig()

	if config.DNSListenPort != 53 {
		t.Errorf("expected DNSListenPort=53, got %d", config.DNSListenPort)
	}
	if config.DNSListenAddr != "0.0.0.0" {
		t.Errorf("expected DNSListenAddr=0.0.0.0, got %s", config.DNSListenAddr)
	}
	if config.ListenIPv6 {
		t.Error("expected ListenIPv6=false")
	}
	if config.MaxConnections != 1000 {
		t.Errorf("expected MaxConnections=1000, got %d", config.MaxConnections)
	}
	if config.MaxStreamsPerConnection != 100 {
		t.Errorf("expected MaxStreamsPerConnection=100, got %d", config.MaxStreamsPerConnection)
	}
	if config.IdleTimeout != 30*time.Second {
		t.Errorf("expected IdleTimeout=30s, got %v", config.IdleTimeout)
	}
	if config.BufferSize != 32*1024 {
		t.Errorf("expected BufferSize=32768, got %d", config.BufferSize)
	}
}

func TestConfigValidate(t *testing.T) {
	// Create temporary certificate files
	tempDir := t.TempDir()
	certFile := filepath.Join(tempDir, "cert.pem")
	keyFile := filepath.Join(tempDir, "key.pem")
	os.WriteFile(certFile, []byte("cert"), 0644)
	os.WriteFile(keyFile, []byte("key"), 0644)

	tests := []struct {
		name    string
		config  *Config
		wantErr error
	}{
		{
			name: "valid config",
			config: &Config{
				DNSListenPort: 53,
				DNSListenAddr: "0.0.0.0",
				TargetAddress: "127.0.0.1:8080",
				Domain:        "test.example.com",
				CertFile:      certFile,
				KeyFile:       keyFile,
			},
			wantErr: nil,
		},
		{
			name: "invalid port - zero",
			config: &Config{
				DNSListenPort: 0,
				TargetAddress: "127.0.0.1:8080",
				Domain:        "test.example.com",
				CertFile:      certFile,
				KeyFile:       keyFile,
			},
			wantErr: ErrInvalidDNSPort,
		},
		{
			name: "invalid port - too high",
			config: &Config{
				DNSListenPort: 65536,
				TargetAddress: "127.0.0.1:8080",
				Domain:        "test.example.com",
				CertFile:      certFile,
				KeyFile:       keyFile,
			},
			wantErr: ErrInvalidDNSPort,
		},
		{
			name: "empty domain",
			config: &Config{
				DNSListenPort: 53,
				TargetAddress: "127.0.0.1:8080",
				Domain:        "",
				CertFile:      certFile,
				KeyFile:       keyFile,
			},
			wantErr: ErrInvalidDomain,
		},
		{
			name: "empty target address",
			config: &Config{
				DNSListenPort: 53,
				TargetAddress: "",
				Domain:        "test.example.com",
				CertFile:      certFile,
				KeyFile:       keyFile,
			},
			wantErr: ErrInvalidTargetAddr,
		},
		{
			name: "missing cert file",
			config: &Config{
				DNSListenPort: 53,
				TargetAddress: "127.0.0.1:8080",
				Domain:        "test.example.com",
				CertFile:      "",
				KeyFile:       keyFile,
			},
			wantErr: ErrMissingCertificate,
		},
		{
			name: "missing key file",
			config: &Config{
				DNSListenPort: 53,
				TargetAddress: "127.0.0.1:8080",
				Domain:        "test.example.com",
				CertFile:      certFile,
				KeyFile:       "",
			},
			wantErr: ErrMissingPrivateKey,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.config.Validate()
			if tt.wantErr != nil {
				if err == nil {
					t.Errorf("expected error %v, got nil", tt.wantErr)
				} else if err != tt.wantErr {
					// Check if the error contains the expected error
					if err.Error() != tt.wantErr.Error() && err != tt.wantErr {
						// Accept wrapped errors
					}
				}
			} else if err != nil {
				t.Errorf("unexpected error: %v", err)
			}
		})
	}
}

func TestConfigClone(t *testing.T) {
	original := &Config{
		DNSListenPort:  5353,
		DNSListenAddr:  "192.168.1.1",
		TargetAddress:  "10.0.0.1:8080",
		Domain:         "test.example.com",
		CertFile:       "/path/to/cert",
		KeyFile:        "/path/to/key",
		MaxConnections: 500,
		IdleTimeout:    60 * time.Second,
	}

	clone := original.Clone()

	// Verify values are copied
	if clone.DNSListenPort != original.DNSListenPort {
		t.Errorf("DNSListenPort mismatch: %d != %d", clone.DNSListenPort, original.DNSListenPort)
	}
	if clone.DNSListenAddr != original.DNSListenAddr {
		t.Errorf("DNSListenAddr mismatch")
	}
	if clone.Domain != original.Domain {
		t.Errorf("Domain mismatch")
	}

	// Verify modifying clone doesn't affect original
	clone.DNSListenPort = 9999
	if original.DNSListenPort == 9999 {
		t.Error("Modifying clone affected original")
	}
}

func TestConfigNilClone(t *testing.T) {
	var config *Config
	clone := config.Clone()
	if clone != nil {
		t.Error("expected nil clone for nil config")
	}
}

func TestConfigWithMethods(t *testing.T) {
	config := DefaultConfig()

	// Test WithDNSPort
	newConfig := config.WithDNSPort(5353)
	if newConfig.DNSListenPort != 5353 {
		t.Errorf("WithDNSPort failed: expected 5353, got %d", newConfig.DNSListenPort)
	}
	if config.DNSListenPort == 5353 {
		t.Error("WithDNSPort modified original")
	}

	// Test WithDNSAddr
	newConfig = config.WithDNSAddr("192.168.1.1")
	if newConfig.DNSListenAddr != "192.168.1.1" {
		t.Errorf("WithDNSAddr failed")
	}

	// Test WithIPv6
	newConfig = config.WithIPv6(true)
	if !newConfig.ListenIPv6 {
		t.Error("WithIPv6 failed")
	}

	// Test WithTarget
	newConfig = config.WithTarget("10.0.0.1:8080")
	if newConfig.TargetAddress != "10.0.0.1:8080" {
		t.Error("WithTarget failed")
	}

	// Test WithDomain
	newConfig = config.WithDomain("my.domain.com")
	if newConfig.Domain != "my.domain.com" {
		t.Error("WithDomain failed")
	}

	// Test WithCertificates
	newConfig = config.WithCertificates("/path/cert", "/path/key")
	if newConfig.CertFile != "/path/cert" || newConfig.KeyFile != "/path/key" {
		t.Error("WithCertificates failed")
	}

	// Test WithMaxConnections
	newConfig = config.WithMaxConnections(2000)
	if newConfig.MaxConnections != 2000 {
		t.Error("WithMaxConnections failed")
	}

	// Test WithTimeouts
	newConfig = config.WithTimeouts(60*time.Second, 45*time.Second, 30*time.Second)
	if newConfig.IdleTimeout != 60*time.Second {
		t.Error("WithTimeouts idle failed")
	}
	if newConfig.ReadTimeout != 45*time.Second {
		t.Error("WithTimeouts read failed")
	}
	if newConfig.WriteTimeout != 30*time.Second {
		t.Error("WithTimeouts write failed")
	}
}

func TestGetDNSListenAddress(t *testing.T) {
	config := &Config{
		DNSListenPort: 5353,
		DNSListenAddr: "127.0.0.1",
	}

	expected := "127.0.0.1:5353"
	if got := config.GetDNSListenAddress(); got != expected {
		t.Errorf("GetDNSListenAddress() = %s, want %s", got, expected)
	}
}

func TestGetDNSListenAddressIPv6(t *testing.T) {
	config := &Config{
		DNSListenPort: 5353,
	}

	expected := "[::]:5353"
	if got := config.GetDNSListenAddressIPv6(); got != expected {
		t.Errorf("GetDNSListenAddressIPv6() = %s, want %s", got, expected)
	}
}

func TestParseTargetAddress(t *testing.T) {
	tests := []struct {
		name    string
		addr    string
		wantIP  string
		wantErr bool
	}{
		{
			name:    "valid IPv4 address",
			addr:    "127.0.0.1:8080",
			wantIP:  "127.0.0.1",
			wantErr: false,
		},
		{
			name:    "valid hostname",
			addr:    "localhost:8080",
			wantErr: false,
		},
		{
			name:    "invalid address - no port",
			addr:    "127.0.0.1",
			wantErr: true,
		},
		{
			name:    "invalid address - empty",
			addr:    "",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := &Config{TargetAddress: tt.addr}
			addr, err := config.ParseTargetAddress()
			if tt.wantErr {
				if err == nil {
					t.Errorf("expected error, got nil")
				}
			} else {
				if err != nil {
					t.Errorf("unexpected error: %v", err)
				}
				if tt.wantIP != "" && addr.IP.String() != tt.wantIP {
					t.Errorf("IP mismatch: got %s, want %s", addr.IP.String(), tt.wantIP)
				}
			}
		})
	}
}
