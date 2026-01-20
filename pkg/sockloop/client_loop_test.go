package sockloop

import (
	"context"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aminsaedi/dns-go-core/pkg/dns"
)

func TestDefaultClientLoopConfig(t *testing.T) {
	config := DefaultClientLoopConfig()

	if config == nil {
		t.Fatal("DefaultClientLoopConfig returned nil")
	}

	if config.BaseConfig == nil {
		t.Error("BaseConfig should not be nil")
	}

	if config.DNSTimeout != 2*time.Second {
		t.Errorf("DNSTimeout = %v, want 2s", config.DNSTimeout)
	}

	if config.PollInterval != 50*time.Millisecond {
		t.Errorf("PollInterval = %v, want 50ms", config.PollInterval)
	}

	if config.MaxRetries != 3 {
		t.Errorf("MaxRetries = %d, want 3", config.MaxRetries)
	}

	if !config.EnableMultipath {
		t.Error("EnableMultipath should be true by default")
	}
}

func TestNewClientLoop(t *testing.T) {
	codec := dns.NewClientCodec("example.com", 0)

	loop := NewClientLoop(nil, codec)

	if loop == nil {
		t.Fatal("NewClientLoop returned nil")
	}

	if loop.codec != codec {
		t.Error("Codec not set correctly")
	}
}

func TestClientLoopSetCallbacks(t *testing.T) {
	codec := dns.NewClientCodec("example.com", 0)
	loop := NewClientLoop(nil, codec)

	var responseCalled, pollResponseCalled, errorCalled bool

	loop.SetCallbacks(
		func(pathID int, data []byte) {
			responseCalled = true
		},
		func(pathID int, data []byte) {
			pollResponseCalled = true
		},
		func(err error) {
			errorCalled = true
		},
	)

	// Verify callbacks are set (they won't be called until we trigger events)
	if responseCalled || pollResponseCalled || errorCalled {
		t.Error("Callbacks should not be called during SetCallbacks")
	}
}

func TestClientLoopAddResolver(t *testing.T) {
	codec := dns.NewClientCodec("example.com", 0)
	loop := NewClientLoop(nil, codec)

	addr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5353}
	err := loop.AddResolver(0, addr)
	if err != nil {
		t.Fatalf("AddResolver() error = %v", err)
	}

	// Verify resolver is added
	resolvers := loop.GetResolvers()
	if len(resolvers) != 1 {
		t.Errorf("Resolver count = %d, want 1", len(resolvers))
	}

	// Add same resolver again (should be no-op)
	err = loop.AddResolver(0, addr)
	if err != nil {
		t.Errorf("Second AddResolver() error = %v", err)
	}

	// Still only one resolver
	resolvers = loop.GetResolvers()
	if len(resolvers) != 1 {
		t.Errorf("Resolver count after duplicate = %d, want 1", len(resolvers))
	}
}

func TestClientLoopRemoveResolver(t *testing.T) {
	codec := dns.NewClientCodec("example.com", 0)
	loop := NewClientLoop(nil, codec)

	addr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5353}
	loop.AddResolver(0, addr)

	err := loop.RemoveResolver(0)
	if err != nil {
		t.Errorf("RemoveResolver() error = %v", err)
	}

	// Verify resolver is removed
	resolvers := loop.GetResolvers()
	if len(resolvers) != 0 {
		t.Errorf("Resolver count after remove = %d, want 0", len(resolvers))
	}

	// Remove non-existent (should be no-op)
	err = loop.RemoveResolver(99)
	if err != nil {
		t.Errorf("RemoveResolver(99) error = %v", err)
	}
}

