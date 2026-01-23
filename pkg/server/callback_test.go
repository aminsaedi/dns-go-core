package server

import (
	"context"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestCallbackTypeString(t *testing.T) {
	tests := []struct {
		callbackType CallbackType
		want         string
	}{
		{CallbackTypeServerStarted, "server_started"},
		{CallbackTypeServerStopped, "server_stopped"},
		{CallbackTypeConnectionAccepted, "connection_accepted"},
		{CallbackTypeConnectionClosed, "connection_closed"},
		{CallbackTypeStreamOpened, "stream_opened"},
		{CallbackTypeStreamClosed, "stream_closed"},
		{CallbackTypeStreamData, "stream_data"},
		{CallbackTypeUpstreamConnected, "upstream_connected"},
		{CallbackTypeUpstreamDisconnected, "upstream_disconnected"},
		{CallbackTypeQueryReceived, "query_received"},
		{CallbackTypeResponseSent, "response_sent"},
		{CallbackTypeError, "error"},
		{CallbackType(99), "unknown"},
	}

	for _, tt := range tests {
		if got := tt.callbackType.String(); got != tt.want {
			t.Errorf("CallbackType(%d).String() = %s, want %s", tt.callbackType, got, tt.want)
		}
	}
}

func TestNewCallbackRegistry(t *testing.T) {
	registry := NewCallbackRegistry()
	if registry == nil {
		t.Fatal("expected registry, got nil")
	}
}

func TestCallbackRegistryRegister(t *testing.T) {
	registry := NewCallbackRegistry()

	called := false
	handler := func(event *CallbackEvent) {
		called = true
	}

	registry.Register(CallbackTypeServerStarted, handler)

	if !registry.HasHandlers(CallbackTypeServerStarted) {
		t.Error("expected HasHandlers to return true")
	}

	// Trigger should call handler
	registry.Trigger(&CallbackEvent{Type: CallbackTypeServerStarted})

	if !called {
		t.Error("expected handler to be called")
	}
}

func TestCallbackRegistryRegisterNil(t *testing.T) {
	registry := NewCallbackRegistry()

	// Should not panic
	registry.Register(CallbackTypeServerStarted, nil)

	if registry.HasHandlers(CallbackTypeServerStarted) {
		t.Error("expected no handlers for nil registration")
	}
}

func TestCallbackRegistryUnregister(t *testing.T) {
	registry := NewCallbackRegistry()

	registry.Register(CallbackTypeServerStarted, func(event *CallbackEvent) {})

	registry.Unregister(CallbackTypeServerStarted)

	if registry.HasHandlers(CallbackTypeServerStarted) {
		t.Error("expected no handlers after unregister")
	}
}

func TestCallbackRegistryTriggerNil(t *testing.T) {
	registry := NewCallbackRegistry()

	// Should not panic
	registry.Trigger(nil)
}

func TestCallbackRegistryMultipleHandlers(t *testing.T) {
	registry := NewCallbackRegistry()

	count := 0
	handler1 := func(event *CallbackEvent) { count++ }
	handler2 := func(event *CallbackEvent) { count++ }
	handler3 := func(event *CallbackEvent) { count++ }

	registry.Register(CallbackTypeServerStarted, handler1)
	registry.Register(CallbackTypeServerStarted, handler2)
	registry.Register(CallbackTypeServerStarted, handler3)

	registry.Trigger(&CallbackEvent{Type: CallbackTypeServerStarted})

	if count != 3 {
		t.Errorf("expected 3 handler calls, got %d", count)
	}
}

func TestCallbackRegistryTriggerAsync(t *testing.T) {
	registry := NewCallbackRegistry()

	var wg sync.WaitGroup
	wg.Add(1)

	registry.Register(CallbackTypeServerStarted, func(event *CallbackEvent) {
		defer wg.Done()
		time.Sleep(10 * time.Millisecond)
	})

	registry.TriggerAsync(&CallbackEvent{Type: CallbackTypeServerStarted})

	// Wait for async handler
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		// Good
	case <-time.After(100 * time.Millisecond):
		t.Error("async handler did not complete")
	}
}

