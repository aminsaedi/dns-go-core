package quic

import (
	"math"
	"testing"
	"time"
)

func TestUnlimitedCongestionController(t *testing.T) {
	cc := NewUnlimitedCongestionController()

	t.Run("initial state", func(t *testing.T) {
		// Congestion window should be max
		if cc.GetCongestionWindow() != math.MaxUint64 {
			t.Errorf("GetCongestionWindow() = %d, want %d", cc.GetCongestionWindow(), uint64(math.MaxUint64))
		}

		// Should not be in slow start or recovery
		if cc.InSlowStart() {
			t.Error("InSlowStart() should return false")
		}
		if cc.InRecovery() {
			t.Error("InRecovery() should return false")
		}
	})

	t.Run("packet sent does not affect window", func(t *testing.T) {
		windowBefore := cc.GetCongestionWindow()
		cc.OnPacketSent(time.Now(), 1000, 100, true)
		windowAfter := cc.GetCongestionWindow()

		if windowBefore != windowAfter {
			t.Errorf("Window changed from %d to %d", windowBefore, windowAfter)
		}
	})

	t.Run("packet acked does not affect window", func(t *testing.T) {
		windowBefore := cc.GetCongestionWindow()
		cc.OnPacketAcked(100, 1000, time.Now())
		windowAfter := cc.GetCongestionWindow()

		if windowBefore != windowAfter {
			t.Errorf("Window changed from %d to %d", windowBefore, windowAfter)
		}
	})

	t.Run("packet lost does not affect window", func(t *testing.T) {
		windowBefore := cc.GetCongestionWindow()
		cc.OnPacketLost(100, 1000, time.Now())
		windowAfter := cc.GetCongestionWindow()

		if windowBefore != windowAfter {
			t.Errorf("Window changed from %d to %d", windowBefore, windowAfter)
		}
	})

	t.Run("RTO does not affect window", func(t *testing.T) {
		windowBefore := cc.GetCongestionWindow()
		cc.OnRetransmissionTimeout(true)
		windowAfter := cc.GetCongestionWindow()

		if windowBefore != windowAfter {
			t.Errorf("Window changed from %d to %d", windowBefore, windowAfter)
		}
	})

	t.Run("set max datagram size", func(t *testing.T) {
		cc.SetMaxDatagramSize(1400)
		// Should not panic and window should still be max
		if cc.GetCongestionWindow() != math.MaxUint64 {
			t.Errorf("GetCongestionWindow() = %d, want %d", cc.GetCongestionWindow(), uint64(math.MaxUint64))
		}
	})
}

func TestBBRCongestionController(t *testing.T) {
	cc := NewBBRCongestionController()

	t.Run("initial state", func(t *testing.T) {
		// Initial window should be 10 packets (12000 bytes)
		window := cc.GetCongestionWindow()
		if window != 10*1200 {
			t.Errorf("Initial window = %d, want %d", window, 10*1200)
		}

		// Should start in slow start
		if !cc.InSlowStart() {
			t.Error("Should start in slow start")
		}
		if cc.InRecovery() {
			t.Error("Should not start in recovery")
		}
	})

	t.Run("packet sent updates state", func(t *testing.T) {
		cc := NewBBRCongestionController()
		cc.OnPacketSent(time.Now(), 0, 1000, true)
		// Should not panic
	})

	t.Run("packet acked updates bandwidth", func(t *testing.T) {
		cc := NewBBRCongestionController()
		now := time.Now()
		cc.OnPacketSent(now, 0, 1000, true)

		// Simulate some delay
		time.Sleep(10 * time.Millisecond)

		cc.OnPacketAcked(1000, 0, time.Now())
		// Should not panic and bandwidth should be estimated
	})

	t.Run("packet lost exits slow start", func(t *testing.T) {
		cc := NewBBRCongestionController()

		if !cc.InSlowStart() {
			t.Error("Should start in slow start")
		}

		cc.OnPacketLost(100, 1000, time.Now())

		if cc.InSlowStart() {
			t.Error("Should exit slow start after loss")
		}
	})

	t.Run("RTO reduces window", func(t *testing.T) {
		cc := NewBBRCongestionController()
		windowBefore := cc.GetCongestionWindow()

		cc.OnRetransmissionTimeout(true)

		windowAfter := cc.GetCongestionWindow()
		if windowAfter >= windowBefore {
			t.Errorf("Window should decrease after RTO: %d >= %d", windowAfter, windowBefore)
		}
	})

	t.Run("set max datagram size", func(t *testing.T) {
		cc := NewBBRCongestionController()
		cc.SetMaxDatagramSize(1400)
		// Should not panic
	})

	t.Run("maybe exit slow start", func(t *testing.T) {
		cc := NewBBRCongestionController()

		// Add some bandwidth samples that show no growth
		now := time.Now()
		for i := 0; i < 5; i++ {
			cc.OnPacketSent(now, 0, 1000, true)
			cc.OnPacketAcked(1000, 0, now.Add(time.Duration(i)*10*time.Millisecond))
		}

		cc.MaybeExitSlowStart()
		// Should not panic
	})
}

