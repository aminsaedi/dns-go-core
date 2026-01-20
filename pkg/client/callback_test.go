package client

import (
	"context"
	"errors"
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
		{CallbackTypeConnected, "connected"},
		{CallbackTypeConnectionClosed, "connection_closed"},
		{CallbackTypeStreamData, "stream_data"},
		{CallbackTypeStreamOpened, "stream_opened"},
		{CallbackTypeStreamClosed, "stream_closed"},
		{CallbackTypeStreamReset, "stream_reset"},
		{CallbackTypePollResponse, "poll_response"},
		{CallbackTypePathAdded, "path_added"},
		{CallbackTypePathRemoved, "path_removed"},
		{CallbackTypeError, "error"},
		{CallbackType(99), "unknown"},
	}

	for _, tt := range tests {
		if got := tt.callbackType.String(); got != tt.want {
			t.Errorf("CallbackType(%d).String() = %s, want %s", tt.callbackType, got, tt.want)
		}
	}
}

func TestCallbackRegistry(t *testing.T) {
	registry := NewCallbackRegistry()

	if registry == nil {
		t.Fatal("NewCallbackRegistry returned nil")
	}

	// Register a handler
	called := false
	registry.Register(CallbackTypeConnected, func(event *CallbackEvent) {
		called = true
	})

	if !registry.HasHandlers(CallbackTypeConnected) {
		t.Error("HasHandlers should return true after registration")
	}

	if registry.HasHandlers(CallbackTypeStreamData) {
		t.Error("HasHandlers should return false for unregistered type")
	}

	// Trigger the callback
	registry.Trigger(&CallbackEvent{Type: CallbackTypeConnected})

	if !called {
		t.Error("Callback was not called")
	}
}

func TestCallbackRegistryMultipleHandlers(t *testing.T) {
	registry := NewCallbackRegistry()

	count := 0
	for i := 0; i < 3; i++ {
		registry.Register(CallbackTypeStreamData, func(event *CallbackEvent) {
			count++
		})
	}

	registry.Trigger(&CallbackEvent{Type: CallbackTypeStreamData})

	if count != 3 {
		t.Errorf("Expected 3 handlers to be called, got %d", count)
	}
}

func TestCallbackRegistryUnregister(t *testing.T) {
	registry := NewCallbackRegistry()

	called := false
	registry.Register(CallbackTypeConnected, func(event *CallbackEvent) {
		called = true
	})

	registry.Unregister(CallbackTypeConnected)

	if registry.HasHandlers(CallbackTypeConnected) {
		t.Error("HasHandlers should return false after unregister")
	}

	registry.Trigger(&CallbackEvent{Type: CallbackTypeConnected})

	if called {
		t.Error("Callback should not be called after unregister")
	}
}

func TestCallbackRegistryTriggerNil(t *testing.T) {
	registry := NewCallbackRegistry()

	// Should not panic
	registry.Trigger(nil)
}

func TestCallbackRegistryRegisterNil(t *testing.T) {
	registry := NewCallbackRegistry()

	// Should not add nil handler
	registry.Register(CallbackTypeConnected, nil)

	if registry.HasHandlers(CallbackTypeConnected) {
		t.Error("Nil handler should not be registered")
	}
}

func TestCallbackRegistryTriggerAsync(t *testing.T) {
	registry := NewCallbackRegistry()

	var called int32
	var wg sync.WaitGroup
	wg.Add(3)

	for i := 0; i < 3; i++ {
		registry.Register(CallbackTypeStreamData, func(event *CallbackEvent) {
			atomic.AddInt32(&called, 1)
			wg.Done()
		})
	}

	registry.TriggerAsync(&CallbackEvent{Type: CallbackTypeStreamData})

	// Wait for async handlers
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		// Success
	case <-time.After(time.Second):
		t.Error("Async handlers did not complete in time")
	}

	if atomic.LoadInt32(&called) != 3 {
		t.Errorf("Expected 3 async handlers to be called, got %d", called)
	}
}

func TestCallbackRegistryConcurrent(t *testing.T) {
	registry := NewCallbackRegistry()

	var count int32
	registry.Register(CallbackTypeStreamData, func(event *CallbackEvent) {
		atomic.AddInt32(&count, 1)
	})

	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			registry.Trigger(&CallbackEvent{Type: CallbackTypeStreamData})
		}()
	}

	wg.Wait()

	if atomic.LoadInt32(&count) != 100 {
		t.Errorf("Expected 100 triggers, got %d", count)
	}
}