func TestCallbackRegistryTriggerAsyncNil(t *testing.T) {
	registry := NewCallbackRegistry()

	// Should not panic
	registry.TriggerAsync(nil)
}

func TestCallbackRegistryHasHandlers(t *testing.T) {
	registry := NewCallbackRegistry()

	if registry.HasHandlers(CallbackTypeServerStarted) {
		t.Error("expected no handlers initially")
	}

	registry.Register(CallbackTypeServerStarted, func(event *CallbackEvent) {})

	if !registry.HasHandlers(CallbackTypeServerStarted) {
		t.Error("expected handlers after registration")
	}

	if registry.HasHandlers(CallbackTypeServerStopped) {
		t.Error("expected no handlers for unregistered type")
	}
}

func TestDefaultServerCallbacks(t *testing.T) {
	callbacks := DefaultServerCallbacks()

	// All should be non-nil and callable without panic
	callbacks.OnServerStarted()
	callbacks.OnServerStopped(nil)
	callbacks.OnConnectionAccepted("", nil)
	callbacks.OnConnectionClosed("")
	callbacks.OnStreamOpened("", 0)
	callbacks.OnStreamClosed("", 0)
	callbacks.OnStreamData("", 0, nil)
	callbacks.OnUpstreamConnected("", 0, nil)
	callbacks.OnUpstreamDisconnected("", 0)
	callbacks.OnQueryReceived(nil, 0)
	callbacks.OnResponseSent(nil, 0)
	callbacks.OnError(nil)
}

func TestServerCallbacksToRegistry(t *testing.T) {
	startedCalled := false
	stoppedCalled := false
	connAcceptedCalled := false
	streamOpenedCalled := false

	callbacks := &ServerCallbacks{
		OnServerStarted: func() {
			startedCalled = true
		},
		OnServerStopped: func(err error) {
			stoppedCalled = true
		},
		OnConnectionAccepted: func(connID string, addr *net.UDPAddr) {
			connAcceptedCalled = true
		},
		OnStreamOpened: func(connID string, streamID int64) {
			streamOpenedCalled = true
		},
	}

	registry := callbacks.ToRegistry()

	// Trigger events
	registry.Trigger(&CallbackEvent{Type: CallbackTypeServerStarted})
	registry.Trigger(&CallbackEvent{Type: CallbackTypeServerStopped})
	registry.Trigger(&CallbackEvent{Type: CallbackTypeConnectionAccepted})
	registry.Trigger(&CallbackEvent{Type: CallbackTypeStreamOpened})

	if !startedCalled {
		t.Error("expected OnServerStarted to be called")
	}
	if !stoppedCalled {
		t.Error("expected OnServerStopped to be called")
	}
	if !connAcceptedCalled {
		t.Error("expected OnConnectionAccepted to be called")
	}
	if !streamOpenedCalled {
		t.Error("expected OnStreamOpened to be called")
	}
}

func TestServerCallbacksToRegistryAllCallbacks(t *testing.T) {
	callbacks := &ServerCallbacks{
		OnServerStarted:        func() {},
		OnServerStopped:        func(error) {},
		OnConnectionAccepted:   func(string, *net.UDPAddr) {},
		OnConnectionClosed:     func(string) {},
		OnStreamOpened:         func(string, int64) {},
		OnStreamClosed:         func(string, int64) {},
		OnStreamData:           func(string, int64, []byte) {},
		OnUpstreamConnected:    func(string, int64, net.Addr) {},
		OnUpstreamDisconnected: func(string, int64) {},
		OnQueryReceived:        func(*net.UDPAddr, int) {},
		OnResponseSent:         func(*net.UDPAddr, int) {},
		OnError:                func(error) {},
	}

	registry := callbacks.ToRegistry()

	// Verify all callback types have handlers
	expectedTypes := []CallbackType{
		CallbackTypeServerStarted,
		CallbackTypeServerStopped,
		CallbackTypeConnectionAccepted,
		CallbackTypeConnectionClosed,
		CallbackTypeStreamOpened,
		CallbackTypeStreamClosed,
		CallbackTypeStreamData,
		CallbackTypeUpstreamConnected,
		CallbackTypeUpstreamDisconnected,
		CallbackTypeQueryReceived,
		CallbackTypeResponseSent,
		CallbackTypeError,
	}

	for _, ct := range expectedTypes {
		if !registry.HasHandlers(ct) {
			t.Errorf("expected handlers for %s", ct.String())
		}
	}
}

