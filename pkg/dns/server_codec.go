package dns

import (
	"errors"
	"strings"

	"github.com/miekg/dns"

	"github.com/aminsaedi/dns-go-core/pkg/protocol"
)

// ServerCodec handles DNS encoding and decoding for the server side.
// It decodes DNS TXT queries to extract QUIC packets and encodes QUIC packets
// into DNS TXT responses.
type ServerCodec struct {
	// domain is the base domain for DNS tunneling (e.g., "example.com")
	domain string

	// edns0UDPSize is the advertised EDNS0 UDP payload size
	edns0UDPSize uint16

	// messagePool is a pool for reusing Message objects
	messagePool *MessagePool
}

// NewServerCodec creates a new server codec with the specified configuration
func NewServerCodec(domain string, edns0UDPSize uint16) *ServerCodec {
	if edns0UDPSize == 0 {
		edns0UDPSize = protocol.EDNS0UDPSize
	}
	return &ServerCodec{
		domain:       domain,
		edns0UDPSize: edns0UDPSize,
		messagePool:  NewMessagePool(),
	}
}

// NewServerCodecWithConfig creates a new server codec from a Config
func NewServerCodecWithConfig(cfg *Config) *ServerCodec {
	if cfg == nil {
		cfg = DefaultConfig()
	}
	return NewServerCodec(cfg.Domain, cfg.EDNS0UDPSize)
}

// DecodeQuery decodes a DNS TXT query to extract QUIC packet data.
// The decoding process:
// 1. Parse and validate the DNS query
// 2. Extract the query name and remove domain suffix
// 3. Remove inline dots (undotify)
// 4. Base32 decode to get QUIC packet
//
// Returns the decoded QUIC data, query ID, and any error code.
func (s *ServerCodec) DecodeQuery(rawQuery []byte) ([]byte, uint16, int, error) {
	// Parse DNS message
	msg, err := ParseDNSMessage(rawQuery)
	if err != nil {
		return nil, 0, RcodeFormatError, err
	}

	// Validate the query
	if err := ValidateQuery(msg, s.domain); err != nil {
		if errors.Is(err, ErrInvalidQueryType) || errors.Is(err, ErrInvalidQueryClass) {
			return nil, msg.Id, RcodeNameError, err
		}
		return nil, msg.Id, RcodeFormatError, err
	}

	// Get query name
	queryName := msg.Question[0].Name

	// Check if domain matches
	if !IsDomainMatch(queryName, s.domain) {
		return nil, msg.Id, RcodeNameError, ErrInvalidDomain
	}

	// Extract and decode the data portion
	data, err := protocol.DecodeFromDNSName(queryName, s.domain)
	if err != nil {
		// Return server failure if decoding fails
		return nil, msg.Id, RcodeServerFailure, errors.Join(ErrDecodingFailed, err)
	}

	// Empty subdomain is valid (poll packet)
	if len(data) == 0 {
		return nil, msg.Id, RcodeSuccess, nil
	}

	return data, msg.Id, RcodeSuccess, nil
}

// DecodeQueryToMessage decodes a DNS query and returns a Message struct.
// This is useful for tracking queries with metadata.
func (s *ServerCodec) DecodeQueryToMessage(rawQuery []byte) (*Message, int, error) {
	data, queryID, rcode, err := s.DecodeQuery(rawQuery)

	m := s.messagePool.Get()
	m.ID = queryID
	m.IsQuery = true
	m.Rcode = rcode
	m.SetData(data)
	m.SetRawMsg(rawQuery)

	// Try to get the query name
	if msg, parseErr := ParseDNSMessage(rawQuery); parseErr == nil && len(msg.Question) > 0 {
		m.Name = msg.Question[0].Name
	}

	return m, rcode, err
}

// EncodeResponse encodes QUIC packet data into a DNS TXT response.
// The encoding process:
// 1. Copy the query's question section
// 2. Set response flags
// 3. Add TXT record with QUIC data as payload
// 4. Add EDNS0 OPT record
//
// Returns the raw DNS response bytes.
func (s *ServerCodec) EncodeResponse(queryID uint16, queryName string, quicData []byte, rcode int) ([]byte, error) {
	// Ensure FQDN ends with a dot
	if !strings.HasSuffix(queryName, ".") {
		queryName = queryName + "."
	}

	// Build response message
	msg := &dns.Msg{
		MsgHdr: dns.MsgHdr{
			Id:                 queryID,
			Response:           true,
			Opcode:             dns.OpcodeQuery,
			Authoritative:      true,
			RecursionDesired:   true,
			RecursionAvailable: true,
			Rcode:              rcode,
		},
		Question: []dns.Question{
			{
				Name:   queryName,
				Qtype:  dns.TypeTXT,
				Qclass: dns.ClassINET,
			},
		},
	}

	// Add TXT answer if we have data and success response
	if len(quicData) > 0 && rcode == RcodeSuccess {
		txt := &dns.TXT{
			Hdr: dns.RR_Header{
				Name:   queryName,
				Rrtype: dns.TypeTXT,
				Class:  dns.ClassINET,
				Ttl:    0, // No caching for tunnel data
			},
			Txt: splitTXTData(quicData),
		}
		msg.Answer = append(msg.Answer, txt)
	}

	// Add EDNS0 OPT record
	opt := CreateEDNS0OPT(s.edns0UDPSize)
	msg.Extra = append(msg.Extra, opt)

	// Pack the message
	rawMsg, err := msg.Pack()
	if err != nil {
		return nil, errors.Join(ErrEncodingFailed, err)
	}

	return rawMsg, nil
}

