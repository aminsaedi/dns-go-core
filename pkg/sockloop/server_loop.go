package sockloop

import (
	"context"
	"net"
	"sync/atomic"
	"time"

	"github.com/aminsaedi/dns-go-core/pkg/dns"
	"github.com/aminsaedi/dns-go-core/pkg/protocol"
)

// ServerLoopConfig holds configuration for the server packet loop
type ServerLoopConfig struct {
	// BaseConfig is the base loop configuration
	BaseConfig *LoopConfig

	// ListenAddr is the address to listen on
	ListenAddr string

	// Domain is the domain for DNS queries
	Domain string

	// ResponseTimeout is the timeout for generating responses
	ResponseTimeout time.Duration
}

// DefaultServerLoopConfig returns default server loop configuration
func DefaultServerLoopConfig() *ServerLoopConfig {
	return &ServerLoopConfig{
		BaseConfig:      DefaultLoopConfig(),
		ListenAddr:      ":53",
		Domain:          protocol.SNI,
		ResponseTimeout: 5 * time.Second,
	}
}

// ServerLoop is the packet processing loop for the server
type ServerLoop struct {
	*BaseLoop

	// config is the server-specific configuration
	config *ServerLoopConfig

	// codec is the DNS server codec
	codec *dns.ServerCodec

	// listener is the UDP listener
	listener *net.UDPConn

	// onQuery is called when a query is received
	onQuery func(peerAddr *net.UDPAddr, data []byte) ([]byte, error)

	// onError is called when an error occurs
	onError func(error)
}

// NewServerLoop creates a new server packet loop
func NewServerLoop(config *ServerLoopConfig, codec *dns.ServerCodec) *ServerLoop {
	if config == nil {
		config = DefaultServerLoopConfig()
	}
	if config.BaseConfig == nil {
		config.BaseConfig = DefaultLoopConfig()
	}

	baseLoop := NewBaseLoop(config.BaseConfig, nil)

	return &ServerLoop{
		BaseLoop: baseLoop,
		config:   config,
		codec:    codec,
	}
}

// SetCallbacks sets the callback functions
func (l *ServerLoop) SetCallbacks(onQuery func(*net.UDPAddr, []byte) ([]byte, error), onError func(error)) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.onQuery = onQuery
	l.onError = onError
}

// Start starts the server loop
func (l *ServerLoop) Start() error {
	if !atomic.CompareAndSwapInt32(&l.state, int32(LoopStateInitial), int32(LoopStateRunning)) {
		return ErrLoopRunning
	}

	// Create UDP listener
	addr, err := net.ResolveUDPAddr("udp", l.config.ListenAddr)
	if err != nil {
		l.setState(LoopStateInitial)
		return err
	}

	listener, err := net.ListenUDP("udp", addr)
	if err != nil {
		l.setState(LoopStateInitial)
		return err
	}
	l.listener = listener

	// Start the receive loop
	l.wg.Add(1)
	go l.receiveLoop()

	// Start the send loop
	l.wg.Add(1)
	go l.sendLoop()

	return nil
}

// Stop stops the server loop
func (l *ServerLoop) Stop() {
	l.BaseLoop.Stop()

	if l.listener != nil {
		l.listener.Close()
	}
}

// Addr returns the listener address
func (l *ServerLoop) Addr() net.Addr {
	if l.listener != nil {
		return l.listener.LocalAddr()
	}
	return nil
}

// receiveLoop receives and processes DNS queries
func (l *ServerLoop) receiveLoop() {
	defer l.wg.Done()

	buffer := make([]byte, protocol.EDNS0UDPSize)

	for {
		select {
		case <-l.ctx.Done():
			return
		default:
		}

		// Set read deadline
		_ = l.listener.SetReadDeadline(time.Now().Add(l.config.BaseConfig.ReceiveTimeout))

		n, peerAddr, err := l.listener.ReadFromUDP(buffer)
		if err != nil {
			if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
				continue
			}
			select {
			case <-l.ctx.Done():
				return
			default:
				l.RecordReceiveError()
				continue
			}
		}

		l.RecordReceive(n)

		// Process the query
		l.processQuery(peerAddr, buffer[:n])
	}
}