func TestCallbackEventFields(t *testing.T) {
	ctx := context.Background()
	testErr := errors.New("test error")
	data := []byte("test data")

	event := &CallbackEvent{
		Type:     CallbackTypeStreamData,
		StreamID: 42,
		PathID:   1,
		Data:     data,
		Error:    testErr,
		Context:  ctx,
	}

	if event.Type != CallbackTypeStreamData {
		t.Errorf("Type = %v, want StreamData", event.Type)
	}
	if event.StreamID != 42 {
		t.Errorf("StreamID = %d, want 42", event.StreamID)
	}
	if event.PathID != 1 {
		t.Errorf("PathID = %d, want 1", event.PathID)
	}
	if string(event.Data) != "test data" {
		t.Errorf("Data = %s, want 'test data'", event.Data)
	}
	if event.Error != testErr {
		t.Errorf("Error = %v, want %v", event.Error, testErr)
	}
	if event.Context != ctx {
		t.Error("Context not set correctly")
	}
}

func TestDefaultClientCallbacks(t *testing.T) {
	callbacks := DefaultClientCallbacks()

	if callbacks == nil {
		t.Fatal("DefaultClientCallbacks returned nil")
	}

	// All callbacks should be no-ops (not nil)
	callbacks.OnConnected()
	callbacks.OnConnectionClosed(nil)
	callbacks.OnStreamData(0, nil)
	callbacks.OnStreamOpened(0)
	callbacks.OnStreamClosed(0)
	callbacks.OnStreamReset(0, 0)
	callbacks.OnPollResponse(0, nil)
	callbacks.OnPathAdded(0)
	callbacks.OnPathRemoved(0)
	callbacks.OnError(nil)
}

func TestClientCallbacksToRegistry(t *testing.T) {
	var connectedCalled bool
	var closedErr error
	var streamDataID int64
	var streamDataBytes []byte

	callbacks := &ClientCallbacks{
		OnConnected: func() {
			connectedCalled = true
		},
		OnConnectionClosed: func(err error) {
			closedErr = err
		},
		OnStreamData: func(id int64, data []byte) {
			streamDataID = id
			streamDataBytes = data
		},
	}

	registry := callbacks.ToRegistry()

	// Test OnConnected
	registry.Trigger(&CallbackEvent{Type: CallbackTypeConnected})
	if !connectedCalled {
		t.Error("OnConnected was not called")
	}

	// Test OnConnectionClosed
	testErr := errors.New("test")
	registry.Trigger(&CallbackEvent{Type: CallbackTypeConnectionClosed, Error: testErr})
	if closedErr != testErr {
		t.Error("OnConnectionClosed error not passed correctly")
	}

	// Test OnStreamData
	registry.Trigger(&CallbackEvent{
		Type:     CallbackTypeStreamData,
		StreamID: 42,
		Data:     []byte("hello"),
	})
	if streamDataID != 42 {
		t.Errorf("StreamData ID = %d, want 42", streamDataID)
	}
	if string(streamDataBytes) != "hello" {
		t.Errorf("StreamData bytes = %s, want 'hello'", streamDataBytes)
	}
}

func TestStreamCallback(t *testing.T) {
	var dataReceived []byte
	var closeCalled bool
	var errorReceived error

	callback := &StreamCallback{
		OnData: func(data []byte) {
			dataReceived = data
		},
		OnClose: func() {
			closeCalled = true
		},
		OnError: func(err error) {
			errorReceived = err
		},
	}

	handler := NewStreamCallbackHandler(1, callback)

	// Test HandleData
	handler.HandleData([]byte("test"))
	if string(dataReceived) != "test" {
		t.Errorf("Data = %s, want 'test'", dataReceived)
	}

	// Test HandleClose
	handler.HandleClose()
	if !closeCalled {
		t.Error("Close was not called")
	}

	// Test HandleError
	testErr := errors.New("test error")
	handler.HandleError(testErr)
	if errorReceived != testErr {
		t.Error("Error not passed correctly")
	}
}

