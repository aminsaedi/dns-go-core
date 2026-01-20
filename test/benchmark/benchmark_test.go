// Package benchmark contains performance benchmarks for dns-go-core.
// These benchmarks measure encoding/decoding speed, throughput, and memory usage.
package benchmark

import (
	"fmt"
	"net"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aminsaedi/dns-go-core/internal/mock"
	"github.com/aminsaedi/dns-go-core/internal/testutil"
	"github.com/aminsaedi/dns-go-core/pkg/client"
	"github.com/aminsaedi/dns-go-core/pkg/dns"
	"github.com/aminsaedi/dns-go-core/pkg/protocol"
	"github.com/aminsaedi/dns-go-core/pkg/server"
)

// BenchmarkDotifyEncode benchmarks inline dots encoding
func BenchmarkDotifyEncode(b *testing.B) {
	sizes := []int{10, 100, 500, 1000}

	for _, size := range sizes {
		data := testutil.RandomBytes(size)
		b.Run(fmt.Sprintf("%dB", size), func(b *testing.B) {
			b.SetBytes(int64(size))
			b.ReportAllocs()

			for i := 0; i < b.N; i++ {
				protocol.Dotify(data)
			}
		})
	}
}

// BenchmarkUndotifyDecode benchmarks inline dots decoding
func BenchmarkUndotifyDecode(b *testing.B) {
	sizes := []int{10, 100, 500, 1000}

	for _, size := range sizes {
		data := testutil.RandomBytes(size)
		encoded, _ := protocol.Dotify(data)

		b.Run(fmt.Sprintf("%dB", size), func(b *testing.B) {
			b.SetBytes(int64(len(encoded)))
			b.ReportAllocs()

			for i := 0; i < b.N; i++ {
				// Make a copy since Undotify works in-place
				buf := make([]byte, len(encoded))
				copy(buf, encoded)
				protocol.Undotify(buf)
			}
		})
	}
}

// BenchmarkDotifyRoundTrip benchmarks Dotify + Undotify cycle
func BenchmarkDotifyRoundTrip(b *testing.B) {
	sizes := []int{10, 100, 500, 1000}

	for _, size := range sizes {
		data := testutil.RandomBytes(size)

		b.Run(fmt.Sprintf("%dB", size), func(b *testing.B) {
			b.SetBytes(int64(size))
			b.ReportAllocs()

			for i := 0; i < b.N; i++ {
				encoded, _ := protocol.Dotify(data)
				protocol.Undotify(encoded)
			}
		})
	}
}

// BenchmarkEncodeData benchmarks full data encoding (base32 + dots)
func BenchmarkEncodeData(b *testing.B) {
	sizes := []int{10, 100, 500, 1000}

	for _, size := range sizes {
		data := testutil.RandomBytes(size)
		b.Run(fmt.Sprintf("%dB", size), func(b *testing.B) {
			b.SetBytes(int64(size))
			b.ReportAllocs()

			for i := 0; i < b.N; i++ {
				protocol.EncodeData(data)
			}
		})
	}
}

// BenchmarkDecodeData benchmarks full data decoding (undotify + base32)
func BenchmarkDecodeData(b *testing.B) {
	sizes := []int{10, 100, 500, 1000}

	for _, size := range sizes {
		data := testutil.RandomBytes(size)
		encoded, _ := protocol.EncodeData(data)

		b.Run(fmt.Sprintf("%dB", size), func(b *testing.B) {
			b.SetBytes(int64(len(encoded)))
			b.ReportAllocs()

			for i := 0; i < b.N; i++ {
				protocol.DecodeData(encoded)
			}
		})
	}
}

// BenchmarkEncodeToDNSName benchmarks encoding to full DNS name
func BenchmarkEncodeToDNSName(b *testing.B) {
	sizes := []int{10, 100, 500}

	for _, size := range sizes {
		data := testutil.RandomBytes(size)
		b.Run(fmt.Sprintf("%dB", size), func(b *testing.B) {
			b.SetBytes(int64(size))
			b.ReportAllocs()

			for i := 0; i < b.N; i++ {
				protocol.EncodeToDNSName(data, "test.example.com")
			}
		})
	}
}

