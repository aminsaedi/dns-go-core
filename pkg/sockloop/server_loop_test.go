package sockloop

import (
	"context"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aminsaedi/dns-go-core/pkg/dns"
)

func TestDefaultServerLoopConfig(t *testing.T) {
	config := DefaultServerLoopConfig()

	if config == nil {
		t.Fatal("DefaultServerLoopConfig returned nil")
	}

	if config.BaseConfig == nil {
		t.Error("BaseConfig should not be nil")
	}

	if config.ListenAddr != ":53" {
		t.Errorf("ListenAddr = %s, want :53", config.ListenAddr)
	}

	if config.ResponseTimeout != 5*time.Second {
		t.Errorf("ResponseTimeout = %v, want 5s", config.ResponseTimeout)
	}
}

func TestNewServerLoop(t *testing.T) {
	codec := dns.NewServerCodec("example.com", 0)

	loop := NewServerLoop(nil, codec)

	if loop == nil {
		t.Fatal("NewServerLoop returned nil")
	}

	if loop.codec != codec {
		t.Error("Codec not set correctly")
	}
}

func TestServerLoopSetCallbacks(t *testing.T) {
	codec := dns.NewServerCodec("example.com", 0)
	loop := NewServerLoop(nil, codec)

	var queryCalled, errorCalled bool

	loop.SetCallbacks(
		func(peerAddr *net.UDPAddr, data []byte) ([]byte, error) {
			queryCalled = true
			return []byte("response"), nil
		},
		func(err error) {
			errorCalled = true
		},
	)

	// Verify callbacks are set
	if queryCalled || errorCalled {
		t.Error("Callbacks should not be called during SetCallbacks")
	}
}

func TestServerLoopStartStopErrRunning(t *testing.T) {
	config := &ServerLoopConfig{
		BaseConfig: DefaultLoopConfig(),
		ListenAddr: "127.0.0.1:0", // Use port 0 for automatic assignment
	}

	codec := dns.NewServerCodec("example.com", 0)
	loop := NewServerLoop(config, codec)

	// Start
	err := loop.Start()
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	// Verify address is set
	addr := loop.Addr()
	if addr == nil {
		t.Error("Addr() should not be nil after start")
	}

	// Start again should fail
	err = loop.Start()
	if err != ErrLoopRunning {
		t.Errorf("Second Start() error = %v, want ErrLoopRunning", err)
	}

	// Stop
	loop.Stop()

	// Verify state
	if loop.State() != LoopStateStopped {
		t.Errorf("State after stop = %v, want stopped", loop.State())
	}
}

func TestServerLoopAddr(t *testing.T) {
	codec := dns.NewServerCodec("example.com", 0)
	loop := NewServerLoop(nil, codec)

	// Before start
	addr := loop.Addr()
	if addr != nil {
		t.Error("Addr() should be nil before start")
	}
}

func TestServerLoopStats(t *testing.T) {
	codec := dns.NewServerCodec("example.com", 0)
	loop := NewServerLoop(nil, codec)

	// Record some stats
	loop.RecordReceive(100)
	loop.RecordSend(200)

	stats := loop.Stats()

	if stats.QueriesReceived != 1 {
		t.Errorf("QueriesReceived = %d, want 1", stats.QueriesReceived)
	}
	if stats.ResponsesSent != 1 {
		t.Errorf("ResponsesSent = %d, want 1", stats.ResponsesSent)
	}
}