func TestCallbackEvent(t *testing.T) {
	event := &CallbackEvent{
		Type:         CallbackTypeStreamData,
		ConnectionID: "conn-1",
		StreamID:     123,
		PeerAddr:     &net.UDPAddr{IP: net.ParseIP("192.168.1.1"), Port: 12345},
		Data:         []byte("test data"),
		ByteCount:    100,
		Context:      context.Background(),
	}

	if event.Type != CallbackTypeStreamData {
		t.Error("Type mismatch")
	}
	if event.ConnectionID != "conn-1" {
		t.Error("ConnectionID mismatch")
	}
	if event.StreamID != 123 {
		t.Error("StreamID mismatch")
	}
	if event.PeerAddr.Port != 12345 {
		t.Error("PeerAddr mismatch")
	}
	if string(event.Data) != "test data" {
		t.Error("Data mismatch")
	}
	if event.ByteCount != 100 {
		t.Error("ByteCount mismatch")
	}
}

// ConnectionCallback tests

func TestNewConnectionCallbackHandler(t *testing.T) {
	callback := &ConnectionCallback{
		OnStreamOpened: func(streamID int64) {},
	}

	handler := NewConnectionCallbackHandler("conn-1", callback)
	if handler == nil {
		t.Fatal("expected handler, got nil")
	}
}

func TestConnectionCallbackHandlerEvents(t *testing.T) {
	streamOpenedID := int64(-1)
	streamClosedID := int64(-1)
	streamDataID := int64(-1)
	var streamData []byte
	connClosed := false
	var errorReceived error

	callback := &ConnectionCallback{
		OnStreamOpened: func(streamID int64) {
			streamOpenedID = streamID
		},
		OnStreamClosed: func(streamID int64) {
			streamClosedID = streamID
		},
		OnStreamData: func(streamID int64, data []byte) {
			streamDataID = streamID
			streamData = data
		},
		OnConnectionClosed: func() {
			connClosed = true
		},
		OnError: func(err error) {
			errorReceived = err
		},
	}

	handler := NewConnectionCallbackHandler("conn-1", callback)

	handler.HandleStreamOpened(1)
	if streamOpenedID != 1 {
		t.Errorf("expected streamOpenedID=1, got %d", streamOpenedID)
	}

	handler.HandleStreamClosed(2)
	if streamClosedID != 2 {
		t.Errorf("expected streamClosedID=2, got %d", streamClosedID)
	}

	handler.HandleStreamData(3, []byte("test"))
	if streamDataID != 3 || string(streamData) != "test" {
		t.Error("HandleStreamData failed")
	}

	handler.HandleConnectionClosed()
	if !connClosed {
		t.Error("expected connection closed")
	}

	testErr := ErrServerClosed
	handler.HandleError(testErr)
	if errorReceived != testErr {
		t.Errorf("expected error %v, got %v", testErr, errorReceived)
	}
}

func TestConnectionCallbackHandlerNilCallback(t *testing.T) {
	handler := NewConnectionCallbackHandler("conn-1", nil)

	// Should not panic with nil callback
	handler.HandleStreamOpened(1)
	handler.HandleStreamClosed(1)
	handler.HandleStreamData(1, []byte("data"))
	handler.HandleConnectionClosed()
	handler.HandleError(nil)
}

// ConnectionCallbackRegistry tests

