package quic

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"
)

func TestNewClient(t *testing.T) {
	t.Run("default config", func(t *testing.T) {
		client, err := NewClient(nil)
		if err != nil {
			t.Fatalf("NewClient(nil) failed: %v", err)
		}
		if client == nil {
			t.Fatal("NewClient(nil) returned nil client")
		}
		if client.State() != "initial" {
			t.Errorf("Initial state = %q, want %q", client.State(), "initial")
		}
	})

	t.Run("custom config", func(t *testing.T) {
		config := DefaultClientConfig()
		config.MaxPaths = 8
		config.CongestionControl = CongestionControlDCUBIC

		client, err := NewClient(config)
		if err != nil {
			t.Fatalf("NewClient(config) failed: %v", err)
		}
		if client == nil {
			t.Fatal("NewClient(config) returned nil client")
		}
	})

	t.Run("invalid config", func(t *testing.T) {
		config := &Config{
			ALPN: "", // Invalid
		}
		_, err := NewClient(config)
		if err == nil {
			t.Error("NewClient should fail with invalid config")
		}
	})
}

func TestClientConnect(t *testing.T) {
	t.Run("basic connect", func(t *testing.T) {
		client, _ := NewClient(nil)
		resolverAddr := &net.UDPAddr{IP: net.ParseIP("8.8.8.8"), Port: 53}

		ctx := context.Background()
		err := client.Connect(ctx, resolverAddr)
		if err != nil {
			t.Fatalf("Connect failed: %v", err)
		}

		if client.State() != "connected" {
			t.Errorf("State after connect = %q, want %q", client.State(), "connected")
		}

		// Cleanup
		client.Close()
	})

	t.Run("connect with multiple paths", func(t *testing.T) {
		client, _ := NewClient(nil)
		resolvers := []net.Addr{
			&net.UDPAddr{IP: net.ParseIP("8.8.8.8"), Port: 53},
			&net.UDPAddr{IP: net.ParseIP("1.1.1.1"), Port: 53},
			&net.UDPAddr{IP: net.ParseIP("9.9.9.9"), Port: 53},
		}

		ctx := context.Background()
		err := client.ConnectWithMultiplePaths(ctx, resolvers)
		if err != nil {
			t.Fatalf("ConnectWithMultiplePaths failed: %v", err)
		}

		paths := client.GetPaths()
		if len(paths) != 3 {
			t.Errorf("Number of paths = %d, want 3", len(paths))
		}

		// Cleanup
		client.Close()
	})

	t.Run("connect with empty resolvers", func(t *testing.T) {
		client, _ := NewClient(nil)

		ctx := context.Background()
		err := client.ConnectWithMultiplePaths(ctx, nil)
		if err != ErrNoAvailablePaths {
			t.Errorf("Expected ErrNoAvailablePaths, got %v", err)
		}
	})
}

func TestClientPathManagement(t *testing.T) {
	client, _ := NewClient(nil)
	resolverAddr := &net.UDPAddr{IP: net.ParseIP("8.8.8.8"), Port: 53}

	ctx := context.Background()
	_ = client.Connect(ctx, resolverAddr)

	t.Run("get paths", func(t *testing.T) {
		paths := client.GetPaths()
		if len(paths) != 1 {
			t.Errorf("Number of paths = %d, want 1", len(paths))
		}
	})

	t.Run("select path", func(t *testing.T) {
		path, err := client.SelectPath()
		if err != nil {
			t.Fatalf("SelectPath failed: %v", err)
		}
		if path == nil {
			t.Error("SelectPath returned nil")
		}
	})

	t.Run("update path RTT", func(t *testing.T) {
		paths := client.GetPaths()
		if len(paths) > 0 {
			client.UpdatePathRTT(paths[0].ID, 50*time.Millisecond)
			// Should not panic
		}
	})

	t.Run("remove path", func(t *testing.T) {
		paths := client.GetPaths()
		if len(paths) > 0 {
			// Should fail because it's the last path
			err := client.RemovePath(paths[0].ID)
			if err != ErrNoAvailablePaths {
				t.Logf("RemovePath returned: %v", err)
			}
		}
	})

	client.Close()
}

func TestClientSendReceive(t *testing.T) {
	client, _ := NewClient(nil)
	resolverAddr := &net.UDPAddr{IP: net.ParseIP("8.8.8.8"), Port: 53}

	ctx := context.Background()
	_ = client.Connect(ctx, resolverAddr)

	t.Run("send data", func(t *testing.T) {
		err := client.Send([]byte("test data"))
		if err != nil {
			t.Fatalf("Send failed: %v", err)
		}

		stats := client.Stats()
		if stats.BytesSent != 9 {
			t.Errorf("BytesSent = %d, want 9", stats.BytesSent)
		}
		if stats.PacketsSent != 1 {
			t.Errorf("PacketsSent = %d, want 1", stats.PacketsSent)
		}
	})

	t.Run("send poll", func(t *testing.T) {
		err := client.SendPoll()
		if err != nil {
			t.Fatalf("SendPoll failed: %v", err)
		}

		stats := client.Stats()
		if stats.PacketsSent != 2 { // Including the poll
			t.Errorf("PacketsSent = %d, want 2", stats.PacketsSent)
		}
	})

	t.Run("receive with timeout", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
		defer cancel()

		_, err := client.Receive(ctx)
		if err != context.DeadlineExceeded {
			t.Errorf("Expected context.DeadlineExceeded, got %v", err)
		}
	})

	t.Run("deliver packet", func(t *testing.T) {
		paths := client.GetPaths()
		pathID := 0
		if len(paths) > 0 {
			pathID = paths[0].ID
		}

		// Deliver in a goroutine
		go func() {
			time.Sleep(10 * time.Millisecond)
			client.DeliverPacket([]byte("response"), pathID)
		}()

		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()

		data, err := client.Receive(ctx)
		if err != nil {
			t.Fatalf("Receive failed: %v", err)
		}
		if string(data) != "response" {
			t.Errorf("Received data = %q, want %q", string(data), "response")
		}
	})

	client.Close()
}