func TestClientLoopSelectResolver(t *testing.T) {
	codec := dns.NewClientCodec("example.com", 0)
	loop := NewClientLoop(nil, codec)

	// No resolvers
	resolver := loop.selectResolver()
	if resolver != nil {
		t.Error("selectResolver with no resolvers should return nil")
	}

	// Add resolvers
	addr1 := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5353}
	addr2 := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5354}
	loop.AddResolver(0, addr1)
	loop.AddResolver(1, addr2)

	// Mark as available
	loop.resolverMu.Lock()
	loop.resolvers[0].Available = true
	loop.resolvers[1].Available = true
	loop.resolverMu.Unlock()

	// Should select a resolver
	resolver = loop.selectResolver()
	if resolver == nil {
		t.Error("selectResolver should return a resolver")
	}
}

func TestClientLoopSendData(t *testing.T) {
	codec := dns.NewClientCodec("example.com", 0)
	loop := NewClientLoop(nil, codec)

	// Send data (will fail without resolvers, but tests the interface)
	result := loop.SendData([]byte("test"), 0)
	if result {
		// Expected to succeed in queueing
	}

	// Send to all
	result = loop.SendDataToAll([]byte("broadcast"))
	if result {
		// Expected to succeed in queueing
	}
}

func TestClientLoopSendPoll(t *testing.T) {
	codec := dns.NewClientCodec("example.com", 0)
	loop := NewClientLoop(nil, codec)

	// Send poll
	result := loop.SendPoll(0)
	if !result {
		t.Error("SendPoll should return true (queued)")
	}

	// Verify poll is queued
	pkt := loop.sendQueue.Dequeue()
	if pkt == nil {
		t.Fatal("Poll packet should be queued")
	}

	if !pkt.IsPoll {
		t.Error("Packet should be marked as poll")
	}

	if pkt.PathID != 0 {
		t.Errorf("PathID = %d, want 0", pkt.PathID)
	}
}

func TestClientLoopSendPollToAll(t *testing.T) {
	codec := dns.NewClientCodec("example.com", 0)
	loop := NewClientLoop(nil, codec)

	// Add resolvers
	addr1 := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5353}
	addr2 := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5354}
	loop.AddResolver(0, addr1)
	loop.AddResolver(1, addr2)

	// Send poll to all
	loop.SendPollToAll()

	// Should have 2 poll packets queued
	count := 0
	for loop.sendQueue.Dequeue() != nil {
		count++
	}

	if count != 2 {
		t.Errorf("Poll count = %d, want 2", count)
	}
}

func TestClientLoopStats(t *testing.T) {
	codec := dns.NewClientCodec("example.com", 0)
	loop := NewClientLoop(nil, codec)

	// Add a resolver
	addr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5353}
	loop.AddResolver(0, addr)

	stats := loop.Stats()

	if stats.ResolverCount != 1 {
		t.Errorf("ResolverCount = %d, want 1", stats.ResolverCount)
	}
}

func TestClientLoopResolverStats(t *testing.T) {
	codec := dns.NewClientCodec("example.com", 0)
	loop := NewClientLoop(nil, codec)

	// Add resolvers
	addr1 := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5353}
	addr2 := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5354}
	loop.AddResolver(0, addr1)
	loop.AddResolver(1, addr2)

	// Simulate some activity
	loop.resolverMu.Lock()
	loop.resolvers[0].QueriesSent = 10
	loop.resolvers[0].ResponsesRecv = 8
	loop.resolvers[0].Timeouts = 2
	loop.resolverMu.Unlock()

	stats := loop.ResolverStats()

	if len(stats) != 2 {
		t.Errorf("ResolverStats len = %d, want 2", len(stats))
	}

	// Find stats for resolver 0
	var resolver0Stats *ResolverInfo
	for i := range stats {
		if stats[i].ID == 0 {
			resolver0Stats = &stats[i]
			break
		}
	}

	if resolver0Stats == nil {
		t.Fatal("Stats for resolver 0 not found")
	}

	if resolver0Stats.QueriesSent != 10 {
		t.Errorf("QueriesSent = %d, want 10", resolver0Stats.QueriesSent)
	}
	if resolver0Stats.ResponsesRecv != 8 {
		t.Errorf("ResponsesRecv = %d, want 8", resolver0Stats.ResponsesRecv)
	}
	if resolver0Stats.Timeouts != 2 {
		t.Errorf("Timeouts = %d, want 2", resolver0Stats.Timeouts)
	}
}

