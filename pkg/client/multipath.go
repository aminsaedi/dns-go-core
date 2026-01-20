package client

import (
	"context"
	"errors"
	"math"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/aminsaedi/dns-go-core/pkg/dns"
)

// PathState represents the state of a resolver path
type PathState int32

const (
	// PathStateProbing indicates the path is being probed
	PathStateProbing PathState = iota

	// PathStateActive indicates an active, healthy path
	PathStateActive

	// PathStateDegraded indicates a degraded path (high latency or packet loss)
	PathStateDegraded

	// PathStateFailed indicates a failed path
	PathStateFailed

	// PathStateDisabled indicates a disabled path
	PathStateDisabled
)

// String returns the string representation of the path state
func (s PathState) String() string {
	switch s {
	case PathStateProbing:
		return "probing"
	case PathStateActive:
		return "active"
	case PathStateDegraded:
		return "degraded"
	case PathStateFailed:
		return "failed"
	case PathStateDisabled:
		return "disabled"
	default:
		return "unknown"
	}
}

// ResolverPath represents a path to a DNS resolver
type ResolverPath struct {
	// ID is the unique path identifier
	ID int

	// Address is the resolver address
	Address *net.UDPAddr

	// state is the current path state (atomic)
	state int32

	// conn is the UDP connection to the resolver
	conn *net.UDPConn

	// RTT tracking (exponential moving average)
	rttEWMA float64 // microseconds
	rttMu   sync.RWMutex

	// Statistics (atomic)
	queriesSent      uint64
	responsesRecv    uint64
	bytesSent        uint64
	bytesRecv        uint64
	timeouts         uint64
	errors           uint64
	lastResponseTime int64 // Unix nano

	// probeTimeout is the timeout for probe queries
	probeTimeout time.Duration

	// createdAt is when the path was created
	createdAt time.Time

	// mu protects non-atomic fields
	mu sync.RWMutex
}

// NewResolverPath creates a new resolver path
func NewResolverPath(id int, addr *net.UDPAddr) *ResolverPath {
	return &ResolverPath{
		ID:           id,
		Address:      addr,
		state:        int32(PathStateProbing),
		rttEWMA:      100000, // Initial estimate: 100ms
		probeTimeout: 5 * time.Second,
		createdAt:    time.Now(),
	}
}

// State returns the current path state
func (p *ResolverPath) State() PathState {
	return PathState(atomic.LoadInt32(&p.state))
}

// SetState sets the path state
func (p *ResolverPath) SetState(state PathState) {
	atomic.StoreInt32(&p.state, int32(state))
}

// IsAvailable returns true if the path can be used for sending
func (p *ResolverPath) IsAvailable() bool {
	state := p.State()
	return state == PathStateActive || state == PathStateDegraded
}

// Connect establishes a UDP connection to the resolver
func (p *ResolverPath) Connect() error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.conn != nil {
		return nil // Already connected
	}

	conn, err := net.DialUDP("udp", nil, p.Address)
	if err != nil {
		p.SetState(PathStateFailed)
		return err
	}

	p.conn = conn
	p.SetState(PathStateActive) // Mark path as active after successful connection
	return nil
}

// Close closes the UDP connection
func (p *ResolverPath) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.SetState(PathStateDisabled)

	if p.conn != nil {
		err := p.conn.Close()
		p.conn = nil
		return err
	}
	return nil
}

// Send sends a DNS query to the resolver
func (p *ResolverPath) Send(data []byte) error {
	p.mu.RLock()
	conn := p.conn
	p.mu.RUnlock()

	if conn == nil {
		return errors.New("path not connected")
	}

	n, err := conn.Write(data)
	if err != nil {
		atomic.AddUint64(&p.errors, 1)
		return err
	}

	atomic.AddUint64(&p.queriesSent, 1)
	atomic.AddUint64(&p.bytesSent, uint64(n))
	return nil
}

