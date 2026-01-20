package quic

import (
	"math"
	"sync"
	"time"
)

// CongestionController defines the interface for congestion control algorithms.
// This interface is designed to be compatible with the quic-go congestion control
// interface while allowing custom implementations.
type CongestionController interface {
	// OnPacketSent is called when a packet is sent.
	OnPacketSent(sentTime time.Time, bytesInFlight, bytes uint64, isRetransmittable bool)

	// OnPacketAcked is called when a packet is acknowledged.
	OnPacketAcked(ackedBytes uint64, priorInFlight uint64, eventTime time.Time)

	// OnPacketLost is called when a packet is considered lost.
	OnPacketLost(lostBytes uint64, priorInFlight uint64, eventTime time.Time)

	// OnRetransmissionTimeout is called on retransmission timeout.
	OnRetransmissionTimeout(packetsRetransmitted bool)

	// GetCongestionWindow returns the current congestion window in bytes.
	GetCongestionWindow() uint64

	// SetMaxDatagramSize sets the maximum datagram size.
	SetMaxDatagramSize(size uint64)

	// InSlowStart returns true if the algorithm is in slow start phase.
	InSlowStart() bool

	// InRecovery returns true if the algorithm is in recovery phase.
	InRecovery() bool

	// MaybeExitSlowStart checks if we should exit slow start.
	MaybeExitSlowStart()
}

// UnlimitedCongestionController implements an unlimited congestion window.
// This is used by the server to send as much data as possible.
type UnlimitedCongestionController struct {
	mu              sync.Mutex
	maxDatagramSize uint64
}

// NewUnlimitedCongestionController creates a new unlimited congestion controller.
func NewUnlimitedCongestionController() *UnlimitedCongestionController {
	return &UnlimitedCongestionController{
		maxDatagramSize: 1200, // Default MTU
	}
}

// OnPacketSent is a no-op for unlimited CC.
func (c *UnlimitedCongestionController) OnPacketSent(sentTime time.Time, bytesInFlight, bytes uint64, isRetransmittable bool) {
	// No-op: unlimited window doesn't track sends
}

// OnPacketAcked is a no-op for unlimited CC.
func (c *UnlimitedCongestionController) OnPacketAcked(ackedBytes uint64, priorInFlight uint64, eventTime time.Time) {
	// No-op: unlimited window doesn't adjust based on ACKs
}

// OnPacketLost is a no-op for unlimited CC.
// The server uses RACK-based loss detection only, ignoring out-of-order signals.
func (c *UnlimitedCongestionController) OnPacketLost(lostBytes uint64, priorInFlight uint64, eventTime time.Time) {
	// No-op: unlimited window doesn't reduce on loss
}

// OnRetransmissionTimeout is a no-op for unlimited CC.
func (c *UnlimitedCongestionController) OnRetransmissionTimeout(packetsRetransmitted bool) {
	// No-op: unlimited window doesn't change on RTO
}

// GetCongestionWindow returns the maximum possible value (effectively unlimited).
func (c *UnlimitedCongestionController) GetCongestionWindow() uint64 {
	return math.MaxUint64
}

// SetMaxDatagramSize sets the maximum datagram size.
func (c *UnlimitedCongestionController) SetMaxDatagramSize(size uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.maxDatagramSize = size
}

// InSlowStart always returns false for unlimited CC.
func (c *UnlimitedCongestionController) InSlowStart() bool {
	return false
}

// InRecovery always returns false for unlimited CC.
func (c *UnlimitedCongestionController) InRecovery() bool {
	return false
}

// MaybeExitSlowStart is a no-op for unlimited CC.
func (c *UnlimitedCongestionController) MaybeExitSlowStart() {
	// No-op: not applicable for unlimited window
}

// BBRCongestionController implements the BBR (Bottleneck Bandwidth and RTT) algorithm.
// This is a simplified implementation suitable for DNS tunneling workloads.
type BBRCongestionController struct {
	mu sync.Mutex

	// Configuration
	maxDatagramSize uint64

	// State
	mode                bbrMode
	congestionWindow    uint64
	pacingGain          float64
	cwndGain            float64
	minRTT              time.Duration
	minRTTTimestamp     time.Time
	roundCount          uint64
	roundStart          bool
	lastSentPacket      uint64
	currentRoundTripEnd uint64

	// Bandwidth estimation
	maxBandwidth      uint64 // bytes per second
	maxBandwidthRound uint64
	bandwidthSamples  []bbrBandwidthSample

	// Slow start
	endRecoveryAt uint64
	isInSlowStart bool

	// Timing
	lastSendTime time.Time
}

type bbrMode int

const (
	bbrModeStartup bbrMode = iota
	bbrModeDrain
	bbrModeProbeBW
	bbrModeProbeRTT
)

type bbrBandwidthSample struct {
	bandwidth uint64
	round     uint64
}