func TestClientClose(t *testing.T) {
	client, _ := NewClient(nil)
	resolverAddr := &net.UDPAddr{IP: net.ParseIP("8.8.8.8"), Port: 53}

	ctx := context.Background()
	_ = client.Connect(ctx, resolverAddr)

	t.Run("close", func(t *testing.T) {
		err := client.Close()
		if err != nil {
			t.Fatalf("Close failed: %v", err)
		}

		if client.State() != "closed" {
			t.Errorf("State after close = %q, want %q", client.State(), "closed")
		}
	})

	t.Run("double close", func(t *testing.T) {
		err := client.Close()
		if err != nil {
			t.Fatalf("Second close failed: %v", err)
		}
	})

	t.Run("operations after close", func(t *testing.T) {
		err := client.Send([]byte("test"))
		if err != ErrConnectionClosed {
			t.Errorf("Send after close should return ErrConnectionClosed, got %v", err)
		}

		err = client.SendPoll()
		if err != ErrConnectionClosed {
			t.Errorf("SendPoll after close should return ErrConnectionClosed, got %v", err)
		}
	})
}

func TestClientCongestionControl(t *testing.T) {
	t.Run("BBR client", func(t *testing.T) {
		config := DefaultClientConfig()
		config.CongestionControl = CongestionControlBBR
		client, _ := NewClient(config)

		cwnd := client.GetCongestionWindow()
		if cwnd == 0 {
			t.Error("Congestion window should not be 0")
		}

		if !client.InSlowStart() {
			t.Error("BBR should start in slow start")
		}
	})

	t.Run("DCUBIC client", func(t *testing.T) {
		config := DefaultClientConfig()
		config.CongestionControl = CongestionControlDCUBIC
		client, _ := NewClient(config)

		cwnd := client.GetCongestionWindow()
		if cwnd == 0 {
			t.Error("Congestion window should not be 0")
		}
	})
}

func TestClientStats(t *testing.T) {
	client, _ := NewClient(nil)
	resolverAddr := &net.UDPAddr{IP: net.ParseIP("8.8.8.8"), Port: 53}

	ctx := context.Background()
	_ = client.Connect(ctx, resolverAddr)

	// Perform some operations
	client.Send([]byte("test1"))
	client.Send([]byte("test2"))
	client.SendPoll()

	stats := client.Stats()

	if stats.BytesSent != 10 { // 5 + 5
		t.Errorf("BytesSent = %d, want 10", stats.BytesSent)
	}
	if stats.PacketsSent != 3 {
		t.Errorf("PacketsSent = %d, want 3", stats.PacketsSent)
	}
	if stats.ConnectedAt.IsZero() {
		t.Error("ConnectedAt should be set")
	}
	if stats.LastActivityAt.IsZero() {
		t.Error("LastActivityAt should be set")
	}

	client.Close()
}

func TestClientWaitForConnection(t *testing.T) {
	client, _ := NewClient(nil)

	t.Run("wait when already connected", func(t *testing.T) {
		resolverAddr := &net.UDPAddr{IP: net.ParseIP("8.8.8.8"), Port: 53}
		_ = client.Connect(context.Background(), resolverAddr)

		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()

		err := client.WaitForConnection(ctx)
		if err != nil {
			t.Fatalf("WaitForConnection failed: %v", err)
		}
	})

	client.Close()

	t.Run("wait when closed", func(t *testing.T) {
		client2, _ := NewClient(nil)
		client2.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()

		err := client2.WaitForConnection(ctx)
		if err != ErrConnectionClosed {
			t.Errorf("Expected ErrConnectionClosed, got %v", err)
		}
	})
}

func TestClientCallbacks(t *testing.T) {
	client, _ := NewClient(nil)

	callbacks := &Callbacks{}
	client.SetCallbacks(callbacks)

	// Should not panic
	resolverAddr := &net.UDPAddr{IP: net.ParseIP("8.8.8.8"), Port: 53}
	_ = client.Connect(context.Background(), resolverAddr)
	client.Close()
}

func TestClientConcurrency(t *testing.T) {
	client, _ := NewClient(nil)
	resolverAddr := &net.UDPAddr{IP: net.ParseIP("8.8.8.8"), Port: 53}
	_ = client.Connect(context.Background(), resolverAddr)

	var wg sync.WaitGroup

	// Concurrent sends
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				_ = client.Send([]byte("test"))
				_ = client.SendPoll()
				_ = client.Stats()
				_ = client.State()
				_ = client.GetPaths()
				_, _ = client.SelectPath()
			}
		}()
	}

	// Concurrent receives with timeout
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 1*time.Millisecond)
			defer cancel()
			client.Receive(ctx)
		}()
	}

	wg.Wait()
	client.Close()
}

func BenchmarkClientSend(b *testing.B) {
	client, _ := NewClient(nil)
	resolverAddr := &net.UDPAddr{IP: net.ParseIP("8.8.8.8"), Port: 53}
	_ = client.Connect(context.Background(), resolverAddr)

	data := []byte("benchmark test data")

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		client.Send(data)
	}

	b.StopTimer()
	client.Close()
}

func BenchmarkClientStats(b *testing.B) {
	client, _ := NewClient(nil)
	resolverAddr := &net.UDPAddr{IP: net.ParseIP("8.8.8.8"), Port: 53}
	_ = client.Connect(context.Background(), resolverAddr)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = client.Stats()
	}

	b.StopTimer()
	client.Close()
}
