// Package protocol implements the wire protocol for DNS tunneling.
package protocol

const (
	// ALPN is the Application-Layer Protocol Negotiation identifier
	ALPN = "picoquic_sample"

	// SNI is the Server Name Indication used in TLS handshake
	SNI = "test.example.com"

	// InlineDotsInterval is the number of characters between inline dots in DNS labels
	// DNS labels have a maximum length of 63 characters, so we insert a dot every 57 chars
	// to stay well within the limit.
	InlineDotsInterval = 57

	// MaxDNSLabelLength is the maximum length of a DNS label (RFC 1035)
	MaxDNSLabelLength = 63

	// MaxDNSNameLength is the maximum length of a complete DNS name (RFC 1035)
	MaxDNSNameLength = 255

	// EDNS0UDPSize is the UDP payload size for EDNS0
	EDNS0UDPSize = 1232

	// DefaultClientPort is the default TCP port the client listens on
	DefaultClientPort = 5201

	// DefaultServerPort is the default DNS port the server listens on
	DefaultServerPort = 53

	// DefaultKeepAliveInterval is the default keep-alive interval in milliseconds
	DefaultKeepAliveInterval = 400

	// DummyAddress is the dummy source address used for path management (192.0.2.1)
	// This is from the TEST-NET-1 range (RFC 5737)
	DummyAddress = "192.0.2.1"

	// DummyPort is the dummy port used for path management
	DummyPort = 12345
)

// Error codes
const (
	NoError           = 0
	InternalError     = 0x101
	FileCancelError   = 0x105
)

// DNS-related constants
const (
	// DNSQueryTypeA is the DNS query type for A records
	DNSQueryTypeA = 1

	// DNSQueryTypeAAAA is the DNS query type for AAAA records
	DNSQueryTypeAAAA = 28

	// DNSQueryTypeTXT is the DNS query type for TXT records
	DNSQueryTypeTXT = 16

	// DNSClassINET is the DNS class for Internet
	DNSClassINET = 1

	// DNSResponseCodeNoError indicates success
	DNSResponseCodeNoError = 0

	// DNSResponseCodeNXDomain indicates domain does not exist
	DNSResponseCodeNXDomain = 3

	// DNSResponseCodeServerFailure indicates server failure
	DNSResponseCodeServerFailure = 2
)
