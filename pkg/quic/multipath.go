package quic

import (
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// MultipathManager manages multiple network paths for a QUIC connection.
// This is essential for DNS tunneling where data is sent through multiple
// DNS resolvers to increase throughput and reliability.
type MultipathManager struct {
	mu sync.RWMutex

	// Configuration
	maxPaths        int
	enableMultipath bool

	// Paths indexed by ID
	paths map[int]*Path

	// Next path ID
	nextID int32

	// Path scheduling
	scheduler PathScheduler

	// Statistics
	stats MultipathStats

	// Dummy address for path management (192.0.2.1:12345)
	// All incoming packets are assigned this source address
	// to work around QUIC's address-based path management
	dummyAddr net.Addr
}

// Path represents a single network path.
type Path struct {
	mu sync.RWMutex

	// Identification
	ID int

	// Network addresses
	LocalAddr  net.Addr
	RemoteAddr net.Addr

	// State
	State PathState

	// RTT measurements
	SmoothedRTT time.Duration
	RTTVariance time.Duration
	MinRTT      time.Duration
	LatestRTT   time.Duration

	// Congestion control (per-path)
	CongestionWindow uint64
	BytesInFlight    uint64
	SlowStartThresh  uint64

	// Statistics
	BytesSent       uint64
	BytesReceived   uint64
	PacketsSent     uint64
	PacketsReceived uint64
	PacketsLost     uint64

	// Timing
	AddedAt      time.Time
	LastActivity time.Time
	ValidatedAt  time.Time

	// Validation state
	Validated       bool
	ValidationToken []byte
}

// PathState represents the state of a path.
type PathState int

const (
	// PathStateUnknown indicates the path state is unknown.
	PathStateUnknown PathState = iota

	// PathStateValidating indicates the path is being validated.
	PathStateValidating

	// PathStateActive indicates the path is active and usable.
	PathStateActive

	// PathStateDegraded indicates the path is experiencing issues.
	PathStateDegraded

	// PathStateFailed indicates the path has failed.
	PathStateFailed

	// PathStateClosed indicates the path has been closed.
	PathStateClosed
)

// MultipathStats holds multipath-related statistics.
type MultipathStats struct {
	// Path counts
	PathsAdded   uint64
	PathsRemoved uint64
	PathsFailed  uint64
	ActivePaths  uint64

	// Traffic distribution
	TotalBytesSent     uint64
	TotalBytesReceived uint64

	// Scheduling
	SchedulingDecisions uint64
}

// PathScheduler decides which path to use for sending data.
type PathScheduler interface {
	// SelectPath selects the best path for sending data.
	SelectPath(paths []*Path, dataSize int) *Path

	// UpdatePathMetrics updates the scheduler with new path metrics.
	UpdatePathMetrics(path *Path)

	// Name returns the scheduler name.
	Name() string
}

// NewMultipathManager creates a new multipath manager.
func NewMultipathManager(maxPaths int, enableMultipath bool) *MultipathManager {
	mm := &MultipathManager{
		maxPaths:        maxPaths,
		enableMultipath: enableMultipath,
		paths:           make(map[int]*Path),
		scheduler:       NewRoundRobinScheduler(),
		dummyAddr:       &net.UDPAddr{IP: net.ParseIP("192.0.2.1"), Port: 12345},
	}
	return mm
}

// AddPath adds a new path to the manager.
func (mm *MultipathManager) AddPath(localAddr, remoteAddr net.Addr) (*Path, error) {
	mm.mu.Lock()
	defer mm.mu.Unlock()

	if len(mm.paths) >= mm.maxPaths {
		return nil, ErrMaxPathsReached
	}

	id := int(atomic.AddInt32(&mm.nextID, 1))
	path := &Path{
		ID:               id,
		LocalAddr:        localAddr,
		RemoteAddr:       remoteAddr,
		State:            PathStateActive, // Skip validation for DNS tunneling
		CongestionWindow: 10 * 1200,       // Initial window: 10 packets
		SlowStartThresh:  ^uint64(0),      // Infinity
		AddedAt:          time.Now(),
		LastActivity:     time.Now(),
		Validated:        true, // Assume validated for DNS paths
	}

	mm.paths[id] = path
	atomic.AddUint64(&mm.stats.PathsAdded, 1)
	atomic.AddUint64(&mm.stats.ActivePaths, 1)

	return path, nil
}

// RemovePath removes a path from the manager.
func (mm *MultipathManager) RemovePath(pathID int) error {
	mm.mu.Lock()
	defer mm.mu.Unlock()

	path, exists := mm.paths[pathID]
	if !exists {
		return ErrPathValidationFailed
	}

	path.State = PathStateClosed
	delete(mm.paths, pathID)

	atomic.AddUint64(&mm.stats.PathsRemoved, 1)
	atomic.AddUint64(&mm.stats.ActivePaths, ^uint64(0)) // Decrement

	return nil
}

// GetPath retrieves a path by ID.
func (mm *MultipathManager) GetPath(pathID int) *Path {
	mm.mu.RLock()
	defer mm.mu.RUnlock()
	return mm.paths[pathID]
}

// GetAllPaths returns all paths.
func (mm *MultipathManager) GetAllPaths() []*Path {
	mm.mu.RLock()
	defer mm.mu.RUnlock()

	paths := make([]*Path, 0, len(mm.paths))
	for _, p := range mm.paths {
		paths = append(paths, p)
	}
	return paths
}

// GetActivePaths returns all active paths.
func (mm *MultipathManager) GetActivePaths() []*Path {
	mm.mu.RLock()
	defer mm.mu.RUnlock()

	paths := make([]*Path, 0, len(mm.paths))
	for _, p := range mm.paths {
		if p.State == PathStateActive || p.State == PathStateDegraded {
			paths = append(paths, p)
		}
	}
	return paths
}

// SelectPath selects the best path for sending data.
func (mm *MultipathManager) SelectPath(dataSize int) (*Path, error) {
	paths := mm.GetActivePaths()
	if len(paths) == 0 {
		return nil, ErrNoAvailablePaths
	}

	path := mm.scheduler.SelectPath(paths, dataSize)
	if path == nil {
		return nil, ErrNoAvailablePaths
	}

	atomic.AddUint64(&mm.stats.SchedulingDecisions, 1)
	return path, nil
}

// OnPacketSent records a packet sent on a path.
func (mm *MultipathManager) OnPacketSent(pathID int, bytes uint64) {
	mm.mu.RLock()
	path, exists := mm.paths[pathID]
	mm.mu.RUnlock()

	if !exists {
		return
	}

	path.mu.Lock()
	path.BytesSent += bytes
	path.PacketsSent++
	path.BytesInFlight += bytes
	path.LastActivity = time.Now()
	path.mu.Unlock()

	atomic.AddUint64(&mm.stats.TotalBytesSent, bytes)
}

// OnPacketReceived records a packet received on a path.
func (mm *MultipathManager) OnPacketReceived(pathID int, bytes uint64) {
	mm.mu.RLock()
	path, exists := mm.paths[pathID]
	mm.mu.RUnlock()

	if !exists {
		return
	}

	path.mu.Lock()
	path.BytesReceived += bytes
	path.PacketsReceived++
	path.LastActivity = time.Now()
	path.mu.Unlock()

	atomic.AddUint64(&mm.stats.TotalBytesReceived, bytes)
}

// OnPacketAcked records an ACK received for a path.
func (mm *MultipathManager) OnPacketAcked(pathID int, bytes uint64, rtt time.Duration) {
	mm.mu.RLock()
	path, exists := mm.paths[pathID]
	mm.mu.RUnlock()

	if !exists {
		return
	}

	path.mu.Lock()
	defer path.mu.Unlock()

	// Update bytes in flight
	if path.BytesInFlight >= bytes {
		path.BytesInFlight -= bytes
	}

	// Update RTT estimates (RFC 6298)
	path.LatestRTT = rtt
	if path.SmoothedRTT == 0 {
		// First RTT measurement
		path.SmoothedRTT = rtt
		path.RTTVariance = rtt / 2
		path.MinRTT = rtt
	} else {
		// Update smoothed RTT
		rttDiff := path.SmoothedRTT - rtt
		if rttDiff < 0 {
			rttDiff = -rttDiff
		}
		path.RTTVariance = (3*path.RTTVariance + rttDiff) / 4
		path.SmoothedRTT = (7*path.SmoothedRTT + rtt) / 8

		// Update minimum RTT
		if rtt < path.MinRTT {
			path.MinRTT = rtt
		}
	}

	path.LastActivity = time.Now()

	// Update scheduler
	mm.scheduler.UpdatePathMetrics(path)
}

// OnPacketLost records a packet loss on a path.
func (mm *MultipathManager) OnPacketLost(pathID int, bytes uint64) {
	mm.mu.RLock()
	path, exists := mm.paths[pathID]
	mm.mu.RUnlock()

	if !exists {
		return
	}

	path.mu.Lock()
	defer path.mu.Unlock()

	path.PacketsLost++

	// Update bytes in flight
	if path.BytesInFlight >= bytes {
		path.BytesInFlight -= bytes
	}

	// Consider degrading path if too many losses
	if path.PacketsSent > 10 && float64(path.PacketsLost)/float64(path.PacketsSent) > 0.1 {
		path.State = PathStateDegraded
	}

	// Mark path as failed if too many losses
	if path.PacketsSent > 100 && float64(path.PacketsLost)/float64(path.PacketsSent) > 0.3 {
		path.State = PathStateFailed
		atomic.AddUint64(&mm.stats.PathsFailed, 1)
	}
}

// GetDummyAddr returns the dummy address used for path management.
func (mm *MultipathManager) GetDummyAddr() net.Addr {
	return mm.dummyAddr
}

// Stats returns the multipath statistics.
func (mm *MultipathManager) Stats() MultipathStats {
	return MultipathStats{
		PathsAdded:          atomic.LoadUint64(&mm.stats.PathsAdded),
		PathsRemoved:        atomic.LoadUint64(&mm.stats.PathsRemoved),
		PathsFailed:         atomic.LoadUint64(&mm.stats.PathsFailed),
		ActivePaths:         atomic.LoadUint64(&mm.stats.ActivePaths),
		TotalBytesSent:      atomic.LoadUint64(&mm.stats.TotalBytesSent),
		TotalBytesReceived:  atomic.LoadUint64(&mm.stats.TotalBytesReceived),
		SchedulingDecisions: atomic.LoadUint64(&mm.stats.SchedulingDecisions),
	}
}

// SetScheduler sets the path scheduler.
func (mm *MultipathManager) SetScheduler(scheduler PathScheduler) {
	mm.mu.Lock()
	defer mm.mu.Unlock()
	mm.scheduler = scheduler
}

// Path methods

// String returns the path state as a string.
func (s PathState) String() string {
	switch s {
	case PathStateUnknown:
		return "unknown"
	case PathStateValidating:
		return "validating"
	case PathStateActive:
		return "active"
	case PathStateDegraded:
		return "degraded"
	case PathStateFailed:
		return "failed"
	case PathStateClosed:
		return "closed"
	default:
		return "unknown"
	}
}

// IsUsable returns true if the path can be used for sending.
func (p *Path) IsUsable() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.State == PathStateActive || p.State == PathStateDegraded
}

