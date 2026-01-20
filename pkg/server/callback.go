package server

import (
	"context"
	"net"
	"sync"
)

// CallbackType identifies the type of callback event
type CallbackType int

const (
	// CallbackTypeServerStarted is called when the server starts
	CallbackTypeServerStarted CallbackType = iota

	// CallbackTypeServerStopped is called when the server stops
	CallbackTypeServerStopped

	// CallbackTypeConnectionAccepted is called when a new connection is accepted
	CallbackTypeConnectionAccepted

	// CallbackTypeConnectionClosed is called when a connection is closed
	CallbackTypeConnectionClosed

	// CallbackTypeStreamOpened is called when a new stream is opened
	CallbackTypeStreamOpened

	// CallbackTypeStreamClosed is called when a stream is closed
	CallbackTypeStreamClosed

	// CallbackTypeStreamData is called when data is received on a stream
	CallbackTypeStreamData

	// CallbackTypeUpstreamConnected is called when upstream connection is established
	CallbackTypeUpstreamConnected

	// CallbackTypeUpstreamDisconnected is called when upstream connection is closed
	CallbackTypeUpstreamDisconnected

	// CallbackTypeQueryReceived is called when a DNS query is received
	CallbackTypeQueryReceived

	// CallbackTypeResponseSent is called when a DNS response is sent
	CallbackTypeResponseSent

	// CallbackTypeError is called when an error occurs
	CallbackTypeError
)

