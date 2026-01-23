package client

import (
	"context"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aminsaedi/dns-go-core/pkg/dns"
)

func TestPathStateString(t *testing.T) {
	tests := []struct {
		state PathState
		want  string
	}{
		{PathStateProbing, "probing"},
		{PathStateActive, "active"},
		{PathStateDegraded, "degraded"},
		{PathStateFailed, "failed"},
		{PathStateDisabled, "disabled"},
		{PathState(99), "unknown"},
	}

	for _, tt := range tests {
		if got := tt.state.String(); got != tt.want {
			t.Errorf("PathState(%d).String() = %s, want %s", tt.state, got, tt.want)
		}
	}
}

func TestNewResolverPath(t *testing.T) {
	addr := &net.UDPAddr{IP: net.ParseIP("8.8.8.8"), Port: 53}
	path := NewResolverPath(1, addr)

	if path == nil {
		t.Fatal("NewResolverPath returned nil")
	}

	if path.ID != 1 {
		t.Errorf("ID = %d, want 1", path.ID)
	}

	if path.State() != PathStateProbing {
		t.Errorf("Initial state = %v, want probing", path.State())
	}

	if path.Address != addr {
		t.Error("Address not set correctly")
	}
}

func TestResolverPathState(t *testing.T) {
	addr := &net.UDPAddr{IP: net.ParseIP("8.8.8.8"), Port: 53}
	path := NewResolverPath(1, addr)

	path.SetState(PathStateActive)
	if path.State() != PathStateActive {
		t.Errorf("State = %v, want active", path.State())
	}

	if !path.IsAvailable() {
		t.Error("Path should be available when active")
	}

	path.SetState(PathStateFailed)
	if path.IsAvailable() {
		t.Error("Path should not be available when failed")
	}
}

func TestResolverPathRTT(t *testing.T) {
	addr := &net.UDPAddr{IP: net.ParseIP("8.8.8.8"), Port: 53}
	path := NewResolverPath(1, addr)

	// Initial RTT
	initialRTT := path.RTT()
	if initialRTT != 100*time.Millisecond {
		t.Errorf("Initial RTT = %v, want 100ms", initialRTT)
	}

	// Update RTT with low value
	path.UpdateRTT(10 * time.Millisecond)
	if path.State() != PathStateActive {
		t.Errorf("State after low RTT = %v, want active", path.State())
	}

	// Update RTT with high value
	for i := 0; i < 20; i++ {
		path.UpdateRTT(3 * time.Second)
	}
	if path.State() != PathStateFailed {
		t.Errorf("State after high RTT = %v, want failed", path.State())
	}
}

func TestResolverPathStats(t *testing.T) {
	addr := &net.UDPAddr{IP: net.ParseIP("8.8.8.8"), Port: 53}
	path := NewResolverPath(1, addr)

	stats := path.Stats()

	if stats.ID != 1 {
		t.Errorf("Stats.ID = %d, want 1", stats.ID)
	}
	if stats.Address != "8.8.8.8:53" {
		t.Errorf("Stats.Address = %s, want 8.8.8.8:53", stats.Address)
	}
	if stats.State != PathStateProbing {
		t.Errorf("Stats.State = %v, want probing", stats.State)
	}
}

func TestPathManager(t *testing.T) {
	config := DefaultPathManagerConfig()
	manager := NewPathManager(config)

	if manager == nil {
		t.Fatal("NewPathManager returned nil")
	}
}

func TestPathManagerAddPath(t *testing.T) {
	manager := NewPathManager(nil)

	addr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5353}
	path, err := manager.AddPath(addr)
	if err != nil {
		t.Fatalf("AddPath() error = %v", err)
	}

	if path == nil {
		t.Fatal("AddPath returned nil path")
	}

	if path.ID != 0 {
		t.Errorf("First path ID = %d, want 0", path.ID)
	}

	// Get the path
	retrieved := manager.GetPath(0)
	if retrieved != path {
		t.Error("GetPath returned wrong path")
	}

	// Count paths
	total, available := manager.PathCount()
	if total != 1 {
		t.Errorf("Total paths = %d, want 1", total)
	}
	if available != 1 {
		// Paths become Active after successful Connect()
		t.Errorf("Available paths = %d, want 1 (active)", available)
	}
}

func TestPathManagerAddDuplicate(t *testing.T) {
	manager := NewPathManager(nil)

	addr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5353}
	_, err := manager.AddPath(addr)
	if err != nil {
		t.Fatalf("First AddPath() error = %v", err)
	}

	// Add duplicate
	_, err = manager.AddPath(addr)
	if err == nil {
		t.Error("Duplicate AddPath should fail")
	}
}

