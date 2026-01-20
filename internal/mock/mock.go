// Package mock provides mock implementations for testing dns-go-core components.
package mock

import (
	"context"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// DNSServer is a mock DNS server for testing
type DNSServer struct {
	addr       *net.UDPAddr
	conn       *net.UDPConn
	handler    DNSHandler
	running    int32
	wg         sync.WaitGroup
	ctx        context.Context
	cancel     context.CancelFunc
	queryCount int64
	responses  map[string][]byte
	mu         sync.RWMutex
}

// DNSHandler handles DNS queries
type DNSHandler func(query []byte, addr *net.UDPAddr) []byte

// NewDNSServer creates a new mock DNS server
func NewDNSServer(handler DNSHandler) *DNSServer {
	ctx, cancel := context.WithCancel(context.Background())
	return &DNSServer{
		handler:   handler,
		ctx:       ctx,
		cancel:    cancel,
		responses: make(map[string][]byte),
	}
}

// Start starts the mock DNS server
func (s *DNSServer) Start(addr string) error {
	udpAddr, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		return err
	}

	conn, err := net.ListenUDP("udp", udpAddr)
	if err != nil {
		return err
	}

	s.conn = conn
	s.addr = conn.LocalAddr().(*net.UDPAddr)
	atomic.StoreInt32(&s.running, 1)

	s.wg.Add(1)
	go s.serve()

	return nil
}

// serve handles incoming DNS queries
func (s *DNSServer) serve() {
	defer s.wg.Done()

	buf := make([]byte, 4096)
	for atomic.LoadInt32(&s.running) == 1 {
		s.conn.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
		n, clientAddr, err := s.conn.ReadFromUDP(buf)
		if err != nil {
			if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
				continue
			}
			if atomic.LoadInt32(&s.running) == 0 {
				return
			}
			continue
		}

		atomic.AddInt64(&s.queryCount, 1)

		query := make([]byte, n)
		copy(query, buf[:n])

		// Handle in separate goroutine
		go func(q []byte, addr *net.UDPAddr) {
			var response []byte
			if s.handler != nil {
				response = s.handler(q, addr)
			} else {
				// Check for pre-configured response
				s.mu.RLock()
				if resp, ok := s.responses[string(q)]; ok {
					response = resp
				}
				s.mu.RUnlock()
			}

			if response != nil && len(response) > 0 {
				s.conn.WriteToUDP(response, addr)
			}
		}(query, clientAddr)
	}
}

// Stop stops the mock DNS server
func (s *DNSServer) Stop() {
	atomic.StoreInt32(&s.running, 0)
	s.cancel()
	if s.conn != nil {
		s.conn.Close()
	}
	s.wg.Wait()
}

// Addr returns the server address
func (s *DNSServer) Addr() string {
	if s.addr != nil {
		return s.addr.String()
	}
	return ""
}

// QueryCount returns the number of queries received
func (s *DNSServer) QueryCount() int64 {
	return atomic.LoadInt64(&s.queryCount)
}

// SetResponse sets a canned response for a specific query
func (s *DNSServer) SetResponse(query, response []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.responses[string(query)] = response
}

// TCPServer is a mock TCP server for testing
type TCPServer struct {
	listener    net.Listener
	handler     TCPHandler
	running     int32
	wg          sync.WaitGroup
	ctx         context.Context
	cancel      context.CancelFunc
	connections []*net.Conn
	connMu      sync.Mutex
	connCount   int64
	bytesRead   int64
	bytesWrite  int64
}

// TCPHandler handles TCP connections
type TCPHandler func(conn net.Conn)

// NewTCPServer creates a new mock TCP server
func NewTCPServer(handler TCPHandler) *TCPServer {
	ctx, cancel := context.WithCancel(context.Background())
	return &TCPServer{
		handler:     handler,
		ctx:         ctx,
		cancel:      cancel,
		connections: make([]*net.Conn, 0),
	}
}

// Start starts the mock TCP server
func (s *TCPServer) Start(addr string) error {
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}

	s.listener = listener
	atomic.StoreInt32(&s.running, 1)

	s.wg.Add(1)
	go s.serve()

	return nil
}

// serve handles incoming TCP connections
func (s *TCPServer) serve() {
	defer s.wg.Done()

	for atomic.LoadInt32(&s.running) == 1 {
		s.listener.(*net.TCPListener).SetDeadline(time.Now().Add(100 * time.Millisecond))
		conn, err := s.listener.Accept()
		if err != nil {
			if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
				continue
			}
			if atomic.LoadInt32(&s.running) == 0 {
				return
			}
			continue
		}

		atomic.AddInt64(&s.connCount, 1)

		s.connMu.Lock()
		s.connections = append(s.connections, &conn)
		s.connMu.Unlock()

		if s.handler != nil {
			s.wg.Add(1)
			go func(c net.Conn) {
				defer s.wg.Done()
				s.handler(c)
			}(conn)
		}
	}
}

// Stop stops the mock TCP server
func (s *TCPServer) Stop() {
	atomic.StoreInt32(&s.running, 0)
	s.cancel()

	if s.listener != nil {
		s.listener.Close()
	}

	s.connMu.Lock()
	for _, conn := range s.connections {
		if *conn != nil {
			(*conn).Close()
		}
	}
	s.connMu.Unlock()

	s.wg.Wait()
}

