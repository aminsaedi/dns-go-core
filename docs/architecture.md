# Architecture Documentation

## Overview

dns-go-core is a high-performance DNS tunneling implementation in Go that creates covert channels using QUIC multipath transport. This document describes the system architecture, component design, and data flow.

## System Architecture

```
                           DNS Tunnel Architecture

  Client Side                                              Server Side
+------------------+                                    +------------------+
|  Local TCP App   |                                    |  Upstream TCP    |
|  (e.g., browser) |                                    |    Service       |
+--------+---------+                                    +--------+---------+
         |                                                       ^
         | TCP Connection                                        | TCP Connection
         v                                                       |
+--------+---------+                                    +--------+---------+
|   TCP Acceptor   |                                    | Upstream Manager |
|   (pkg/client)   |                                    |   (pkg/server)   |
+--------+---------+                                    +--------+---------+
         |                                                       ^
         | Stream Data                                           | Stream Data
         v                                                       |
+--------+---------+                                    +--------+---------+
| Stream Manager   |                                    | Stream Manager   |
|   (pkg/client)   |                                    |   (pkg/server)   |
+--------+---------+                                    +--------+---------+
         |                                                       ^
         | QUIC Frames                                           | QUIC Frames
         v                                                       |
+--------+---------+                                    +--------+---------+
|  QUIC Transport  |<-------- Multipath Support ------->|  QUIC Transport  |
|   (pkg/quic)     |                                    |   (pkg/quic)     |
+--------+---------+                                    +--------+---------+
         |                                                       ^
         | Encoded Packets                                       | Encoded Packets
         v                                                       |
+--------+---------+                                    +--------+---------+
|   DNS Codec      |                                    |   DNS Codec      |
|   (pkg/dns)      |                                    |   (pkg/dns)      |
+--------+---------+                                    +--------+---------+
         |                                                       ^
         | DNS TXT Queries                                       | DNS TXT Responses
         v                                                       |
+--------+---------+                                    +--------+---------+
|  Socket Loop     |                                    |  Socket Loop     |
|  (pkg/sockloop)  |                                    |  (pkg/sockloop)  |
+--------+---------+                                    +--------+---------+
         |                                                       ^
         | UDP Packets                                           | UDP Packets
         +-----------------------> DNS Resolvers <---------------+
                                  (8.8.8.8, 1.1.1.1, etc.)
```

## Package Structure

### cmd/ - Command Line Applications

```
cmd/
├── dns-go-client/
│   └── main.go       # Client CLI entry point
└── dns-go-server/
    └── main.go       # Server CLI entry point
```

Both commands parse flags, validate configuration, and initialize the respective client or server.

### pkg/client/ - Client Implementation

| File | Purpose |
|------|---------|
| `client.go` | Main client orchestration, lifecycle management |
| `config.go` | Client configuration and validation |
| `stream.go` | Stream management for TCP connections |
| `multipath.go` | Multipath routing and path management |
| `poller.go` | TCP acceptor and data polling |
| `callback.go` | Event callback system |

**Key Components:**

1. **Client** - Main orchestrator that:
   - Manages TCP listener for incoming connections
   - Coordinates stream creation and data flow
   - Handles multipath QUIC connections

2. **StreamManager** - Tracks active streams:
   - Maps local TCP connections to QUIC streams
   - Handles stream lifecycle (open, data, close)
   - Supports concurrent streams

3. **PathManager** - Manages DNS resolver paths:
   - Round-robin path selection
   - Path health monitoring
   - Automatic failover

### pkg/server/ - Server Implementation

| File | Purpose |
|------|---------|
| `server.go` | Main server orchestration |
| `config.go` | Server configuration and validation |
| `stream.go` | Server-side stream management |
| `upstream.go` | Upstream TCP connection management |
| `callback.go` | Event callback system |

**Key Components:**

1. **Server** - Main orchestrator that:
   - Listens for DNS queries on configured port
   - Decodes QUIC packets from DNS queries
   - Forwards data to upstream TCP services

2. **ConnectionManager** - Tracks QUIC connections:
   - Connection identification by source address
   - Connection lifecycle management
   - Resource cleanup

3. **UpstreamManager** - Handles TCP connections:
   - Connection pooling
   - Automatic reconnection
   - Data forwarding

### pkg/protocol/ - Protocol Layer

| File | Purpose |
|------|---------|
| `encoding.go` | Base32 encoding/decoding |
| `inline_dots.go` | DNS label dotification (every 57 chars) |
| `slot.go` | Request/response slot management |
| `constants.go` | Protocol constants |

**Protocol Constants:**
- ALPN: `"picoquic_sample"`
- SNI: `"test.example.com"`
- Inline dots: Every 57 characters
- Dummy address: `192.0.2.1:12345`
- Default TCP port: 5201
- Default DNS port: 53
- EDNS0 UDP payload: 1232 bytes

