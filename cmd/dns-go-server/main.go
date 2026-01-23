// dns-go-server is a DNS tunneling server that accepts QUIC connections
// through DNS queries and forwards traffic to upstream TCP services.
//
// Usage:
//
//	dns-go-server [flags]
//
// Flags:
//
//	-l, --dns-listen-port=PORT   DNS listen port (default: 53)
//	    --dns-listen-addr=ADDR   DNS listen address (default: 0.0.0.0)
//	-6, --dns-listen-ipv6        Enable IPv6 listening
//	-a, --target-address=ADDR    Upstream TCP target address (default: 127.0.0.1:5201)
//	-d, --domain=DOMAIN          Domain for DNS tunneling (required)
//	-c, --cert=FILE              TLS certificate file (default: certs/cert.pem)
//	-k, --key=FILE               TLS private key file (default: certs/key.pem)
//	    --max-connections=N      Maximum number of connections (default: 1000)
//	    --idle-timeout=DUR       Connection idle timeout (default: 30s)
//	    --verbose                Enable verbose logging
//	    --version                Show version and exit
//	-h, --help                   Show help message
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
//
//	# Using short flags
//	dns-go-server -l 53 -a 127.0.0.1:8080 -d tunnel.example.com -c cert.pem -k key.pem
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
	dnsListenPort  int
	dnsListenAddr  string
	listenIPv6     bool
	targetAddress  string
	domain         string
	certFile       string
	keyFile        string
	maxConnections int
	idleTimeout    time.Duration
	readTimeout    time.Duration
	writeTimeout   time.Duration
	connectTimeout time.Duration
	verbose        bool
	showVersion    bool
	showHelp       bool
)

func init() {
	// DNS listen port: -l, --dns-listen-port
	flag.IntVar(&dnsListenPort, "dns-listen-port", 53, "DNS listen port")
	flag.IntVar(&dnsListenPort, "l", 53, "DNS listen port (shorthand)")

	// DNS listen address: --dns-listen-addr
	flag.StringVar(&dnsListenAddr, "dns-listen-addr", "0.0.0.0", "DNS listen address")

	// IPv6: -6, --dns-listen-ipv6
	flag.BoolVar(&listenIPv6, "dns-listen-ipv6", false, "Enable IPv6 listening")
	flag.BoolVar(&listenIPv6, "6", false, "Enable IPv6 listening (shorthand)")

	// Target address: -a, --target-address
	flag.StringVar(&targetAddress, "target-address", "127.0.0.1:5201", "Upstream TCP target address")
	flag.StringVar(&targetAddress, "a", "127.0.0.1:5201", "Upstream TCP target address (shorthand)")

	// Domain: -d, --domain
	flag.StringVar(&domain, "domain", "", "Domain for DNS tunneling (required)")
	flag.StringVar(&domain, "d", "", "Domain for DNS tunneling (shorthand)")

	// Certificate: -c, --cert
	flag.StringVar(&certFile, "cert", "certs/cert.pem", "TLS certificate file")
	flag.StringVar(&certFile, "c", "certs/cert.pem", "TLS certificate file (shorthand)")

	// Private key: -k, --key
	flag.StringVar(&keyFile, "key", "certs/key.pem", "TLS private key file")
	flag.StringVar(&keyFile, "k", "certs/key.pem", "TLS private key file (shorthand)")

	// Max connections
	flag.IntVar(&maxConnections, "max-connections", 1000, "Maximum number of connections")

	// Timeouts
	flag.DurationVar(&idleTimeout, "idle-timeout", 30*time.Second, "Connection idle timeout")
	flag.DurationVar(&readTimeout, "read-timeout", 30*time.Second, "Read timeout")
	flag.DurationVar(&writeTimeout, "write-timeout", 30*time.Second, "Write timeout")
	flag.DurationVar(&connectTimeout, "connect-timeout", 10*time.Second, "Upstream connect timeout")

	// Verbose logging
	flag.BoolVar(&verbose, "verbose", false, "Enable verbose logging")

	// Version
	flag.BoolVar(&showVersion, "version", false, "Show version and exit")

	// Help: -h, --help
	flag.BoolVar(&showHelp, "help", false, "Show help message")
	flag.BoolVar(&showHelp, "h", false, "Show help message (shorthand)")
}