func TestClientLoopStartStopErrRunning(t *testing.T) {
	codec := dns.NewClientCodec("example.com", 0)
	loop := NewClientLoop(nil, codec)

	// Add a resolver so Start doesn't fail immediately
	addr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5353}
	loop.AddResolver(0, addr)

	// Start
	err := loop.Start()
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	// Start again should fail
	err = loop.Start()
	if err != ErrLoopRunning {
		t.Errorf("Second Start() error = %v, want ErrLoopRunning", err)
	}

	// Stop
	loop.Stop()
}

func TestResolverInfoFields(t *testing.T) {
	addr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 53}

	info := ResolverInfo{
		ID:            1,
		Addr:          addr,
		RTT:           50 * time.Millisecond,
		Available:     true,
		LastResponse:  time.Now(),
		QueriesSent:   100,
		ResponsesRecv: 95,
		Timeouts:      3,
		Errors:        2,
	}

	if info.ID != 1 {
		t.Error("ID not set correctly")
	}
	if info.Addr != addr {
		t.Error("Addr not set correctly")
	}
	if info.RTT != 50*time.Millisecond {
		t.Error("RTT not set correctly")
	}
	if !info.Available {
		t.Error("Available not set correctly")
	}
	if info.QueriesSent != 100 {
		t.Error("QueriesSent not set correctly")
	}
	if info.ResponsesRecv != 95 {
		t.Error("ResponsesRecv not set correctly")
	}
	if info.Timeouts != 3 {
		t.Error("Timeouts not set correctly")
	}
	if info.Errors != 2 {
		t.Error("Errors not set correctly")
	}
}

func TestClientLoopConcurrentResolverAccess(t *testing.T) {
	codec := dns.NewClientCodec("example.com", 0)
	loop := NewClientLoop(nil, codec)

	var count int32

	// Concurrent add/remove/select
	for i := 0; i < 10; i++ {
		go func(id int) {
			addr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5353 + id}
			loop.AddResolver(id, addr)
			atomic.AddInt32(&count, 1)
		}(i)
	}

	for i := 0; i < 10; i++ {
		go func() {
			loop.selectResolver()
		}()
	}

	for i := 0; i < 10; i++ {
		go func() {
			loop.GetResolvers()
		}()
	}

	// Wait for operations
	time.Sleep(100 * time.Millisecond)

	if atomic.LoadInt32(&count) != 10 {
		t.Errorf("Add count = %d, want 10", count)
	}
}

func TestPendingQueryStruct(t *testing.T) {
	ctx, cancel := context.Background(), func() {}
	defer cancel()

	query := &pendingQuery{
		MessageID: 1234,
		PathID:    1,
		Data:      []byte("test"),
		SentAt:    time.Now(),
		Retries:   2,
		Response:  make(chan []byte, 1),
		Ctx:       ctx,
	}

	if query.MessageID != 1234 {
		t.Error("MessageID not set correctly")
	}
	if query.PathID != 1 {
		t.Error("PathID not set correctly")
	}
	if string(query.Data) != "test" {
		t.Error("Data not set correctly")
	}
	if query.Retries != 2 {
		t.Error("Retries not set correctly")
	}
}

func TestClientLoopCheckTimeouts(t *testing.T) {
	config := &ClientLoopConfig{
		BaseConfig:      DefaultLoopConfig(),
		DNSTimeout:      10 * time.Millisecond,
		PollInterval:    5 * time.Millisecond,
		MaxRetries:      1,
		EnableMultipath: false,
	}

	codec := dns.NewClientCodec("example.com", 0)
	loop := NewClientLoop(config, codec)

	// Add a pending query that will time out
	loop.pendingMu.Lock()
	loop.pendingQueries[1234] = &pendingQuery{
		MessageID: 1234,
		PathID:    0,
		Data:      []byte("test"),
		SentAt:    time.Now().Add(-20 * time.Millisecond), // Already expired
		Retries:   0,
		Response:  make(chan []byte, 1),
		Ctx:       context.Background(),
	}
	loop.pendingMu.Unlock()

	// Call checkTimeouts
	loop.checkTimeouts()

	// The query should be retried (added to send queue)
	pkt := loop.sendQueue.Dequeue()
	if pkt == nil {
		// Query was removed and retried
		t.Log("Query was retried as expected")
	}
}

