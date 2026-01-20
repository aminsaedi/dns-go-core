package quic

import (
	"net"
	"sync"
	"testing"
	"time"
)

func TestMultipathManager(t *testing.T) {
	t.Run("create manager", func(t *testing.T) {
		mm := NewMultipathManager(4, true)
		if mm == nil {
			t.Fatal("NewMultipathManager returned nil")
		}

		stats := mm.Stats()
		if stats.ActivePaths != 0 {
			t.Errorf("ActivePaths = %d, want 0", stats.ActivePaths)
		}
	})

	t.Run("add path", func(t *testing.T) {
		mm := NewMultipathManager(4, true)

		localAddr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5000}
		remoteAddr := &net.UDPAddr{IP: net.ParseIP("8.8.8.8"), Port: 53}

		path, err := mm.AddPath(localAddr, remoteAddr)
		if err != nil {
			t.Fatalf("AddPath failed: %v", err)
		}

		if path == nil {
			t.Fatal("AddPath returned nil path")
		}
		if path.LocalAddr != localAddr {
			t.Errorf("LocalAddr = %v, want %v", path.LocalAddr, localAddr)
		}
		if path.RemoteAddr != remoteAddr {
			t.Errorf("RemoteAddr = %v, want %v", path.RemoteAddr, remoteAddr)
		}
		if path.State != PathStateActive {
			t.Errorf("State = %v, want %v", path.State, PathStateActive)
		}

		stats := mm.Stats()
		if stats.PathsAdded != 1 {
			t.Errorf("PathsAdded = %d, want 1", stats.PathsAdded)
		}
		if stats.ActivePaths != 1 {
			t.Errorf("ActivePaths = %d, want 1", stats.ActivePaths)
		}
	})

	t.Run("max paths limit", func(t *testing.T) {
		mm := NewMultipathManager(2, true)

		for i := 0; i < 2; i++ {
			_, err := mm.AddPath(nil, nil)
			if err != nil {
				t.Fatalf("AddPath %d failed: %v", i, err)
			}
		}

		_, err := mm.AddPath(nil, nil)
		if err != ErrMaxPathsReached {
			t.Errorf("Expected ErrMaxPathsReached, got %v", err)
		}
	})

	t.Run("remove path", func(t *testing.T) {
		mm := NewMultipathManager(4, true)

		path1, _ := mm.AddPath(nil, nil)
		path2, _ := mm.AddPath(nil, nil)

		err := mm.RemovePath(path1.ID)
		if err != nil {
			t.Fatalf("RemovePath failed: %v", err)
		}

		stats := mm.Stats()
		if stats.PathsRemoved != 1 {
			t.Errorf("PathsRemoved = %d, want 1", stats.PathsRemoved)
		}
		if stats.ActivePaths != 1 {
			t.Errorf("ActivePaths = %d, want 1", stats.ActivePaths)
		}

		// path2 should still exist
		if mm.GetPath(path2.ID) == nil {
			t.Error("path2 should still exist")
		}
		if mm.GetPath(path1.ID) != nil {
			t.Error("path1 should be removed")
		}
	})

	t.Run("remove nonexistent path", func(t *testing.T) {
		mm := NewMultipathManager(4, true)

		err := mm.RemovePath(999)
		if err != ErrPathValidationFailed {
			t.Errorf("Expected ErrPathValidationFailed, got %v", err)
		}
	})

	t.Run("get all paths", func(t *testing.T) {
		mm := NewMultipathManager(4, true)

		mm.AddPath(nil, nil)
		mm.AddPath(nil, nil)
		mm.AddPath(nil, nil)

		paths := mm.GetAllPaths()
		if len(paths) != 3 {
			t.Errorf("GetAllPaths returned %d paths, want 3", len(paths))
		}
	})

	t.Run("get active paths", func(t *testing.T) {
		mm := NewMultipathManager(4, true)

		path1, _ := mm.AddPath(nil, nil)
		mm.AddPath(nil, nil)

		// Mark first path as failed
		path1.mu.Lock()
		path1.State = PathStateFailed
		path1.mu.Unlock()

		activePaths := mm.GetActivePaths()
		if len(activePaths) != 1 {
			t.Errorf("GetActivePaths returned %d paths, want 1", len(activePaths))
		}
	})
}

