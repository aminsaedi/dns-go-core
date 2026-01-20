// dns-go-server is a DNS tunneling server that accepts QUIC connections
// through DNS queries and forwards traffic to upstream TCP services.
//
// Usage:
//
//	dns-go-server [flags]
//
// Flags:
//
//	--dns-listen-port=PORT   DNS listen port (default: 53)
//	--dns-listen-addr=ADDR   DNS listen address (default: 0.0.0.0)
//	--ipv6                   Enable IPv6 listening
//	--target-address=ADDR    Upstream TCP target address (required)
//	--domain=DOMAIN          Domain for DNS tunneling (required)
//	--cert=FILE              TLS certificate file (required)
//	--key=FILE               TLS private key file (required)
//	--max-connections=N      Maximum number of connections (default: 1000)
//	--idle-timeout=DUR       Connection idle timeout (default: 30s)
//	--verbose                Enable verbose logging
//	--help                   Show help message
//
// Examples:
//
//	# Start server on port 53 forwarding to local HTTP server
//	dns-go-server \
//	  --dns-listen-port=53 \
//	  --target-address=127.0.0.1:8080 \
//	  --domain=tunnel.example.com \
//	  --cert=server.crt \
//	  --key=server.key
//
//	# Start server on non-privileged port for testing
//	dns-go-server \
//	  --dns-listen-port=5353 \
//	  --target-address=127.0.0.1:22 \
//	  --domain=test.local \
//	  --cert=test.crt \
//	  --key=test.key \
//	  --verbose
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/aminsaedi/dns-go-core/pkg/server"
)

const (
	programName    = "dns-go-server"
	programVersion = "1.0.0"
)

// Command line flags
var (
	dnsListenPort  = flag.Int("dns-listen-port", 53, "DNS listen port")
	dnsListenAddr  = flag.String("dns-listen-addr", "0.0.0.0", "DNS listen address")
	listenIPv6     = flag.Bool("ipv6", false, "Enable IPv6 listening")
	targetAddress  = flag.String("target-address", "", "Upstream TCP target address (required)")
	domain         = flag.String("domain", "", "Domain for DNS tunneling (required)")
	certFile       = flag.String("cert", "", "TLS certificate file (required)")
	keyFile        = flag.String("key", "", "TLS private key file (required)")
	maxConnections = flag.Int("max-connections", 1000, "Maximum number of connections")
	idleTimeout    = flag.Duration("idle-timeout", 30*time.Second, "Connection idle timeout")
	readTimeout    = flag.Duration("read-timeout", 30*time.Second, "Read timeout")
	writeTimeout   = flag.Duration("write-timeout", 30*time.Second, "Write timeout")
	connectTimeout = flag.Duration("connect-timeout", 10*time.Second, "Upstream connect timeout")
	verbose        = flag.Bool("verbose", false, "Enable verbose logging")
	showVersion    = flag.Bool("version", false, "Show version and exit")
	showHelp       = flag.Bool("help", false, "Show help message")
)