func TestStreamCallbackRegistry(t *testing.T) {
	registry := NewStreamCallbackRegistry()

	var dataReceived []byte
	registry.Register(42, &StreamCallback{
		OnData: func(data []byte) {
			dataReceived = data
		},
	})

	// Trigger data
	registry.TriggerData(42, []byte("hello"))
	if string(dataReceived) != "hello" {
		t.Errorf("Data = %s, want 'hello'", dataReceived)
	}

	// Get handler
	handler := registry.Get(42)
	if handler == nil {
		t.Error("Get returned nil")
	}

	// Trigger close (removes handler)
	registry.TriggerClose(42)
	handler = registry.Get(42)
	if handler != nil {
		t.Error("Handler should be removed after close")
	}
}

func TestStreamCallbackRegistryUnregister(t *testing.T) {
	registry := NewStreamCallbackRegistry()

	registry.Register(42, &StreamCallback{
		OnData: func(data []byte) {},
	})

	registry.Unregister(42)

	handler := registry.Get(42)
	if handler != nil {
		t.Error("Handler should be removed after unregister")
	}
}

func TestStreamCallbackRegistryConcurrent(t *testing.T) {
	registry := NewStreamCallbackRegistry()

	var count int32

	// Register handlers
	for i := int64(0); i < 10; i++ {
		registry.Register(i, &StreamCallback{
			OnData: func(data []byte) {
				atomic.AddInt32(&count, 1)
			},
		})
	}

	// Trigger concurrently
	var wg sync.WaitGroup
	for i := int64(0); i < 10; i++ {
		wg.Add(1)
		go func(id int64) {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				registry.TriggerData(id, []byte("x"))
			}
		}(i)
	}

	wg.Wait()

	if atomic.LoadInt32(&count) != 100 {
		t.Errorf("Expected 100 triggers, got %d", count)
	}
}

func TestStreamCallbackHandlerNilCallback(t *testing.T) {
	handler := NewStreamCallbackHandler(1, nil)

	// Should not panic with nil callback
	handler.HandleData([]byte("test"))
	handler.HandleClose()
	handler.HandleError(errors.New("test"))
}

func TestStreamCallbackNilFunctions(t *testing.T) {
	callback := &StreamCallback{
		OnData:  nil,
		OnClose: nil,
		OnError: nil,
	}

	handler := NewStreamCallbackHandler(1, callback)

	// Should not panic with nil functions
	handler.HandleData([]byte("test"))
	handler.HandleClose()
	handler.HandleError(errors.New("test"))
}

func TestStreamCallbackRegistryTriggerError(t *testing.T) {
	registry := NewStreamCallbackRegistry()

	var errorReceived error
	registry.Register(42, &StreamCallback{
		OnError: func(err error) {
			errorReceived = err
		},
	})

	testErr := errors.New("test error")
	registry.TriggerError(42, testErr)

	if errorReceived != testErr {
		t.Errorf("Error = %v, want %v", errorReceived, testErr)
	}

	// Test triggering on non-existent stream (should not panic)
	registry.TriggerError(999, errors.New("non-existent"))
}

func TestStreamCallbackRegistryTriggerDataNonExistent(t *testing.T) {
	registry := NewStreamCallbackRegistry()

	// Should not panic when triggering on non-existent stream
	registry.TriggerData(999, []byte("test"))
	registry.TriggerClose(999)
	registry.TriggerError(999, errors.New("test"))
}

func TestCallbackEventWithAllFields(t *testing.T) {
	ctx := context.Background()
	testErr := errors.New("test error")

	event := &CallbackEvent{
		Type:     CallbackTypeStreamData,
		StreamID: 123,
		PathID:   2,
		Data:     []byte("test data"),
		Error:    testErr,
		Context:  ctx,
	}

	if event.Type != CallbackTypeStreamData {
		t.Error("Type not set correctly")
	}
	if event.StreamID != 123 {
		t.Errorf("StreamID = %d, want 123", event.StreamID)
	}
	if event.PathID != 2 {
		t.Errorf("PathID = %d, want 2", event.PathID)
	}
}