// Receive receives a DNS response from the resolver with timeout
func (p *ResolverPath) Receive(buffer []byte, timeout time.Duration) (int, error) {
	p.mu.RLock()
	conn := p.conn
	p.mu.RUnlock()

	if conn == nil {
		return 0, errors.New("path not connected")
	}

	if err := conn.SetReadDeadline(time.Now().Add(timeout)); err != nil {
		return 0, err
	}

	n, err := conn.Read(buffer)
	if err != nil {
		if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
			atomic.AddUint64(&p.timeouts, 1)
		} else {
			atomic.AddUint64(&p.errors, 1)
		}
		return 0, err
	}

	atomic.AddUint64(&p.responsesRecv, 1)
	atomic.AddUint64(&p.bytesRecv, uint64(n))
	atomic.StoreInt64(&p.lastResponseTime, time.Now().UnixNano())

	return n, nil
}

// UpdateRTT updates the RTT estimate with a new sample
func (p *ResolverPath) UpdateRTT(rtt time.Duration) {
	const alpha = 0.125 // EWMA smoothing factor

	p.rttMu.Lock()
	defer p.rttMu.Unlock()

	rttMicros := float64(rtt.Microseconds())
	p.rttEWMA = alpha*rttMicros + (1-alpha)*p.rttEWMA

	// Update state based on RTT
	if p.rttEWMA < 500000 { // < 500ms
		p.SetState(PathStateActive)
	} else if p.rttEWMA < 2000000 { // < 2s
		p.SetState(PathStateDegraded)
	} else {
		p.SetState(PathStateFailed)
	}
}

// RTT returns the current RTT estimate
func (p *ResolverPath) RTT() time.Duration {
	p.rttMu.RLock()
	defer p.rttMu.RUnlock()
	return time.Duration(p.rttEWMA) * time.Microsecond
}

// Stats returns the path statistics
func (p *ResolverPath) Stats() ResolverPathStats {
	return ResolverPathStats{
		ID:               p.ID,
		Address:          p.Address.String(),
		State:            p.State(),
		RTT:              p.RTT(),
		QueriesSent:      atomic.LoadUint64(&p.queriesSent),
		ResponsesRecv:    atomic.LoadUint64(&p.responsesRecv),
		BytesSent:        atomic.LoadUint64(&p.bytesSent),
		BytesRecv:        atomic.LoadUint64(&p.bytesRecv),
		Timeouts:         atomic.LoadUint64(&p.timeouts),
		Errors:           atomic.LoadUint64(&p.errors),
		LastResponseTime: time.Unix(0, atomic.LoadInt64(&p.lastResponseTime)),
	}
}

// ResolverPathStats holds statistics for a resolver path
type ResolverPathStats struct {
	ID               int
	Address          string
	State            PathState
	RTT              time.Duration
	QueriesSent      uint64
	ResponsesRecv    uint64
	BytesSent        uint64
	BytesRecv        uint64
	Timeouts         uint64
	Errors           uint64
	LastResponseTime time.Time
}

// PathManager manages multiple resolver paths
type PathManager struct {
	// paths holds all paths indexed by path ID
	paths map[int]*ResolverPath

	// scheduler is the path selection scheduler
	scheduler PathScheduler

	// udpClient is the shared UDP client for all paths
	udpClient *dns.UDPClient

	// maxPaths is the maximum number of paths
	maxPaths int

	// nextPathID is the next path ID to assign
	nextPathID int

	// mu protects all fields
	mu sync.RWMutex

	// callbacks for path events
	onPathAdded   func(int)
	onPathRemoved func(int)
	onPathFailed  func(int)

	// closed indicates if the manager is closed
	closed bool
}

// PathManagerConfig holds configuration for the path manager
type PathManagerConfig struct {
	// MaxPaths is the maximum number of paths
	MaxPaths int

	// Scheduler is the path selection scheduler
	Scheduler PathScheduler

	// ProbeTimeout is the timeout for path probing
	ProbeTimeout time.Duration
}