func TestServerLoopSendResponseQueuing(t *testing.T) {
	config := &ServerLoopConfig{
		BaseConfig: DefaultLoopConfig(),
		ListenAddr: "127.0.0.1:0",
	}

	codec := dns.NewServerCodec("example.com", 0)
	loop := NewServerLoop(config, codec)

	// Create a mock raw query by creating a valid DNS query
	clientCodec := dns.NewClientCodec("example.com", 0)
	rawQuery, _, err := clientCodec.EncodeQuery([]byte("test"))
	if err != nil {
		t.Fatalf("EncodeQuery error = %v", err)
	}

	peerAddr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 12345}

	// Queue response
	loop.queueResponse(peerAddr, []byte("response"))

	// Verify packet is queued
	pkt := loop.sendQueue.Dequeue()
	if pkt == nil {
		t.Fatal("Response should be queued")
	}

	if pkt.PeerAddr.String() != peerAddr.String() {
		t.Errorf("PeerAddr = %s, want %s", pkt.PeerAddr, peerAddr)
	}

	// Test SendResponse method
	loop.SendResponse(peerAddr, rawQuery, []byte("test response"))

	// Test SendErrorResponse method
	loop.SendErrorResponse(peerAddr, rawQuery, dns.RcodeServerFailure)
}

func TestProcessQueryFunc(t *testing.T) {
	var receivedData []byte

	processFunc := ProcessQueryFunc(func(ctx context.Context, data []byte) ([]byte, error) {
		receivedData = data
		return []byte("response"), nil
	})

	peerAddr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 12345}

	result, err := processFunc(peerAddr, []byte("query"))
	if err != nil {
		t.Errorf("Process error = %v", err)
	}

	if string(receivedData) != "query" {
		t.Errorf("Received data = %s, want query", receivedData)
	}

	if string(result) != "response" {
		t.Errorf("Result = %s, want response", result)
	}
}

func TestServerLoopIntegration(t *testing.T) {
	config := &ServerLoopConfig{
		BaseConfig: DefaultLoopConfig(),
		ListenAddr: "127.0.0.1:0",
		Domain:     "example.com",
	}

	codec := dns.NewServerCodec("example.com", 0)
	loop := NewServerLoop(config, codec)

	var queryReceived atomic.Bool
	loop.SetCallbacks(
		func(peerAddr *net.UDPAddr, data []byte) ([]byte, error) {
			queryReceived.Store(true)
			return []byte("echo"), nil
		},
		func(err error) {},
	)

	// Start server
	err := loop.Start()
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer loop.Stop()

	serverAddr := loop.Addr().(*net.UDPAddr)

	// Create client and send query
	clientCodec := dns.NewClientCodec("example.com", 0)
	queryData, _, err := clientCodec.EncodeQuery([]byte("test"))
	if err != nil {
		t.Fatalf("EncodeQuery error = %v", err)
	}

	// Send query to server
	conn, err := net.DialUDP("udp", nil, serverAddr)
	if err != nil {
		t.Fatalf("DialUDP error = %v", err)
	}
	defer conn.Close()

	_, err = conn.Write(queryData)
	if err != nil {
		t.Fatalf("Write error = %v", err)
	}

	// Wait for processing
	time.Sleep(100 * time.Millisecond)

	// Query should have been received
	if !queryReceived.Load() {
		t.Error("Query should have been received by handler")
	}
}

func TestServerLoopStatsStructure(t *testing.T) {
	stats := ServerLoopStats{
		LoopStats: LoopStats{
			PacketsReceived: 100,
			PacketsSent:     90,
			BytesReceived:   10000,
			BytesSent:       9000,
		},
		QueriesReceived:    100,
		ResponsesSent:      85,
		ErrorResponsesSent: 5,
	}

	if stats.QueriesReceived != 100 {
		t.Error("QueriesReceived not set correctly")
	}
	if stats.ResponsesSent != 85 {
		t.Error("ResponsesSent not set correctly")
	}
	if stats.ErrorResponsesSent != 5 {
		t.Error("ErrorResponsesSent not set correctly")
	}
	if stats.PacketsReceived != 100 {
		t.Error("Base PacketsReceived not inherited correctly")
	}
}

func TestServerLoopConfigValidation(t *testing.T) {
	// Test with nil base config
	config := &ServerLoopConfig{
		BaseConfig: nil,
		ListenAddr: "127.0.0.1:0",
	}

	codec := dns.NewServerCodec("example.com", 0)
	loop := NewServerLoop(config, codec)

	// Should use default base config
	if loop.config.BaseConfig == nil {
		t.Error("BaseConfig should be set to default")
	}
}
