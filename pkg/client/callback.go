package client

import (
	"context"
	"sync"
)

// CallbackType identifies the type of callback event
type CallbackType int

const (
	// CallbackTypeConnected is called when the QUIC connection is established
	CallbackTypeConnected CallbackType = iota

	// CallbackTypeConnectionClosed is called when the QUIC connection is closed
	CallbackTypeConnectionClosed

	// CallbackTypeStreamData is called when data is received on a stream
	CallbackTypeStreamData

	// CallbackTypeStreamOpened is called when a new stream is opened
	CallbackTypeStreamOpened

	// CallbackTypeStreamClosed is called when a stream is closed
	CallbackTypeStreamClosed

	// CallbackTypeStreamReset is called when a stream is reset
	CallbackTypeStreamReset

	// CallbackTypePollResponse is called when a poll response is received
	CallbackTypePollResponse

	// CallbackTypePathAdded is called when a new path is added
	CallbackTypePathAdded

	// CallbackTypePathRemoved is called when a path is removed
	CallbackTypePathRemoved

	// CallbackTypeError is called when an error occurs
	CallbackTypeError
)

// String returns the string representation of the callback type
func (t CallbackType) String() string {
	switch t {
	case CallbackTypeConnected:
		return "connected"
	case CallbackTypeConnectionClosed:
		return "connection_closed"
	case CallbackTypeStreamData:
		return "stream_data"
	case CallbackTypeStreamOpened:
		return "stream_opened"
	case CallbackTypeStreamClosed:
		return "stream_closed"
	case CallbackTypeStreamReset:
		return "stream_reset"
	case CallbackTypePollResponse:
		return "poll_response"
	case CallbackTypePathAdded:
		return "path_added"
	case CallbackTypePathRemoved:
		return "path_removed"
	case CallbackTypeError:
		return "error"
	default:
		return "unknown"
	}
}

// CallbackEvent represents an event passed to callback handlers
type CallbackEvent struct {
	// Type is the type of callback event
	Type CallbackType

	// StreamID is the QUIC stream ID (if applicable)
	StreamID int64

	// PathID is the path ID (if applicable)
	PathID int

	// Data is the event data (if applicable)
	Data []byte

	// Error is the error (if applicable)
	Error error

	// Context provides additional context
	Context context.Context
}

// CallbackHandler is a function that handles callback events
type CallbackHandler func(event *CallbackEvent)

// CallbackRegistry manages callback registrations
type CallbackRegistry struct {
	// handlers holds registered handlers by callback type
	handlers map[CallbackType][]CallbackHandler

	// mu protects handlers
	mu sync.RWMutex
}

// NewCallbackRegistry creates a new callback registry
func NewCallbackRegistry() *CallbackRegistry {
	return &CallbackRegistry{
		handlers: make(map[CallbackType][]CallbackHandler),
	}
}

// Register registers a handler for a callback type
func (r *CallbackRegistry) Register(callbackType CallbackType, handler CallbackHandler) {
	if handler == nil {
		return
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	r.handlers[callbackType] = append(r.handlers[callbackType], handler)
}

// Unregister removes all handlers for a callback type
func (r *CallbackRegistry) Unregister(callbackType CallbackType) {
	r.mu.Lock()
	defer r.mu.Unlock()

	delete(r.handlers, callbackType)
}

// Trigger triggers all handlers for a callback event
func (r *CallbackRegistry) Trigger(event *CallbackEvent) {
	if event == nil {
		return
	}

	r.mu.RLock()
	handlers := r.handlers[event.Type]
	// Make a copy to avoid holding the lock during callback execution
	handlersCopy := make([]CallbackHandler, len(handlers))
	copy(handlersCopy, handlers)
	r.mu.RUnlock()

	for _, handler := range handlersCopy {
		handler(event)
	}
}

// TriggerAsync triggers all handlers asynchronously
func (r *CallbackRegistry) TriggerAsync(event *CallbackEvent) {
	if event == nil {
		return
	}

	r.mu.RLock()
	handlers := r.handlers[event.Type]
	handlersCopy := make([]CallbackHandler, len(handlers))
	copy(handlersCopy, handlers)
	r.mu.RUnlock()

	for _, handler := range handlersCopy {
		go handler(event)
	}
}

// HasHandlers returns true if there are handlers registered for a callback type
func (r *CallbackRegistry) HasHandlers(callbackType CallbackType) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.handlers[callbackType]) > 0
}

// ClientCallbacks holds callback functions for client events
type ClientCallbacks struct {
	// OnConnected is called when the QUIC connection is established
	OnConnected func()

	// OnConnectionClosed is called when the QUIC connection is closed
	OnConnectionClosed func(error)

	// OnStreamData is called when data is received on a stream
	OnStreamData func(streamID int64, data []byte)

	// OnStreamOpened is called when a new stream is opened
	OnStreamOpened func(streamID int64)

	// OnStreamClosed is called when a stream is closed
	OnStreamClosed func(streamID int64)

	// OnStreamReset is called when a stream is reset by the server
	OnStreamReset func(streamID int64, errorCode uint64)

	// OnPollResponse is called when a poll response is received
	OnPollResponse func(pathID int, data []byte)

	// OnPathAdded is called when a new path is added
	OnPathAdded func(pathID int)

	// OnPathRemoved is called when a path is removed
	OnPathRemoved func(pathID int)

	// OnError is called when an error occurs
	OnError func(error)
}

// DefaultClientCallbacks returns a ClientCallbacks with no-op handlers
func DefaultClientCallbacks() *ClientCallbacks {
	return &ClientCallbacks{
		OnConnected:        func() {},
		OnConnectionClosed: func(error) {},
		OnStreamData:       func(int64, []byte) {},
		OnStreamOpened:     func(int64) {},
		OnStreamClosed:     func(int64) {},
		OnStreamReset:      func(int64, uint64) {},
		OnPollResponse:     func(int, []byte) {},
		OnPathAdded:        func(int) {},
		OnPathRemoved:      func(int) {},
		OnError:            func(error) {},
	}
}