func main() {
	// Custom usage message
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: %s [flags]\n\n", programName)
		fmt.Fprintf(os.Stderr, "DNS tunneling server that accepts QUIC connections through DNS queries\n")
		fmt.Fprintf(os.Stderr, "and forwards traffic to upstream TCP services.\n\n")
		fmt.Fprintf(os.Stderr, "Flags:\n")
		flag.PrintDefaults()
		fmt.Fprintf(os.Stderr, "\nExamples:\n")
		fmt.Fprintf(os.Stderr, "  # Start server forwarding to local HTTP server\n")
		fmt.Fprintf(os.Stderr, "  %s --dns-listen-port=53 --target-address=127.0.0.1:8080 \\\n", programName)
		fmt.Fprintf(os.Stderr, "    --domain=tunnel.example.com --cert=server.crt --key=server.key\n\n")
		fmt.Fprintf(os.Stderr, "  # Start server on non-privileged port for testing\n")
		fmt.Fprintf(os.Stderr, "  %s --dns-listen-port=5353 --target-address=127.0.0.1:22 \\\n", programName)
		fmt.Fprintf(os.Stderr, "    --domain=test.local --cert=test.crt --key=test.key --verbose\n")
	}

	flag.Parse()

	// Handle version flag
	if *showVersion {
		fmt.Printf("%s version %s\n", programName, programVersion)
		os.Exit(0)
	}

	// Handle help flag
	if *showHelp {
		flag.Usage()
		os.Exit(0)
	}

	// Validate required flags
	if *targetAddress == "" {
		fmt.Fprintf(os.Stderr, "Error: --target-address is required\n\n")
		flag.Usage()
		os.Exit(1)
	}
	if *domain == "" {
		fmt.Fprintf(os.Stderr, "Error: --domain is required\n\n")
		flag.Usage()
		os.Exit(1)
	}
	if *certFile == "" {
		fmt.Fprintf(os.Stderr, "Error: --cert is required\n\n")
		flag.Usage()
		os.Exit(1)
	}
	if *keyFile == "" {
		fmt.Fprintf(os.Stderr, "Error: --key is required\n\n")
		flag.Usage()
		os.Exit(1)
	}

	// Set up logging
	logger := log.New(os.Stdout, "", log.LstdFlags)
	if *verbose {
		logger.Printf("Starting %s version %s", programName, programVersion)
	}

	// Create server configuration
	config := &server.Config{
		DNSListenPort:           *dnsListenPort,
		DNSListenAddr:           *dnsListenAddr,
		ListenIPv6:              *listenIPv6,
		TargetAddress:           *targetAddress,
		Domain:                  *domain,
		CertFile:                *certFile,
		KeyFile:                 *keyFile,
		MaxConnections:          *maxConnections,
		MaxStreamsPerConnection: 100,
		IdleTimeout:             *idleTimeout,
		ReadTimeout:             *readTimeout,
		WriteTimeout:            *writeTimeout,
		UpstreamConnectTimeout:  *connectTimeout,
		BufferSize:              32 * 1024,
		EnableLogging:           *verbose,
	}

	// Validate configuration
	if err := config.Validate(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: invalid configuration: %v\n", err)
		os.Exit(1)
	}

	// Create server
	srv, err := server.New(config)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to create server: %v\n", err)
		os.Exit(1)
	}

	// Set up callbacks for logging
	if *verbose {
		srv.SetCallbacks(&server.ServerCallbacks{
			OnServerStarted: func() {
				logger.Println("Server started")
			},
			OnServerStopped: func(err error) {
				if err != nil {
					logger.Printf("Server stopped with error: %v", err)
				} else {
					logger.Println("Server stopped")
				}
			},
			OnConnectionAccepted: func(connID string, peerAddr *net.UDPAddr) {
				logger.Printf("Connection accepted: %s from %s", connID, peerAddr.String())
			},
			OnConnectionClosed: func(connID string) {
				logger.Printf("Connection closed: %s", connID)
			},
			OnStreamOpened: func(connID string, streamID int64) {
				logger.Printf("Stream opened: %d on connection %s", streamID, connID)
			},
			OnStreamClosed: func(connID string, streamID int64) {
				logger.Printf("Stream closed: %d on connection %s", streamID, connID)
			},
			OnUpstreamConnected: func(connID string, streamID int64, addr net.Addr) {
				logger.Printf("Upstream connected: stream %d -> %s", streamID, addr.String())
			},
			OnUpstreamDisconnected: func(connID string, streamID int64) {
				logger.Printf("Upstream disconnected: stream %d", streamID)
			},
			OnError: func(err error) {
				logger.Printf("Error: %v", err)
			},
		})
	}

	// Set up signal handling for graceful shutdown
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Start server
	if err := srv.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to start server: %v\n", err)
		os.Exit(1)
	}

	// Print startup message
	logger.Printf("DNS server listening on %s", config.GetDNSListenAddress())
	logger.Printf("Forwarding to upstream: %s", config.TargetAddress)
	logger.Printf("Domain: %s", config.Domain)

	// Wait for shutdown signal
	<-ctx.Done()
	logger.Println("Received shutdown signal, stopping server...")

	// Create shutdown context with timeout
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Stop server
	done := make(chan struct{})
	go func() {
		srv.Stop()
		close(done)
	}()

	select {
	case <-done:
		logger.Println("Server stopped gracefully")
	case <-shutdownCtx.Done():
		logger.Println("Shutdown timeout, forcing exit")
	}

	// Print final statistics
	stats := srv.Stats()
	logger.Printf("Final statistics:")
	logger.Printf("  Connections: accepted=%d, active=%d, closed=%d",
		stats.ConnectionsAccepted, stats.ConnectionsActive, stats.ConnectionsClosed)
	logger.Printf("  Streams: opened=%d, closed=%d",
		stats.StreamsOpened, stats.StreamsClosed)
	logger.Printf("  Queries: received=%d, responses=%d",
		stats.QueriesReceived, stats.ResponsesSent)
	logger.Printf("  Bytes: from_clients=%d, to_clients=%d",
		stats.BytesFromClients, stats.BytesToClients)
	logger.Printf("  Errors: %d", stats.Errors)
}