// BenchmarkDecodeFromDNSName benchmarks decoding from DNS name
func BenchmarkDecodeFromDNSName(b *testing.B) {
	sizes := []int{10, 100, 500}

	for _, size := range sizes {
		data := testutil.RandomBytes(size)
		name, _ := protocol.EncodeToDNSName(data, "test.example.com")

		b.Run(fmt.Sprintf("%dB", size), func(b *testing.B) {
			b.SetBytes(int64(len(name)))
			b.ReportAllocs()

			for i := 0; i < b.N; i++ {
				protocol.DecodeFromDNSName(name, "test.example.com")
			}
		})
	}
}

// BenchmarkDNSQueryEncode benchmarks DNS query encoding
func BenchmarkDNSQueryEncode(b *testing.B) {
	codec := dns.NewClientCodec("test.example.com", protocol.EDNS0UDPSize)
	sizes := []int{10, 100, 500}

	for _, size := range sizes {
		data := testutil.RandomBytes(size)
		b.Run(fmt.Sprintf("%dB", size), func(b *testing.B) {
			b.SetBytes(int64(size))
			b.ReportAllocs()

			for i := 0; i < b.N; i++ {
				codec.EncodeQuery(data)
			}
		})
	}
}

// BenchmarkDNSQueryDecode benchmarks DNS query decoding
func BenchmarkDNSQueryDecode(b *testing.B) {
	clientCodec := dns.NewClientCodec("test.example.com", protocol.EDNS0UDPSize)
	serverCodec := dns.NewServerCodec("test.example.com", protocol.EDNS0UDPSize)
	sizes := []int{10, 100, 500}

	for _, size := range sizes {
		data := testutil.RandomBytes(size)
		query, _, _ := clientCodec.EncodeQuery(data)

		b.Run(fmt.Sprintf("%dB", size), func(b *testing.B) {
			b.SetBytes(int64(len(query)))
			b.ReportAllocs()

			for i := 0; i < b.N; i++ {
				serverCodec.DecodeQuery(query)
			}
		})
	}
}

// BenchmarkDNSResponseEncode benchmarks DNS response encoding
func BenchmarkDNSResponseEncode(b *testing.B) {
	codec := dns.NewServerCodec("test.example.com", protocol.EDNS0UDPSize)
	sizes := []int{10, 100, 500}

	for _, size := range sizes {
		data := testutil.RandomBytes(size)
		b.Run(fmt.Sprintf("%dB", size), func(b *testing.B) {
			b.SetBytes(int64(size))
			b.ReportAllocs()

			for i := 0; i < b.N; i++ {
				codec.EncodeResponse(uint16(i), "test.example.com", data, dns.RcodeSuccess)
			}
		})
	}
}

// BenchmarkDNSResponseDecode benchmarks DNS response decoding
func BenchmarkDNSResponseDecode(b *testing.B) {
	clientCodec := dns.NewClientCodec("test.example.com", protocol.EDNS0UDPSize)
	serverCodec := dns.NewServerCodec("test.example.com", protocol.EDNS0UDPSize)
	sizes := []int{10, 100, 500}

	for _, size := range sizes {
		data := testutil.RandomBytes(size)
		response, _ := serverCodec.EncodeResponse(12345, "test.example.com", data, dns.RcodeSuccess)

		b.Run(fmt.Sprintf("%dB", size), func(b *testing.B) {
			b.SetBytes(int64(len(response)))
			b.ReportAllocs()

			for i := 0; i < b.N; i++ {
				clientCodec.DecodeResponse(response)
			}
		})
	}
}