// DefaultPathManagerConfig returns default path manager configuration
func DefaultPathManagerConfig() *PathManagerConfig {
	return &PathManagerConfig{
		MaxPaths:     16,
		Scheduler:    NewRoundRobinPathScheduler(),
		ProbeTimeout: 5 * time.Second,
	}
}

// NewPathManager creates a new path manager
func NewPathManager(config *PathManagerConfig) *PathManager {
	if config == nil {
		config = DefaultPathManagerConfig()
	}

	return &PathManager{
		paths:     make(map[int]*ResolverPath),
		scheduler: config.Scheduler,
		maxPaths:  config.MaxPaths,
	}
}

// AddPath adds a new resolver path
func (m *PathManager) AddPath(addr *net.UDPAddr) (*ResolverPath, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.closed {
		return nil, ErrClientClosed
	}

	if len(m.paths) >= m.maxPaths {
		return nil, errors.New("maximum paths reached")
	}

	// Check for duplicate address
	for _, p := range m.paths {
		if p.Address.String() == addr.String() {
			return nil, errors.New("path already exists")
		}
	}

	path := NewResolverPath(m.nextPathID, addr)
	m.nextPathID++

	// Connect the path
	if err := path.Connect(); err != nil {
		return nil, err
	}

	m.paths[path.ID] = path
	m.scheduler.AddPath(path.ID)

	// Trigger callback
	if m.onPathAdded != nil {
		go m.onPathAdded(path.ID)
	}

	return path, nil
}

// AddPathsFromConfig adds paths from resolver addresses
func (m *PathManager) AddPathsFromConfig(resolvers []ResolverAddress) error {
	for _, resolver := range resolvers {
		_, err := m.AddPath(resolver.ParsedAddr)
		if err != nil {
			return err
		}
	}
	return nil
}

// RemovePath removes a path by ID
func (m *PathManager) RemovePath(pathID int) error {
	m.mu.Lock()
	path, ok := m.paths[pathID]
	if !ok {
		m.mu.Unlock()
		return errors.New("path not found")
	}

	delete(m.paths, pathID)
	m.scheduler.RemovePath(pathID)
	callback := m.onPathRemoved
	m.mu.Unlock()

	// Close the path
	if err := path.Close(); err != nil {
		return err
	}

	// Trigger callback
	if callback != nil {
		go callback(pathID)
	}

	return nil
}

// GetPath returns a path by ID
func (m *PathManager) GetPath(pathID int) *ResolverPath {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.paths[pathID]
}

// GetAvailablePaths returns all available paths
func (m *PathManager) GetAvailablePaths() []*ResolverPath {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var paths []*ResolverPath
	for _, p := range m.paths {
		if p.IsAvailable() {
			paths = append(paths, p)
		}
	}
	return paths
}

// GetAllPaths returns all paths
func (m *PathManager) GetAllPaths() []*ResolverPath {
	m.mu.RLock()
	defer m.mu.RUnlock()

	paths := make([]*ResolverPath, 0, len(m.paths))
	for _, p := range m.paths {
		paths = append(paths, p)
	}
	return paths
}

// SelectPath selects a path for sending using the scheduler
func (m *PathManager) SelectPath() *ResolverPath {
	m.mu.RLock()
	defer m.mu.RUnlock()

	pathID := m.scheduler.SelectPath()
	if pathID < 0 {
		return nil
	}

	path := m.paths[pathID]
	if path == nil || !path.IsAvailable() {
		// Try to find any available path
		for _, p := range m.paths {
			if p.IsAvailable() {
				return p
			}
		}
		return nil
	}

	return path
}

// SelectAllPaths returns all available paths for broadcast
func (m *PathManager) SelectAllPaths() []*ResolverPath {
	return m.GetAvailablePaths()
}

// PathCount returns the number of paths (total and available)
func (m *PathManager) PathCount() (total, available int) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	total = len(m.paths)
	for _, p := range m.paths {
		if p.IsAvailable() {
			available++
		}
	}
	return
}