// GetRTT returns the smoothed RTT for the path.
func (p *Path) GetRTT() time.Duration {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.SmoothedRTT
}

// GetCongestionWindow returns the congestion window for the path.
func (p *Path) GetCongestionWindow() uint64 {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.CongestionWindow
}

// AvailableWindow returns the available congestion window (cwnd - bytes_in_flight).
func (p *Path) AvailableWindow() uint64 {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.CongestionWindow > p.BytesInFlight {
		return p.CongestionWindow - p.BytesInFlight
	}
	return 0
}

// Schedulers

// RoundRobinScheduler implements a simple round-robin path scheduler.
type RoundRobinScheduler struct {
	mu       sync.Mutex
	lastPath int
}

// NewRoundRobinScheduler creates a new round-robin scheduler.
func NewRoundRobinScheduler() *RoundRobinScheduler {
	return &RoundRobinScheduler{lastPath: -1}
}

// SelectPath selects the next path in round-robin order.
func (s *RoundRobinScheduler) SelectPath(paths []*Path, dataSize int) *Path {
	if len(paths) == 0 {
		return nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	// Find the next usable path
	for i := 0; i < len(paths); i++ {
		idx := (s.lastPath + 1 + i) % len(paths)
		path := paths[idx]
		if path.IsUsable() && path.AvailableWindow() >= uint64(dataSize) {
			s.lastPath = idx
			return path
		}
	}

	// If no path has enough window, use the one with the most available
	var bestPath *Path
	var bestWindow uint64
	for _, path := range paths {
		if path.IsUsable() {
			window := path.AvailableWindow()
			if window > bestWindow {
				bestWindow = window
				bestPath = path
			}
		}
	}

	return bestPath
}

// UpdatePathMetrics updates the scheduler with new path metrics.
func (s *RoundRobinScheduler) UpdatePathMetrics(path *Path) {
	// Round-robin doesn't use metrics for scheduling
}

// Name returns the scheduler name.
func (s *RoundRobinScheduler) Name() string {
	return "round-robin"
}

// MinRTTScheduler implements a scheduler that prefers paths with lower RTT.
type MinRTTScheduler struct{}

// NewMinRTTScheduler creates a new min-RTT scheduler.
func NewMinRTTScheduler() *MinRTTScheduler {
	return &MinRTTScheduler{}
}

// SelectPath selects the path with the lowest RTT.
func (s *MinRTTScheduler) SelectPath(paths []*Path, dataSize int) *Path {
	if len(paths) == 0 {
		return nil
	}

	var bestPath *Path
	var bestRTT time.Duration = time.Duration(1<<63 - 1) // Max duration

	for _, path := range paths {
		if !path.IsUsable() {
			continue
		}
		if path.AvailableWindow() < uint64(dataSize) {
			continue
		}

		rtt := path.GetRTT()
		if rtt == 0 {
			// Path hasn't been measured yet, give it a chance
			rtt = 100 * time.Millisecond
		}

		if rtt < bestRTT {
			bestRTT = rtt
			bestPath = path
		}
	}

	return bestPath
}

// UpdatePathMetrics updates the scheduler with new path metrics.
func (s *MinRTTScheduler) UpdatePathMetrics(path *Path) {
	// Min-RTT uses live metrics from paths
}

// Name returns the scheduler name.
func (s *MinRTTScheduler) Name() string {
	return "min-rtt"
}

// WeightedScheduler implements a scheduler that distributes traffic based on weights.
type WeightedScheduler struct {
	mu      sync.Mutex
	weights map[int]float64
}

// NewWeightedScheduler creates a new weighted scheduler.
func NewWeightedScheduler() *WeightedScheduler {
	return &WeightedScheduler{
		weights: make(map[int]float64),
	}
}

// SetWeight sets the weight for a path.
func (s *WeightedScheduler) SetWeight(pathID int, weight float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.weights[pathID] = weight
}

// SelectPath selects a path based on weights and available capacity.
func (s *WeightedScheduler) SelectPath(paths []*Path, dataSize int) *Path {
	if len(paths) == 0 {
		return nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	var totalWeight float64
	usablePaths := make([]*Path, 0, len(paths))

	for _, path := range paths {
		if !path.IsUsable() || path.AvailableWindow() < uint64(dataSize) {
			continue
		}
		usablePaths = append(usablePaths, path)
		weight := s.weights[path.ID]
		if weight <= 0 {
			weight = 1.0 // Default weight
		}
		totalWeight += weight
	}

	if len(usablePaths) == 0 {
		return nil
	}

	// Select based on weighted probability
	// Use the path with highest (weight * available_window) score
	var bestPath *Path
	var bestScore float64

	for _, path := range usablePaths {
		weight := s.weights[path.ID]
		if weight <= 0 {
			weight = 1.0
		}
		score := weight * float64(path.AvailableWindow())
		if score > bestScore {
			bestScore = score
			bestPath = path
		}
	}

	return bestPath
}

// UpdatePathMetrics updates weights based on path performance.
func (s *WeightedScheduler) UpdatePathMetrics(path *Path) {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Adjust weight based on loss rate
	lossRate := float64(0)
	if path.PacketsSent > 0 {
		lossRate = float64(path.PacketsLost) / float64(path.PacketsSent)
	}

	// Higher loss = lower weight
	s.weights[path.ID] = 1.0 - lossRate
}

// Name returns the scheduler name.
func (s *WeightedScheduler) Name() string {
	return "weighted"
}