// String returns the string representation of the callback type
func (t CallbackType) String() string {
	switch t {
	case CallbackTypeServerStarted:
		return "server_started"
	case CallbackTypeServerStopped:
		return "server_stopped"
	case CallbackTypeConnectionAccepted:
		return "connection_accepted"
	case CallbackTypeConnectionClosed:
		return "connection_closed"
	case CallbackTypeStreamOpened:
		return "stream_opened"
	case CallbackTypeStreamClosed:
		return "stream_closed"
	case CallbackTypeStreamData:
		return "stream_data"
	case CallbackTypeUpstreamConnected:
		return "upstream_connected"
	case CallbackTypeUpstreamDisconnected:
		return "upstream_disconnected"
	case CallbackTypeQueryReceived:
		return "query_received"
	case CallbackTypeResponseSent:
		return "response_sent"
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

	// ConnectionID is the connection identifier (if applicable)
	ConnectionID string

	// StreamID is the stream identifier (if applicable)
	StreamID int64

	// PeerAddr is the peer address (DNS client)
	PeerAddr *net.UDPAddr

	// UpstreamAddr is the upstream address
	UpstreamAddr net.Addr

	// Data is the event data (if applicable)
	Data []byte

	// ByteCount is the number of bytes transferred
	ByteCount int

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

// ServerCallbacks holds callback functions for server events.
// This provides a simpler interface than the registry-based approach.
type ServerCallbacks struct {
	// OnServerStarted is called when the server starts
	OnServerStarted func()

	// OnServerStopped is called when the server stops
	OnServerStopped func(error)

	// OnConnectionAccepted is called when a new QUIC connection is accepted
	OnConnectionAccepted func(connectionID string, peerAddr *net.UDPAddr)

	// OnConnectionClosed is called when a QUIC connection is closed
	OnConnectionClosed func(connectionID string)

	// OnStreamOpened is called when a new stream is opened
	OnStreamOpened func(connectionID string, streamID int64)

	// OnStreamClosed is called when a stream is closed
	OnStreamClosed func(connectionID string, streamID int64)

	// OnStreamData is called when data is received on a stream
	OnStreamData func(connectionID string, streamID int64, data []byte)

	// OnUpstreamConnected is called when upstream connection is established
	OnUpstreamConnected func(connectionID string, streamID int64, addr net.Addr)

	// OnUpstreamDisconnected is called when upstream connection is closed
	OnUpstreamDisconnected func(connectionID string, streamID int64)

	// OnQueryReceived is called when a DNS query is received
	OnQueryReceived func(peerAddr *net.UDPAddr, queryLen int)

	// OnResponseSent is called when a DNS response is sent
	OnResponseSent func(peerAddr *net.UDPAddr, responseLen int)

	// OnError is called when an error occurs
	OnError func(err error)
}

// DefaultServerCallbacks returns ServerCallbacks with no-op handlers
func DefaultServerCallbacks() *ServerCallbacks {
	return &ServerCallbacks{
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
}

// ToRegistry converts ServerCallbacks to a CallbackRegistry
func (c *ServerCallbacks) ToRegistry() *CallbackRegistry {
	registry := NewCallbackRegistry()

	if c.OnServerStarted != nil {
		registry.Register(CallbackTypeServerStarted, func(event *CallbackEvent) {
			c.OnServerStarted()
		})
	}

	if c.OnServerStopped != nil {
		registry.Register(CallbackTypeServerStopped, func(event *CallbackEvent) {
			c.OnServerStopped(event.Error)
		})
	}

	if c.OnConnectionAccepted != nil {
		registry.Register(CallbackTypeConnectionAccepted, func(event *CallbackEvent) {
			c.OnConnectionAccepted(event.ConnectionID, event.PeerAddr)
		})
	}

	if c.OnConnectionClosed != nil {
		registry.Register(CallbackTypeConnectionClosed, func(event *CallbackEvent) {
			c.OnConnectionClosed(event.ConnectionID)
		})
	}

	if c.OnStreamOpened != nil {
		registry.Register(CallbackTypeStreamOpened, func(event *CallbackEvent) {
			c.OnStreamOpened(event.ConnectionID, event.StreamID)
		})
	}

	if c.OnStreamClosed != nil {
		registry.Register(CallbackTypeStreamClosed, func(event *CallbackEvent) {
			c.OnStreamClosed(event.ConnectionID, event.StreamID)
		})
	}

	if c.OnStreamData != nil {
		registry.Register(CallbackTypeStreamData, func(event *CallbackEvent) {
			c.OnStreamData(event.ConnectionID, event.StreamID, event.Data)
		})
	}

	if c.OnUpstreamConnected != nil {
		registry.Register(CallbackTypeUpstreamConnected, func(event *CallbackEvent) {
			c.OnUpstreamConnected(event.ConnectionID, event.StreamID, event.UpstreamAddr)
		})
	}

	if c.OnUpstreamDisconnected != nil {
		registry.Register(CallbackTypeUpstreamDisconnected, func(event *CallbackEvent) {
			c.OnUpstreamDisconnected(event.ConnectionID, event.StreamID)
		})
	}

	if c.OnQueryReceived != nil {
		registry.Register(CallbackTypeQueryReceived, func(event *CallbackEvent) {
			c.OnQueryReceived(event.PeerAddr, event.ByteCount)
		})
	}

	if c.OnResponseSent != nil {
		registry.Register(CallbackTypeResponseSent, func(event *CallbackEvent) {
			c.OnResponseSent(event.PeerAddr, event.ByteCount)
		})
	}

	if c.OnError != nil {
		registry.Register(CallbackTypeError, func(event *CallbackEvent) {
			c.OnError(event.Error)
		})
	}

	return registry
}

// ConnectionCallback represents callbacks for a specific connection
type ConnectionCallback struct {
	// OnStreamOpened is called when a stream is opened on this connection
	OnStreamOpened func(streamID int64)

	// OnStreamClosed is called when a stream is closed on this connection
	OnStreamClosed func(streamID int64)

	// OnStreamData is called when data is received on a stream
	OnStreamData func(streamID int64, data []byte)

	// OnConnectionClosed is called when this connection is closed
	OnConnectionClosed func()

	// OnError is called when an error occurs on this connection
	OnError func(err error)
}

// ConnectionCallbackHandler wraps ConnectionCallback for handling
type ConnectionCallbackHandler struct {
	connectionID string
	callback     *ConnectionCallback
	mu           sync.RWMutex
}

// NewConnectionCallbackHandler creates a new connection callback handler
func NewConnectionCallbackHandler(connectionID string, callback *ConnectionCallback) *ConnectionCallbackHandler {
	return &ConnectionCallbackHandler{
		connectionID: connectionID,
		callback:     callback,
	}
}

// HandleStreamOpened handles stream opened events
func (h *ConnectionCallbackHandler) HandleStreamOpened(streamID int64) {
	h.mu.RLock()
	cb := h.callback
	h.mu.RUnlock()

	if cb != nil && cb.OnStreamOpened != nil {
		cb.OnStreamOpened(streamID)
	}
}

// HandleStreamClosed handles stream closed events
func (h *ConnectionCallbackHandler) HandleStreamClosed(streamID int64) {
	h.mu.RLock()
	cb := h.callback
	h.mu.RUnlock()

	if cb != nil && cb.OnStreamClosed != nil {
		cb.OnStreamClosed(streamID)
	}
}

// HandleStreamData handles stream data events
func (h *ConnectionCallbackHandler) HandleStreamData(streamID int64, data []byte) {
	h.mu.RLock()
	cb := h.callback
	h.mu.RUnlock()

	if cb != nil && cb.OnStreamData != nil {
		cb.OnStreamData(streamID, data)
	}
}

// HandleConnectionClosed handles connection closed events
func (h *ConnectionCallbackHandler) HandleConnectionClosed() {
	h.mu.RLock()
	cb := h.callback
	h.mu.RUnlock()

	if cb != nil && cb.OnConnectionClosed != nil {
		cb.OnConnectionClosed()
	}
}

// HandleError handles error events
func (h *ConnectionCallbackHandler) HandleError(err error) {
	h.mu.RLock()
	cb := h.callback
	h.mu.RUnlock()

	if cb != nil && cb.OnError != nil {
		cb.OnError(err)
	}
}

// ConnectionCallbackRegistry manages per-connection callbacks
type ConnectionCallbackRegistry struct {
	callbacks map[string]*ConnectionCallbackHandler
	mu        sync.RWMutex
}

// NewConnectionCallbackRegistry creates a new connection callback registry
func NewConnectionCallbackRegistry() *ConnectionCallbackRegistry {
	return &ConnectionCallbackRegistry{
		callbacks: make(map[string]*ConnectionCallbackHandler),
	}
}

// Register registers callbacks for a connection
func (r *ConnectionCallbackRegistry) Register(connectionID string, callback *ConnectionCallback) {
	if callback == nil {
		return
	}

	handler := NewConnectionCallbackHandler(connectionID, callback)

	r.mu.Lock()
	r.callbacks[connectionID] = handler
	r.mu.Unlock()
}

// Unregister removes callbacks for a connection
func (r *ConnectionCallbackRegistry) Unregister(connectionID string) {
	r.mu.Lock()
	delete(r.callbacks, connectionID)
	r.mu.Unlock()
}

// Get returns the callback handler for a connection
func (r *ConnectionCallbackRegistry) Get(connectionID string) *ConnectionCallbackHandler {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.callbacks[connectionID]
}

// TriggerStreamOpened triggers the stream opened callback for a connection
func (r *ConnectionCallbackRegistry) TriggerStreamOpened(connectionID string, streamID int64) {
	handler := r.Get(connectionID)
	if handler != nil {
		handler.HandleStreamOpened(streamID)
	}
}

// TriggerStreamClosed triggers the stream closed callback for a connection
func (r *ConnectionCallbackRegistry) TriggerStreamClosed(connectionID string, streamID int64) {
	handler := r.Get(connectionID)
	if handler != nil {
		handler.HandleStreamClosed(streamID)
	}
}

// TriggerStreamData triggers the stream data callback for a connection
func (r *ConnectionCallbackRegistry) TriggerStreamData(connectionID string, streamID int64, data []byte) {
	handler := r.Get(connectionID)
	if handler != nil {
		handler.HandleStreamData(streamID, data)
	}
}

// TriggerConnectionClosed triggers the connection closed callback
func (r *ConnectionCallbackRegistry) TriggerConnectionClosed(connectionID string) {
	handler := r.Get(connectionID)
	if handler != nil {
		handler.HandleConnectionClosed()
	}
	r.Unregister(connectionID)
}

// TriggerError triggers the error callback for a connection
func (r *ConnectionCallbackRegistry) TriggerError(connectionID string, err error) {
	handler := r.Get(connectionID)
	if handler != nil {
		handler.HandleError(err)
	}
}
