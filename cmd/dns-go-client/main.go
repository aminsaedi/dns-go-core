// dns-go-client is a DNS tunneling client that tunnels TCP traffic through
// DNS queries to multiple resolvers using QUIC multipath.
//
// Usage:
//
//	dns-go-client [flags]
//
// Flags:
//
//	-l, --tcp-listen-port=PORT   TCP listen port (default: 5201)
//	-r, --resolver=ADDR          DNS resolver address (can be specified multiple times)
//	-d, --domain=DOMAIN          Domain for DNS tunneling (required)
//	-c, --congestion-control=ALG Congestion control algorithm: bbr, dcubic (default: dcubic)
//	-g, --gso                    Enable Generic Segmentation Offload
//	-t, --keep-alive-interval=MS Keep-alive interval in milliseconds (default: 400, 0 to disable)
//	    --verbose                Enable verbose logging
//	    --version                Show version and exit
//	    --help                   Show help message
//
// Examples:
//
//	# Connect through a single resolver
//	dns-go-client \
//	  --tcp-listen-port=5201 \
//	  --resolver=8.8.8.8:53 \
//	  --domain=tunnel.example.com
//
//	# Connect through multiple resolvers (multipath)
//	dns-go-client \
//	  --tcp-listen-port=5201 \
//	  --resolver=8.8.8.8:53 \
//	  --resolver=1.1.1.1:53 \
//	  --resolver=9.9.9.9:53 \
//	  --domain=tunnel.example.com \
//	  --congestion-control=bbr
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/aminsaedi/dns-go-core/pkg/client"
)

const (
	programName    = "dns-go-client"
	programVersion = "1.0.0"
)

// resolverList implements flag.Value to accept multiple -r/--resolver flags
type resolverList []string

func (r *resolverList) String() string {
	if r == nil {
		return ""
	}
	return strings.Join(*r, ", ")
}

func (r *resolverList) Set(value string) error {
	*r = append(*r, value)
	return nil
}

// Command line flags
var (
	tcpListenPort     int
	resolvers         resolverList
	domain            string
	congestionControl string
	enableGSO         bool
	keepAliveInterval int
	listenAddr        string
	verbose           bool
	showVersion       bool
	showHelp          bool
)

func init() {
	// TCP listen port: -l, --tcp-listen-port
	flag.IntVar(&tcpListenPort, "tcp-listen-port", 5201, "TCP listen port")
	flag.IntVar(&tcpListenPort, "l", 5201, "TCP listen port (shorthand)")

	// Resolver addresses: -r, --resolver (can be specified multiple times)
	flag.Var(&resolvers, "resolver", "DNS resolver address (can be specified multiple times)")
	flag.Var(&resolvers, "r", "DNS resolver address (shorthand)")

	// Domain: -d, --domain
	flag.StringVar(&domain, "domain", "", "Domain for DNS tunneling (required)")
	flag.StringVar(&domain, "d", "", "Domain for DNS tunneling (shorthand)")

	// Congestion control: -c, --congestion-control
	flag.StringVar(&congestionControl, "congestion-control", "dcubic", "Congestion control algorithm: bbr, dcubic")
	flag.StringVar(&congestionControl, "c", "dcubic", "Congestion control algorithm (shorthand)")

	// GSO: -g, --gso
	flag.BoolVar(&enableGSO, "gso", false, "Enable Generic Segmentation Offload")
	flag.BoolVar(&enableGSO, "g", false, "Enable GSO (shorthand)")

	// Keep-alive interval: -t, --keep-alive-interval
	flag.IntVar(&keepAliveInterval, "keep-alive-interval", 400, "Keep-alive interval in milliseconds (0 to disable)")
	flag.IntVar(&keepAliveInterval, "t", 400, "Keep-alive interval (shorthand)")

	// Listen address (extended option, not in original slipstream)
	flag.StringVar(&listenAddr, "tcp-listen-addr", "127.0.0.1", "TCP listen address")

	// Verbose logging
	flag.BoolVar(&verbose, "verbose", false, "Enable verbose logging")

	// Version
	flag.BoolVar(&showVersion, "version", false, "Show version and exit")

	// Help
	flag.BoolVar(&showHelp, "help", false, "Show help message")
	flag.BoolVar(&showHelp, "h", false, "Show help message (shorthand)")
}