// processQuery processes a DNS query and generates a response
func (l *ServerLoop) processQuery(peerAddr *net.UDPAddr, rawQuery []byte) {
	// Decode the query
	payload, _, rcode, err := l.codec.DecodeQuery(rawQuery)
	if err != nil {
		l.RecordDecodeError()
		// Send error response
		l.sendErrorResponse(peerAddr, rawQuery, rcode)
		return
	}

	// Call the query handler
	l.mu.RLock()
	handler := l.onQuery
	l.mu.RUnlock()

	var responseData []byte
	if handler != nil {
		responseData, err = handler(peerAddr, payload)
		if err != nil {
			l.RecordHandlerError()
			// Send NXDOMAIN for no data
			l.sendErrorResponse(peerAddr, rawQuery, dns.RcodeNameError)
			return
		}
	}

	// Encode and send response
	if responseData == nil {
		// No data, send NXDOMAIN
		l.sendErrorResponse(peerAddr, rawQuery, dns.RcodeNameError)
		return
	}

	l.sendResponse(peerAddr, rawQuery, responseData)
}

// sendResponse sends a DNS response with data
func (l *ServerLoop) sendResponse(peerAddr *net.UDPAddr, rawQuery []byte, data []byte) {
	responseData, err := l.codec.EncodeResponseFromQuery(rawQuery, data, dns.RcodeSuccess)
	if err != nil {
		l.RecordEncodeError()
		return
	}

	l.queueResponse(peerAddr, responseData)
}

// sendErrorResponse sends a DNS error response
func (l *ServerLoop) sendErrorResponse(peerAddr *net.UDPAddr, rawQuery []byte, rcode int) {
	responseData, err := l.codec.EncodeErrorResponseFromQuery(rawQuery, rcode)
	if err != nil {
		l.RecordEncodeError()
		return
	}

	l.queueResponse(peerAddr, responseData)
}

// queueResponse queues a response for sending
func (l *ServerLoop) queueResponse(peerAddr *net.UDPAddr, data []byte) {
	pkt := l.packetPool.Get()
	pkt.SetData(data)
	pkt.PeerAddr = peerAddr
	pkt.Timestamp = time.Now()

	if !l.sendQueue.Enqueue(pkt) {
		l.packetPool.Put(pkt)
		l.RecordSendError()
	}
}

// sendLoop processes the send queue
func (l *ServerLoop) sendLoop() {
	defer l.wg.Done()

	for {
		select {
		case <-l.ctx.Done():
			return

		case pkt := <-l.sendQueue.Items():
			if pkt == nil {
				continue
			}

			if pkt.PeerAddr != nil && l.listener != nil {
				n, err := l.listener.WriteToUDP(pkt.Data, pkt.PeerAddr)
				if err != nil {
					l.RecordSendError()
				} else {
					l.RecordSend(n)
				}
			}

			l.packetPool.Put(pkt)
		}
	}
}

// SendResponse sends a response to a client
func (l *ServerLoop) SendResponse(peerAddr *net.UDPAddr, rawQuery []byte, data []byte) {
	l.sendResponse(peerAddr, rawQuery, data)
}

// SendErrorResponse sends an error response to a client
func (l *ServerLoop) SendErrorResponse(peerAddr *net.UDPAddr, rawQuery []byte, rcode int) {
	l.sendErrorResponse(peerAddr, rawQuery, rcode)
}

// ServerLoopStats holds statistics for the server loop
type ServerLoopStats struct {
	// Base stats
	LoopStats

	// Query stats
	QueriesReceived    uint64
	ResponsesSent      uint64
	ErrorResponsesSent uint64
}

// Stats returns the server loop statistics
func (l *ServerLoop) Stats() ServerLoopStats {
	baseStats := l.BaseLoop.Stats()

	return ServerLoopStats{
		LoopStats:       baseStats,
		QueriesReceived: baseStats.PacketsReceived,
		ResponsesSent:   baseStats.PacketsSent,
	}
}

// ProcessQueryFunc creates a query handler function
func ProcessQueryFunc(process func(context.Context, []byte) ([]byte, error)) func(*net.UDPAddr, []byte) ([]byte, error) {
	return func(peerAddr *net.UDPAddr, data []byte) ([]byte, error) {
		ctx := context.Background()
		return process(ctx, data)
	}
}