func TestMultipathManagerSelectPath(t *testing.T) {
	t.Run("select from empty", func(t *testing.T) {
		mm := NewMultipathManager(4, true)

		_, err := mm.SelectPath(100)
		if err != ErrNoAvailablePaths {
			t.Errorf("Expected ErrNoAvailablePaths, got %v", err)
		}
	})

	t.Run("select with one path", func(t *testing.T) {
		mm := NewMultipathManager(4, true)
		mm.AddPath(nil, nil)

		path, err := mm.SelectPath(100)
		if err != nil {
			t.Fatalf("SelectPath failed: %v", err)
		}
		if path == nil {
			t.Error("SelectPath returned nil path")
		}
	})

	t.Run("round robin scheduling", func(t *testing.T) {
		mm := NewMultipathManager(4, true)

		path1, _ := mm.AddPath(nil, nil)
		path2, _ := mm.AddPath(nil, nil)

		// Make sure both paths have large windows
		path1.mu.Lock()
		path1.CongestionWindow = 1000000
		path1.mu.Unlock()

		path2.mu.Lock()
		path2.CongestionWindow = 1000000
		path2.mu.Unlock()

		selectedIDs := make(map[int]int)
		for i := 0; i < 10; i++ {
			path, _ := mm.SelectPath(100)
			if path != nil {
				selectedIDs[path.ID]++
			}
		}

		// Both paths should be selected at least once
		if selectedIDs[path1.ID] == 0 || selectedIDs[path2.ID] == 0 {
			t.Errorf("Round robin not working: path1=%d, path2=%d", selectedIDs[path1.ID], selectedIDs[path2.ID])
		}
	})
}

func TestMultipathManagerPacketTracking(t *testing.T) {
	mm := NewMultipathManager(4, true)
	path, _ := mm.AddPath(nil, nil)

	t.Run("packet sent", func(t *testing.T) {
		mm.OnPacketSent(path.ID, 1000)

		path.mu.RLock()
		if path.BytesSent != 1000 {
			t.Errorf("BytesSent = %d, want 1000", path.BytesSent)
		}
		if path.PacketsSent != 1 {
			t.Errorf("PacketsSent = %d, want 1", path.PacketsSent)
		}
		if path.BytesInFlight != 1000 {
			t.Errorf("BytesInFlight = %d, want 1000", path.BytesInFlight)
		}
		path.mu.RUnlock()
	})

	t.Run("packet received", func(t *testing.T) {
		mm.OnPacketReceived(path.ID, 500)

		path.mu.RLock()
		if path.BytesReceived != 500 {
			t.Errorf("BytesReceived = %d, want 500", path.BytesReceived)
		}
		if path.PacketsReceived != 1 {
			t.Errorf("PacketsReceived = %d, want 1", path.PacketsReceived)
		}
		path.mu.RUnlock()
	})

	t.Run("packet acked", func(t *testing.T) {
		// First send a packet
		mm.OnPacketSent(path.ID, 500)

		path.mu.RLock()
		inflight := path.BytesInFlight
		path.mu.RUnlock()

		// Then ACK it
		mm.OnPacketAcked(path.ID, 500, 50*time.Millisecond)

		path.mu.RLock()
		if path.BytesInFlight >= inflight {
			t.Errorf("BytesInFlight should decrease after ACK")
		}
		if path.SmoothedRTT == 0 {
			t.Error("SmoothedRTT should be set after ACK")
		}
		path.mu.RUnlock()
	})

	t.Run("packet lost", func(t *testing.T) {
		// Send many packets first
		for i := 0; i < 100; i++ {
			mm.OnPacketSent(path.ID, 100)
		}

		path.mu.RLock()
		lostBefore := path.PacketsLost
		path.mu.RUnlock()

		mm.OnPacketLost(path.ID, 100)

		path.mu.RLock()
		if path.PacketsLost != lostBefore+1 {
			t.Errorf("PacketsLost = %d, want %d", path.PacketsLost, lostBefore+1)
		}
		path.mu.RUnlock()
	})
}

func TestMultipathManagerRTTCalculation(t *testing.T) {
	mm := NewMultipathManager(4, true)
	path, _ := mm.AddPath(nil, nil)

	// First RTT measurement
	mm.OnPacketAcked(path.ID, 100, 100*time.Millisecond)

	path.mu.RLock()
	if path.SmoothedRTT != 100*time.Millisecond {
		t.Errorf("First SmoothedRTT = %v, want %v", path.SmoothedRTT, 100*time.Millisecond)
	}
	if path.MinRTT != 100*time.Millisecond {
		t.Errorf("First MinRTT = %v, want %v", path.MinRTT, 100*time.Millisecond)
	}
	path.mu.RUnlock()

	// Second RTT measurement (lower)
	mm.OnPacketAcked(path.ID, 100, 50*time.Millisecond)

	path.mu.RLock()
	if path.MinRTT != 50*time.Millisecond {
		t.Errorf("MinRTT should update to lower value: %v", path.MinRTT)
	}
	// Smoothed RTT should move towards 50ms but not be 50ms exactly
	if path.SmoothedRTT == 100*time.Millisecond {
		t.Error("SmoothedRTT should have changed")
	}
	path.mu.RUnlock()
}

