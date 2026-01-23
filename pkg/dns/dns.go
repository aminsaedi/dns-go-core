// Package dns provides DNS message encoding and decoding for the DNS tunneling protocol.
// It handles the conversion between QUIC packets and DNS TXT queries/responses.
package dns

import (
	"errors"
	"math/rand"
	"net"
	"sync"
	"time"

	"github.com/miekg/dns"

	"github.com/aminsaedi/dns-go-core/pkg/protocol"
)

// DNS response codes matching RFC standards
const (
	RcodeSuccess        = dns.RcodeSuccess        // 0 - No error
	RcodeFormatError    = dns.RcodeFormatError    // 1 - Format error
	RcodeServerFailure  = dns.RcodeServerFailure  // 2 - Server failure
	RcodeNameError      = dns.RcodeNameError      // 3 - NXDOMAIN
	RcodeNotImplemented = dns.RcodeNotImplemented // 4 - Not implemented
	RcodeRefused        = dns.RcodeRefused        // 5 - Query refused
)

// Common errors
var (
	ErrInvalidDNSMessage    = errors.New("invalid DNS message")
	ErrInvalidQueryType     = errors.New("invalid query type, expected TXT")
	ErrInvalidQueryClass    = errors.New("invalid query class, expected IN")
	ErrInvalidQuestionCount = errors.New("invalid question count, expected 1")
	ErrInvalidAnswerCount   = errors.New("invalid answer count")
	ErrInvalidDomain        = errors.New("query domain does not match expected domain")
	ErrEncodingFailed       = errors.New("encoding failed")
	ErrDecodingFailed       = errors.New("decoding failed")
	ErrResponseNotQuery     = errors.New("response flag indicates a query, expected response")
	ErrNoData               = errors.New("no data in response")
	ErrEmptySubdomain       = errors.New("empty subdomain in query")
)

// Config holds DNS-specific configuration
type Config struct {
	// Domain is the base domain used for tunneling (e.g., "example.com")
	Domain string

	// EDNS0UDPSize is the advertised UDP payload size (default: 1232)
	EDNS0UDPSize uint16

	// Timeout is the DNS query timeout
	Timeout time.Duration

	// MaxRetries is the maximum number of retries for failed queries
	MaxRetries int
}

// DefaultConfig returns a Config with sensible defaults
func DefaultConfig() *Config {
	return &Config{
		Domain:       protocol.SNI,
		EDNS0UDPSize: protocol.EDNS0UDPSize,
		Timeout:      2 * time.Second,
		MaxRetries:   3,
	}
}

// Message represents a DNS message with additional metadata
type Message struct {
	// ID is the DNS message ID
	ID uint16

	// IsQuery indicates if this is a query (true) or response (false)
	IsQuery bool

	// Name is the query name (FQDN)
	Name string

	// Rcode is the response code
	Rcode int

	// Data is the decoded payload (QUIC packet data)
	Data []byte

	// RawMsg is the raw DNS message bytes
	RawMsg []byte

	// PeerAddr is the address of the peer
	PeerAddr net.Addr

	// Timestamp is when the message was created/received
	Timestamp time.Time
}

// MessagePool manages a pool of reusable Message objects
type MessagePool struct {
	pool sync.Pool
}

// NewMessagePool creates a new message pool
func NewMessagePool() *MessagePool {
	return &MessagePool{
		pool: sync.Pool{
			New: func() interface{} {
				return &Message{
					Data:   make([]byte, 0, 512),
					RawMsg: make([]byte, 0, protocol.EDNS0UDPSize),
				}
			},
		},
	}
}

// Get retrieves a message from the pool
func (p *MessagePool) Get() *Message {
	m := p.pool.Get().(*Message)
	m.Reset()
	return m
}

// Put returns a message to the pool
func (p *MessagePool) Put(m *Message) {
	if m != nil {
		p.pool.Put(m)
	}
}

// Reset clears all fields of the message for reuse
func (m *Message) Reset() {
	m.ID = 0
	m.IsQuery = false
	m.Name = ""
	m.Rcode = 0
	m.Data = m.Data[:0]
	m.RawMsg = m.RawMsg[:0]
	m.PeerAddr = nil
	m.Timestamp = time.Time{}
}

// SetData sets the data, reusing the underlying buffer
func (m *Message) SetData(data []byte) {
	m.Data = append(m.Data[:0], data...)
}

// SetRawMsg sets the raw message, reusing the underlying buffer
func (m *Message) SetRawMsg(raw []byte) {
	m.RawMsg = append(m.RawMsg[:0], raw...)
}

// generateID generates a random DNS message ID
func generateID() uint16 {
	return uint16(rand.Uint32() % 0xFFFF)
}