// Stats returns statistics for all paths
func (m *PathManager) Stats() []ResolverPathStats {
	m.mu.RLock()
	defer m.mu.RUnlock()

	stats := make([]ResolverPathStats, 0, len(m.paths))
	for _, p := range m.paths {
		stats = append(stats, p.Stats())
	}
	return stats
}

// SetCallbacks sets the path event callbacks
func (m *PathManager) SetCallbacks(onAdded, onRemoved, onFailed func(int)) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.onPathAdded = onAdded
	m.onPathRemoved = onRemoved
	m.onPathFailed = onFailed
}

// Close closes all paths and the manager
func (m *PathManager) Close() error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true

	paths := make([]*ResolverPath, 0, len(m.paths))
	for _, p := range m.paths {
		paths = append(paths, p)
	}
	m.mu.Unlock()

	var lastErr error
	for _, p := range paths {
		if err := p.Close(); err != nil {
			lastErr = err
		}
	}

	return lastErr
}

// ProbePath sends a probe query to verify path connectivity
func (m *PathManager) ProbePath(ctx context.Context, pathID int, codec *dns.ClientCodec) error {
	path := m.GetPath(pathID)
	if path == nil {
		return errors.New("path not found")
	}

	// Create a simple probe query (empty data)
	queryData, _, err := codec.EncodeQuery([]byte{})
	if err != nil {
		return err
	}

	// Send the probe
	start := time.Now()
	if err := path.Send(queryData); err != nil {
		path.SetState(PathStateFailed)
		return err
	}

	// Wait for response
	buffer := make([]byte, 1500)
	_, err = path.Receive(buffer, 5*time.Second)
	if err != nil {
		path.SetState(PathStateFailed)
		return err
	}

	// Update RTT and mark as active
	rtt := time.Since(start)
	path.UpdateRTT(rtt)
	path.SetState(PathStateActive)

	return nil
}

// ProbeAllPaths probes all paths concurrently
func (m *PathManager) ProbeAllPaths(ctx context.Context, codec *dns.ClientCodec) []error {
	paths := m.GetAllPaths()
	errs := make([]error, len(paths))

	var wg sync.WaitGroup
	for i, p := range paths {
		wg.Add(1)
		go func(idx int, path *ResolverPath) {
			defer wg.Done()
			errs[idx] = m.ProbePath(ctx, path.ID, codec)
		}(i, p)
	}
	wg.Wait()

	return errs
}

// PathScheduler selects paths for sending
type PathScheduler interface {
	// SelectPath returns the next path ID to use, or -1 if none available
	SelectPath() int

	// AddPath adds a path to the scheduler
	AddPath(pathID int)

	// RemovePath removes a path from the scheduler
	RemovePath(pathID int)

	// UpdatePathMetrics updates metrics for a path
	UpdatePathMetrics(pathID int, rtt time.Duration, loss float64)
}

// RoundRobinPathScheduler selects paths in round-robin order
type RoundRobinPathScheduler struct {
	paths   []int
	current int
	mu      sync.Mutex
}

// NewRoundRobinPathScheduler creates a new round-robin scheduler
func NewRoundRobinPathScheduler() *RoundRobinPathScheduler {
	return &RoundRobinPathScheduler{
		paths: make([]int, 0),
	}
}

// SelectPath returns the next path in round-robin order
func (s *RoundRobinPathScheduler) SelectPath() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(s.paths) == 0 {
		return -1
	}

	pathID := s.paths[s.current]
	s.current = (s.current + 1) % len(s.paths)
	return pathID
}

// AddPath adds a path to the scheduler
func (s *RoundRobinPathScheduler) AddPath(pathID int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.paths = append(s.paths, pathID)
}

