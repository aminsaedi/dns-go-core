package quic

import (
	"context"
	"io"
	"net"
	"time"
)

// Connection represents a QUIC connection.
// This interface abstracts the underlying QUIC implementation (e.g., quic-go).
type Connection interface {
	// OpenStream opens a new bidirectional stream.
	OpenStream() (Stream, error)

	// OpenStreamSync opens a new bidirectional stream, blocking until the
	// peer's stream limit allows it.
	OpenStreamSync(ctx context.Context) (Stream, error)

	// OpenUniStream opens a new unidirectional stream.
	OpenUniStream() (SendStream, error)

	// OpenUniStreamSync opens a new unidirectional stream, blocking until
	// the peer's stream limit allows it.
	OpenUniStreamSync(ctx context.Context) (SendStream, error)

	// AcceptStream accepts the next incoming bidirectional stream.
	AcceptStream(ctx context.Context) (Stream, error)

	// AcceptUniStream accepts the next incoming unidirectional stream.
	AcceptUniStream(ctx context.Context) (ReceiveStream, error)

	// LocalAddr returns the local address of the connection.
	LocalAddr() net.Addr

	// RemoteAddr returns the remote address of the connection.
	RemoteAddr() net.Addr

	// ConnectionState returns the current connection state.
	ConnectionState() ConnectionState

	// CloseWithError closes the connection with an application error.
	CloseWithError(code uint64, msg string) error

	// Context returns a context that is cancelled when the connection is closed.
	Context() context.Context

	// ConnectionID returns the connection ID.
	ConnectionID() []byte

	// SendDatagram sends a QUIC datagram (RFC 9221).
	// Returns an error if datagrams are not enabled or the data is too large.
	SendDatagram(data []byte) error

	// ReceiveDatagram receives a QUIC datagram.
	// Blocks until a datagram is available or the context is cancelled.
	ReceiveDatagram(ctx context.Context) ([]byte, error)
}

// Stream represents a bidirectional QUIC stream.
type Stream interface {
	ReceiveStream
	SendStream
}

// ReceiveStream represents the receiving side of a QUIC stream.
type ReceiveStream interface {
	io.Reader

	// StreamID returns the stream ID.
	StreamID() int64

	// CancelRead cancels reading from this stream with an error code.
	CancelRead(code uint64)

	// SetReadDeadline sets the deadline for future Read calls.
	SetReadDeadline(t time.Time) error
}

// SendStream represents the sending side of a QUIC stream.
type SendStream interface {
	io.Writer
	io.Closer

	// StreamID returns the stream ID.
	StreamID() int64

	// CancelWrite cancels writing to this stream with an error code.
	CancelWrite(code uint64)

	// SetWriteDeadline sets the deadline for future Write calls.
	SetWriteDeadline(t time.Time) error
}

// ConnectionState represents the state of a QUIC connection.
type ConnectionState struct {
	// TLS contains TLS-related information.
	TLS TLSConnectionState

	// SupportsDatagrams indicates whether the peer supports QUIC datagrams.
	SupportsDatagrams bool

	// Version is the QUIC version negotiated for this connection.
	Version uint32

	// RTT is the smoothed round-trip time.
	RTT time.Duration

	// BytesSent is the total number of bytes sent on this connection.
	BytesSent uint64

	// BytesReceived is the total number of bytes received on this connection.
	BytesReceived uint64

	// PacketsSent is the total number of packets sent.
	PacketsSent uint64

	// PacketsReceived is the total number of packets received.
	PacketsReceived uint64

	// PacketsLost is the total number of packets considered lost.
	PacketsLost uint64
}

// TLSConnectionState contains TLS-specific connection information.
type TLSConnectionState struct {
	// ServerName is the server name indicated by the client (SNI).
	ServerName string

	// NegotiatedProtocol is the ALPN negotiated for this connection.
	NegotiatedProtocol string

	// HandshakeComplete indicates whether the TLS handshake completed.
	HandshakeComplete bool

	// CipherSuite is the negotiated cipher suite.
	CipherSuite uint16

	// PeerCertificates contains the peer's certificate chain.
	PeerCertificates [][]byte
}

// Listener accepts incoming QUIC connections.
type Listener interface {
	// Accept accepts the next incoming connection.
	Accept(ctx context.Context) (Connection, error)

	// Close closes the listener.
	Close() error

	// Addr returns the local address the listener is bound to.
	Addr() net.Addr
}