// init seeds the random number generator
func init() {
	rand.Seed(time.Now().UnixNano())
}

// CreateEDNS0OPT creates an EDNS0 OPT record with the specified UDP size
func CreateEDNS0OPT(udpSize uint16) *dns.OPT {
	opt := &dns.OPT{
		Hdr: dns.RR_Header{
			Name:   ".",
			Rrtype: dns.TypeOPT,
		},
	}
	opt.SetUDPSize(udpSize)
	return opt
}

// ParseDNSMessage parses a raw DNS message into a *dns.Msg
func ParseDNSMessage(data []byte) (*dns.Msg, error) {
	msg := new(dns.Msg)
	if err := msg.Unpack(data); err != nil {
		return nil, errors.Join(ErrInvalidDNSMessage, err)
	}
	return msg, nil
}

// PackDNSMessage packs a *dns.Msg into raw bytes
func PackDNSMessage(msg *dns.Msg) ([]byte, error) {
	data, err := msg.Pack()
	if err != nil {
		return nil, errors.Join(ErrEncodingFailed, err)
	}
	return data, nil
}

// ExtractTXTData extracts the TXT record data from a DNS response
func ExtractTXTData(msg *dns.Msg) ([]byte, error) {
	if len(msg.Answer) == 0 {
		return nil, ErrNoData
	}

	for _, rr := range msg.Answer {
		if txt, ok := rr.(*dns.TXT); ok {
			// TXT records can have multiple strings, concatenate them
			var data []byte
			for _, s := range txt.Txt {
				// The miekg/dns library escapes non-printable bytes as \DDD
				// We need to unescape them back to binary
				data = append(data, unescapeTXTString(s)...)
			}
			return data, nil
		}
	}

	return nil, ErrInvalidAnswerCount
}

// unescapeTXTString unescapes a TXT string that may contain escape sequences
// The miekg/dns library escapes:
// - Non-printable characters as \DDD (decimal)
// - Backslash as \\
// - Double quote as \"
func unescapeTXTString(s string) []byte {
	var result []byte
	i := 0
	for i < len(s) {
		if s[i] == '\\' && i+1 < len(s) {
			// Check for \DDD escape sequence (decimal digits)
			if i+3 < len(s) && isDigit(s[i+1]) && isDigit(s[i+2]) && isDigit(s[i+3]) {
				// Parse decimal value
				val := int(s[i+1]-'0')*100 + int(s[i+2]-'0')*10 + int(s[i+3]-'0')
				if val <= 255 {
					result = append(result, byte(val))
					i += 4
					continue
				}
			}
			// Handle single-character escapes: \\, \", etc.
			// In DNS TXT, any character after \ is the literal character
			result = append(result, s[i+1])
			i += 2
			continue
		}
		result = append(result, s[i])
		i++
	}
	return result
}

// isDigit returns true if c is an ASCII digit
func isDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

// ValidateQuery validates a DNS query message
func ValidateQuery(msg *dns.Msg, expectedDomain string) error {
	// Check if it's a query
	if msg.Response {
		return ErrResponseNotQuery
	}

	// Check question count
	if len(msg.Question) != 1 {
		return ErrInvalidQuestionCount
	}

	q := msg.Question[0]

	// Check query type (must be TXT)
	if q.Qtype != dns.TypeTXT {
		return ErrInvalidQueryType
	}

	// Check query class (must be IN)
	if q.Qclass != dns.ClassINET {
		return ErrInvalidQueryClass
	}

	return nil
}

// ValidateResponse validates a DNS response message
func ValidateResponse(msg *dns.Msg) error {
	// Check if it's a response
	if !msg.Response {
		return ErrResponseNotQuery
	}

	return nil
}

// IsDomainMatch checks if a query name matches the expected domain suffix
func IsDomainMatch(queryName, domain string) bool {
	// Normalize names (remove trailing dots)
	if len(queryName) > 0 && queryName[len(queryName)-1] == '.' {
		queryName = queryName[:len(queryName)-1]
	}
	if len(domain) > 0 && domain[len(domain)-1] == '.' {
		domain = domain[:len(domain)-1]
	}

	// Check if query ends with domain
	if len(queryName) < len(domain) {
		return false
	}

	// Query should be exactly domain or end with .domain
	if queryName == domain {
		return true
	}

	suffix := "." + domain
	return len(queryName) > len(suffix) && queryName[len(queryName)-len(suffix):] == suffix
}

// GetQueryType returns a string representation of the DNS query type
func GetQueryType(qtype uint16) string {
	return dns.TypeToString[qtype]
}

// GetRcodeString returns a string representation of the DNS response code
func GetRcodeString(rcode int) string {
	return dns.RcodeToString[rcode]
}