// RemovePath removes a path from the scheduler
func (s *RoundRobinPathScheduler) RemovePath(pathID int) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i, id := range s.paths {
		if id == pathID {
			s.paths = append(s.paths[:i], s.paths[i+1:]...)
			if s.current >= len(s.paths) && len(s.paths) > 0 {
				s.current = 0
			}
			break
		}
	}
}

// UpdatePathMetrics is a no-op for round-robin
func (s *RoundRobinPathScheduler) UpdatePathMetrics(pathID int, rtt time.Duration, loss float64) {
	// Round-robin doesn't use metrics
}

// MinRTTPathScheduler selects the path with the lowest RTT
type MinRTTPathScheduler struct {
	paths map[int]*pathMetrics
	mu    sync.RWMutex
}

type pathMetrics struct {
	rtt  time.Duration
	loss float64
}

// NewMinRTTPathScheduler creates a new min-RTT scheduler
func NewMinRTTPathScheduler() *MinRTTPathScheduler {
	return &MinRTTPathScheduler{
		paths: make(map[int]*pathMetrics),
	}
}

// SelectPath returns the path with the lowest RTT
func (s *MinRTTPathScheduler) SelectPath() int {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if len(s.paths) == 0 {
		return -1
	}

	minRTT := time.Duration(math.MaxInt64)
	minPathID := -1

	for id, metrics := range s.paths {
		if metrics.rtt < minRTT {
			minRTT = metrics.rtt
			minPathID = id
		}
	}

	return minPathID
}

// AddPath adds a path with default metrics
func (s *MinRTTPathScheduler) AddPath(pathID int) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.paths[pathID] = &pathMetrics{
		rtt:  100 * time.Millisecond, // Default RTT estimate
		loss: 0,
	}
}

// RemovePath removes a path
func (s *MinRTTPathScheduler) RemovePath(pathID int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.paths, pathID)
}

// UpdatePathMetrics updates the metrics for a path
func (s *MinRTTPathScheduler) UpdatePathMetrics(pathID int, rtt time.Duration, loss float64) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if metrics, ok := s.paths[pathID]; ok {
		metrics.rtt = rtt
		metrics.loss = loss
	}
}

// WeightedPathScheduler selects paths based on weighted probability
type WeightedPathScheduler struct {
	paths  map[int]*pathMetrics
	random func() float64 // For testing
	mu     sync.RWMutex
}

// NewWeightedPathScheduler creates a new weighted scheduler
func NewWeightedPathScheduler() *WeightedPathScheduler {
	return &WeightedPathScheduler{
		paths: make(map[int]*pathMetrics),
		random: func() float64 {
			return float64(time.Now().UnixNano()%1000) / 1000.0
		},
	}
}

// SelectPath returns a path based on weighted probability (inverse RTT)
func (s *WeightedPathScheduler) SelectPath() int {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if len(s.paths) == 0 {
		return -1
	}

	// Calculate total weight (inverse RTT)
	var totalWeight float64
	weights := make(map[int]float64)

	for id, metrics := range s.paths {
		weight := 1.0 / float64(metrics.rtt.Microseconds()+1)
		weights[id] = weight
		totalWeight += weight
	}

	// Select based on weighted probability
	r := s.random() * totalWeight
	var cumulative float64

	for id, weight := range weights {
		cumulative += weight
		if r <= cumulative {
			return id
		}
	}

	// Fallback to first path
	for id := range s.paths {
		return id
	}

	return -1
}

// AddPath adds a path with default metrics
func (s *WeightedPathScheduler) AddPath(pathID int) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.paths[pathID] = &pathMetrics{
		rtt:  100 * time.Millisecond,
		loss: 0,
	}
}

// RemovePath removes a path
func (s *WeightedPathScheduler) RemovePath(pathID int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.paths, pathID)
}

// UpdatePathMetrics updates the metrics for a path
func (s *WeightedPathScheduler) UpdatePathMetrics(pathID int, rtt time.Duration, loss float64) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if metrics, ok := s.paths[pathID]; ok {
		metrics.rtt = rtt
		metrics.loss = loss
	}
}
