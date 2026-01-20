# Go Implementation Plan: dns-go-core

## Executive Summary

Port slipstream (high-performance DNS covert channel) from C/C++ to Go with 100% feature parity and comprehensive testing. The original C implementation (~2,378 lines) has **no formal tests**, making this an opportunity to build a robust, well-tested Go implementation.

**Key Constraints:**
- Timeline: 15 weeks (phased development with testing alongside)
- Binary names: `dns-go-client` and `dns-go-server`
- Performance target: Within 20% of C implementation
- Development approach: Feature-by-feature with concurrent testing

**Success Criteria:**
- 100% feature parity with C version
- Wire protocol compatibility (Go ↔ C interoperability)
- >80% test coverage
- Comprehensive integration and E2E tests
- Production-ready codebase

---

## What is Slipstream?

Slipstream is a high-performance DNS tunneling tool that uses QUIC multipath to create covert channels. Key characteristics:

**Architecture:** Client-server TCP proxy tunneling data over DNS
- **Client:** TCP listener (port 5201) → encodes to DNS queries → sends to multiple resolvers
- **Server:** DNS listener (port 53) → decodes DNS queries → forwards to target TCP service

**Protocol Features:**
- QUIC multipath (draft v11) for transport
- Base32 encoding with inline dots (every 57 chars)
- TXT record queries/responses
- 24-byte header overhead (vs 59 for dnstt)
- EDNS0 support (1232 byte UDP payload)
- Custom congestion control (server: unlimited window, client: DCUBIC/BBR)
- Custom poll frame (size 0, non-ACK-eliciting)
- Dummy source addresses (192.0.2.1) for path management

---

## Architecture Overview

### Core Components to Implement

1. **Client** (slipstream_client.c - 848 lines)
   - TCP proxy listening on configurable port
   - Stream management with active stream marking
   - DNS query encoding (base32 + inline dots)
   - Multipath connection to multiple resolvers
   - Polling mechanism for bidirectional communication
   - DCUBIC or BBR congestion control

2. **Server** (slipstream_server.c - 790 lines)
   - DNS listener on configurable port
   - DNS query decoding to QUIC packets
   - Stream management and connection tracking
   - Upstream TCP connection management
   - FIFO queue for DNS messages
   - Custom congestion control (unlimited window)

3. **Protocol Layer**
   - slipstream_inline_dots.c (54 lines) - Dotification algorithm
   - Base32 encoding/decoding wrapper
   - DNS message construction (TXT queries/responses)
   - QUIC packet encoding/decoding

4. **Socket Loop** (slipstream_sockloop.c - 352 lines)
   - Custom packet loop for TCP + DNS sockets
   - Batched packet receiving
   - FIFO queue management
   - Path-specific addressing

5. **Utilities**
   - Connection ID conversion
   - Dummy sockaddr generation (192.0.2.1:12345)
   - Configuration parsing

---

## Go Library Selections

### QUIC: quic-go with multipath support