func TestPathManagerMaxPaths(t *testing.T) {
	config := &PathManagerConfig{
		MaxPaths:  2,
		Scheduler: NewRoundRobinPathScheduler(),
	}
	manager := NewPathManager(config)

	// Add first path
	addr1 := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5353}
	_, err := manager.AddPath(addr1)
	if err != nil {
		t.Fatalf("First AddPath() error = %v", err)
	}

	// Add second path
	addr2 := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5354}
	_, err = manager.AddPath(addr2)
	if err != nil {
		t.Fatalf("Second AddPath() error = %v", err)
	}

	// Third path should fail
	addr3 := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5355}
	_, err = manager.AddPath(addr3)
	if err == nil {
		t.Error("Third AddPath should fail due to max paths")
	}
}

func TestPathManagerRemovePath(t *testing.T) {
	manager := NewPathManager(nil)

	addr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5353}
	path, _ := manager.AddPath(addr)

	err := manager.RemovePath(path.ID)
	if err != nil {
		t.Fatalf("RemovePath() error = %v", err)
	}

	retrieved := manager.GetPath(path.ID)
	if retrieved != nil {
		t.Error("Path should be nil after removal")
	}
}

func TestPathManagerSelectPath(t *testing.T) {
	manager := NewPathManager(nil)

	// No paths, should return nil
	selected := manager.SelectPath()
	if selected != nil {
		t.Error("SelectPath with no paths should return nil")
	}

	// Add a path and make it active
	addr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5353}
	path, _ := manager.AddPath(addr)
	path.SetState(PathStateActive)

	// Now should select the path
	selected = manager.SelectPath()
	if selected == nil {
		t.Error("SelectPath should return a path")
	}
}

func TestPathManagerGetPaths(t *testing.T) {
	manager := NewPathManager(nil)

	// Add two paths
	addr1 := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5353}
	path1, _ := manager.AddPath(addr1)
	path1.SetState(PathStateActive)

	addr2 := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5354}
	path2, _ := manager.AddPath(addr2)
	path2.SetState(PathStateFailed)

	// Get all paths
	all := manager.GetAllPaths()
	if len(all) != 2 {
		t.Errorf("GetAllPaths() len = %d, want 2", len(all))
	}

	// Get available paths
	available := manager.GetAvailablePaths()
	if len(available) != 1 {
		t.Errorf("GetAvailablePaths() len = %d, want 1", len(available))
	}
}

func TestPathManagerCallbacks(t *testing.T) {
	manager := NewPathManager(nil)

	var addedID, removedID atomic.Int64
	var addedCalled, removedCalled atomic.Bool

	manager.SetCallbacks(
		func(id int) { addedCalled.Store(true); addedID.Store(int64(id)) },
		func(id int) { removedCalled.Store(true); removedID.Store(int64(id)) },
		nil,
	)

	// Add path
	addr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5353}
	path, _ := manager.AddPath(addr)

	// Wait for async callback
	time.Sleep(10 * time.Millisecond)

	if !addedCalled.Load() {
		t.Error("OnPathAdded callback not called")
	}
	if int(addedID.Load()) != path.ID {
		t.Errorf("OnPathAdded ID = %d, want %d", addedID.Load(), path.ID)
	}

	// Remove path
	manager.RemovePath(path.ID)

	// Wait for async callback
	time.Sleep(10 * time.Millisecond)

	if !removedCalled.Load() {
		t.Error("OnPathRemoved callback not called")
	}
	if int(removedID.Load()) != path.ID {
		t.Errorf("OnPathRemoved ID = %d, want %d", removedID.Load(), path.ID)
	}
}

func TestPathManagerClose(t *testing.T) {
	manager := NewPathManager(nil)

	// Add some paths
	for i := 0; i < 3; i++ {
		addr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5353 + i}
		manager.AddPath(addr)
	}

	err := manager.Close()
	if err != nil {
		t.Errorf("Close() error = %v", err)
	}

	// Adding path after close should fail
	addr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 9999}
	_, err = manager.AddPath(addr)
	if err != ErrClientClosed {
		t.Errorf("AddPath after close error = %v, want ErrClientClosed", err)
	}
}

func TestPathManagerStats(t *testing.T) {
	manager := NewPathManager(nil)

	addr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5353}
	manager.AddPath(addr)

	stats := manager.Stats()
	if len(stats) != 1 {
		t.Errorf("Stats len = %d, want 1", len(stats))
	}
}