// NewBBRCongestionController creates a new BBR congestion controller.
func NewBBRCongestionController() *BBRCongestionController {
	return &BBRCongestionController{
		maxDatagramSize:  1200,
		mode:             bbrModeStartup,
		congestionWindow: 10 * 1200, // 10 packets initial window
		pacingGain:       2.89,      // Startup gain
		cwndGain:         2.0,
		minRTT:           time.Duration(math.MaxInt64),
		isInSlowStart:    true,
		bandwidthSamples: make([]bbrBandwidthSample, 0, 10),
	}
}

// OnPacketSent is called when a packet is sent.
func (c *BBRCongestionController) OnPacketSent(sentTime time.Time, bytesInFlight, bytes uint64, isRetransmittable bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.lastSendTime = sentTime
	c.lastSentPacket++
}

// OnPacketAcked is called when a packet is acknowledged.
func (c *BBRCongestionController) OnPacketAcked(ackedBytes uint64, priorInFlight uint64, eventTime time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()

	// Update bandwidth estimate
	if !c.lastSendTime.IsZero() {
		elapsed := eventTime.Sub(c.lastSendTime)
		if elapsed > 0 {
			bandwidth := uint64(float64(ackedBytes) / elapsed.Seconds())
			if bandwidth > c.maxBandwidth {
				c.maxBandwidth = bandwidth
				c.maxBandwidthRound = c.roundCount
			}
			c.bandwidthSamples = append(c.bandwidthSamples, bbrBandwidthSample{
				bandwidth: bandwidth,
				round:     c.roundCount,
			})
			// Keep only recent samples
			if len(c.bandwidthSamples) > 10 {
				c.bandwidthSamples = c.bandwidthSamples[1:]
			}
		}
	}

	c.updateCongestionWindow()
}

// OnPacketLost is called when a packet is considered lost.
func (c *BBRCongestionController) OnPacketLost(lostBytes uint64, priorInFlight uint64, eventTime time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()

	// BBR doesn't reduce cwnd on loss in the traditional way
	// It relies on bandwidth estimation instead
	c.isInSlowStart = false
	c.endRecoveryAt = c.lastSentPacket
}

// OnRetransmissionTimeout is called on retransmission timeout.
func (c *BBRCongestionController) OnRetransmissionTimeout(packetsRetransmitted bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if packetsRetransmitted {
		// On RTO, reset to minimum window
		c.congestionWindow = 2 * c.maxDatagramSize
		c.isInSlowStart = false
	}
}

// GetCongestionWindow returns the current congestion window in bytes.
func (c *BBRCongestionController) GetCongestionWindow() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.congestionWindow
}

// SetMaxDatagramSize sets the maximum datagram size.
func (c *BBRCongestionController) SetMaxDatagramSize(size uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.maxDatagramSize = size
}

// InSlowStart returns true if in slow start phase.
func (c *BBRCongestionController) InSlowStart() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.isInSlowStart
}

// InRecovery returns true if in recovery phase.
func (c *BBRCongestionController) InRecovery() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.endRecoveryAt > 0 && c.lastSentPacket <= c.endRecoveryAt
}

// MaybeExitSlowStart checks if we should exit slow start.
func (c *BBRCongestionController) MaybeExitSlowStart() {
	c.mu.Lock()
	defer c.mu.Unlock()

	// Exit slow start if bandwidth growth has stalled
	if len(c.bandwidthSamples) >= 3 {
		recent := c.bandwidthSamples[len(c.bandwidthSamples)-3:]
		if recent[2].bandwidth <= uint64(float64(recent[0].bandwidth)*1.25) {
			c.isInSlowStart = false
			c.mode = bbrModeDrain
		}
	}
}

func (c *BBRCongestionController) updateCongestionWindow() {
	if c.maxBandwidth == 0 || c.minRTT == time.Duration(math.MaxInt64) {
		return
	}

	// BDP = bandwidth * RTT
	bdp := uint64(float64(c.maxBandwidth) * c.minRTT.Seconds())

	// Set cwnd based on mode
	switch c.mode {
	case bbrModeStartup:
		c.congestionWindow = uint64(float64(bdp) * c.cwndGain)
	case bbrModeDrain:
		c.congestionWindow = bdp
	case bbrModeProbeBW:
		c.congestionWindow = uint64(float64(bdp) * c.cwndGain)
	case bbrModeProbeRTT:
		c.congestionWindow = 4 * c.maxDatagramSize
	}

	// Minimum window
	minWindow := 4 * c.maxDatagramSize
	if c.congestionWindow < minWindow {
		c.congestionWindow = minWindow
	}
}

// DCUBICCongestionController implements a modified CUBIC algorithm.
// This is similar to standard CUBIC but optimized for DNS tunneling.
type DCUBICCongestionController struct {
	mu sync.Mutex

	// Configuration
	maxDatagramSize uint64

	// CUBIC parameters
	beta float64 // Multiplicative decrease factor
	c    float64 // CUBIC parameter

	// State
	congestionWindow     uint64
	ssthresh             uint64
	wMax                 uint64    // Window size before last reduction
	epochStart           time.Time // Start of current congestion epoch
	originPoint          uint64    // Origin of the CUBIC function
	k                    float64   // Time to grow to wMax
	ackCnt               uint64    // Count of ACKs since last cwnd increase
	tcpFriendlyWindow    uint64    // TCP-friendly window size
	lastMaxCongestionWin uint64

	// Recovery state
	endRecoveryAt  uint64
	lastSentPacket uint64
	isInSlowStart  bool
}

