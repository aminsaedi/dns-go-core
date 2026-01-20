package client

import (
	"testing"
	"time"
)

func TestDefaultConfig(t *testing.T) {
	cfg := DefaultConfig()

	if cfg == nil {
		t.Fatal("DefaultConfig returned nil")
	}

	if cfg.ListenPort != 5201 {
		t.Errorf("ListenPort = %d, want 5201", cfg.ListenPort)
	}

	if cfg.ListenAddr != "127.0.0.1" {
		t.Errorf("ListenAddr = %s, want 127.0.0.1", cfg.ListenAddr)
	}

	if cfg.CongestionControl != CongestionControlBBR {
		t.Errorf("CongestionControl = %v, want BBR", cfg.CongestionControl)
	}

	if cfg.KeepAliveInterval != 400*time.Millisecond {
		t.Errorf("KeepAliveInterval = %v, want 400ms", cfg.KeepAliveInterval)
	}

	if cfg.MaxStreams != 100 {
		t.Errorf("MaxStreams = %d, want 100", cfg.MaxStreams)
	}
}

func TestConfigValidate(t *testing.T) {
	tests := []struct {
		name    string
		config  *Config
		wantErr error
	}{
		{
			name: "valid config",
			config: &Config{
				ListenPort: 5201,
				Resolvers:  []string{"8.8.8.8:53"},
				Domain:     "example.com",
			},
			wantErr: nil,
		},
		{
			name: "invalid listen port zero",
			config: &Config{
				ListenPort: 0,
				Resolvers:  []string{"8.8.8.8:53"},
				Domain:     "example.com",
			},
			wantErr: ErrInvalidListenPort,
		},
		{
			name: "invalid listen port too high",
			config: &Config{
				ListenPort: 65536,
				Resolvers:  []string{"8.8.8.8:53"},
				Domain:     "example.com",
			},
			wantErr: ErrInvalidListenPort,
		},
		{
			name: "no resolvers",
			config: &Config{
				ListenPort: 5201,
				Resolvers:  nil,
				Domain:     "example.com",
			},
			wantErr: ErrNoResolvers,
		},
		{
			name: "empty resolvers",
			config: &Config{
				ListenPort: 5201,
				Resolvers:  []string{},
				Domain:     "example.com",
			},
			wantErr: ErrNoResolvers,
		},
		{
			name: "empty domain",
			config: &Config{
				ListenPort: 5201,
				Resolvers:  []string{"8.8.8.8:53"},
				Domain:     "",
			},
			wantErr: ErrInvalidDomain,
		},
		{
			name: "valid multiple resolvers IPv4",
			config: &Config{
				ListenPort: 5201,
				Resolvers:  []string{"8.8.8.8:53", "1.1.1.1:53"},
				Domain:     "example.com",
			},
			wantErr: nil,
		},
		{
			name: "valid multiple resolvers IPv6",
			config: &Config{
				ListenPort: 5201,
				Resolvers:  []string{"[2001:4860:4860::8888]:53", "[2606:4700:4700::1111]:53"},
				Domain:     "example.com",
			},
			wantErr: nil,
		},
		{
			name: "mixed address families",
			config: &Config{
				ListenPort: 5201,
				Resolvers:  []string{"8.8.8.8:53", "[2606:4700:4700::1111]:53"},
				Domain:     "example.com",
			},
			wantErr: ErrMixedAddressFamilies,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.config.Validate()
			if tt.wantErr != nil {
				if err == nil {
					t.Errorf("Validate() error = nil, want %v", tt.wantErr)
				} else if err != tt.wantErr {
					t.Errorf("Validate() error = %v, want %v", err, tt.wantErr)
				}
			} else if err != nil {
				t.Errorf("Validate() error = %v, want nil", err)
			}
		})
	}
}

func TestConfigClone(t *testing.T) {
	original := &Config{
		ListenPort: 5201,
		ListenAddr: "127.0.0.1",
		Resolvers:  []string{"8.8.8.8:53", "1.1.1.1:53"},
		Domain:     "example.com",
	}

	clone := original.Clone()

	// Verify values are copied
	if clone.ListenPort != original.ListenPort {
		t.Errorf("ListenPort not cloned")
	}
	if clone.Domain != original.Domain {
		t.Errorf("Domain not cloned")
	}

	// Modify clone and verify original is unchanged
	clone.ListenPort = 9999
	clone.Resolvers[0] = "modified"

	if original.ListenPort != 5201 {
		t.Errorf("Original ListenPort modified")
	}
	if original.Resolvers[0] != "8.8.8.8:53" {
		t.Errorf("Original Resolvers modified")
	}
}

