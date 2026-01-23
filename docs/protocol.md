# Protocol Specification

## Overview

dns-go-core implements a DNS tunneling protocol that encapsulates QUIC traffic within DNS TXT queries and responses. This document specifies the wire protocol format and encoding schemes.

## Protocol Stack

```
+------------------+
|   Application    |  (TCP data stream)
+------------------+
|      QUIC        |  (Reliable, ordered transport)
+------------------+
|    Encoding      |  (Base32 + inline dots)
+------------------+
|      DNS         |  (TXT records)
+------------------+
|      UDP         |  (Transport)
+------------------+
```

## DNS Encoding

### Query Format

DNS queries are encoded as subdomains of the tunnel domain:

```
<encoded-data>.<tunnel-domain>
```

Example:
```
MFUWG33VOJXWK3TUN5XWC.ZLU.NVQXI2LTMQXC.A3DFOJXWK3TUN5.example.com
```

### TXT Query Structure

| Field | Value |
|-------|-------|
| Type | TXT (16) |
| Class | IN (1) |
| Name | `<encoded-payload>.<domain>` |

### Response Format

DNS TXT responses contain the encoded downstream data:

```
<encoded-data> in TXT RDATA
```

### EDNS0 Support

- UDP Payload Size: 1232 bytes
- Version: 0
- DO bit: 0 (DNSSEC not required)

## Base32 Encoding

### Character Set

Standard Base32 alphabet (RFC 4648):
```
ABCDEFGHIJKLMNOPQRSTUVWXYZ234567
```

### Padding

Padding (`=`) is stripped from encoded data and reconstructed during decoding based on length.

### Case Sensitivity

DNS is case-insensitive, so both upper and lower case are accepted during decoding.

## Inline Dots (Dotification)

DNS labels are limited to 63 characters. The inline dots algorithm inserts dots every 57 characters to create valid DNS labels while preserving the encoded data.

### Algorithm

**Encoding (dotify):**
```
for i, char := range input:
    if i > 0 && i % 57 == 0:
        output.append('.')
    output.append(char)
```

**Decoding (undotify):**
```
output = input.replace('.', '')
```

### Example

Input (70 chars):
```
MFUWG33VOJXWK3TUNFXW4ZLUORSW223QNFZXI5DU.NVQXI2LTMQXCA3DFOJXWK3TUN5XW
```

After dotification:
```
MFUWG33VOJXWK3TUNFXW4ZLUORSW223QNFZXI5DU.NVQXI2LTMQXC.A3DFOJXWK3TUN5XW
```

Note: The dot is inserted after position 57, creating two labels.

## QUIC Protocol

### Connection Parameters

| Parameter | Value |
|-----------|-------|
| ALPN | `picoquic_sample` |
| SNI | `test.example.com` |
| QUIC Version | Draft v11 (multipath) |
| Initial Max Data | 1MB |
| Initial Max Stream Data | 256KB |

### Header Overhead

dns-go-core achieves 24-byte header overhead compared to 59 bytes for alternatives like dnstt.

### Stream Management

- Unidirectional streams for data transfer
- Stream ID 0 reserved for control
- Client-initiated streams: even IDs
- Server-initiated streams: odd IDs

## Slot Structure

Each DNS query/response pair uses a "slot" structure:

```go
type Slot struct {
    PeerAddr    *net.UDPAddr  // Real peer address
    DNSQuery    []byte        // Raw DNS query
    DNSResponse []byte        // Raw DNS response
    Timestamp   time.Time     // Slot creation time
}
```

### Dummy Address Handling

To work around QUIC's address-based path management:

1. All incoming packets assigned dummy address: `192.0.2.1:12345`
2. Real address stored in slot metadata
3. Responses routed to correct real address

This allows multiple resolvers to appear as a single QUIC path.

## Congestion Control

### Server-Side

Unlimited congestion window for maximum throughput:
- Initial CWND: MaxUint64
- No backoff on loss
- Trust client-side flow control

### Client-Side

Configurable algorithm:

**DCUBIC:**
- Standard TCP CUBIC adaptation
- Responds to packet loss
- Good for lossy networks

**BBR:**
- Bandwidth-delay product based
- Better for high-BDP paths
- Less responsive to random loss

## Polling Mechanism

The client maintains bidirectional communication using poll frames:

1. Client sends poll frame (empty query) when idle
2. Server responds with pending data or empty response
3. Poll frames are non-ACK-eliciting

```
Client                           Server
   |                               |
   |------- Poll Query ----------->|
   |                               |
   |<------ Data Response ---------|
   |                               |
   |------- Poll Query ----------->|
   |                               |
   |<------ Empty Response --------|
   |                               |
```

## Error Handling

### DNS Response Codes

| RCODE | Meaning | Action |
|-------|---------|--------|
| NOERROR (0) | Success | Process response |
| NXDOMAIN (3) | Domain not found | Retry with backoff |
| SERVFAIL (2) | Server failure | Retry with backoff |
| REFUSED (5) | Query refused | Mark resolver unavailable |

### Connection Recovery

1. **Path Failure**: Remove path, continue with remaining paths
2. **All Paths Failed**: Attempt reconnection with exponential backoff
3. **Stream Failure**: Close stream, notify application

## Wire Protocol Examples

### Encoding a Message

Original data: `Hello, World!` (13 bytes)

1. **Base32 encode**:
   ```
   JBSWY3DPEBLW64TMMQQQ
   ```

2. **Add inline dots** (not needed, < 57 chars):
   ```
   JBSWY3DPEBLW64TMMQQQ
   ```

3. **Append domain**:
   ```
   JBSWY3DPEBLW64TMMQQQ.tunnel.example.com
   ```

4. **DNS TXT Query**:
   ```
   ;; QUESTION SECTION:
   ;JBSWY3DPEBLW64TMMQQQ.tunnel.example.com. IN TXT
   ```

### Decoding a Response

DNS TXT Response:
```
JBSWY3DPEBLW64TMMQQQ
```

1. **Remove dots** (none in this case)
2. **Base32 decode**: `Hello, World!`

## Security Considerations

### Domain Validation

All queries must match the configured domain suffix:
```go
if !strings.HasSuffix(query.Name, "."+domain) {
    return nil, ErrDomainMismatch
}
```

### Payload Limits

| Limit | Value |
|-------|-------|
| Max query name length | 253 chars |
| Max label length | 63 chars |
| Max TXT RDATA | 65535 bytes |
| EDNS0 UDP payload | 1232 bytes |

### Encryption

All data is encrypted by QUIC's TLS 1.3 layer before DNS encoding.

## Interoperability

### Wire Compatibility

dns-go-core maintains wire protocol compatibility with the original C implementation (slipstream), allowing:

- Go client ↔ C server
- C client ↔ Go server
- Go client ↔ Go server

### Version Negotiation

QUIC version negotiation handled by transport layer. Fallback to supported versions on mismatch.

## Performance Characteristics

### Throughput

Theoretical maximum limited by:
1. DNS query/response size limits
2. Resolver rate limits
3. Network latency

Typical observed: 100 Kbps - 1 Mbps depending on resolvers and network conditions.

### Latency

Additional latency from:
- DNS query/response round-trip
- Base32 encoding overhead
- Resolver processing time

Typical observed: +50-200ms over direct connection.

### Efficiency

| Metric | Value |
|--------|-------|
| Encoding overhead | ~37.5% (Base32) |
| Header overhead | 24 bytes |
| Useful payload ratio | ~60-70% |