func main() {
	// Custom usage message
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: %s [flags]\n\n", programName)
		fmt.Fprintf(os.Stderr, "DNS tunneling server that accepts QUIC connections through DNS queries\n")
		fmt.Fprintf(os.Stderr, "and forwards traffic to upstream TCP services.\n\n")
		fmt.Fprintf(os.Stderr, "Flags:\n")
		fmt.Fprintf(os.Stderr, "  -l, --dns-listen-port=PORT\n")
		fmt.Fprintf(os.Stderr, "        DNS listen port (default: 53)\n")
		fmt.Fprintf(os.Stderr, "      --dns-listen-addr=ADDR\n")
		fmt.Fprintf(os.Stderr, "        DNS listen address (default: 0.0.0.0)\n")
		fmt.Fprintf(os.Stderr, "  -6, --dns-listen-ipv6\n")
		fmt.Fprintf(os.Stderr, "        Enable IPv6 listening (default: false)\n")
		fmt.Fprintf(os.Stderr, "  -a, --target-address=ADDR\n")
		fmt.Fprintf(os.Stderr, "        Upstream TCP target address (default: 127.0.0.1:5201)\n")
		fmt.Fprintf(os.Stderr, "  -d, --domain=DOMAIN\n")
		fmt.Fprintf(os.Stderr, "        Domain name this server is authoritative for (required)\n")
		fmt.Fprintf(os.Stderr, "  -c, --cert=FILE\n")
		fmt.Fprintf(os.Stderr, "        TLS certificate file (default: certs/cert.pem)\n")
		fmt.Fprintf(os.Stderr, "  -k, --key=FILE\n")
		fmt.Fprintf(os.Stderr, "        TLS private key file (default: certs/key.pem)\n")
		fmt.Fprintf(os.Stderr, "      --max-connections=N\n")
		fmt.Fprintf(os.Stderr, "        Maximum number of connections (default: 1000)\n")
		fmt.Fprintf(os.Stderr, "      --idle-timeout=DUR\n")
		fmt.Fprintf(os.Stderr, "        Connection idle timeout (default: 30s)\n")
		fmt.Fprintf(os.Stderr, "      --verbose\n")
		fmt.Fprintf(os.Stderr, "        Enable verbose logging\n")
		fmt.Fprintf(os.Stderr, "      --version\n")
		fmt.Fprintf(os.Stderr, "        Show version and exit\n")
		fmt.Fprintf(os.Stderr, "  -h, --help\n")
		fmt.Fprintf(os.Stderr, "        Show this help message\n")
		fmt.Fprintf(os.Stderr, "\nExamples:\n")
		fmt.Fprintf(os.Stderr, "  # Start server forwarding to local HTTP server\n")
		fmt.Fprintf(os.Stderr, "  %s -l 53 -a 127.0.0.1:8080 -d tunnel.example.com -c server.crt -k server.key\n\n", programName)
		fmt.Fprintf(os.Stderr, "  # Start server on non-privileged port for testing\n")
		fmt.Fprintf(os.Stderr, "  %s --dns-listen-port=5353 --target-address=127.0.0.1:22 \\\n", programName)
		fmt.Fprintf(os.Stderr, "    --domain=test.local --cert=test.crt --key=test.key --verbose\n")
	}

	flag.Parse()

	// Handle version flag
	if showVersion {
		fmt.Printf("%s version %s\n", programName, programVersion)
		os.Exit(0)
	}

	// Handle help flag
	if showHelp {
		flag.Usage()
		os.Exit(0)
	}

	// Validate required flags
	if domain == "" {
		fmt.Fprintf(os.Stderr, "Error: --domain is required\n\n")
		flag.Usage()
		os.Exit(1)
	}

	// Validate port range
	if dnsListenPort < 1 || dnsListenPort > 65535 {
		fmt.Fprintf(os.Stderr, "Error: --dns-listen-port must be between 1 and 65535\n")
		os.Exit(1)
	}

	// Set up logging
	logger := log.New(os.Stdout, "", log.LstdFlags)
	if verbose {
		logger.Printf("Starting %s version %s", programName, programVersion)
	}

	// Create server configuration
	config := &server.Config{
		DNSListenPort:           dnsListenPort,
		DNSListenAddr:           dnsListenAddr,
		ListenIPv6:              listenIPv6,
		TargetAddress:           targetAddress,
		Domain:                  domain,
		CertFile:                certFile,
		KeyFile:                 keyFile,
		MaxConnections:          maxConnections,
		MaxStreamsPerConnection: 100,
		IdleTimeout:             idleTimeout,
		ReadTimeout:             readTimeout,
		WriteTimeout:            writeTimeout,
		UpstreamConnectTimeout:  connectTimeout,
		BufferSize:              32 * 1024,
		EnableLogging:           verbose,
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
	if verbose {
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
		_ = srv.Stop()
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