**Primary: github.com/qdeconinck/mp-quic or github.com/mutdroco/mpquic_nonml**
- Most mature Go QUIC implementation with multipath
- Need to verify draft version compatibility (target: draft v11)
- Alternative: Wait for official quic-go multipath (issue #3343)

**Implementation Notes:**
- May need to fork for specific features
- Must support custom congestion control
- Dummy address handling for path management
- Disable path validation features

### DNS: codeberg.org/miekg/dns v2

**Rationale:**
- Complete DNS library with all RR types
- EDNS0 support built-in
- TXT record handling
- Active development (v2 released Dec 2025)
- Performance optimized

### Base32: encoding/base32 (stdlib)

**Rationale:**
- Well-tested and reliable
- Sufficient performance
- No external dependencies
- RFC 4648 compliant

### Additional Components

- **Congestion Control:** Custom implementation mimicking picoquic's DCUBIC/BBR
- **Concurrency:** Goroutines + channels (replaces pthread)
- **Networking:** net package for TCP/UDP
- **Error Handling:** errors package with wrapping

---

## Package Structure

```
dns-go-core/
├── cmd/
│   ├── dns-go-client/
│   │   └── main.go              # Client CLI entry point
│   └── dns-go-server/
│       └── main.go              # Server CLI entry point
│
├── pkg/
│   ├── client/
│   │   ├── client.go            # Main client logic
│   │   ├── encode.go            # DNS query encoding
│   │   ├── decode.go            # DNS response decoding
│   │   ├── stream.go            # Stream context management
│   │   ├── multipath.go         # Multipath connection management
│   │   └── poller.go            # TCP socket polling
│   │
│   ├── server/
│   │   ├── server.go            # Main server logic
│   │   ├── decode.go            # DNS query decoding
│   │   ├── encode.go            # DNS response encoding
│   │   ├── stream.go            # Stream context management
│   │   ├── congestion.go        # Custom congestion control
│   │   └── upstream.go          # Upstream TCP connection mgmt
│   │
│   ├── protocol/
│   │   ├── dns.go               # DNS message handling
│   │   ├── encoding.go          # Base32 + inline dots wrapper
│   │   ├── inline_dots.go       # DNS label dotification
│   │   ├── constants.go         # Protocol constants
│   │   └── slot.go              # Request/response slot structure
│   │
│   ├── quic/
│   │   ├── client.go            # QUIC client wrapper
│   │   ├── server.go            # QUIC server wrapper
│   │   ├── config.go            # QUIC configuration
│   │   ├── congestion.go        # Congestion control interface
│   │   └── multipath.go         # Multipath extensions
│   │
│   ├── sockloop/
│   │   ├── loop.go              # Main packet loop
│   │   ├── client_loop.go       # Client-specific loop
│   │   └── server_loop.go       # Server-specific loop
│   │
│   └── utils/
│       ├── connid.go            # Connection ID utilities
│       ├── sockaddr.go          # Socket address utilities
│       └── config.go            # Configuration parsing
│
├── internal/
│   ├── testutil/                # Shared test utilities
│   └── mock/                    # Mock implementations
│
├── test/
│   ├── integration/             # Integration tests
│   ├── e2e/                     # End-to-end tests
│   └── benchmark/               # Performance benchmarks
│
├── docs/
│   ├── protocol.md              # Protocol documentation
│   ├── architecture.md          # Architecture overview
│   └── testing.md               # Testing strategy
│
├── go.mod
├── go.sum
├── Makefile
├── README.md
└── LICENSE
```

**Key Architectural Decisions:**
- Protocol handling separate from transport
- DNS encoding/decoding isolated
- QUIC abstracted behind interfaces
- Testability via dependency injection
- Go idioms: context, error wrapping, table-driven tests

---

## Implementation Phases (15 weeks)

### Phase 1: Foundation (Weeks 1-2)

**Milestone 1.1: Project Setup**
- Initialize Go module (`go mod init github.com/aminsaedi/dns-go-core`)
- Set up CI/CD (GitHub Actions: lint, test, build)
- Configure golangci-lint
- Create package structure
- Add README, LICENSE

**Milestone 1.2: Protocol Layer**
- Implement inline dots encoding/decoding (pkg/protocol/inline_dots.go)
- Base32 encoding wrapper (pkg/protocol/encoding.go)
- DNS message structure (pkg/protocol/dns.go)
- Slot management (pkg/protocol/slot.go)
- Protocol constants (pkg/protocol/constants.go)

**Deliverables:**
- [ ] Working protocol encoding/decoding
- [ ] Unit tests for all protocol functions (table-driven)
- [ ] Benchmarks comparing to C implementation
- [ ] Test coverage >80%

**Testing Focus:**
- Inline dots: edge cases (0 length, 57 chars, 114 chars, etc.)
- Base32: encoding correctness, padding
- Round-trip tests: encode → decode → verify

---

### Phase 2: QUIC Integration (Weeks 3-4)

**Milestone 2.1: QUIC Library Evaluation & Wrapper**
- Evaluate quic-go multipath options (mp-quic forks)
- Verify draft version compatibility
- Implement QUIC client wrapper (pkg/quic/client.go)
- Implement QUIC server wrapper (pkg/quic/server.go)
- Configuration management (pkg/quic/config.go)
- Connection lifecycle handling

**Milestone 2.2: Custom Congestion Control**
- Define congestion control interface (pkg/quic/congestion.go)
- Server-side unlimited window CC
- Client-side BBR/DCUBIC selection
- Loss signal handling (RACK-only, ignore out-of-order)
- Out-of-order packet tolerance

**Deliverables:**
- [ ] QUIC connection establishment working
- [ ] Multipath connection support verified
- [ ] Custom congestion control implemented
- [ ] Unit tests for QUIC layer (with mocks)
- [ ] Integration test: basic QUIC connection

---

### Phase 3: DNS Integration (Weeks 5-6)

**Milestone 3.1: DNS Encoding/Decoding**
- Client: Encode QUIC packets into DNS TXT queries
- Client: Decode DNS TXT responses
- Server: Decode DNS TXT queries
- Server: Encode QUIC packets into DNS TXT responses
- EDNS0 support (1232 byte UDP payload)
- Error responses (NXDOMAIN, SERVER_FAILURE)

**Milestone 3.2: DNS Socket Handling**
- UDP socket management
- Dummy sockaddr implementation (192.0.2.1:12345)
- DNS message queuing (FIFO)
- Path-specific addressing
- Source address spoofing

**Deliverables:**
- [ ] Complete DNS codec
- [ ] Unit tests for all encoding/decoding
- [ ] Integration tests with real DNS messages
- [ ] Test coverage >80%
- [ ] Performance benchmarks

---

### Phase 4: Client Implementation (Weeks 7-8)

**Milestone 4.1: Client Core**
- TCP proxy listener (configurable port)
- Stream management (pkg/client/stream.go)
- Client callback handlers
- Active stream marking
- Socket polling with goroutines (pkg/client/poller.go)

**Milestone 4.2: Multipath & Congestion**
- Multiple DNS resolver support (pkg/client/multipath.go)
- Path addition after handshake
- Congestion control configuration (DCUBIC/BBR)
- Keep-alive handling (configurable interval)

**Milestone 4.3: Socket Loop**
- Packet receive loop (pkg/sockloop/client_loop.go)
- Packet send loop
- Poll message handling (custom QUIC frame)
- Error handling & recovery

**Deliverables:**
- [ ] Functional client binary
- [ ] Can establish QUIC connection
- [ ] Can tunnel TCP traffic
- [ ] Unit tests for all client components
- [ ] Integration test: client with mock server

---

### Phase 5: Server Implementation (Weeks 9-10)

**Milestone 5.1: Server Core**
- DNS listener (configurable port)
- Stream management (pkg/server/stream.go)
- Server callback handlers
- Upstream TCP connection management (pkg/server/upstream.go)
- Pipe-based I/O copy

**Milestone 5.2: DNS Processing**
- FIFO queue for DNS messages
- Response generation (immediate, no buffering)
- Error handling (NXDOMAIN, SERVER_FAILURE)
- One response per query

**Milestone 5.3: Socket Loop**
- Packet receive loop (pkg/sockloop/server_loop.go)
- Packet send loop
- Connection tracking
- Error handling & recovery

**Deliverables:**
- [ ] Functional server binary
- [ ] Can accept QUIC connections via DNS
- [ ] Can forward to upstream TCP service
- [ ] Unit tests for all server components
- [ ] Integration test: server with mock client

---

### Phase 6: CLI & Configuration (Week 11)

**Milestone 6.1: Client CLI (cmd/dns-go-client/main.go)**
- Flag parsing (stdlib flag or cobra)
- Resolver addresses (IPv4/IPv6, multiple)
- Domain configuration
- TCP listen port (default: 5201)
- Congestion control selection (dcubic/bbr)
- GSO options
- Keep-alive interval (default: 400ms)

**Milestone 6.2: Server CLI (cmd/dns-go-server/main.go)**
- Flag parsing
- Target address configuration
- Domain configuration
- DNS listen port (default: 53)
- Certificate/key loading
- IPv6 support

**Deliverables:**
- [ ] User-friendly CLI for both binaries
- [ ] Configuration validation
- [ ] Help text and usage examples
- [ ] Compatible flag names with C version
- [ ] Manual testing with real DNS resolvers

---

### Phase 7: Testing & Validation (Weeks 12-14)

**Milestone 7.1: Unit Tests**
- Achieve >80% code coverage across all packages
- Test all error paths
- Mock all external dependencies
- Table-driven tests for comprehensive scenarios

**Milestone 7.2: Integration Tests**
- Client-server communication (test/integration/)
- Multiple resolver scenarios
- Error handling (resolver failures, malformed packets)
- Connection lifecycle (establish, idle, disconnect)
- Stream management (concurrent streams)

**Milestone 7.3: End-to-End Tests**
- Real DNS tunneling scenarios (test/e2e/)
- Large file transfer (100MB, verify integrity)
- Multiple concurrent clients
- Multiple resolvers (multipath verification)
- Long-running stability (24-hour test)

**Milestone 7.4: Cross-Compatibility Testing**
- Go client ↔ C server
- C client ↔ Go server
- Wire protocol verification (packet captures)
- Performance comparison

**Milestone 7.5: Performance Testing**
- Benchmark vs C implementation (test/benchmark/)
- Throughput tests (single/multipath)
- Latency measurements
- Memory profiling (pprof)
- CPU profiling
- Goroutine leak detection

**Deliverables:**
- [ ] >80% test coverage report
- [ ] All tests passing in CI
- [ ] Cross-compatibility verified
- [ ] Performance comparison report
- [ ] Memory and CPU profiles
- [ ] Benchmark results documented

---

### Phase 8: Documentation & Polish (Week 15)

**Milestone 8.1: Documentation**
- README with usage examples
- Architecture documentation (docs/architecture.md)
- Protocol documentation (docs/protocol.md)
- API documentation (godoc for all packages)
- Testing guide (docs/testing.md)
- Contribution guidelines

**Milestone 8.2: Polish**
- Code cleanup and refactoring
- Logging improvements (structured logging)
- Error message clarity
- Configuration validation
- Example scripts and Docker setup

**Deliverables:**
- [ ] Complete documentation
- [ ] Production-ready binaries
- [ ] Release artifacts (Linux, macOS, Windows)
- [ ] Docker images
- [ ] GitHub release with notes

---

## Testing Strategy

### Test Pyramid

```
        /\
       /E2E\        (10% - End-to-end tests)
      /------\
     /  Int   \     (20% - Integration tests)
    /----------\
   /   Unit     \   (70% - Unit tests)
  /--------------\
```

### Unit Testing (>80% coverage)

**Protocol Layer:**
- Inline dots: encoding/decoding, edge cases
- Base32: correctness, padding, invalid input
- DNS messages: construction, parsing, EDNS0
- Round-trip tests

**QUIC Layer:**
- Connection establishment (mocked)
- Stream creation
- Congestion control behavior
- Path management
- Mock QUIC implementation for testing

**DNS Layer:**
- Query encoding/decoding
- Response encoding/decoding
- Error responses
- Invalid input handling

**Client/Server:**
- Stream management
- Connection tracking
- Error recovery
- State transitions

### Integration Testing

**Scenarios:**
1. Basic tunnel: client → single resolver → server → upstream
2. Multipath tunnel: client → multiple resolvers → server
3. Congestion scenarios: rate-limited resolver simulation
4. Connection lifecycle: establish, idle timeout, graceful shutdown
5. Error conditions: invalid DNS responses, resolver failures

**Infrastructure:**
- Docker-based test environment
- Mock DNS resolver
- Network simulation (rate limits, packet loss)

### End-to-End Testing

**Scenarios:**
1. Real DNS infrastructure (8.8.8.8, 1.1.1.1)
2. Large file transfer (100MB with checksum verification)
3. Multiple concurrent streams
4. Long-running stability (24-hour test)
5. Cross-version compatibility (Go ↔ C)

**Metrics:**
- Throughput (compare to C)
- Latency (RTT, first byte)
- Resource usage (memory, CPU, goroutines)
- Stability (no crashes, no leaks)

### Performance Testing

**Benchmarks:**
- Encoding/decoding speed (compare to C)
- Throughput: single path vs multipath
- Latency under various MTU sizes
- Memory allocation patterns
- CPU profiling (identify hot paths)

**Profiling Tools:**
- `go test -bench`
- `pprof` for CPU/memory/goroutine analysis
- Continuous benchmarking in CI

### Fuzzing

**Targets:**
- DNS message parsing
- Base32 decoding
- Protocol decoding
- Invalid input handling

**Tools:**
- Go's built-in fuzzing (Go 1.18+)

---

## Critical Features Implementation

### 1. Multipath QUIC

**Challenge:** Ensure proper multipath support with draft v11 compatibility

**Implementation:**
1. Evaluate quic-go/mp-quic fork compatibility
2. Fork and maintain if needed
3. Implement path management:
   - Add paths after QUIC handshake
   - Dummy sockaddr for all incoming packets (192.0.2.1:12345)
   - Disable path validation
4. Track real addresses in slot metadata

**Verification:**
- Multiple paths established and used
- Data distributed across paths
- Path failures handled gracefully
- Bandwidth aggregation working

### 2. DNS Encoding Optimization

**Challenge:** Maintain encoding/decoding performance

**Implementation:**
1. Benchmark stdlib base32 vs alternatives
2. Optimize inline dots algorithm:
   - Pre-allocate buffers
   - Use sync.Pool for buffer reuse
   - Avoid allocations in hot path
3. Profile and optimize

**Verification:**
- Benchmark encoding/decoding speed
- Compare to C implementation (within 20%)
- Profile to identify bottlenecks

### 3. Custom Congestion Control

**Challenge:** Implement server-side unlimited window CC

**Implementation:**
1. Study quic-go's CC interface
2. Implement custom CC:
   - Server: Unlimited cwin (set to max uint64)
   - Client: BBR or DCUBIC (configurable)
   - Ignore out-of-order loss signals
   - RACK-based loss detection only
3. Integrate with quic-go

**Verification:**
- Server sends at maximum rate
- Client adapts to rate limits
- No unnecessary backoff
- Stable under packet loss

### 4. Polling Mechanism

**Challenge:** Implement custom QUIC poll frame (size 0, non-ACK-eliciting)

**Implementation:**
1. Define poll frame type
2. Integrate with quic-go's frame handling
3. Client sends poll after each server response
4. Server ignores poll if no data
5. Replace poll with real data when available

**Verification:**
- Poll messages sent correctly
- No infinite ping-pong
- Data takes precedence
- Server-to-client latency acceptable

### 5. Dummy Sockaddr & Path Spoofing

**Challenge:** Work around QUIC's address-based path management

**Implementation:**
1. Hard-code dummy address (192.0.2.1:12345)
2. Replace all incoming packet source addresses
3. Track real addresses in slot metadata
4. Disable QUIC path validation
5. Route responses to correct real addresses

**Verification:**
- QUIC sees single dummy path
- Responses routed to correct addresses
- Path validation bypassed
- No migration issues

---

## Architectural Differences: C vs Go

### Memory Management
- **C:** Manual malloc/free → **Go:** Garbage collected
- Use `sync.Pool` for frequent allocations
- Profile to avoid excessive GC pressure

### Concurrency
- **C:** pthread + mutexes → **Go:** Goroutines + channels
- Much simpler coordination
- Use context for cancellation
- Select for multiplexing

### Error Handling
- **C:** Return codes, easy to ignore → **Go:** Explicit error returns
- More robust error handling
- Error wrapping with `fmt.Errorf` and `%w`

### Type Safety
- **C:** Void pointers, manual casting → **Go:** Strong typing, interfaces
- Fewer runtime bugs
- Better compile-time checks

### Standard Library
- **C:** Minimal stdlib, many dependencies → **Go:** Rich stdlib
- Easier networking code
- Better cross-platform support

---

## Potential Challenges & Solutions

### Challenge 1: QUIC Multipath Draft Version Mismatch
- **Problem:** picoquic uses draft v11, Go libraries may differ
- **Solution:** Fork and update quic-go, maintain compatibility layer
- **Mitigation:** Early prototype, extensive cross-version testing

### Challenge 2: Performance Parity with C
- **Problem:** Go may be slower in tight loops
- **Solution:** Profile extensively, optimize hot paths, accept 20% trade-off
- **Mitigation:** Continuous performance monitoring, benchmark in CI

### Challenge 3: QUIC Library Maturity
- **Problem:** quic-go multipath may not be fully mature
- **Solution:** Contribute fixes upstream, maintain fork if needed
- **Mitigation:** Build strong test suite, document known issues

### Challenge 4: Testing Without Original Tests
- **Problem:** No reference test suite from C implementation
- **Solution:** Create tests from protocol docs, use C as oracle
- **Mitigation:** Extensive fuzzing, manual testing scenarios

### Challenge 5: DNS Library Performance
- **Problem:** miekg/dns may be overkill, potentially slower
- **Solution:** Benchmark early, implement minimal codec if needed
- **Mitigation:** Early performance testing, have backup plan

---

## Critical Files for Reference

**Original C Implementation:**

1. **Core Logic:**
   - `/Users/amin/w/foss/slipstream/src/slipstream_client.c` (848 lines)
   - `/Users/amin/w/foss/slipstream/src/slipstream_server.c` (790 lines)
   - `/Users/amin/w/foss/slipstream/src/slipstream_sockloop.c` (352 lines)

2. **Protocol:**
   - `/Users/amin/w/foss/slipstream/src/slipstream_inline_dots.c` (54 lines)
   - `/Users/amin/w/foss/slipstream/include/slipstream.h`
   - `/Users/amin/w/foss/slipstream/include/slipstream_slot.h`

3. **Congestion Control:**
   - `/Users/amin/w/foss/slipstream/src/slipstream_server_cc.c` (59 lines)

4. **Utilities:**
   - `/Users/amin/w/foss/slipstream/src/slipstream_utils.c` (68 lines)

5. **CLI:**
   - `/Users/amin/w/foss/slipstream/src/slipstream_client_cli.cpp` (125 lines)
   - `/Users/amin/w/foss/slipstream/src/slipstream_server_cli.cpp` (85 lines)

6. **Documentation:**
   - `/Users/amin/w/foss/slipstream/docs/protocol.md` (protocol specification)
   - `/Users/amin/w/foss/slipstream/docs/usage.md` (usage examples)
   - `/Users/amin/w/foss/slipstream/README.md`

**Key Protocol Constants:**
- ALPN: "picoquic_sample"
- SNI: "test.example.com"
- Inline dots: every 57 characters
- Dummy address: 192.0.2.1:12345
- Default TCP port: 5201
- Default DNS port: 53
- Default keep-alive: 400ms
- EDNS0 UDP payload: 1232 bytes

---

## Verification Plan

### End-to-End Testing Procedure

**Setup:**
1. Build both C and Go implementations
2. Generate TLS certificates
3. Set up test environment (local or Docker)

**Test 1: Go Client → Go Server**
```bash
# Terminal 1: Start netcat listener
nc -l -p 5201

# Terminal 2: Start Go server
dns-go-server \
  --dns-listen-port=8853 \
  --target-address=127.0.0.1:5201 \
  --domain=test.com \
  --cert=certs/cert.pem \
  --key=certs/key.pem

# Terminal 3: Start Go client
dns-go-client \
  --tcp-listen-port=7000 \
  --resolver=127.0.0.1:8853 \
  --domain=test.com \
  --congestion-control=bbr

# Terminal 4: Send test data
base64 /dev/urandom | head -c 5000000 | nc 127.0.0.1 7000

# Verify: data appears in Terminal 1, check integrity
```

**Test 2: C Client → Go Server**
```bash
# Replace Go client with C client
slipstream-client \
  --tcp-listen-port=7000 \
  --resolver=127.0.0.1:8853 \
  --domain=test.com \
  --congestion-control=bbr

# Verify wire protocol compatibility
```

**Test 3: Go Client → C Server**
```bash
# Replace Go server with C server
slipstream-server \
  --dns-listen-port=8853 \
  --target-address=127.0.0.1:5201 \
  --domain=test.com \
  --cert=certs/cert.pem \
  --key=certs/key.pem

# Verify wire protocol compatibility
```

**Test 4: Multipath**
```bash
# Start multiple mock DNS resolvers on different ports
# Configure client with multiple resolvers
dns-go-client \
  --tcp-listen-port=7000 \
  --resolver=127.0.0.1:8853 \
  --resolver=127.0.0.1:8854 \
  --resolver=127.0.0.1:8855 \
  --domain=test.com

# Verify multiple paths established and used
# Monitor with packet capture: tcpdump -i lo port 8853 or port 8854 or port 8855
```

**Test 5: Performance Benchmark**
```bash
# Measure throughput with iperf
# Terminal 1: iperf server
iperf3 -s -p 5201

# Terminal 2: DNS server (Go or C)
dns-go-server --dns-listen-port=8853 --target-address=127.0.0.1:5201 --domain=test.com

# Terminal 3: DNS client (Go or C)
dns-go-client --tcp-listen-port=7000 --resolver=127.0.0.1:8853 --domain=test.com

# Terminal 4: iperf client
iperf3 -c 127.0.0.1 -p 7000 -t 60

# Compare Go vs C throughput
```

**Test 6: Real DNS Resolvers**
```bash
# Deploy server as authoritative nameserver for test domain
# Configure DNS: test.com NS ns.test.com, ns.test.com A x.x.x.x

# Test with real resolvers
dns-go-client \
  --tcp-listen-port=7000 \
  --resolver=8.8.8.8:53 \
  --resolver=1.1.1.1:53 \
  --domain=test.com

# Verify functionality over internet
```

### Acceptance Criteria

**Functional:**
- ✅ Go client can establish connection to Go server
- ✅ Data transfers correctly (integrity verified with checksums)
- ✅ Multiple resolvers used simultaneously (multipath)
- ✅ Cross-compatibility: Go ↔ C interoperability works
- ✅ Error handling: graceful failures, clear error messages
- ✅ Connection lifecycle: establish, idle, disconnect

**Performance:**
- ✅ Throughput within 20% of C implementation
- ✅ Latency comparable to C implementation
- ✅ Memory usage reasonable (no leaks)
- ✅ CPU usage acceptable

**Quality:**
- ✅ >80% test coverage
- ✅ All CI tests passing
- ✅ No critical bugs
- ✅ Code passes linters (golangci-lint)
- ✅ Documentation complete

**Production Readiness:**
- ✅ Binaries for Linux, macOS, Windows
- ✅ Docker images available
- ✅ Usage examples documented
- ✅ Installation instructions clear

---

## Development Workflow

### Version Control
- Git with conventional commits
- Feature branches for all work
- Pull request reviews
- Squash merges for clean history

### CI/CD Pipeline

**On Every Commit:**
- Lint (golangci-lint)
- Format check (gofmt)
- Build (all platforms)
- Unit tests
- Code coverage report

**On Pull Request:**
- Integration tests
- Performance benchmarks
- Cross-platform verification

**On Main Branch:**
- E2E tests
- Publish code coverage
- Generate documentation

**On Release Tag:**
- Build release binaries (Linux, macOS, Windows)
- Create GitHub release
- Publish Docker images
- Update documentation site

### Code Quality Standards
- golangci-lint with strict settings
- gofmt for formatting
- go vet for static analysis
- errcheck for error handling
- godoc for all exported functions

---

## Timeline Summary

| Phase | Duration | Key Deliverables |
|-------|----------|------------------|
| 1. Foundation | 2 weeks | Project setup, protocol layer, unit tests |
| 2. QUIC Integration | 2 weeks | QUIC wrapper, congestion control, tests |
| 3. DNS Integration | 2 weeks | DNS codec, socket handling, tests |
| 4. Client Implementation | 2 weeks | Full client functionality, tests |
| 5. Server Implementation | 2 weeks | Full server functionality, tests |
| 6. CLI & Configuration | 1 week | User-facing interfaces |
| 7. Testing & Validation | 3 weeks | Comprehensive test suite, benchmarks |
| 8. Documentation & Polish | 1 week | Documentation, cleanup, release |

**Total: 15 weeks**

---

## Success Metrics

**Functional:**
- 100% feature parity with C version
- Wire protocol compatibility verified
- All critical features working

**Quality:**
- >80% code coverage
- All tests passing in CI
- No critical bugs

**Performance:**
- Within 20% of C implementation throughput
- Latency comparable to C version
- Memory usage reasonable

**Development:**
- On schedule (15 weeks)
- Clean, maintainable codebase
- Comprehensive documentation

---

## Next Steps (Week 1, Day 1)

1. **Initialize Repository**
   ```bash
   cd dns-go-core
   go mod init github.com/aminsaedi/dns-go-core
   mkdir -p cmd/dns-go-{client,server} pkg/{client,server,protocol,quic,sockloop,utils} test/{integration,e2e,benchmark} docs
   ```

2. **Set Up CI/CD**
   - Create `.github/workflows/ci.yml`
   - Configure golangci-lint
   - Set up test coverage reporting

3. **Evaluate QUIC Libraries**
   - Clone and test quic-go/mp-quic
   - Verify multipath support
   - Check draft version compatibility
   - Create proof-of-concept

4. **Create Initial Architecture**
   - Define package interfaces
   - Set up test framework
   - Create Makefile

5. **Start Phase 1: Protocol Layer**
   - Implement inline_dots.go
   - Add unit tests
   - Benchmark against C

---

## Risk Assessment

### High Risks
1. **QUIC multipath compatibility** → Mitigation: Early prototype and testing
2. **Performance vs C** → Mitigation: Continuous benchmarking, profile optimization
3. **No reference tests** → Mitigation: Build comprehensive test suite from scratch

### Medium Risks
1. **Congestion control complexity** → Mitigation: Study picoquic implementation closely
2. **DNS library performance** → Mitigation: Early evaluation, backup plan
3. **Cross-version compatibility** → Mitigation: Extensive cross-testing

### Low Risks
1. **CLI implementation** → Straightforward with Go stdlib/cobra
2. **Documentation** → Ongoing process throughout development
3. **Go ecosystem familiarity** → Well-established, mature

---

## Conclusion

This plan provides a comprehensive roadmap for implementing dns-go-core with 100% feature parity to slipstream, addressing the critical gap of comprehensive testing in the original C implementation. The phased approach minimizes risk, library selections leverage mature Go ecosystems, and the testing-first strategy ensures production readiness.

**Key Success Factors:**
- Early QUIC multipath prototyping
- Continuous performance benchmarking
- Testing alongside development (not at the end)
- Wire protocol compatibility maintained
- Go idioms for maintainability

**Expected Outcome:**
A production-ready, well-tested, maintainable Go implementation of a high-performance DNS covert channel that can fully replace the C version.