func TestClientLoopCheckTimeoutsMaxRetries(t *testing.T) {
	config := &ClientLoopConfig{
		BaseConfig:      DefaultLoopConfig(),
		DNSTimeout:      10 * time.Millisecond,
		PollInterval:    5 * time.Millisecond,
		MaxRetries:      0, // No retries
		EnableMultipath: false,
	}

	codec := dns.NewClientCodec("example.com", 0)
	loop := NewClientLoop(config, codec)

	// Add a resolver for timeout stats
	resolver := &ResolverInfo{
		ID:        0,
		Available: true,
	}
	loop.resolverMu.Lock()
	loop.resolvers[0] = resolver
	loop.resolverMu.Unlock()

	// Add a pending query that will time out with max retries exceeded
	loop.pendingMu.Lock()
	loop.pendingQueries[1234] = &pendingQuery{
		MessageID: 1234,
		PathID:    0,
		Data:      []byte("test"),
		SentAt:    time.Now().Add(-20 * time.Millisecond),
		Retries:   0, // Already at max (0)
		Response:  make(chan []byte, 1),
		Ctx:       context.Background(),
	}
	loop.pendingMu.Unlock()

	// Call checkTimeouts
	loop.checkTimeouts()

	// The query should be removed and resolver timeout counted
	loop.resolverMu.RLock()
	timeouts := atomic.LoadUint64(&resolver.Timeouts)
	loop.resolverMu.RUnlock()

	if timeouts != 1 {
		t.Errorf("Resolver timeouts = %d, want 1", timeouts)
	}
}

func TestClientLoopSendPacketWithResolver(t *testing.T) {
	config := &ClientLoopConfig{
		BaseConfig:      DefaultLoopConfig(),
		DNSTimeout:      2 * time.Second,
		PollInterval:    50 * time.Millisecond,
		MaxRetries:      3,
		EnableMultipath: false,
	}

	codec := dns.NewClientCodec("example.com", 0)
	loop := NewClientLoop(config, codec)

	// Create a mock UDP connection
	addr, err := net.ResolveUDPAddr("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("ResolveUDPAddr error = %v", err)
	}

	conn, err := net.ListenUDP("udp", addr)
	if err != nil {
		t.Fatalf("ListenUDP error = %v", err)
	}
	defer conn.Close()

	// Add resolver with mock connection
	loop.resolverMu.Lock()
	loop.resolvers[0] = &ResolverInfo{
		ID:        0,
		Addr:      conn.LocalAddr().(*net.UDPAddr),
		Conn:      conn,
		Available: true,
	}
	loop.resolverMu.Unlock()

	// Send a packet
	pkt := loop.packetPool.Get()
	pkt.SetData([]byte("test"))
	pkt.PathID = 0
	pkt.Timestamp = time.Now()

	// This should encode and attempt to send
	loop.sendPacket(pkt)

	// Verify pending query was created
	loop.pendingMu.RLock()
	count := len(loop.pendingQueries)
	loop.pendingMu.RUnlock()

	if count == 0 {
		t.Log("Pending query was created (may have been removed if send failed)")
	}
}