// Addr returns the server address
func (s *TCPServer) Addr() string {
	if s.listener != nil {
		return s.listener.Addr().String()
	}
	return ""
}

// ConnectionCount returns the number of connections handled
func (s *TCPServer) ConnectionCount() int64 {
	return atomic.LoadInt64(&s.connCount)
}

// EchoHandler creates a TCP handler that echoes received data
func EchoHandler() TCPHandler {
	return func(conn net.Conn) {
		defer conn.Close()
		io.Copy(conn, conn)
	}
}

// SinkHandler creates a TCP handler that accepts but discards all data
func SinkHandler() TCPHandler {
	return func(conn net.Conn) {
		defer conn.Close()
		io.Copy(io.Discard, conn)
	}
}

// DataHandler creates a TCP handler that sends specific data then closes
func DataHandler(data []byte) TCPHandler {
	return func(conn net.Conn) {
		defer conn.Close()
		conn.Write(data)
	}
}

// CollectingHandler creates a TCP handler that collects received data
func CollectingHandler(collector *DataCollector) TCPHandler {
	return func(conn net.Conn) {
		defer conn.Close()
		buf := make([]byte, 4096)
		for {
			n, err := conn.Read(buf)
			if err != nil {
				return
			}
			if n > 0 {
				collector.Collect(buf[:n])
			}
		}
	}
}

// DataCollector collects data for verification
type DataCollector struct {
	data [][]byte
	mu   sync.Mutex
}

// NewDataCollector creates a new data collector
func NewDataCollector() *DataCollector {
	return &DataCollector{
		data: make([][]byte, 0),
	}
}

// Collect adds data to the collector
func (c *DataCollector) Collect(data []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.data = append(c.data, append([]byte(nil), data...))
}

// Data returns all collected data
func (c *DataCollector) Data() [][]byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	result := make([][]byte, len(c.data))
	copy(result, c.data)
	return result
}

// Count returns the number of collected items
func (c *DataCollector) Count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.data)
}

// TotalBytes returns the total bytes collected
func (c *DataCollector) TotalBytes() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	total := 0
	for _, d := range c.data {
		total += len(d)
	}
	return total
}

// PathSchedulerMock is a mock path scheduler for testing
type PathSchedulerMock struct {
	selectedPathID int
	mu             sync.RWMutex
}

// NewPathSchedulerMock creates a new mock path scheduler
func NewPathSchedulerMock() *PathSchedulerMock {
	return &PathSchedulerMock{
		selectedPathID: 0,
	}
}

// SetSelectedPath sets the path ID to return from SelectPath
func (m *PathSchedulerMock) SetSelectedPath(id int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.selectedPathID = id
}

// SelectPath returns the mock selected path ID
func (m *PathSchedulerMock) SelectPath() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.selectedPathID
}

// UpdatePathMetrics is a no-op for the mock
func (m *PathSchedulerMock) UpdatePathMetrics(pathID int, rtt time.Duration, cwnd uint64) {
	// No-op for mock
}

// ConnectionMock is a mock network connection
type ConnectionMock struct {
	readData    []byte
	readOffset  int
	writeData   []byte
	closed      bool
	readErr     error
	writeErr    error
	localAddr   net.Addr
	remoteAddr  net.Addr
	mu          sync.Mutex
}

// NewConnectionMock creates a new mock connection
func NewConnectionMock(readData []byte) *ConnectionMock {
	return &ConnectionMock{
		readData:   readData,
		writeData:  make([]byte, 0),
		localAddr:  &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 12345},
		remoteAddr: &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 54321},
	}
}

func (c *ConnectionMock) Read(b []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.readErr != nil {
		return 0, c.readErr
	}

	if c.readOffset >= len(c.readData) {
		return 0, io.EOF
	}

	n := copy(b, c.readData[c.readOffset:])
	c.readOffset += n
	return n, nil
}

func (c *ConnectionMock) Write(b []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.writeErr != nil {
		return 0, c.writeErr
	}

	c.writeData = append(c.writeData, b...)
	return len(b), nil
}

func (c *ConnectionMock) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	return nil
}

func (c *ConnectionMock) LocalAddr() net.Addr  { return c.localAddr }
func (c *ConnectionMock) RemoteAddr() net.Addr { return c.remoteAddr }

func (c *ConnectionMock) SetDeadline(t time.Time) error      { return nil }
func (c *ConnectionMock) SetReadDeadline(t time.Time) error  { return nil }
func (c *ConnectionMock) SetWriteDeadline(t time.Time) error { return nil }

// WrittenData returns the data written to the mock connection
func (c *ConnectionMock) WrittenData() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	result := make([]byte, len(c.writeData))
	copy(result, c.writeData)
	return result
}

// IsClosed returns whether the connection was closed
func (c *ConnectionMock) IsClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

// SetReadError sets an error to return on Read
func (c *ConnectionMock) SetReadError(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.readErr = err
}

// SetWriteError sets an error to return on Write
func (c *ConnectionMock) SetWriteError(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.writeErr = err
}