// ToRegistry converts ClientCallbacks to a CallbackRegistry
func (c *ClientCallbacks) ToRegistry() *CallbackRegistry {
	registry := NewCallbackRegistry()

	if c.OnConnected != nil {
		registry.Register(CallbackTypeConnected, func(event *CallbackEvent) {
			c.OnConnected()
		})
	}

	if c.OnConnectionClosed != nil {
		registry.Register(CallbackTypeConnectionClosed, func(event *CallbackEvent) {
			c.OnConnectionClosed(event.Error)
		})
	}

	if c.OnStreamData != nil {
		registry.Register(CallbackTypeStreamData, func(event *CallbackEvent) {
			c.OnStreamData(event.StreamID, event.Data)
		})
	}

	if c.OnStreamOpened != nil {
		registry.Register(CallbackTypeStreamOpened, func(event *CallbackEvent) {
			c.OnStreamOpened(event.StreamID)
		})
	}

	if c.OnStreamClosed != nil {
		registry.Register(CallbackTypeStreamClosed, func(event *CallbackEvent) {
			c.OnStreamClosed(event.StreamID)
		})
	}

	if c.OnStreamReset != nil {
		registry.Register(CallbackTypeStreamReset, func(event *CallbackEvent) {
			// Error code would need to be passed differently
			c.OnStreamReset(event.StreamID, 0)
		})
	}

	if c.OnPollResponse != nil {
		registry.Register(CallbackTypePollResponse, func(event *CallbackEvent) {
			c.OnPollResponse(event.PathID, event.Data)
		})
	}

	if c.OnPathAdded != nil {
		registry.Register(CallbackTypePathAdded, func(event *CallbackEvent) {
			c.OnPathAdded(event.PathID)
		})
	}

	if c.OnPathRemoved != nil {
		registry.Register(CallbackTypePathRemoved, func(event *CallbackEvent) {
			c.OnPathRemoved(event.PathID)
		})
	}

	if c.OnError != nil {
		registry.Register(CallbackTypeError, func(event *CallbackEvent) {
			c.OnError(event.Error)
		})
	}

	return registry
}

// StreamCallback represents a callback for stream events
type StreamCallback struct {
	// OnData is called when data is received
	OnData func([]byte)

	// OnClose is called when the stream is closed
	OnClose func()

	// OnError is called when an error occurs
	OnError func(error)
}

// StreamCallbackHandler wraps StreamCallback to implement handling
type StreamCallbackHandler struct {
	streamID int64
	callback *StreamCallback
	mu       sync.RWMutex
}

// NewStreamCallbackHandler creates a new stream callback handler
func NewStreamCallbackHandler(streamID int64, callback *StreamCallback) *StreamCallbackHandler {
	return &StreamCallbackHandler{
		streamID: streamID,
		callback: callback,
	}
}

// HandleData handles data received on the stream
func (h *StreamCallbackHandler) HandleData(data []byte) {
	h.mu.RLock()
	cb := h.callback
	h.mu.RUnlock()

	if cb != nil && cb.OnData != nil {
		cb.OnData(data)
	}
}

// HandleClose handles stream close
func (h *StreamCallbackHandler) HandleClose() {
	h.mu.RLock()
	cb := h.callback
	h.mu.RUnlock()

	if cb != nil && cb.OnClose != nil {
		cb.OnClose()
	}
}

// HandleError handles stream error
func (h *StreamCallbackHandler) HandleError(err error) {
	h.mu.RLock()
	cb := h.callback
	h.mu.RUnlock()

	if cb != nil && cb.OnError != nil {
		cb.OnError(err)
	}
}

// StreamCallbackRegistry manages per-stream callbacks
type StreamCallbackRegistry struct {
	callbacks map[int64]*StreamCallbackHandler
	mu        sync.RWMutex
}

// NewStreamCallbackRegistry creates a new stream callback registry
func NewStreamCallbackRegistry() *StreamCallbackRegistry {
	return &StreamCallbackRegistry{
		callbacks: make(map[int64]*StreamCallbackHandler),
	}
}

// Register registers callbacks for a stream
func (r *StreamCallbackRegistry) Register(streamID int64, callback *StreamCallback) {
	if callback == nil {
		return
	}

	handler := NewStreamCallbackHandler(streamID, callback)

	r.mu.Lock()
	r.callbacks[streamID] = handler
	r.mu.Unlock()
}

// Unregister removes callbacks for a stream
func (r *StreamCallbackRegistry) Unregister(streamID int64) {
	r.mu.Lock()
	delete(r.callbacks, streamID)
	r.mu.Unlock()
}

// Get returns the callback handler for a stream
func (r *StreamCallbackRegistry) Get(streamID int64) *StreamCallbackHandler {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.callbacks[streamID]
}

// TriggerData triggers the data callback for a stream
func (r *StreamCallbackRegistry) TriggerData(streamID int64, data []byte) {
	handler := r.Get(streamID)
	if handler != nil {
		handler.HandleData(data)
	}
}

// TriggerClose triggers the close callback for a stream
func (r *StreamCallbackRegistry) TriggerClose(streamID int64) {
	handler := r.Get(streamID)
	if handler != nil {
		handler.HandleClose()
	}
	r.Unregister(streamID)
}

// TriggerError triggers the error callback for a stream
func (r *StreamCallbackRegistry) TriggerError(streamID int64, err error) {
	handler := r.Get(streamID)
	if handler != nil {
		handler.HandleError(err)
	}
}