func TestConfigCloneNil(t *testing.T) {
	var cfg *Config
	clone := cfg.Clone()
	if clone != nil {
		t.Errorf("Clone of nil should be nil")
	}
}

func TestConfigBuilders(t *testing.T) {
	cfg := DefaultConfig()

	// Test WithResolvers
	cfg = cfg.WithResolvers("8.8.8.8:53", "1.1.1.1:53")
	if len(cfg.Resolvers) != 2 {
		t.Errorf("WithResolvers: got %d resolvers, want 2", len(cfg.Resolvers))
	}

	// Test WithDomain
	cfg = cfg.WithDomain("test.example.com")
	if cfg.Domain != "test.example.com" {
		t.Errorf("WithDomain: got %s, want test.example.com", cfg.Domain)
	}

	// Test WithCongestionControl
	cfg = cfg.WithCongestionControl(CongestionControlDCUBIC)
	if cfg.CongestionControl != CongestionControlDCUBIC {
		t.Errorf("WithCongestionControl: got %v, want DCUBIC", cfg.CongestionControl)
	}

	// Test WithListenPort
	cfg = cfg.WithListenPort(9999)
	if cfg.ListenPort != 9999 {
		t.Errorf("WithListenPort: got %d, want 9999", cfg.ListenPort)
	}

	// Test WithListenAddr
	cfg = cfg.WithListenAddr("0.0.0.0")
	if cfg.ListenAddr != "0.0.0.0" {
		t.Errorf("WithListenAddr: got %s, want 0.0.0.0", cfg.ListenAddr)
	}

	// Test WithKeepAlive
	cfg = cfg.WithKeepAlive(500 * time.Millisecond)
	if cfg.KeepAliveInterval != 500*time.Millisecond {
		t.Errorf("WithKeepAlive: got %v, want 500ms", cfg.KeepAliveInterval)
	}

	// Test WithGSO
	cfg = cfg.WithGSO(true)
	if !cfg.EnableGSO {
		t.Errorf("WithGSO: got false, want true")
	}
}

func TestConfigGetListenAddress(t *testing.T) {
	cfg := &Config{
		ListenAddr: "127.0.0.1",
		ListenPort: 5201,
	}

	addr := cfg.GetListenAddress()
	if addr != "127.0.0.1:5201" {
		t.Errorf("GetListenAddress() = %s, want 127.0.0.1:5201", addr)
	}
}

func TestConfigParseResolvers(t *testing.T) {
	cfg := &Config{
		Resolvers: []string{"8.8.8.8:53", "1.1.1.1:53"},
	}

	resolvers, err := cfg.ParseResolvers()
	if err != nil {
		t.Fatalf("ParseResolvers() error = %v", err)
	}

	if len(resolvers) != 2 {
		t.Errorf("ParseResolvers() len = %d, want 2", len(resolvers))
	}

	if resolvers[0].PathID != 0 {
		t.Errorf("First resolver PathID = %d, want 0", resolvers[0].PathID)
	}
	if resolvers[1].PathID != 1 {
		t.Errorf("Second resolver PathID = %d, want 1", resolvers[1].PathID)
	}
}

func TestParseResolverAddressDefaultPort(t *testing.T) {
	addr, err := parseResolverAddress("8.8.8.8")
	if err != nil {
		t.Fatalf("parseResolverAddress() error = %v", err)
	}

	if addr.Port != 53 {
		t.Errorf("Default port = %d, want 53", addr.Port)
	}
}

func TestConfigIsIPv6(t *testing.T) {
	tests := []struct {
		name    string
		config  *Config
		want    bool
		wantErr bool
	}{
		{
			name: "IPv4 resolvers",
			config: &Config{
				Resolvers: []string{"8.8.8.8:53"},
			},
			want:    false,
			wantErr: false,
		},
		{
			name: "IPv6 resolvers",
			config: &Config{
				Resolvers: []string{"[2001:4860:4860::8888]:53"},
			},
			want:    true,
			wantErr: false,
		},
		{
			name: "no resolvers",
			config: &Config{
				Resolvers: []string{},
			},
			want:    false,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.config.IsIPv6()
			if (err != nil) != tt.wantErr {
				t.Errorf("IsIPv6() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if got != tt.want {
				t.Errorf("IsIPv6() = %v, want %v", got, tt.want)
			}
		})
	}
}