// BenchmarkDNSRoundTrip benchmarks full DNS encode/decode cycle
func BenchmarkDNSRoundTrip(b *testing.B) {
	clientCodec := dns.NewClientCodec("test.example.com", protocol.EDNS0UDPSize)
	serverCodec := dns.NewServerCodec("test.example.com", protocol.EDNS0UDPSize)
	sizes := []int{10, 100, 500}

	for _, size := range sizes {
		data := testutil.RandomBytes(size)
		b.Run(fmt.Sprintf("%dB", size), func(b *testing.B) {
			b.SetBytes(int64(size * 2)) // Data encoded twice (query + response)
			b.ReportAllocs()

			for i := 0; i < b.N; i++ {
				// Client encodes query
				query, msgID, _ := clientCodec.EncodeQuery(data)

				// Server decodes query
				serverCodec.DecodeQuery(query)

				// Server encodes response
				response, _ := serverCodec.EncodeResponse(msgID, "test.example.com", data, dns.RcodeSuccess)

				// Client decodes response
				clientCodec.DecodeResponse(response)
			}
		})
	}
}

// BenchmarkThroughput benchmarks end-to-end throughput
func BenchmarkThroughput(b *testing.B) {
	serverCodec := dns.NewServerCodec("test.example.com", protocol.EDNS0UDPSize)
	clientCodec := dns.NewClientCodec("test.example.com", protocol.EDNS0UDPSize)

	handler := func(query []byte, addr *net.UDPAddr) []byte {
		data, msgID, _, err := serverCodec.DecodeQuery(query)
		if err != nil {
			return nil
		}
		response, _ := serverCodec.EncodeResponse(msgID, "test.example.com", data, dns.RcodeSuccess)
		return response
	}

	server := mock.NewDNSServer(handler)
	if err := server.Start("127.0.0.1:0"); err != nil {
		b.Fatalf("failed to start server: %v", err)
	}
	defer server.Stop()

	addr, _ := net.ResolveUDPAddr("udp", server.Addr())
	conn, err := net.DialUDP("udp", nil, addr)
	if err != nil {
		b.Fatalf("failed to connect: %v", err)
	}
	defer conn.Close()

	sizes := []int{10, 100, 500}

	for _, size := range sizes {
		data := testutil.RandomBytes(size)
		query, _, _ := clientCodec.EncodeQuery(data)
		buf := make([]byte, 4096)

		b.Run(fmt.Sprintf("%dB", size), func(b *testing.B) {
			b.SetBytes(int64(size))
			b.ReportAllocs()

			for i := 0; i < b.N; i++ {
				conn.Write(query)
				conn.SetReadDeadline(time.Now().Add(time.Second))
				conn.Read(buf)
			}
		})
	}
}

// BenchmarkConcurrentThroughput benchmarks concurrent throughput
func BenchmarkConcurrentThroughput(b *testing.B) {
	serverCodec := dns.NewServerCodec("test.example.com", protocol.EDNS0UDPSize)

	handler := func(query []byte, addr *net.UDPAddr) []byte {
		data, msgID, _, err := serverCodec.DecodeQuery(query)
		if err != nil {
			return nil
		}
		response, _ := serverCodec.EncodeResponse(msgID, "test.example.com", data, dns.RcodeSuccess)
		return response
	}

	server := mock.NewDNSServer(handler)
	if err := server.Start("127.0.0.1:0"); err != nil {
		b.Fatalf("failed to start server: %v", err)
	}
	defer server.Stop()

	concurrencies := []int{1, 4, 8, 16}
	data := testutil.RandomBytes(100)

	for _, conc := range concurrencies {
		b.Run(fmt.Sprintf("conc%d", conc), func(b *testing.B) {
			b.SetBytes(int64(len(data)))
			b.ReportAllocs()

			var wg sync.WaitGroup
			opsPerWorker := b.N / conc

			for i := 0; i < conc; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()

					clientCodec := dns.NewClientCodec("test.example.com", protocol.EDNS0UDPSize)
					addr, _ := net.ResolveUDPAddr("udp", server.Addr())
					conn, err := net.DialUDP("udp", nil, addr)
					if err != nil {
						return
					}
					defer conn.Close()

					query, _, _ := clientCodec.EncodeQuery(data)
					buf := make([]byte, 4096)

					for j := 0; j < opsPerWorker; j++ {
						conn.Write(query)
						conn.SetReadDeadline(time.Now().Add(time.Second))
						conn.Read(buf)
					}
				}()
			}

			wg.Wait()
		})
	}
}