func TestDCUBICCongestionController(t *testing.T) {
	cc := NewDCUBICCongestionController()

	t.Run("initial state", func(t *testing.T) {
		// Initial window should be 10 packets (12000 bytes)
		window := cc.GetCongestionWindow()
		if window != 10*1200 {
			t.Errorf("Initial window = %d, want %d", window, 10*1200)
		}

		// Should start in slow start
		if !cc.InSlowStart() {
			t.Error("Should start in slow start")
		}
		if cc.InRecovery() {
			t.Error("Should not start in recovery")
		}
	})

	t.Run("slow start increases window", func(t *testing.T) {
		cc := NewDCUBICCongestionController()
		windowBefore := cc.GetCongestionWindow()

		cc.OnPacketAcked(1200, 1200, time.Now())

		windowAfter := cc.GetCongestionWindow()
		if windowAfter <= windowBefore {
			t.Errorf("Window should increase in slow start: %d <= %d", windowAfter, windowBefore)
		}
	})

	t.Run("packet loss reduces window", func(t *testing.T) {
		cc := NewDCUBICCongestionController()

		// Increase window first
		for i := 0; i < 10; i++ {
			cc.OnPacketAcked(1200, 1200, time.Now())
		}

		windowBefore := cc.GetCongestionWindow()
		cc.OnPacketLost(1200, windowBefore, time.Now())
		windowAfter := cc.GetCongestionWindow()

		if windowAfter >= windowBefore {
			t.Errorf("Window should decrease after loss: %d >= %d", windowAfter, windowBefore)
		}
	})

	t.Run("packet loss exits slow start", func(t *testing.T) {
		cc := NewDCUBICCongestionController()

		if !cc.InSlowStart() {
			t.Error("Should start in slow start")
		}

		cc.OnPacketLost(100, 1000, time.Now())

		if cc.InSlowStart() {
			t.Error("Should exit slow start after loss")
		}
	})

	t.Run("RTO reduces window to minimum", func(t *testing.T) {
		cc := NewDCUBICCongestionController()

		// Increase window first
		for i := 0; i < 10; i++ {
			cc.OnPacketAcked(1200, 1200, time.Now())
		}

		cc.OnRetransmissionTimeout(true)

		windowAfter := cc.GetCongestionWindow()
		// Should be 2 * MTU
		if windowAfter != 2*1200 {
			t.Errorf("Window after RTO = %d, want %d", windowAfter, 2*1200)
		}
	})

	t.Run("beta parameter", func(t *testing.T) {
		cc := NewDCUBICCongestionController()
		// DCUBIC uses beta = 0.7 (more aggressive than standard CUBIC)
		// After loss, window should be reduced to 70% of previous

		// Set up a known window
		for i := 0; i < 20; i++ {
			cc.OnPacketAcked(1200, 1200, time.Now())
		}

		windowBefore := cc.GetCongestionWindow()
		cc.OnPacketLost(1200, windowBefore, time.Now())
		windowAfter := cc.GetCongestionWindow()

		expected := uint64(float64(windowBefore) * 0.7)
		// Allow some tolerance
		if windowAfter < expected-1200 || windowAfter > expected+1200 {
			t.Errorf("Window after loss = %d, expected ~%d (70%% of %d)", windowAfter, expected, windowBefore)
		}
	})

	t.Run("maybe exit slow start", func(t *testing.T) {
		cc := NewDCUBICCongestionController()

		// Set ssthresh to a low value
		cc.mu.Lock()
		cc.ssthresh = 5000
		cc.mu.Unlock()

		// Increase window past ssthresh
		for i := 0; i < 10; i++ {
			cc.OnPacketAcked(1200, 1200, time.Now())
		}

		cc.MaybeExitSlowStart()

		if cc.InSlowStart() {
			t.Error("Should exit slow start when window >= ssthresh")
		}
	})
}