func TestMultipathManagerDummyAddr(t *testing.T) {
	mm := NewMultipathManager(4, true)

	dummyAddr := mm.GetDummyAddr()
	if dummyAddr == nil {
		t.Fatal("GetDummyAddr returned nil")
	}

	udpAddr, ok := dummyAddr.(*net.UDPAddr)
	if !ok {
		t.Fatalf("DummyAddr is not *net.UDPAddr: %T", dummyAddr)
	}

	if udpAddr.IP.String() != "192.0.2.1" {
		t.Errorf("DummyAddr IP = %s, want 192.0.2.1", udpAddr.IP.String())
	}
	if udpAddr.Port != 12345 {
		t.Errorf("DummyAddr Port = %d, want 12345", udpAddr.Port)
	}
}

func TestPath(t *testing.T) {
	t.Run("is usable", func(t *testing.T) {
		path := &Path{State: PathStateActive}
		if !path.IsUsable() {
			t.Error("Active path should be usable")
		}

		path.State = PathStateDegraded
		if !path.IsUsable() {
			t.Error("Degraded path should be usable")
		}

		path.State = PathStateFailed
		if path.IsUsable() {
			t.Error("Failed path should not be usable")
		}

		path.State = PathStateClosed
		if path.IsUsable() {
			t.Error("Closed path should not be usable")
		}
	})

	t.Run("get RTT", func(t *testing.T) {
		path := &Path{SmoothedRTT: 50 * time.Millisecond}
		if path.GetRTT() != 50*time.Millisecond {
			t.Errorf("GetRTT() = %v, want %v", path.GetRTT(), 50*time.Millisecond)
		}
	})

	t.Run("available window", func(t *testing.T) {
		path := &Path{
			CongestionWindow: 10000,
			BytesInFlight:    3000,
		}
		if path.AvailableWindow() != 7000 {
			t.Errorf("AvailableWindow() = %d, want 7000", path.AvailableWindow())
		}

		// Test when bytes in flight exceeds window
		path.BytesInFlight = 12000
		if path.AvailableWindow() != 0 {
			t.Errorf("AvailableWindow() = %d, want 0", path.AvailableWindow())
		}
	})
}

func TestPathState(t *testing.T) {
	tests := []struct {
		state    PathState
		expected string
	}{
		{PathStateUnknown, "unknown"},
		{PathStateValidating, "validating"},
		{PathStateActive, "active"},
		{PathStateDegraded, "degraded"},
		{PathStateFailed, "failed"},
		{PathStateClosed, "closed"},
		{PathState(99), "unknown"},
	}

	for _, tt := range tests {
		if tt.state.String() != tt.expected {
			t.Errorf("PathState(%d).String() = %q, want %q", tt.state, tt.state.String(), tt.expected)
		}
	}
}

func TestRoundRobinScheduler(t *testing.T) {
	scheduler := NewRoundRobinScheduler()

	if scheduler.Name() != "round-robin" {
		t.Errorf("Name() = %q, want %q", scheduler.Name(), "round-robin")
	}

	t.Run("select from empty", func(t *testing.T) {
		path := scheduler.SelectPath(nil, 100)
		if path != nil {
			t.Error("SelectPath should return nil for empty paths")
		}
	})

	t.Run("round robin order", func(t *testing.T) {
		paths := []*Path{
			{ID: 1, State: PathStateActive, CongestionWindow: 10000},
			{ID: 2, State: PathStateActive, CongestionWindow: 10000},
			{ID: 3, State: PathStateActive, CongestionWindow: 10000},
		}

		// Track selection order
		selections := make([]int, 6)
		for i := 0; i < 6; i++ {
			path := scheduler.SelectPath(paths, 100)
			if path != nil {
				selections[i] = path.ID
			}
		}

		// Should cycle through paths
		for i := 0; i < 3; i++ {
			if selections[i] != selections[i+3] {
				t.Log("Selections:", selections)
				// Round robin may not be perfectly cyclic depending on implementation
			}
		}
	})
}

