package dns

import (
	"errors"
	"strings"

	"github.com/miekg/dns"

	"github.com/aminsaedi/dns-go-core/pkg/protocol"
)

// ClientCodec handles DNS encoding and decoding for the client side.
// It encodes QUIC packets into DNS TXT queries and decodes DNS TXT responses.
type ClientCodec struct {
	// domain is the base domain for DNS tunneling (e.g., "example.com")
	domain string

	// edns0UDPSize is the advertised EDNS0 UDP payload size
	edns0UDPSize uint16

	// messagePool is a pool for reusing Message objects
	messagePool *MessagePool
}

// NewClientCodec creates a new client codec with the specified configuration
func NewClientCodec(domain string, edns0UDPSize uint16) *ClientCodec {
	if edns0UDPSize == 0 {
		edns0UDPSize = protocol.EDNS0UDPSize
	}
	return &ClientCodec{
		domain:       domain,
		edns0UDPSize: edns0UDPSize,
		messagePool:  NewMessagePool(),
	}
}

// NewClientCodecWithConfig creates a new client codec from a Config
func NewClientCodecWithConfig(cfg *Config) *ClientCodec {
	if cfg == nil {
		cfg = DefaultConfig()
	}
	return NewClientCodec(cfg.Domain, cfg.EDNS0UDPSize)
}

// EncodeQuery encodes QUIC packet data into a DNS TXT query.
// The encoding process:
// 1. Base32 encode the QUIC data (no padding)
// 2. Insert inline dots every 57 characters
// 3. Append domain suffix to form FQDN
// 4. Construct DNS TXT query with EDNS0 extension
//
// Returns the raw DNS query bytes.
func (c *ClientCodec) EncodeQuery(quicData []byte) ([]byte, uint16, error) {
	// Step 1-3: Encode data to DNS name
	queryName, err := protocol.EncodeToDNSName(quicData, c.domain)
	if err != nil {
		return nil, 0, errors.Join(ErrEncodingFailed, err)
	}

	// Ensure FQDN ends with a dot
	if !strings.HasSuffix(queryName, ".") {
		queryName = queryName + "."
	}

	// Generate random query ID
	queryID := generateID()

	// Construct DNS query message
	msg := &dns.Msg{
		MsgHdr: dns.MsgHdr{
			Id:               queryID,
			RecursionDesired: true,
			Opcode:           dns.OpcodeQuery,
		},
		Question: []dns.Question{
			{
				Name:   queryName,
				Qtype:  dns.TypeTXT,
				Qclass: dns.ClassINET,
			},
		},
	}

	// Add EDNS0 OPT record for larger UDP payloads
	opt := CreateEDNS0OPT(c.edns0UDPSize)
	msg.Extra = append(msg.Extra, opt)

	// Pack the message
	rawMsg, err := msg.Pack()
	if err != nil {
		return nil, 0, errors.Join(ErrEncodingFailed, err)
	}

	return rawMsg, queryID, nil
}

// EncodeQueryToMessage encodes QUIC packet data into a Message struct.
// This is useful for tracking the query with metadata.
func (c *ClientCodec) EncodeQueryToMessage(quicData []byte) (*Message, error) {
	rawMsg, queryID, err := c.EncodeQuery(quicData)
	if err != nil {
		return nil, err
	}

	m := c.messagePool.Get()
	m.ID = queryID
	m.IsQuery = true
	m.SetData(quicData)
	m.SetRawMsg(rawMsg)

	return m, nil
}

// DecodeResponse decodes a DNS TXT response into QUIC packet data.
// The decoding process:
// 1. Parse and validate the DNS response
// 2. Extract TXT record data
// 3. Return the raw QUIC packet data (TXT payload is already binary)
//
// Returns the decoded QUIC data and response code.
func (c *ClientCodec) DecodeResponse(rawResponse []byte) ([]byte, int, error) {
	// Parse DNS message
	msg, err := ParseDNSMessage(rawResponse)
	if err != nil {
		return nil, 0, err
	}

	// Validate it's a response
	if err := ValidateResponse(msg); err != nil {
		return nil, 0, err
	}

	// Check response code
	rcode := msg.Rcode
	if rcode != RcodeSuccess {
		// NXDOMAIN means server has nothing to send (poll response with no data)
		if rcode == RcodeNameError {
			return nil, rcode, nil
		}
		// Other error codes indicate actual errors
		return nil, rcode, nil
	}

	// Extract TXT record data
	data, err := ExtractTXTData(msg)
	if err != nil {
		// No data is acceptable (empty response)
		if errors.Is(err, ErrNoData) {
			return nil, rcode, nil
		}
		return nil, rcode, err
	}

	return data, rcode, nil
}

// DecodeResponseToMessage decodes a DNS response and returns a Message struct.
// This is useful for tracking responses with metadata.
func (c *ClientCodec) DecodeResponseToMessage(rawResponse []byte) (*Message, error) {
	data, rcode, err := c.DecodeResponse(rawResponse)
	if err != nil {
		return nil, err
	}

	m := c.messagePool.Get()
	m.IsQuery = false
	m.Rcode = rcode
	m.SetData(data)
	m.SetRawMsg(rawResponse)

	// Try to get the ID from the response
	if msg, err := ParseDNSMessage(rawResponse); err == nil {
		m.ID = msg.Id
	}

	return m, nil
}

// ReleaseMessage returns a Message to the pool
func (c *ClientCodec) ReleaseMessage(m *Message) {
	c.messagePool.Put(m)
}

// GetDomain returns the configured domain
func (c *ClientCodec) GetDomain() string {
	return c.domain
}

// GetEDNS0UDPSize returns the configured EDNS0 UDP size
func (c *ClientCodec) GetEDNS0UDPSize() uint16 {
	return c.edns0UDPSize
}

// MaxPayloadSize returns the maximum QUIC payload size that can be encoded
// in a DNS query name, given the domain suffix length.
func (c *ClientCodec) MaxPayloadSize() int {
	return protocol.MaxDataLengthForDNSName(protocol.MaxDNSNameLength, len(c.domain))
}

// IsSuccessResponse checks if a response code indicates success
func IsSuccessResponse(rcode int) bool {
	return rcode == RcodeSuccess
}

// IsNXDomainResponse checks if a response code indicates NXDOMAIN
// (server has nothing to send)
func IsNXDomainResponse(rcode int) bool {
	return rcode == RcodeNameError
}

// IsErrorResponse checks if a response code indicates an error
func IsErrorResponse(rcode int) bool {
	return rcode != RcodeSuccess && rcode != RcodeNameError
}