// BenchmarkMemoryAllocation benchmarks memory allocation patterns
func BenchmarkMemoryAllocation(b *testing.B) {
	clientCodec := dns.NewClientCodec("test.example.com", protocol.EDNS0UDPSize)
	data := testutil.RandomBytes(100)

	var m1, m2 runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m1)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		query, _, _ := clientCodec.EncodeQuery(data)
		_ = query
	}
	b.StopTimer()

	runtime.GC()
	runtime.ReadMemStats(&m2)

	b.ReportMetric(float64(m2.TotalAlloc-m1.TotalAlloc)/float64(b.N), "bytes/op")
	b.ReportMetric(float64(m2.Mallocs-m1.Mallocs)/float64(b.N), "allocs/op")
}

// BenchmarkClientCreation benchmarks client creation time
func BenchmarkClientCreation(b *testing.B) {
	// Get a free TCP port for client
	tcpPorts, err := testutil.FreePorts(1)
	if err != nil {
		b.Fatalf("failed to get free port: %v", err)
	}

	config := &client.Config{
		ListenPort:        tcpPorts[0],
		Resolvers:         []string{"127.0.0.1:53"},
		Domain:            "test.example.com",
		CongestionControl: client.CongestionControlBBR,
	}

	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		cli, err := client.New(config)
		if err != nil {
			b.Fatalf("failed to create client: %v", err)
		}
		_ = cli
	}
}

// BenchmarkServerCreation benchmarks server creation time
func BenchmarkServerCreation(b *testing.B) {
	certDir := b.TempDir()
	certPath, keyPath, err := testutil.GenerateTestCerts(certDir)
	if err != nil {
		b.Fatalf("failed to generate certs: %v", err)
	}

	// Get a free UDP port for DNS server
	dnsPort, err := testutil.FreeUDPPorts(1)
	if err != nil {
		b.Fatalf("failed to get free port: %v", err)
	}

	config := &server.Config{
		DNSListenPort: dnsPort[0],
		Domain:        "test.example.com",
		TargetAddress: "127.0.0.1:5000",
		CertFile:      certPath,
		KeyFile:       keyPath,
	}

	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		srv, err := server.New(config)
		if err != nil {
			b.Fatalf("failed to create server: %v", err)
		}
		_ = srv
	}
}

// BenchmarkSlotPool benchmarks slot pool operations
func BenchmarkSlotPool(b *testing.B) {
	pool := protocol.NewSlotPool()

	b.Run("GetPut", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			slot := pool.Get()
			pool.Put(slot)
		}
	})

	b.Run("SetQuery", func(b *testing.B) {
		slot := pool.Get()
		data := testutil.RandomBytes(100)
		b.ReportAllocs()

		for i := 0; i < b.N; i++ {
			slot.SetDNSQuery(data)
		}

		pool.Put(slot)
	})

	b.Run("SetResponse", func(b *testing.B) {
		slot := pool.Get()
		data := testutil.RandomBytes(100)
		b.ReportAllocs()

		for i := 0; i < b.N; i++ {
			slot.SetDNSResponse(data)
		}

		pool.Put(slot)
	})
}

// BenchmarkSlotQueue benchmarks slot queue operations
func BenchmarkSlotQueue(b *testing.B) {
	b.Run("EnqueueDequeue", func(b *testing.B) {
		queue := protocol.NewSlotQueue()
		pool := protocol.NewSlotPool()
		b.ReportAllocs()

		// Pre-fill with slots
		for i := 0; i < b.N; i++ {
			queue.Enqueue(pool.Get())
		}

		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			slot := queue.TryDequeue()
			if slot != nil {
				pool.Put(slot)
			}
		}
	})
}