// EncodeResponseFromQuery encodes a response using the original query message
// This is the preferred method as it preserves all query details.
func (s *ServerCodec) EncodeResponseFromQuery(rawQuery []byte, quicData []byte, rcode int) ([]byte, error) {
	// Parse the original query
	queryMsg, err := ParseDNSMessage(rawQuery)
	if err != nil {
		return nil, err
	}

	// Get query name from the question
	queryName := ""
	if len(queryMsg.Question) > 0 {
		queryName = queryMsg.Question[0].Name
	}

	return s.EncodeResponse(queryMsg.Id, queryName, quicData, rcode)
}

// EncodeErrorResponse creates an error response for the given query
func (s *ServerCodec) EncodeErrorResponse(queryID uint16, queryName string, rcode int) ([]byte, error) {
	return s.EncodeResponse(queryID, queryName, nil, rcode)
}

// EncodeErrorResponseFromQuery creates an error response from the original query
func (s *ServerCodec) EncodeErrorResponseFromQuery(rawQuery []byte, rcode int) ([]byte, error) {
	return s.EncodeResponseFromQuery(rawQuery, nil, rcode)
}

// EncodeNXDomainResponse creates an NXDOMAIN response (no data to send)
func (s *ServerCodec) EncodeNXDomainResponse(queryID uint16, queryName string) ([]byte, error) {
	return s.EncodeResponse(queryID, queryName, nil, RcodeNameError)
}

// EncodeServerFailureResponse creates a SERVER_FAILURE response
func (s *ServerCodec) EncodeServerFailureResponse(queryID uint16, queryName string) ([]byte, error) {
	return s.EncodeResponse(queryID, queryName, nil, RcodeServerFailure)
}

// EncodeFormatErrorResponse creates a FORMAT_ERROR response
func (s *ServerCodec) EncodeFormatErrorResponse(queryID uint16, queryName string) ([]byte, error) {
	return s.EncodeResponse(queryID, queryName, nil, RcodeFormatError)
}

// EncodeResponseToMessage encodes a response and returns a Message struct.
func (s *ServerCodec) EncodeResponseToMessage(queryID uint16, queryName string, quicData []byte, rcode int) (*Message, error) {
	rawMsg, err := s.EncodeResponse(queryID, queryName, quicData, rcode)
	if err != nil {
		return nil, err
	}

	m := s.messagePool.Get()
	m.ID = queryID
	m.IsQuery = false
	m.Name = queryName
	m.Rcode = rcode
	m.SetData(quicData)
	m.SetRawMsg(rawMsg)

	return m, nil
}

// ReleaseMessage returns a Message to the pool
func (s *ServerCodec) ReleaseMessage(m *Message) {
	s.messagePool.Put(m)
}

// GetDomain returns the configured domain
func (s *ServerCodec) GetDomain() string {
	return s.domain
}

// GetEDNS0UDPSize returns the configured EDNS0 UDP size
func (s *ServerCodec) GetEDNS0UDPSize() uint16 {
	return s.edns0UDPSize
}

// splitTXTData splits data into chunks suitable for TXT records.
// TXT records have a maximum of 255 bytes per string, so we split longer data.
// The data is escaped for the miekg/dns library which interprets escape sequences.
func splitTXTData(data []byte) []string {
	const maxTXTLength = 255

	if len(data) == 0 {
		return nil
	}

	// Split into chunks and escape each chunk
	var chunks []string
	for len(data) > 0 {
		chunkSize := maxTXTLength
		if chunkSize > len(data) {
			chunkSize = len(data)
		}
		chunks = append(chunks, escapeTXTString(data[:chunkSize]))
		data = data[chunkSize:]
	}

	return chunks
}

// escapeTXTString escapes binary data for use in TXT records.
// The miekg/dns library interprets escape sequences when packing,
// so we must escape backslashes and non-printable characters.
func escapeTXTString(data []byte) string {
	// Estimate buffer size: worst case is 4 bytes per input byte (\DDD)
	buf := make([]byte, 0, len(data)*4)

	for _, b := range data {
		switch {
		case b == '\\':
			// Escape backslash as double backslash
			buf = append(buf, '\\', '\\')
		case b == '"':
			// Escape double quote
			buf = append(buf, '\\', '"')
		case b < 32 || b > 126:
			// Non-printable: escape as \DDD (decimal)
			buf = append(buf, '\\',
				'0'+b/100,
				'0'+(b/10)%10,
				'0'+b%10)
		default:
			// Printable ASCII, no escaping needed
			buf = append(buf, b)
		}
	}

	return string(buf)
}

// ProcessQuery is a convenience function that decodes a query, processes it,
// and returns an appropriate response.
// The handler function receives the decoded QUIC data and returns the response data.
func (s *ServerCodec) ProcessQuery(rawQuery []byte, handler func(quicData []byte) ([]byte, error)) ([]byte, error) {
	// Decode the query
	quicData, queryID, rcode, err := s.DecodeQuery(rawQuery)
	if err != nil {
		// Return error response
		queryName := s.domain
		if msg, parseErr := ParseDNSMessage(rawQuery); parseErr == nil && len(msg.Question) > 0 {
			queryName = msg.Question[0].Name
		}
		return s.EncodeResponse(queryID, queryName, nil, rcode)
	}

	// Get query name for response
	queryName := s.domain
	if msg, parseErr := ParseDNSMessage(rawQuery); parseErr == nil && len(msg.Question) > 0 {
		queryName = msg.Question[0].Name
	}

	// Call handler with decoded data
	responseData, err := handler(quicData)
	if err != nil {
		return s.EncodeResponse(queryID, queryName, nil, RcodeServerFailure)
	}

	// If no response data, send NXDOMAIN (nothing to send)
	if len(responseData) == 0 {
		return s.EncodeResponse(queryID, queryName, nil, RcodeNameError)
	}

	// Encode and return response
	return s.EncodeResponse(queryID, queryName, responseData, RcodeSuccess)
}
