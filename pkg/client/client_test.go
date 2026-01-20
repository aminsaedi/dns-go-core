package client

import (
	"testing"
	"time"
)

func TestClientStateString(t *testing.T) {
	tests := []struct {
		state ClientState
		want  string
	}{
		{ClientStateInitial, "initial"},
		{ClientStateConnecting, "connecting"},
		{ClientStateConnected, "connected"},
		{ClientStateClosing, "closing"},
		{ClientStateClosed, "closed"},
		{ClientState(99), "unknown"},
	}

	for _, tt := range tests {
		if got := tt.state.String(); got != tt.want {
			t.Errorf("ClientState(%d).String() = %s, want %s", tt.state, got, tt.want)
		}
	}
}

func TestNewClient(t *testing.T) {
	config := DefaultConfig().
		WithResolvers("127.0.0.1:5353").
		WithDomain("example.com")

	client, err := New(config)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	if client == nil {
		t.Fatal("New() returned nil client")
	}

	if client.State() != ClientStateInitial {
		t.Errorf("Initial state = %v, want initial", client.State())
	}
}

func TestNewClientNilConfig(t *testing.T) {
	// Nil config should use defaults but fail validation (no resolvers)
	_, err := New(nil)
	if err == nil {
		t.Error("New(nil) should fail due to missing resolvers")
	}
}

func TestNewClientInvalidConfig(t *testing.T) {
	// Invalid port
	config := &Config{
		ListenPort: 0,
		Resolvers:  []string{"8.8.8.8:53"},
		Domain:     "example.com",
	}

	_, err := New(config)
	if err == nil {
		t.Error("New() with invalid config should fail")
	}
}

func TestClientConfig(t *testing.T) {
	config := DefaultConfig().
		WithResolvers("127.0.0.1:5353").
		WithDomain("example.com").
		WithListenPort(9999)

	client, err := New(config)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	// Get config copy
	retrieved := client.Config()
	if retrieved.ListenPort != 9999 {
		t.Errorf("Config().ListenPort = %d, want 9999", retrieved.ListenPort)
	}

	// Modifying retrieved config should not affect client
	retrieved.ListenPort = 1111
	if client.Config().ListenPort != 9999 {
		t.Error("Modifying retrieved config affected client")
	}
}

func TestClientIsRunning(t *testing.T) {
	config := DefaultConfig().
		WithResolvers("127.0.0.1:5353").
		WithDomain("example.com")

	client, err := New(config)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	if client.IsRunning() {
		t.Error("Client should not be running initially")
	}
}

func TestClientContext(t *testing.T) {
	config := DefaultConfig().
		WithResolvers("127.0.0.1:5353").
		WithDomain("example.com")

	client, err := New(config)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	ctx := client.Context()
	if ctx == nil {
		t.Error("Context() should not be nil")
	}
}

func TestClientStats(t *testing.T) {
	config := DefaultConfig().
		WithResolvers("127.0.0.1:5353").
		WithDomain("example.com")

	client, err := New(config)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	stats := client.Stats()

	// Initial stats should be zero
	if stats.BytesSent != 0 {
		t.Errorf("Initial BytesSent = %d, want 0", stats.BytesSent)
	}
	if stats.BytesReceived != 0 {
		t.Errorf("Initial BytesReceived = %d, want 0", stats.BytesReceived)
	}
}

func TestClientStreamStats(t *testing.T) {
	config := DefaultConfig().
		WithResolvers("127.0.0.1:5353").
		WithDomain("example.com")

	client, err := New(config)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	stats := client.StreamStats()

	if stats.TotalStreams != 0 {
		t.Errorf("Initial TotalStreams = %d, want 0", stats.TotalStreams)
	}
}

func TestClientPathStats(t *testing.T) {
	config := DefaultConfig().
		WithResolvers("127.0.0.1:5353").
		WithDomain("example.com")

	client, err := New(config)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	stats := client.PathStats()

	// Initially no paths (not started yet)
	if len(stats) != 0 {
		t.Errorf("Initial PathStats len = %d, want 0", len(stats))
	}
}

func TestClientAcceptorStats(t *testing.T) {
	config := DefaultConfig().
		WithResolvers("127.0.0.1:5353").
		WithDomain("example.com")

	client, err := New(config)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	// Before start, acceptor is nil
	stats := client.AcceptorStats()
	if stats.AcceptedCount != 0 {
		t.Errorf("Initial AcceptedCount = %d, want 0", stats.AcceptedCount)
	}
}

func TestClientRegisterCallback(t *testing.T) {
	config := DefaultConfig().
		WithResolvers("127.0.0.1:5353").
		WithDomain("example.com")

	client, err := New(config)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	called := false
	client.RegisterCallback(CallbackTypeError, func(event *CallbackEvent) {
		called = true
	})

	// Trigger internally (this tests the registration works)
	client.callbacks.Trigger(&CallbackEvent{Type: CallbackTypeError})

	if !called {
		t.Error("Callback was not called")
	}
}

func TestClientListenAddr(t *testing.T) {
	config := DefaultConfig().
		WithResolvers("127.0.0.1:5353").
		WithDomain("example.com").
		WithListenAddr("0.0.0.0").
		WithListenPort(9999)

	client, err := New(config)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	// Before start
	addr := client.ListenAddr()
	if addr != "0.0.0.0:9999" {
		t.Errorf("ListenAddr() = %s, want 0.0.0.0:9999", addr)
	}
}