// NewDCUBICCongestionController creates a new DCUBIC congestion controller.
func NewDCUBICCongestionController() *DCUBICCongestionController {
	initialWindow := uint64(10 * 1200)
	return &DCUBICCongestionController{
		maxDatagramSize:  1200,
		beta:             0.7, // More aggressive than standard CUBIC (0.7 vs 0.3)
		c:                0.4, // CUBIC constant
		congestionWindow: initialWindow,
		ssthresh:         math.MaxUint64,
		isInSlowStart:    true,
	}
}

// OnPacketSent is called when a packet is sent.
func (c *DCUBICCongestionController) OnPacketSent(sentTime time.Time, bytesInFlight, bytes uint64, isRetransmittable bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lastSentPacket++
}

// OnPacketAcked is called when a packet is acknowledged.
func (c *DCUBICCongestionController) OnPacketAcked(ackedBytes uint64, priorInFlight uint64, eventTime time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.isInSlowStart {
		// Slow start: increase by ackedBytes
		c.congestionWindow += ackedBytes
		if c.congestionWindow >= c.ssthresh {
			c.isInSlowStart = false
			c.epochStart = eventTime
		}
		return
	}

	// Congestion avoidance using CUBIC
	c.updateCUBIC(eventTime)
}

// OnPacketLost is called when a packet is considered lost.
func (c *DCUBICCongestionController) OnPacketLost(lostBytes uint64, priorInFlight uint64, eventTime time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()

	// Exit slow start
	c.isInSlowStart = false

	// Remember max window
	c.lastMaxCongestionWin = c.congestionWindow

	// Multiplicative decrease
	c.wMax = c.congestionWindow
	c.congestionWindow = uint64(float64(c.congestionWindow) * c.beta)
	c.ssthresh = c.congestionWindow

	// Minimum window
	minWindow := 2 * c.maxDatagramSize
	if c.congestionWindow < minWindow {
		c.congestionWindow = minWindow
	}

	// Reset epoch
	c.epochStart = eventTime
	c.k = c.calculateK()
	c.originPoint = c.wMax

	c.endRecoveryAt = c.lastSentPacket
}

// OnRetransmissionTimeout is called on retransmission timeout.
func (c *DCUBICCongestionController) OnRetransmissionTimeout(packetsRetransmitted bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if packetsRetransmitted {
		// Reset to minimum window
		c.congestionWindow = 2 * c.maxDatagramSize
		c.ssthresh = c.congestionWindow
		c.isInSlowStart = false
	}
}

// GetCongestionWindow returns the current congestion window in bytes.
func (c *DCUBICCongestionController) GetCongestionWindow() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.congestionWindow
}

// SetMaxDatagramSize sets the maximum datagram size.
func (c *DCUBICCongestionController) SetMaxDatagramSize(size uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.maxDatagramSize = size
}

// InSlowStart returns true if in slow start phase.
func (c *DCUBICCongestionController) InSlowStart() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.isInSlowStart
}

// InRecovery returns true if in recovery phase.
func (c *DCUBICCongestionController) InRecovery() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.endRecoveryAt > 0 && c.lastSentPacket <= c.endRecoveryAt
}

// MaybeExitSlowStart checks if we should exit slow start.
func (c *DCUBICCongestionController) MaybeExitSlowStart() {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.congestionWindow >= c.ssthresh {
		c.isInSlowStart = false
	}
}

func (c *DCUBICCongestionController) calculateK() float64 {
	// K = cubic_root(wMax * (1 - beta) / C)
	return math.Cbrt(float64(c.wMax) * (1 - c.beta) / c.c)
}

func (c *DCUBICCongestionController) updateCUBIC(now time.Time) {
	if c.epochStart.IsZero() {
		c.epochStart = now
		c.originPoint = c.congestionWindow
		c.k = 0
	}

	// Time since epoch start in seconds
	t := now.Sub(c.epochStart).Seconds()

	// CUBIC function: W(t) = C * (t - K)^3 + wMax
	target := c.c*math.Pow(t-c.k, 3) + float64(c.wMax)

	// TCP-friendly behavior
	tcpTarget := float64(c.congestionWindow) + (3*c.beta)/(2-c.beta)*t

	// Use the larger of CUBIC or TCP-friendly
	if target < tcpTarget {
		target = tcpTarget
	}

	// Update window
	if target > float64(c.congestionWindow) {
		c.congestionWindow = uint64(target)
	}
}

// NewCongestionController creates a new congestion controller based on the algorithm type.
func NewCongestionController(algorithm CongestionControlAlgorithm) CongestionController {
	switch algorithm {
	case CongestionControlBBR:
		return NewBBRCongestionController()
	case CongestionControlDCUBIC:
		return NewDCUBICCongestionController()
	case CongestionControlUnlimited:
		return NewUnlimitedCongestionController()
	default:
		// Default to BBR
		return NewBBRCongestionController()
	}
}