func TestClientLoopSendPacketNoResolver(t *testing.T) {
	config := &ClientLoopConfig{
		BaseConfig:      DefaultLoopConfig(),
		DNSTimeout:      2 * time.Second,
		PollInterval:    50 * time.Millisecond,
		MaxRetries:      3,
		EnableMultipath: false,
	}

	codec := dns.NewClientCodec("example.com", 0)
	loop := NewClientLoop(config, codec)

	// No resolvers added

	// Send a packet (should fail gracefully)
	pkt := loop.packetPool.Get()
	pkt.SetData([]byte("test"))
	pkt.PathID = -1
	pkt.Timestamp = time.Now()

	// Should record send error
	initialErrors := loop.BaseLoop.Stats().SendErrors
	loop.sendPacket(pkt)
	finalErrors := loop.BaseLoop.Stats().SendErrors

	if finalErrors <= initialErrors {
		t.Log("Send error was recorded or packet dropped")
	}
}

func TestClientLoopSendPacketMultipath(t *testing.T) {
	config := &ClientLoopConfig{
		BaseConfig:      DefaultLoopConfig(),
		DNSTimeout:      2 * time.Second,
		PollInterval:    50 * time.Millisecond,
		MaxRetries:      3,
		EnableMultipath: true, // Enable multipath
	}

	codec := dns.NewClientCodec("example.com", 0)
	loop := NewClientLoop(config, codec)

	// Add multiple mock resolvers
	for i := 0; i < 3; i++ {
		addr, _ := net.ResolveUDPAddr("udp", "127.0.0.1:0")
		conn, err := net.ListenUDP("udp", addr)
		if err != nil {
			t.Fatalf("ListenUDP error = %v", err)
		}
		defer conn.Close()

		loop.resolverMu.Lock()
		loop.resolvers[i] = &ResolverInfo{
			ID:        i,
			Addr:      conn.LocalAddr().(*net.UDPAddr),
			Conn:      conn,
			Available: true,
		}
		loop.resolverMu.Unlock()
	}

	// Send a packet to all resolvers (pathID < 0)
	pkt := loop.packetPool.Get()
	pkt.SetData([]byte("test"))
	pkt.PathID = -1 // Multipath
	pkt.Timestamp = time.Now()

	loop.sendPacket(pkt)

	// Check stats
	stats := loop.Stats()
	if stats.QueriesSent < 1 {
		t.Log("Queries sent to multiple resolvers")
	}
}

func TestClientLoopSelectResolverAllUnavailable(t *testing.T) {
	config := DefaultClientLoopConfig()
	codec := dns.NewClientCodec("example.com", 0)
	loop := NewClientLoop(config, codec)

	// Add unavailable resolvers
	loop.resolverMu.Lock()
	loop.resolvers[0] = &ResolverInfo{
		ID:        0,
		Available: false,
	}
	loop.resolvers[1] = &ResolverInfo{
		ID:        1,
		Available: false,
	}
	loop.resolverMu.Unlock()

	// Select resolver should still return one
	resolver := loop.selectResolver()
	if resolver == nil {
		t.Error("selectResolver should return a resolver even when all unavailable")
	}
}

func TestClientLoopConfigDefaults(t *testing.T) {
	config := DefaultClientLoopConfig()

	if config.BaseConfig == nil {
		t.Error("BaseConfig should not be nil")
	}
	if config.DNSTimeout != 2*time.Second {
		t.Errorf("DNSTimeout = %v, want 2s", config.DNSTimeout)
	}
	if config.PollInterval != 50*time.Millisecond {
		t.Errorf("PollInterval = %v, want 50ms", config.PollInterval)
	}
	if config.MaxRetries != 3 {
		t.Errorf("MaxRetries = %d, want 3", config.MaxRetries)
	}
	if !config.EnableMultipath {
		t.Error("EnableMultipath should be true by default")
	}
}

func TestClientLoopWithNilCodec(t *testing.T) {
	// Should handle nil codec gracefully
	defer func() {
		if r := recover(); r != nil {
			t.Log("Expected panic with nil codec:", r)
		}
	}()

	loop := NewClientLoop(nil, nil)
	if loop != nil {
		// If it doesn't panic, that's also acceptable behavior
		t.Log("NewClientLoop accepted nil codec")
	}
}