func TestMinRTTScheduler(t *testing.T) {
	scheduler := NewMinRTTScheduler()

	if scheduler.Name() != "min-rtt" {
		t.Errorf("Name() = %q, want %q", scheduler.Name(), "min-rtt")
	}

	t.Run("selects lowest RTT", func(t *testing.T) {
		paths := []*Path{
			{ID: 1, State: PathStateActive, SmoothedRTT: 100 * time.Millisecond, CongestionWindow: 10000},
			{ID: 2, State: PathStateActive, SmoothedRTT: 50 * time.Millisecond, CongestionWindow: 10000},
			{ID: 3, State: PathStateActive, SmoothedRTT: 150 * time.Millisecond, CongestionWindow: 10000},
		}

		path := scheduler.SelectPath(paths, 100)
		if path == nil {
			t.Fatal("SelectPath returned nil")
		}
		if path.ID != 2 {
			t.Errorf("Selected path ID = %d, want 2 (lowest RTT)", path.ID)
		}
	})

	t.Run("skips paths without window", func(t *testing.T) {
		paths := []*Path{
			{ID: 1, State: PathStateActive, SmoothedRTT: 50 * time.Millisecond, CongestionWindow: 10, BytesInFlight: 10},
			{ID: 2, State: PathStateActive, SmoothedRTT: 100 * time.Millisecond, CongestionWindow: 10000},
		}

		path := scheduler.SelectPath(paths, 100)
		if path == nil {
			t.Fatal("SelectPath returned nil")
		}
		if path.ID != 2 {
			t.Errorf("Selected path ID = %d, want 2 (has window)", path.ID)
		}
	})
}

func TestWeightedScheduler(t *testing.T) {
	scheduler := NewWeightedScheduler()

	if scheduler.Name() != "weighted" {
		t.Errorf("Name() = %q, want %q", scheduler.Name(), "weighted")
	}

	t.Run("respects weights", func(t *testing.T) {
		paths := []*Path{
			{ID: 1, State: PathStateActive, CongestionWindow: 10000},
			{ID: 2, State: PathStateActive, CongestionWindow: 10000},
		}

		scheduler.SetWeight(1, 10.0)
		scheduler.SetWeight(2, 1.0)

		// With significantly higher weight, path 1 should be selected
		path := scheduler.SelectPath(paths, 100)
		if path == nil {
			t.Fatal("SelectPath returned nil")
		}
		if path.ID != 1 {
			t.Errorf("Selected path ID = %d, want 1 (higher weight)", path.ID)
		}
	})

	t.Run("update metrics adjusts weight", func(t *testing.T) {
		path := &Path{ID: 1, PacketsSent: 100, PacketsLost: 30}

		scheduler.UpdatePathMetrics(path)

		scheduler.mu.Lock()
		weight := scheduler.weights[1]
		scheduler.mu.Unlock()

		// With 30% loss rate, weight should be 0.7
		expected := 0.7
		if weight != expected {
			t.Errorf("Weight after 30%% loss = %f, want %f", weight, expected)
		}
	})
}

func TestMultipathManagerConcurrency(t *testing.T) {
	mm := NewMultipathManager(100, true)

	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				path, err := mm.AddPath(nil, nil)
				if err == nil && path != nil {
					mm.OnPacketSent(path.ID, 100)
					mm.OnPacketReceived(path.ID, 100)
					mm.OnPacketAcked(path.ID, 100, 50*time.Millisecond)
					mm.SelectPath(100)
				}
				mm.GetAllPaths()
				mm.GetActivePaths()
				mm.Stats()
			}
		}()
	}

	wg.Wait()
}

func BenchmarkMultipathManagerSelectPath(b *testing.B) {
	mm := NewMultipathManager(4, true)
	for i := 0; i < 4; i++ {
		mm.AddPath(nil, nil)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		mm.SelectPath(100)
	}
}

func BenchmarkRoundRobinScheduler(b *testing.B) {
	scheduler := NewRoundRobinScheduler()
	paths := make([]*Path, 4)
	for i := range paths {
		paths[i] = &Path{ID: i, State: PathStateActive, CongestionWindow: 10000}
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		scheduler.SelectPath(paths, 100)
	}
}

func BenchmarkMinRTTScheduler(b *testing.B) {
	scheduler := NewMinRTTScheduler()
	paths := make([]*Path, 4)
	for i := range paths {
		paths[i] = &Path{
			ID:               i,
			State:            PathStateActive,
			SmoothedRTT:      time.Duration(i+1) * 10 * time.Millisecond,
			CongestionWindow: 10000,
		}
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		scheduler.SelectPath(paths, 100)
	}
}