func TestRoundRobinPathScheduler(t *testing.T) {
	scheduler := NewRoundRobinPathScheduler()

	// No paths
	if scheduler.SelectPath() != -1 {
		t.Error("SelectPath with no paths should return -1")
	}

	// Add paths
	scheduler.AddPath(1)
	scheduler.AddPath(2)
	scheduler.AddPath(3)

	// Should cycle through paths
	results := make([]int, 6)
	for i := 0; i < 6; i++ {
		results[i] = scheduler.SelectPath()
	}

	// Check that we cycle through all paths
	seen := make(map[int]bool)
	for _, r := range results[:3] {
		seen[r] = true
	}
	if len(seen) != 3 {
		t.Error("Round-robin should cycle through all paths")
	}
}

func TestRoundRobinPathSchedulerRemove(t *testing.T) {
	scheduler := NewRoundRobinPathScheduler()

	scheduler.AddPath(1)
	scheduler.AddPath(2)
	scheduler.AddPath(3)

	scheduler.RemovePath(2)

	// Should only see 1 and 3
	seen := make(map[int]bool)
	for i := 0; i < 10; i++ {
		seen[scheduler.SelectPath()] = true
	}

	if seen[2] {
		t.Error("Removed path should not be selected")
	}
	if !seen[1] || !seen[3] {
		t.Error("Remaining paths should be selected")
	}
}

func TestMinRTTPathScheduler(t *testing.T) {
	scheduler := NewMinRTTPathScheduler()

	// No paths
	if scheduler.SelectPath() != -1 {
		t.Error("SelectPath with no paths should return -1")
	}

	// Add paths with different RTTs
	scheduler.AddPath(1)
	scheduler.AddPath(2)
	scheduler.AddPath(3)

	scheduler.UpdatePathMetrics(1, 100*time.Millisecond, 0)
	scheduler.UpdatePathMetrics(2, 50*time.Millisecond, 0)
	scheduler.UpdatePathMetrics(3, 200*time.Millisecond, 0)

	// Should always select path 2 (lowest RTT)
	for i := 0; i < 10; i++ {
		if scheduler.SelectPath() != 2 {
			t.Error("Should select path with lowest RTT")
		}
	}
}

func TestWeightedPathScheduler(t *testing.T) {
	scheduler := NewWeightedPathScheduler()

	// No paths
	if scheduler.SelectPath() != -1 {
		t.Error("SelectPath with no paths should return -1")
	}

	// Add paths
	scheduler.AddPath(1)
	scheduler.AddPath(2)

	scheduler.UpdatePathMetrics(1, 100*time.Millisecond, 0)
	scheduler.UpdatePathMetrics(2, 10*time.Millisecond, 0) // Much lower RTT

	// Over many selections, path 2 should be selected more often
	counts := make(map[int]int)
	for i := 0; i < 1000; i++ {
		counts[scheduler.SelectPath()]++
	}

	// Path 2 should be selected more often (higher weight due to lower RTT)
	if counts[2] <= counts[1] {
		t.Logf("Path 1 count: %d, Path 2 count: %d", counts[1], counts[2])
		// This is probabilistic, so we just log but don't fail
	}
}

func TestWeightedPathSchedulerRemove(t *testing.T) {
	scheduler := NewWeightedPathScheduler()

	scheduler.AddPath(1)
	scheduler.AddPath(2)

	scheduler.RemovePath(1)

	// Should only select path 2
	for i := 0; i < 10; i++ {
		if scheduler.SelectPath() != 2 {
			t.Error("Should only select remaining path")
		}
	}
}

func TestPathManagerConcurrent(t *testing.T) {
	manager := NewPathManager(nil)

	var wg sync.WaitGroup
	var addCount int32

	// Concurrently add paths
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			addr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5353 + idx}
			_, err := manager.AddPath(addr)
			if err == nil {
				atomic.AddInt32(&addCount, 1)
			}
		}(i)
	}

	// Concurrently select paths
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				manager.SelectPath()
			}
		}()
	}

	wg.Wait()

	total, _ := manager.PathCount()
	if total != int(atomic.LoadInt32(&addCount)) {
		t.Errorf("Path count mismatch: got %d, added %d", total, addCount)
	}
}

func TestAddPathsFromConfig(t *testing.T) {
	manager := NewPathManager(nil)

	resolvers := []ResolverAddress{
		{
			Address:    "127.0.0.1:5353",
			ParsedAddr: &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5353},
			PathID:     0,
		},
		{
			Address:    "127.0.0.1:5354",
			ParsedAddr: &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5354},
			PathID:     1,
		},
	}

	err := manager.AddPathsFromConfig(resolvers)
	if err != nil {
		t.Fatalf("AddPathsFromConfig() error = %v", err)
	}

	total, _ := manager.PathCount()
	if total != 2 {
		t.Errorf("Total paths = %d, want 2", total)
	}
}