func main() {
	// Custom usage message
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: %s [flags]\n\n", programName)
		fmt.Fprintf(os.Stderr, "DNS tunneling client that tunnels TCP traffic through DNS queries\n")
		fmt.Fprintf(os.Stderr, "to multiple resolvers using QUIC multipath.\n\n")
		fmt.Fprintf(os.Stderr, "Flags:\n")
		fmt.Fprintf(os.Stderr, "  -l, --tcp-listen-port=PORT\n")
		fmt.Fprintf(os.Stderr, "        TCP listen port (default: 5201)\n")
		fmt.Fprintf(os.Stderr, "  -r, --resolver=ADDR\n")
		fmt.Fprintf(os.Stderr, "        DNS resolver address, e.g., 1.1.1.1, 8.8.8.8:53, or [2001:db8::1]:53\n")
		fmt.Fprintf(os.Stderr, "        Can be specified multiple times for multipath (required)\n")
		fmt.Fprintf(os.Stderr, "  -d, --domain=DOMAIN\n")
		fmt.Fprintf(os.Stderr, "        Domain name for the covert channel (required)\n")
		fmt.Fprintf(os.Stderr, "  -c, --congestion-control=ALG\n")
		fmt.Fprintf(os.Stderr, "        Congestion control algorithm: bbr, dcubic (default: dcubic)\n")
		fmt.Fprintf(os.Stderr, "  -g, --gso\n")
		fmt.Fprintf(os.Stderr, "        Enable Generic Segmentation Offload (default: false)\n")
		fmt.Fprintf(os.Stderr, "  -t, --keep-alive-interval=MS\n")
		fmt.Fprintf(os.Stderr, "        Keep-alive interval in milliseconds (default: 400, 0 to disable)\n")
		fmt.Fprintf(os.Stderr, "      --tcp-listen-addr=ADDR\n")
		fmt.Fprintf(os.Stderr, "        TCP listen address (default: 127.0.0.1)\n")
		fmt.Fprintf(os.Stderr, "      --verbose\n")
		fmt.Fprintf(os.Stderr, "        Enable verbose logging\n")
		fmt.Fprintf(os.Stderr, "      --version\n")
		fmt.Fprintf(os.Stderr, "        Show version and exit\n")
		fmt.Fprintf(os.Stderr, "  -h, --help\n")
		fmt.Fprintf(os.Stderr, "        Show this help message\n")
		fmt.Fprintf(os.Stderr, "\nExamples:\n")
		fmt.Fprintf(os.Stderr, "  # Connect through a single resolver\n")
		fmt.Fprintf(os.Stderr, "  %s -l 5201 -r 8.8.8.8:53 -d tunnel.example.com\n\n", programName)
		fmt.Fprintf(os.Stderr, "  # Connect through multiple resolvers (multipath)\n")
		fmt.Fprintf(os.Stderr, "  %s \\\n", programName)
		fmt.Fprintf(os.Stderr, "    --tcp-listen-port=5201 \\\n")
		fmt.Fprintf(os.Stderr, "    --resolver=8.8.8.8:53 \\\n")
		fmt.Fprintf(os.Stderr, "    --resolver=1.1.1.1:53 \\\n")
		fmt.Fprintf(os.Stderr, "    --resolver=9.9.9.9:53 \\\n")
		fmt.Fprintf(os.Stderr, "    --domain=tunnel.example.com \\\n")
		fmt.Fprintf(os.Stderr, "    --congestion-control=bbr\n\n")
		fmt.Fprintf(os.Stderr, "  # Use IPv6 resolver\n")
		fmt.Fprintf(os.Stderr, "  %s -r [2001:4860:4860::8888]:53 -d tunnel.example.com\n", programName)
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
	if len(resolvers) == 0 {
		fmt.Fprintf(os.Stderr, "Error: at least one --resolver is required\n\n")
		flag.Usage()
		os.Exit(1)
	}
	if domain == "" {
		fmt.Fprintf(os.Stderr, "Error: --domain is required\n\n")
		flag.Usage()
		os.Exit(1)
	}

	// Validate port range
	if tcpListenPort < 1 || tcpListenPort > 65535 {
		fmt.Fprintf(os.Stderr, "Error: --tcp-listen-port must be between 1 and 65535\n")
		os.Exit(1)
	}

	// Validate and parse congestion control
	var cc client.CongestionControlAlgorithm
	switch strings.ToLower(congestionControl) {
	case "bbr":
		cc = client.CongestionControlBBR
	case "dcubic":
		cc = client.CongestionControlDCUBIC
	default:
		fmt.Fprintf(os.Stderr, "Error: --congestion-control must be 'bbr' or 'dcubic'\n")
		os.Exit(1)
	}

	// Validate keep-alive interval
	if keepAliveInterval < 0 {
		fmt.Fprintf(os.Stderr, "Error: --keep-alive-interval must be >= 0\n")
		os.Exit(1)
	}

	// Set up logging
	logger := log.New(os.Stdout, "", log.LstdFlags)
	if verbose {
		logger.Printf("Starting %s version %s", programName, programVersion)
	}

	// Create client configuration
	config := &client.Config{
		ListenPort:        tcpListenPort,
		ListenAddr:        listenAddr,
		Resolvers:         resolvers,
		Domain:            domain,
		CongestionControl: cc,
		EnableGSO:         enableGSO,
		KeepAliveInterval: time.Duration(keepAliveInterval) * time.Millisecond,
		ConnectTimeout:    10 * time.Second,
		MaxStreams:        100,
		BufferSize:        32 * 1024,
		DNSTimeout:        2 * time.Second,
		PollInterval:      50 * time.Millisecond,
		MaxRetries:        3,
		Debug:             verbose,
	}

	// Validate configuration
	if err := config.Validate(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: invalid configuration: %v\n", err)
		os.Exit(1)
	}

	// Create client
	cli, err := client.New(config)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to create client: %v\n", err)
		os.Exit(1)
	}

	// Set up callbacks for logging
	if verbose {
		cli.RegisterCallback(client.CallbackTypeConnected, func(event *client.CallbackEvent) {
			logger.Println("Connected to server")
		})
		cli.RegisterCallback(client.CallbackTypeConnectionClosed, func(event *client.CallbackEvent) {
			if event.Error != nil {
				logger.Printf("Connection closed with error: %v", event.Error)
			} else {
				logger.Println("Connection closed")
			}
		})
		cli.RegisterCallback(client.CallbackTypeStreamOpened, func(event *client.CallbackEvent) {
			logger.Printf("Stream %d opened", event.StreamID)
		})
		cli.RegisterCallback(client.CallbackTypeStreamClosed, func(event *client.CallbackEvent) {
			logger.Printf("Stream %d closed", event.StreamID)
		})
		cli.RegisterCallback(client.CallbackTypePathAdded, func(event *client.CallbackEvent) {
			logger.Printf("Path %d added", event.PathID)
		})
		cli.RegisterCallback(client.CallbackTypePathRemoved, func(event *client.CallbackEvent) {
			logger.Printf("Path %d removed", event.PathID)
		})
		cli.RegisterCallback(client.CallbackTypeError, func(event *client.CallbackEvent) {
			logger.Printf("Error: %v", event.Error)
		})
	}

	// Set up signal handling for graceful shutdown
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Start client
	if err := cli.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to start client: %v\n", err)
		os.Exit(1)
	}

	// Print startup message
	logger.Printf("TCP proxy listening on %s", config.GetListenAddress())
	logger.Printf("Domain: %s", config.Domain)
	logger.Printf("Resolvers: %s", strings.Join(config.Resolvers, ", "))
	logger.Printf("Congestion control: %s", congestionControl)
	if keepAliveInterval > 0 {
		logger.Printf("Keep-alive interval: %dms", keepAliveInterval)
	} else {
		logger.Printf("Keep-alive: disabled")
	}

	// Wait for shutdown signal
	<-ctx.Done()
	logger.Println("Received shutdown signal, stopping client...")

	// Create shutdown context with timeout
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Stop client
	done := make(chan struct{})
	go func() {
		_ = cli.Stop()
		close(done)
	}()

	select {
	case <-done:
		logger.Println("Client stopped gracefully")
	case <-shutdownCtx.Done():
		logger.Println("Shutdown timeout, forcing exit")
	}

	// Print final statistics
	stats := cli.Stats()
	logger.Printf("Final statistics:")
	logger.Printf("  Bytes: sent=%d, received=%d", stats.BytesSent, stats.BytesReceived)
	logger.Printf("  Queries: sent=%d, responses=%d", stats.QueriesSent, stats.ResponsesReceived)
	logger.Printf("  Streams: opened=%d, closed=%d", stats.StreamsOpened, stats.StreamsClosed)
	logger.Printf("  Errors: %d", stats.Errors)

	// Print path statistics
	pathStats := cli.PathStats()
	if len(pathStats) > 0 && verbose {
		logger.Printf("  Path statistics:")
		for _, ps := range pathStats {
			logger.Printf("    Path %d (%s): queries_sent=%d, responses=%d, rtt=%v",
				ps.ID, ps.Address, ps.QueriesSent, ps.ResponsesRecv, ps.RTT)
		}
	}
}