func TestClientStartStopIntegration(t *testing.T) {
	// This test requires network access to localhost
	config := DefaultConfig().
		WithResolvers("127.0.0.1:5353"). // Use a non-standard port
		WithDomain("example.com").
		WithListenAddr("127.0.0.1").
		WithListenPort(15201) // Use a high port for testing

	client, err := New(config)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	// Start client
	err = client.Start()
	if err != nil {
		// Path connection might fail if port not listening
		t.Skipf("Start() error (expected if resolver not available): %v", err)
	}

	// Verify state
	if client.State() != ClientStateConnected {
		t.Errorf("State after start = %v, want connected", client.State())
	}

	if !client.IsRunning() {
		t.Error("IsRunning() should be true after start")
	}

	// Stop client
	err = client.Stop()
	if err != nil {
		t.Errorf("Stop() error = %v", err)
	}

	// Verify state
	if client.State() != ClientStateClosed {
		t.Errorf("State after stop = %v, want closed", client.State())
	}

	if client.IsRunning() {
		t.Error("IsRunning() should be false after stop")
	}
}

func TestClientStopNotRunning(t *testing.T) {
	config := DefaultConfig().
		WithResolvers("127.0.0.1:5353").
		WithDomain("example.com")

	client, err := New(config)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	// Stop without starting
	err = client.Stop()
	if err != ErrClientNotRunning {
		t.Errorf("Stop() error = %v, want ErrClientNotRunning", err)
	}
}

func TestClientClose(t *testing.T) {
	config := DefaultConfig().
		WithResolvers("127.0.0.1:5353").
		WithDomain("example.com")

	client, err := New(config)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	// Close is alias for Stop
	err = client.Close()
	if err != ErrClientNotRunning {
		t.Errorf("Close() error = %v, want ErrClientNotRunning", err)
	}
}

func TestClientStatsStructure(t *testing.T) {
	stats := ClientStats{
		ConnectionAttempts: 5,
		ConnectionFailures: 2,
		ConnectionTime:     time.Now(),
		BytesSent:          1000,
		BytesReceived:      2000,
		QueriesSent:        50,
		ResponsesReceived:  45,
		StreamsOpened:      10,
		StreamsClosed:      8,
		Errors:             3,
	}

	if stats.ConnectionAttempts != 5 {
		t.Error("ConnectionAttempts not set correctly")
	}
	if stats.ConnectionFailures != 2 {
		t.Error("ConnectionFailures not set correctly")
	}
	if stats.BytesSent != 1000 {
		t.Error("BytesSent not set correctly")
	}
	if stats.BytesReceived != 2000 {
		t.Error("BytesReceived not set correctly")
	}
	if stats.QueriesSent != 50 {
		t.Error("QueriesSent not set correctly")
	}
	if stats.ResponsesReceived != 45 {
		t.Error("ResponsesReceived not set correctly")
	}
	if stats.StreamsOpened != 10 {
		t.Error("StreamsOpened not set correctly")
	}
	if stats.StreamsClosed != 8 {
		t.Error("StreamsClosed not set correctly")
	}
	if stats.Errors != 3 {
		t.Error("Errors not set correctly")
	}
}

func TestClientConfigCongestionControl(t *testing.T) {
	tests := []struct {
		name string
		cc   CongestionControlAlgorithm
	}{
		{"BBR", CongestionControlBBR},
		{"DCUBIC", CongestionControlDCUBIC},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := DefaultConfig().
				WithResolvers("127.0.0.1:5353").
				WithDomain("example.com").
				WithCongestionControl(tt.cc)

			client, err := New(config)
			if err != nil {
				t.Fatalf("New() error = %v", err)
			}

			if client.quicConfig.CongestionControl != tt.cc {
				t.Errorf("CongestionControl = %v, want %v", client.quicConfig.CongestionControl, tt.cc)
			}
		})
	}
}

func TestClientConfigGSO(t *testing.T) {
	config := DefaultConfig().
		WithResolvers("127.0.0.1:5353").
		WithDomain("example.com").
		WithGSO(true)

	client, err := New(config)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	if !client.quicConfig.EnableGSO {
		t.Error("EnableGSO should be true")
	}
}

func TestClientConfigKeepAlive(t *testing.T) {
	config := DefaultConfig().
		WithResolvers("127.0.0.1:5353").
		WithDomain("example.com").
		WithKeepAlive(500 * time.Millisecond)

	client, err := New(config)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	if client.quicConfig.KeepAlivePeriod != 500*time.Millisecond {
		t.Errorf("KeepAlivePeriod = %v, want 500ms", client.quicConfig.KeepAlivePeriod)
	}
}

func TestClientMultipleResolvers(t *testing.T) {
	config := DefaultConfig().
		WithResolvers("127.0.0.1:5353", "127.0.0.1:5354", "127.0.0.1:5355").
		WithDomain("example.com")

	client, err := New(config)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	cfg := client.Config()
	if len(cfg.Resolvers) != 3 {
		t.Errorf("Resolver count = %d, want 3", len(cfg.Resolvers))
	}
}