### pkg/dns/ - DNS Integration

| File | Purpose |
|------|---------|
| `dns.go` | DNS message handling |
| `client_codec.go` | Client-side DNS encoding |
| `server_codec.go` | Server-side DNS decoding |
| `socket.go` | UDP socket management |

**Key Features:**
- TXT record queries and responses
- EDNS0 support for larger payloads
- Error responses (NXDOMAIN, SERVFAIL)

### pkg/quic/ - QUIC Transport Layer

| File | Purpose |
|------|---------|
| `client.go` | QUIC client implementation |
| `server.go` | QUIC server implementation |
| `config.go` | QUIC configuration |
| `congestion.go` | Custom congestion control |
| `multipath.go` | Multipath extensions |
| `transport.go` | Transport layer abstraction |

**Congestion Control:**
- Server: Unlimited window (max throughput)
- Client: DCUBIC or BBR (configurable)
- Loss detection: RACK-based only

### pkg/sockloop/ - Socket Event Loop

| File | Purpose |
|------|---------|
| `loop.go` | Base event loop |
| `client_loop.go` | Client-specific socket loop |
| `server_loop.go` | Server-specific socket loop |

**Features:**
- Non-blocking packet processing
- Packet queuing and batching
- Concurrent resolver support

## Data Flow

### Client → Server (Upstream)

1. **TCP Accept**: Local application connects to client's TCP port
2. **Stream Create**: Client creates QUIC stream for the connection
3. **Data Read**: Client reads data from TCP socket
4. **QUIC Encode**: Data encoded into QUIC frames
5. **DNS Encode**: QUIC packets encoded as Base32 + dots in DNS TXT query
6. **UDP Send**: DNS query sent to resolver(s)
7. **Resolver Forward**: Resolvers forward to authoritative DNS server
8. **DNS Decode**: Server decodes DNS query
9. **QUIC Decode**: Server extracts QUIC frames
10. **Upstream Forward**: Data forwarded to upstream TCP service

### Server → Client (Downstream)

1. **Upstream Read**: Server reads data from upstream TCP service
2. **QUIC Encode**: Data encoded into QUIC frames
3. **DNS Response**: QUIC packets encoded in DNS TXT response
4. **UDP Response**: Response sent back through resolver chain
5. **DNS Decode**: Client decodes DNS response
6. **QUIC Decode**: Client extracts QUIC frames
7. **TCP Write**: Data written to local TCP connection

## Multipath Support

The client can connect through multiple DNS resolvers simultaneously:

```
Client ─┬─ Resolver 1 (8.8.8.8) ─┐
        ├─ Resolver 2 (1.1.1.1) ─┼─ Server
        └─ Resolver 3 (9.9.9.9) ─┘
```

Benefits:
- Aggregated bandwidth
- Redundancy and failover
- Load distribution

## Threading Model

```
Client Goroutines:
├── main goroutine (orchestration)
├── TCP acceptor goroutine
├── Stream handler goroutines (per stream)
├── Resolver goroutines (per resolver)
│   ├── Send loop
│   └── Receive loop
└── Timeout checker goroutine

Server Goroutines:
├── main goroutine (orchestration)
├── DNS receiver goroutine
├── Packet processor goroutines
├── Connection handler goroutines
└── Upstream I/O goroutines (per connection)
```

## Security Considerations

1. **TLS**: QUIC connections use TLS 1.3 for encryption
2. **Domain Validation**: DNS queries validated against configured domain
3. **Rate Limiting**: Configurable connection and stream limits
4. **No Amplification**: Responses sized appropriately to prevent amplification attacks

## Performance Optimization

1. **Buffer Pools**: `sync.Pool` for packet buffer reuse
2. **Atomic Counters**: Lock-free statistics updates
3. **Batch Processing**: Packet batching for efficiency
4. **Zero-Copy**: Minimal data copying in hot paths

## Error Handling

1. **Graceful Degradation**: Path failures don't crash the tunnel
2. **Automatic Retry**: Failed queries retried with backoff
3. **Clean Shutdown**: Context-based cancellation for clean cleanup
4. **Error Callbacks**: Customizable error handling hooks

## Configuration

### Client Configuration

```go
type Config struct {
    ListenPort        int      // TCP listen port (default: 5201)
    Resolvers         []string // DNS resolver addresses
    Domain            string   // Tunnel domain
    CongestionControl string   // "dcubic" or "bbr"
    KeepAliveInterval time.Duration
}
```

### Server Configuration

```go
type Config struct {
    DNSListenPort    int    // DNS listen port (default: 53)
    TargetAddress    string // Upstream TCP address
    Domain           string // Tunnel domain
    CertFile         string // TLS certificate
    KeyFile          string // TLS private key
    MaxConnections   int    // Max concurrent connections
}
```