func TestNewCongestionController(t *testing.T) {
	tests := []struct {
		algorithm CongestionControlAlgorithm
		wantType  string
	}{
		{CongestionControlBBR, "*quic.BBRCongestionController"},
		{CongestionControlDCUBIC, "*quic.DCUBICCongestionController"},
		{CongestionControlUnlimited, "*quic.UnlimitedCongestionController"},
		{"unknown", "*quic.BBRCongestionController"}, // Default to BBR
	}

	for _, tt := range tests {
		t.Run(string(tt.algorithm), func(t *testing.T) {
			cc := NewCongestionController(tt.algorithm)
			if cc == nil {
				t.Fatal("NewCongestionController returned nil")
			}

			// Verify the controller works
			cc.OnPacketSent(time.Now(), 0, 100, true)
			_ = cc.GetCongestionWindow()
			_ = cc.InSlowStart()
			_ = cc.InRecovery()
		})
	}
}

func TestCongestionControllerConcurrency(t *testing.T) {
	algorithms := []CongestionControlAlgorithm{
		CongestionControlBBR,
		CongestionControlDCUBIC,
		CongestionControlUnlimited,
	}

	for _, alg := range algorithms {
		t.Run(string(alg), func(t *testing.T) {
			cc := NewCongestionController(alg)

			done := make(chan struct{})
			for i := 0; i < 10; i++ {
				go func() {
					for j := 0; j < 100; j++ {
						now := time.Now()
						cc.OnPacketSent(now, 1000, 100, true)
						cc.OnPacketAcked(100, 1000, now)
						cc.OnPacketLost(50, 500, now)
						_ = cc.GetCongestionWindow()
						_ = cc.InSlowStart()
						_ = cc.InRecovery()
						cc.MaybeExitSlowStart()
					}
					done <- struct{}{}
				}()
			}

			// Wait for all goroutines
			for i := 0; i < 10; i++ {
				<-done
			}
		})
	}
}

func BenchmarkUnlimitedCongestionController(b *testing.B) {
	cc := NewUnlimitedCongestionController()
	now := time.Now()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cc.OnPacketSent(now, 1000, 100, true)
		cc.OnPacketAcked(100, 1000, now)
		_ = cc.GetCongestionWindow()
	}
}

func BenchmarkBBRCongestionController(b *testing.B) {
	cc := NewBBRCongestionController()
	now := time.Now()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cc.OnPacketSent(now, 1000, 100, true)
		cc.OnPacketAcked(100, 1000, now)
		_ = cc.GetCongestionWindow()
	}
}

func BenchmarkDCUBICCongestionController(b *testing.B) {
	cc := NewDCUBICCongestionController()
	now := time.Now()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cc.OnPacketSent(now, 1000, 100, true)
		cc.OnPacketAcked(100, 1000, now)
		_ = cc.GetCongestionWindow()
	}
}