// BenchmarkLatency measures operation latency
func BenchmarkLatency(b *testing.B) {
	serverCodec := dns.NewServerCodec("test.example.com", protocol.EDNS0UDPSize)
	clientCodec := dns.NewClientCodec("test.example.com", protocol.EDNS0UDPSize)

	handler := func(query []byte, addr *net.UDPAddr) []byte {
		data, msgID, _, _ := serverCodec.DecodeQuery(query)
		response, _ := serverCodec.EncodeResponse(msgID, "test.example.com", data, dns.RcodeSuccess)
		return response
	}

	srv := mock.NewDNSServer(handler)
	if err := srv.Start("127.0.0.1:0"); err != nil {
		b.Fatalf("failed to start server: %v", err)
	}
	defer srv.Stop()

	addr, _ := net.ResolveUDPAddr("udp", srv.Addr())
	conn, err := net.DialUDP("udp", nil, addr)
	if err != nil {
		b.Fatalf("failed to connect: %v", err)
	}
	defer conn.Close()

	data := testutil.RandomBytes(100)
	query, _, _ := clientCodec.EncodeQuery(data)
	buf := make([]byte, 4096)

	var totalLatency int64
	var count int64

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		start := time.Now()
		conn.Write(query)
		conn.SetReadDeadline(time.Now().Add(time.Second))
		_, err := conn.Read(buf)
		if err == nil {
			latency := time.Since(start)
			atomic.AddInt64(&totalLatency, int64(latency))
			atomic.AddInt64(&count, 1)
		}
	}
	b.StopTimer()

	if count > 0 {
		avgLatency := time.Duration(totalLatency / count)
		b.ReportMetric(float64(avgLatency.Microseconds()), "μs/op")
	}
}

// BenchmarkGoroutineLeak tests for goroutine leaks
func BenchmarkGoroutineLeak(b *testing.B) {
	certDir := b.TempDir()
	certPath, keyPath, err := testutil.GenerateTestCerts(certDir)
	if err != nil {
		b.Fatalf("failed to generate certs: %v", err)
	}

	echoServer := mock.NewTCPServer(mock.EchoHandler())
	if err := echoServer.Start("127.0.0.1:0"); err != nil {
		b.Fatalf("failed to start echo server: %v", err)
	}
	defer echoServer.Stop()

	initialGoroutines := runtime.NumGoroutine()

	for i := 0; i < b.N; i++ {
		// Get a free UDP port for DNS server for each iteration
		dnsPort, err := testutil.FreeUDPPorts(1)
		if err != nil {
			b.Fatalf("failed to get free port: %v", err)
		}

		config := &server.Config{
			DNSListenPort: dnsPort[0],
			Domain:        "test.example.com",
			TargetAddress: echoServer.Addr(),
			CertFile:      certPath,
			KeyFile:       keyPath,
		}

		srv, err := server.New(config)
		if err != nil {
			b.Fatalf("failed to create server: %v", err)
		}

		if err := srv.Start(); err != nil {
			b.Fatalf("failed to start server: %v", err)
		}

		// Do some work
		time.Sleep(time.Millisecond)

		if err := srv.Stop(); err != nil {
			b.Fatalf("failed to stop server: %v", err)
		}
	}

	// Wait for goroutines to clean up
	time.Sleep(100 * time.Millisecond)
	runtime.GC()

	finalGoroutines := runtime.NumGoroutine()
	leaked := finalGoroutines - initialGoroutines

	// Allow for some variance due to runtime goroutines
	if leaked > 5 {
		b.Errorf("potential goroutine leak: started with %d, ended with %d (leaked %d)",
			initialGoroutines, finalGoroutines, leaked)
	}

	b.ReportMetric(float64(leaked), "goroutines_leaked")
}

// BenchmarkCalculateDotifiedLength benchmarks the length calculation
func BenchmarkCalculateDotifiedLength(b *testing.B) {
	lengths := []int{10, 57, 100, 500, 1000}

	for _, length := range lengths {
		b.Run(fmt.Sprintf("%d", length), func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				protocol.CalculateDotifiedLength(length)
			}
		})
	}
}

// BenchmarkCalculateEncodedLength benchmarks encoded length calculation
func BenchmarkCalculateEncodedLength(b *testing.B) {
	lengths := []int{10, 100, 500, 1000}

	for _, length := range lengths {
		b.Run(fmt.Sprintf("%d", length), func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				protocol.CalculateEncodedLength(length)
			}
		})
	}
}