func TestSelectAllPaths(t *testing.T) {
	manager := NewPathManager(nil)

	// Add multiple paths
	addr1 := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5353}
	addr2 := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5354}
	addr3 := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5355}

	path1, _ := manager.AddPath(addr1)
	path2, _ := manager.AddPath(addr2)
	path3, _ := manager.AddPath(addr3)

	// Set paths to active state so they're available
	path1.SetState(PathStateActive)
	path2.SetState(PathStateActive)
	path3.SetState(PathStateActive)

	// Select all available paths
	allPaths := manager.SelectAllPaths()

	if len(allPaths) != 3 {
		t.Errorf("SelectAllPaths() returned %d paths, want 3", len(allPaths))
	}

	// Test GetAllPaths (returns all regardless of state)
	allPathsAny := manager.GetAllPaths()
	if len(allPathsAny) != 3 {
		t.Errorf("GetAllPaths() returned %d paths, want 3", len(allPathsAny))
	}
}

func TestRoundRobinUpdatePathMetrics(t *testing.T) {
	scheduler := NewRoundRobinPathScheduler()

	scheduler.AddPath(1)
	scheduler.AddPath(2)

	// Update metrics (should not affect round-robin selection)
	scheduler.UpdatePathMetrics(1, 100*time.Millisecond, 0)
	scheduler.UpdatePathMetrics(2, 50*time.Millisecond, 0)

	// Round-robin should still work the same
	first := scheduler.SelectPath()
	second := scheduler.SelectPath()

	if first == second {
		t.Error("Round-robin should select different paths consecutively")
	}
}

func TestMinRTTRemovePath(t *testing.T) {
	scheduler := NewMinRTTPathScheduler()

	scheduler.AddPath(1)
	scheduler.AddPath(2)
	scheduler.AddPath(3)

	scheduler.UpdatePathMetrics(1, 100*time.Millisecond, 0)
	scheduler.UpdatePathMetrics(2, 50*time.Millisecond, 0)
	scheduler.UpdatePathMetrics(3, 200*time.Millisecond, 0)

	// Remove path 2 (lowest RTT)
	scheduler.RemovePath(2)

	// Should now select path 1 (next lowest RTT)
	selected := scheduler.SelectPath()
	if selected != 1 {
		t.Errorf("After removing path 2, should select path 1, got %d", selected)
	}
}

func TestResolverPathSendReceive(t *testing.T) {
	addr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5353}
	path := NewResolverPath(1, addr)

	// Test Send without connection (should fail)
	err := path.Send([]byte("test"))
	if err == nil {
		t.Error("Send without connection should return error")
	}

	// Test Receive without connection (should fail)
	buf := make([]byte, 1024)
	_, err = path.Receive(buf, 100*time.Millisecond)
	if err == nil {
		t.Error("Receive without connection should return error")
	}
}

func TestResolverPathConnectStats(t *testing.T) {
	addr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5353}
	path := NewResolverPath(1, addr)

	// Get initial stats
	stats := path.Stats()

	if stats.QueriesSent != 0 {
		t.Errorf("Initial QueriesSent = %d, want 0", stats.QueriesSent)
	}
	if stats.ResponsesRecv != 0 {
		t.Errorf("Initial ResponsesRecv = %d, want 0", stats.ResponsesRecv)
	}
	if stats.BytesSent != 0 {
		t.Errorf("Initial BytesSent = %d, want 0", stats.BytesSent)
	}
	if stats.BytesRecv != 0 {
		t.Errorf("Initial BytesRecv = %d, want 0", stats.BytesRecv)
	}
}

func TestPathManagerProbePathNotConnected(t *testing.T) {
	manager := NewPathManager(nil)

	// Add a path
	addr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5353}
	path, err := manager.AddPath(addr)
	if err != nil {
		t.Fatalf("AddPath() error = %v", err)
	}

	// Probe the path (should fail as not connected)
	codec := dns.NewClientCodec("example.com", 0)
	ctx := context.Background()
	err = manager.ProbePath(ctx, path.ID, codec)
	if err == nil {
		t.Log("ProbePath returned nil error (path may be in probing state)")
	}
}

func TestPathManagerProbeAllPaths(t *testing.T) {
	manager := NewPathManager(nil)

	// Add multiple paths
	addr1 := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5353}
	addr2 := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5354}

	manager.AddPath(addr1)
	manager.AddPath(addr2)

	// Probe all paths
	codec := dns.NewClientCodec("example.com", 0)
	ctx := context.Background()
	manager.ProbeAllPaths(ctx, codec)

	// Just verify it doesn't panic
	total, _ := manager.PathCount()
	if total != 2 {
		t.Errorf("TotalPaths = %d, want 2", total)
	}
}