func TestNewConnectionCallbackRegistry(t *testing.T) {
	registry := NewConnectionCallbackRegistry()
	if registry == nil {
		t.Fatal("expected registry, got nil")
	}
}

func TestConnectionCallbackRegistryRegister(t *testing.T) {
	registry := NewConnectionCallbackRegistry()

	callback := &ConnectionCallback{
		OnStreamOpened: func(streamID int64) {},
	}

	registry.Register("conn-1", callback)

	handler := registry.Get("conn-1")
	if handler == nil {
		t.Error("expected handler after registration")
	}
}

func TestConnectionCallbackRegistryRegisterNil(t *testing.T) {
	registry := NewConnectionCallbackRegistry()

	registry.Register("conn-1", nil)

	handler := registry.Get("conn-1")
	if handler != nil {
		t.Error("expected no handler for nil registration")
	}
}

func TestConnectionCallbackRegistryUnregister(t *testing.T) {
	registry := NewConnectionCallbackRegistry()

	callback := &ConnectionCallback{}
	registry.Register("conn-1", callback)
	registry.Unregister("conn-1")

	handler := registry.Get("conn-1")
	if handler != nil {
		t.Error("expected no handler after unregister")
	}
}

func TestConnectionCallbackRegistryTriggers(t *testing.T) {
	registry := NewConnectionCallbackRegistry()

	openedCount := 0
	closedCount := 0
	dataCount := 0
	connClosedCount := 0
	errorCount := 0

	callback := &ConnectionCallback{
		OnStreamOpened: func(streamID int64) {
			openedCount++
		},
		OnStreamClosed: func(streamID int64) {
			closedCount++
		},
		OnStreamData: func(streamID int64, data []byte) {
			dataCount++
		},
		OnConnectionClosed: func() {
			connClosedCount++
		},
		OnError: func(err error) {
			errorCount++
		},
	}

	registry.Register("conn-1", callback)

	registry.TriggerStreamOpened("conn-1", 1)
	if openedCount != 1 {
		t.Errorf("expected openedCount=1, got %d", openedCount)
	}

	registry.TriggerStreamClosed("conn-1", 1)
	if closedCount != 1 {
		t.Errorf("expected closedCount=1, got %d", closedCount)
	}

	registry.TriggerStreamData("conn-1", 1, []byte("data"))
	if dataCount != 1 {
		t.Errorf("expected dataCount=1, got %d", dataCount)
	}

	registry.TriggerError("conn-1", nil)
	if errorCount != 1 {
		t.Errorf("expected errorCount=1, got %d", errorCount)
	}

	// TriggerConnectionClosed also unregisters
	registry.TriggerConnectionClosed("conn-1")
	if connClosedCount != 1 {
		t.Errorf("expected connClosedCount=1, got %d", connClosedCount)
	}

	// Handler should be unregistered
	if registry.Get("conn-1") != nil {
		t.Error("expected handler to be unregistered after TriggerConnectionClosed")
	}
}

func TestConnectionCallbackRegistryTriggerNonExistent(t *testing.T) {
	registry := NewConnectionCallbackRegistry()

	// Should not panic
	registry.TriggerStreamOpened("nonexistent", 1)
	registry.TriggerStreamClosed("nonexistent", 1)
	registry.TriggerStreamData("nonexistent", 1, nil)
	registry.TriggerConnectionClosed("nonexistent")
	registry.TriggerError("nonexistent", nil)
}

func TestCallbackRegistryConcurrency(t *testing.T) {
	registry := NewCallbackRegistry()

	var wg sync.WaitGroup
	var count atomic.Int64

	// Register handler
	registry.Register(CallbackTypeStreamData, func(event *CallbackEvent) {
		// Simulate some work
		time.Sleep(1 * time.Millisecond)
	})

	// Trigger many events concurrently
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			registry.Trigger(&CallbackEvent{Type: CallbackTypeStreamData})
			count.Add(1)
		}()
	}

	wg.Wait()

	if count.Load() != 100 {
		t.Errorf("expected 100 triggers, got %d", count.Load())
	}
}