// Transport is the underlying transport for QUIC connections.
// It manages the UDP sockets and connection state.
type Transport interface {
	// Listen creates a new listener for incoming connections.
	Listen(config *Config) (Listener, error)

	// Dial establishes a new connection to a server.
	Dial(ctx context.Context, addr net.Addr, config *Config) (Connection, error)

	// DialEarly establishes a new connection with 0-RTT support.
	DialEarly(ctx context.Context, addr net.Addr, config *Config) (Connection, error)

	// Close closes the transport and all associated connections.
	Close() error

	// LocalAddr returns the local address of the transport.
	LocalAddr() net.Addr
}

// PacketHandler processes raw QUIC packets.
// This interface is used for custom packet processing in DNS tunneling.
type PacketHandler interface {
	// HandlePacket processes a received packet.
	// It returns the decoded QUIC data and any error.
	HandlePacket(data []byte, addr net.Addr) ([]byte, error)

	// PreparePacket prepares a packet for sending.
	// It returns the encoded packet data.
	PreparePacket(data []byte, addr net.Addr) ([]byte, error)
}

// StreamHandler handles incoming streams on a connection.
type StreamHandler interface {
	// HandleStream is called for each new incoming bidirectional stream.
	HandleStream(stream Stream)

	// HandleUniStream is called for each new incoming unidirectional stream.
	HandleUniStream(stream ReceiveStream)
}

// ConnectionHandler handles connection lifecycle events.
type ConnectionHandler interface {
	// OnConnectionEstablished is called when a connection is fully established.
	OnConnectionEstablished(conn Connection)

	// OnConnectionClosed is called when a connection is closed.
	OnConnectionClosed(conn Connection, err error)
}

// Callbacks groups all callback interfaces for a QUIC endpoint.
type Callbacks struct {
	// StreamHandler handles incoming streams.
	StreamHandler StreamHandler

	// ConnectionHandler handles connection lifecycle events.
	ConnectionHandler ConnectionHandler

	// PacketHandler handles raw packet processing (for DNS tunneling).
	PacketHandler PacketHandler
}

// StreamContext holds context for a single stream.
type StreamContext struct {
	// Stream is the underlying QUIC stream.
	Stream Stream

	// Connection is the parent connection.
	Connection Connection

	// Data holds arbitrary user data associated with this stream.
	Data interface{}

	// CreatedAt is when the stream was created.
	CreatedAt time.Time

	// BytesRead is the total bytes read from this stream.
	BytesRead uint64

	// BytesWritten is the total bytes written to this stream.
	BytesWritten uint64
}

// NewStreamContext creates a new stream context.
func NewStreamContext(stream Stream, conn Connection) *StreamContext {
	return &StreamContext{
		Stream:     stream,
		Connection: conn,
		CreatedAt:  time.Now(),
	}
}

// ConnectionContext holds context for a single connection.
type ConnectionContext struct {
	// Connection is the underlying QUIC connection.
	Connection Connection

	// Streams maps stream IDs to stream contexts.
	Streams map[int64]*StreamContext

	// Data holds arbitrary user data associated with this connection.
	Data interface{}

	// EstablishedAt is when the connection was established.
	EstablishedAt time.Time

	// LastActivity is the time of the last activity on this connection.
	LastActivity time.Time
}

// NewConnectionContext creates a new connection context.
func NewConnectionContext(conn Connection) *ConnectionContext {
	return &ConnectionContext{
		Connection:    conn,
		Streams:       make(map[int64]*StreamContext),
		EstablishedAt: time.Now(),
		LastActivity:  time.Now(),
	}
}

// AddStream adds a stream to the connection context.
func (c *ConnectionContext) AddStream(stream Stream) *StreamContext {
	ctx := NewStreamContext(stream, c.Connection)
	c.Streams[stream.StreamID()] = ctx
	c.LastActivity = time.Now()
	return ctx
}

// RemoveStream removes a stream from the connection context.
func (c *ConnectionContext) RemoveStream(streamID int64) {
	delete(c.Streams, streamID)
}

// GetStream retrieves a stream context by ID.
func (c *ConnectionContext) GetStream(streamID int64) *StreamContext {
	return c.Streams[streamID]
}
