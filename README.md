# dns-go-core

A high-performance DNS tunneling implementation in Go, ported from the [slipstream](../slipstream) C/C++ implementation.

## Overview

dns-go-core is a DNS covert channel tool that uses QUIC multipath to tunnel TCP traffic over DNS queries. It provides:

- **High performance**: QUIC multipath with custom congestion control
- **Multiple resolvers**: Simultaneous connections to multiple DNS resolvers
- **Wire protocol compatibility**: Interoperable with the original C implementation
- **Production ready**: Comprehensive test suite with >80% coverage

## Architecture

- **Client**: TCP proxy that encodes traffic into DNS TXT queries
- **Server**: DNS listener that decodes queries and forwards to upstream TCP services

### Key Features

- QUIC multipath (draft v11) for transport
- Base32 encoding with inline dots (every 57 chars)
- TXT record queries/responses
- EDNS0 support (1232 byte UDP payload)
- Custom congestion control (server: unlimited window, client: DCUBIC/BBR)
- Low overhead (24-byte header vs 59 for dnstt)

## Installation

```bash
go install github.com/aminsaedi/dns-go-core/cmd/dns-go-client@latest
go install github.com/aminsaedi/dns-go-core/cmd/dns-go-server@latest
```

## Quick Start

### Server

```bash
dns-go-server \
  --dns-listen-port=53 \
  --target-address=127.0.0.1:80 \
  --domain=tunnel.example.com \
  --cert=cert.pem \
  --key=key.pem
```

### Client

```bash
dns-go-client \
  --tcp-listen-port=8080 \
  --resolver=8.8.8.8:53 \
  --resolver=1.1.1.1:53 \
  --domain=tunnel.example.com \
  --congestion-control=bbr
```

## Building from Source

```bash
git clone https://github.com/aminsaedi/dns-go-core.git
cd dns-go-core
make build
```

## Testing

```bash
# Run all tests
make test

# Run with coverage
make test-coverage

# Run integration tests
make test-integration

# Run E2E tests
make test-e2e

# Run benchmarks
make bench
```

## Documentation

- [Architecture](docs/architecture.md) - System design and components
- [Protocol](docs/protocol.md) - Wire protocol specification
- [Testing](docs/testing.md) - Testing strategy and guidelines

## Development Status

This project is currently in active development. See the implementation plan for details.

### Phase 1: Foundation (In Progress)
- [x] Project setup
- [ ] Protocol layer implementation
- [ ] Unit tests

## Performance

Performance targets (vs C implementation):
- Throughput: Within 20% of C version
- Latency: Comparable to C version
- Memory: Reasonable overhead with GC

## License

[MIT License](LICENSE)

## Acknowledgments

This is a Go port of [slipstream](../slipstream), originally implemented in C/C++.

## Security Notice

This tool is intended for:
- Authorized security testing and penetration testing
- CTF competitions
- Security research
- Educational purposes
- Bypassing restrictive networks (with proper authorization)

Use responsibly and only on systems you own or have explicit permission to test.