func TestCallbackTypeAllValues(t *testing.T) {
	types := []CallbackType{
		CallbackTypeConnected,
		CallbackTypeConnectionClosed,
		CallbackTypeStreamOpened,
		CallbackTypeStreamClosed,
		CallbackTypeStreamData,
		CallbackTypeStreamReset,
		CallbackTypePollResponse,
		CallbackTypePathAdded,
		CallbackTypePathRemoved,
		CallbackTypeError,
	}

	for _, ct := range types {
		s := ct.String()
		if s == "" {
			t.Errorf("CallbackType %d has empty string representation", ct)
		}
	}
}

func TestCallbackRegistryRegisterMultipleHandlers(t *testing.T) {
	registry := NewCallbackRegistry()

	var count int
	handler := func(event *CallbackEvent) {
		count++
	}

	// Register multiple handlers for same type
	registry.Register(CallbackTypeConnected, handler)
	registry.Register(CallbackTypeConnected, handler)
	registry.Register(CallbackTypeConnected, handler)

	// Trigger
	registry.Trigger(&CallbackEvent{Type: CallbackTypeConnected})

	if count != 3 {
		t.Errorf("count = %d, want 3", count)
	}
}

func TestClientCallbacksToRegistryComplete(t *testing.T) {
	var onStreamOpenedID int64
	var onStreamClosedID int64
	var onStreamResetID int64
	var onPollResponsePathID int
	var onPollResponseData []byte
	var onPathAddedID int
	var onPathRemovedID int
	var onErrorErr error

	callbacks := &ClientCallbacks{
		OnStreamOpened: func(id int64) {
			onStreamOpenedID = id
		},
		OnStreamClosed: func(id int64) {
			onStreamClosedID = id
		},
		OnStreamReset: func(id int64, code uint64) {
			onStreamResetID = id
			_ = code // Use code to avoid unused variable warning
		},
		OnPollResponse: func(pathID int, data []byte) {
			onPollResponsePathID = pathID
			onPollResponseData = data
		},
		OnPathAdded: func(pathID int) {
			onPathAddedID = pathID
		},
		OnPathRemoved: func(pathID int) {
			onPathRemovedID = pathID
		},
		OnError: func(err error) {
			onErrorErr = err
		},
	}

	registry := callbacks.ToRegistry()

	// Test OnStreamOpened
	registry.Trigger(&CallbackEvent{Type: CallbackTypeStreamOpened, StreamID: 10})
	if onStreamOpenedID != 10 {
		t.Errorf("OnStreamOpened ID = %d, want 10", onStreamOpenedID)
	}

	// Test OnStreamClosed
	registry.Trigger(&CallbackEvent{Type: CallbackTypeStreamClosed, StreamID: 20})
	if onStreamClosedID != 20 {
		t.Errorf("OnStreamClosed ID = %d, want 20", onStreamClosedID)
	}

	// Test OnStreamReset
	registry.Trigger(&CallbackEvent{Type: CallbackTypeStreamReset, StreamID: 30, Data: make([]byte, 8)})
	if onStreamResetID != 30 {
		t.Errorf("OnStreamReset ID = %d, want 30", onStreamResetID)
	}

	// Test OnPollResponse
	registry.Trigger(&CallbackEvent{Type: CallbackTypePollResponse, PathID: 5, Data: []byte("poll")})
	if onPollResponsePathID != 5 {
		t.Errorf("OnPollResponse PathID = %d, want 5", onPollResponsePathID)
	}
	if string(onPollResponseData) != "poll" {
		t.Errorf("OnPollResponse Data = %s, want 'poll'", onPollResponseData)
	}

	// Test OnPathAdded
	registry.Trigger(&CallbackEvent{Type: CallbackTypePathAdded, PathID: 3})
	if onPathAddedID != 3 {
		t.Errorf("OnPathAdded ID = %d, want 3", onPathAddedID)
	}

	// Test OnPathRemoved
	registry.Trigger(&CallbackEvent{Type: CallbackTypePathRemoved, PathID: 4})
	if onPathRemovedID != 4 {
		t.Errorf("OnPathRemoved ID = %d, want 4", onPathRemovedID)
	}

	// Test OnError
	testErr := errors.New("test error")
	registry.Trigger(&CallbackEvent{Type: CallbackTypeError, Error: testErr})
	if onErrorErr != testErr {
		t.Errorf("OnError = %v, want %v", onErrorErr, testErr)
	}
}
