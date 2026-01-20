package dns

import (
	"bytes"
	"testing"

	"github.com/miekg/dns"

	"github.com/aminsaedi/dns-go-core/pkg/protocol"
)

func TestNewClientCodec(t *testing.T) {
	codec := NewClientCodec("example.com", 0)

	if codec == nil {
		t.Fatal("NewClientCodec returned nil")
	}

	if codec.domain != "example.com" {
		t.Errorf("expected domain 'example.com', got %q", codec.domain)
	}

	if codec.edns0UDPSize != protocol.EDNS0UDPSize {
		t.Errorf("expected EDNS0 size %d, got %d", protocol.EDNS0UDPSize, codec.edns0UDPSize)
	}
}

func TestNewClientCodecWithConfig(t *testing.T) {
	cfg := &Config{
		Domain:       "test.com",
		EDNS0UDPSize: 1500,
	}
	codec := NewClientCodecWithConfig(cfg)

	if codec.domain != "test.com" {
		t.Errorf("expected domain 'test.com', got %q", codec.domain)
	}

	if codec.edns0UDPSize != 1500 {
		t.Errorf("expected EDNS0 size 1500, got %d", codec.edns0UDPSize)
	}
}

func TestNewClientCodecWithNilConfig(t *testing.T) {
	codec := NewClientCodecWithConfig(nil)

	if codec == nil {
		t.Fatal("NewClientCodecWithConfig(nil) returned nil")
	}

	if codec.domain != protocol.SNI {
		t.Errorf("expected default domain %q, got %q", protocol.SNI, codec.domain)
	}
}

func TestClientCodecEncodeQuery(t *testing.T) {
	codec := NewClientCodec("example.com", 1232)

	testData := []byte("Hello, World!")
	rawQuery, queryID, err := codec.EncodeQuery(testData)

	if err != nil {
		t.Fatalf("EncodeQuery failed: %v", err)
	}

	if len(rawQuery) == 0 {
		t.Error("EncodeQuery returned empty query")
	}

	// Parse the query to verify structure
	msg, err := ParseDNSMessage(rawQuery)
	if err != nil {
		t.Fatalf("failed to parse encoded query: %v", err)
	}

	// Verify query ID
	if msg.Id != queryID {
		t.Errorf("query ID mismatch: got %d, expected %d", msg.Id, queryID)
	}

	// Verify it's a query
	if msg.Response {
		t.Error("expected query, got response")
	}

	// Verify question count
	if len(msg.Question) != 1 {
		t.Errorf("expected 1 question, got %d", len(msg.Question))
	}

	// Verify question type
	if msg.Question[0].Qtype != dns.TypeTXT {
		t.Errorf("expected TXT query type, got %d", msg.Question[0].Qtype)
	}

	// Verify EDNS0 OPT record is present
	hasOPT := false
	for _, rr := range msg.Extra {
		if _, ok := rr.(*dns.OPT); ok {
			hasOPT = true
			break
		}
	}
	if !hasOPT {
		t.Error("expected EDNS0 OPT record in Extra section")
	}
}

func TestClientCodecEncodeQueryEmpty(t *testing.T) {
	codec := NewClientCodec("example.com", 1232)

	rawQuery, _, err := codec.EncodeQuery([]byte{})
	if err != nil {
		t.Fatalf("EncodeQuery failed for empty data: %v", err)
	}

	msg, err := ParseDNSMessage(rawQuery)
	if err != nil {
		t.Fatalf("failed to parse encoded query: %v", err)
	}

	// Should just have the domain
	expectedName := "example.com."
	if msg.Question[0].Name != expectedName {
		t.Errorf("expected name %q, got %q", expectedName, msg.Question[0].Name)
	}
}

func TestClientCodecEncodeQueryToMessage(t *testing.T) {
	codec := NewClientCodec("example.com", 1232)

	testData := []byte("test data")
	msg, err := codec.EncodeQueryToMessage(testData)

	if err != nil {
		t.Fatalf("EncodeQueryToMessage failed: %v", err)
	}

	if msg == nil {
		t.Fatal("EncodeQueryToMessage returned nil message")
	}

	if !msg.IsQuery {
		t.Error("expected IsQuery to be true")
	}

	if !bytes.Equal(msg.Data, testData) {
		t.Errorf("data mismatch: got %v, expected %v", msg.Data, testData)
	}

	if len(msg.RawMsg) == 0 {
		t.Error("RawMsg should not be empty")
	}

	// Clean up
	codec.ReleaseMessage(msg)
}

func TestClientCodecDecodeResponse(t *testing.T) {
	// Build a valid DNS response
	responseData := []byte("response data here")
	msg := &dns.Msg{
		MsgHdr: dns.MsgHdr{
			Id:       12345,
			Response: true,
			Rcode:    dns.RcodeSuccess,
		},
		Question: []dns.Question{
			{Name: "test.example.com.", Qtype: dns.TypeTXT, Qclass: dns.ClassINET},
		},
		Answer: []dns.RR{
			&dns.TXT{
				Hdr: dns.RR_Header{
					Name:   "test.example.com.",
					Rrtype: dns.TypeTXT,
					Class:  dns.ClassINET,
					Ttl:    0,
				},
				Txt: []string{string(responseData)},
			},
		},
	}

	rawResponse, err := msg.Pack()
	if err != nil {
		t.Fatalf("failed to pack response: %v", err)
	}

	codec := NewClientCodec("example.com", 1232)

	data, rcode, err := codec.DecodeResponse(rawResponse)
	if err != nil {
		t.Fatalf("DecodeResponse failed: %v", err)
	}

	if rcode != RcodeSuccess {
		t.Errorf("expected rcode %d, got %d", RcodeSuccess, rcode)
	}

	if !bytes.Equal(data, responseData) {
		t.Errorf("data mismatch: got %q, expected %q", data, responseData)
	}
}

func TestClientCodecDecodeResponseNXDomain(t *testing.T) {
	// Build an NXDOMAIN response
	msg := &dns.Msg{
		MsgHdr: dns.MsgHdr{
			Id:       12345,
			Response: true,
			Rcode:    dns.RcodeNameError,
		},
		Question: []dns.Question{
			{Name: "test.example.com.", Qtype: dns.TypeTXT, Qclass: dns.ClassINET},
		},
	}

	rawResponse, err := msg.Pack()
	if err != nil {
		t.Fatalf("failed to pack response: %v", err)
	}

	codec := NewClientCodec("example.com", 1232)

	data, rcode, err := codec.DecodeResponse(rawResponse)
	if err != nil {
		t.Fatalf("DecodeResponse failed: %v", err)
	}

	if rcode != RcodeNameError {
		t.Errorf("expected rcode %d (NXDOMAIN), got %d", RcodeNameError, rcode)
	}

	// NXDOMAIN means no data
	if len(data) != 0 {
		t.Errorf("expected empty data for NXDOMAIN, got %v", data)
	}
}

func TestClientCodecDecodeResponseServerFailure(t *testing.T) {
	msg := &dns.Msg{
		MsgHdr: dns.MsgHdr{
			Id:       12345,
			Response: true,
			Rcode:    dns.RcodeServerFailure,
		},
		Question: []dns.Question{
			{Name: "test.example.com.", Qtype: dns.TypeTXT, Qclass: dns.ClassINET},
		},
	}

	rawResponse, err := msg.Pack()
	if err != nil {
		t.Fatalf("failed to pack response: %v", err)
	}

	codec := NewClientCodec("example.com", 1232)

	_, rcode, err := codec.DecodeResponse(rawResponse)
	if err != nil {
		t.Fatalf("DecodeResponse failed: %v", err)
	}

	if rcode != RcodeServerFailure {
		t.Errorf("expected rcode %d (SERVER_FAILURE), got %d", RcodeServerFailure, rcode)
	}
}

func TestClientCodecDecodeResponseInvalid(t *testing.T) {
	codec := NewClientCodec("example.com", 1232)

	// Test with invalid data
	_, _, err := codec.DecodeResponse([]byte{0x00, 0x01, 0x02})
	if err == nil {
		t.Error("expected error for invalid response, got nil")
	}
}

func TestClientCodecDecodeResponseToMessage(t *testing.T) {
	responseData := []byte("test response")
	msg := &dns.Msg{
		MsgHdr: dns.MsgHdr{
			Id:       12345,
			Response: true,
			Rcode:    dns.RcodeSuccess,
		},
		Question: []dns.Question{
			{Name: "test.example.com.", Qtype: dns.TypeTXT, Qclass: dns.ClassINET},
		},
		Answer: []dns.RR{
			&dns.TXT{
				Hdr: dns.RR_Header{
					Name:   "test.example.com.",
					Rrtype: dns.TypeTXT,
					Class:  dns.ClassINET,
				},
				Txt: []string{string(responseData)},
			},
		},
	}

	rawResponse, err := msg.Pack()
	if err != nil {
		t.Fatalf("failed to pack response: %v", err)
	}

	codec := NewClientCodec("example.com", 1232)

	respMsg, err := codec.DecodeResponseToMessage(rawResponse)
	if err != nil {
		t.Fatalf("DecodeResponseToMessage failed: %v", err)
	}

	if respMsg == nil {
		t.Fatal("DecodeResponseToMessage returned nil")
	}

	if respMsg.IsQuery {
		t.Error("expected IsQuery to be false")
	}

	if respMsg.ID != 12345 {
		t.Errorf("expected ID 12345, got %d", respMsg.ID)
	}

	if respMsg.Rcode != RcodeSuccess {
		t.Errorf("expected rcode %d, got %d", RcodeSuccess, respMsg.Rcode)
	}

	if !bytes.Equal(respMsg.Data, responseData) {
		t.Errorf("data mismatch: got %q, expected %q", respMsg.Data, responseData)
	}

	codec.ReleaseMessage(respMsg)
}

func TestClientCodecMaxPayloadSize(t *testing.T) {
	codec := NewClientCodec("example.com", 1232)

	maxSize := codec.MaxPayloadSize()

	// Should be a reasonable positive value
	if maxSize <= 0 {
		t.Errorf("expected positive max payload size, got %d", maxSize)
	}

	// Max DNS name is 255, domain is "example.com" (11 chars + 1 dot separator)
	// So we have 255 - 12 = 243 chars for encoded data
	// After removing dots and base32 decoding, this gives us some reasonable payload size
	if maxSize > 200 {
		t.Errorf("max payload size %d seems too large", maxSize)
	}
}

func TestResponseHelpers(t *testing.T) {
	if !IsSuccessResponse(RcodeSuccess) {
		t.Error("IsSuccessResponse(Success) should be true")
	}
	if IsSuccessResponse(RcodeNameError) {
		t.Error("IsSuccessResponse(NameError) should be false")
	}

	if !IsNXDomainResponse(RcodeNameError) {
		t.Error("IsNXDomainResponse(NameError) should be true")
	}
	if IsNXDomainResponse(RcodeSuccess) {
		t.Error("IsNXDomainResponse(Success) should be false")
	}

	if !IsErrorResponse(RcodeServerFailure) {
		t.Error("IsErrorResponse(ServerFailure) should be true")
	}
	if IsErrorResponse(RcodeSuccess) {
		t.Error("IsErrorResponse(Success) should be false")
	}
	if IsErrorResponse(RcodeNameError) {
		t.Error("IsErrorResponse(NameError) should be false (NXDOMAIN is not an error)")
	}
}

func TestClientCodecRoundTrip(t *testing.T) {
	// Test that we can encode data and the encoded query is valid
	codec := NewClientCodec("example.com", 1232)

	testCases := [][]byte{
		[]byte(""),
		[]byte("A"),
		[]byte("Hello"),
		[]byte("Hello, World! This is a test of DNS tunneling."),
		make([]byte, 100), // 100 zero bytes
	}

	for i, testData := range testCases {
		rawQuery, queryID, err := codec.EncodeQuery(testData)
		if err != nil {
			t.Errorf("case %d: EncodeQuery failed: %v", i, err)
			continue
		}

		// Parse and verify the query
		msg, err := ParseDNSMessage(rawQuery)
		if err != nil {
			t.Errorf("case %d: ParseDNSMessage failed: %v", i, err)
			continue
		}

		if msg.Id != queryID {
			t.Errorf("case %d: ID mismatch", i)
		}

		if msg.Response {
			t.Errorf("case %d: should be query, not response", i)
		}

		if len(msg.Question) != 1 {
			t.Errorf("case %d: expected 1 question", i)
		}

		if msg.Question[0].Qtype != dns.TypeTXT {
			t.Errorf("case %d: expected TXT query", i)
		}
	}
}

func BenchmarkClientCodecEncodeQuery(b *testing.B) {
	codec := NewClientCodec("example.com", 1232)
	testData := []byte("This is test data for benchmarking the DNS encoding")

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _, err := codec.EncodeQuery(testData)
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkClientCodecDecodeResponse(b *testing.B) {
	// Build a response once
	msg := &dns.Msg{
		MsgHdr: dns.MsgHdr{
			Id:       12345,
			Response: true,
			Rcode:    dns.RcodeSuccess,
		},
		Question: []dns.Question{
			{Name: "test.example.com.", Qtype: dns.TypeTXT, Qclass: dns.ClassINET},
		},
		Answer: []dns.RR{
			&dns.TXT{
				Hdr: dns.RR_Header{
					Name:   "test.example.com.",
					Rrtype: dns.TypeTXT,
					Class:  dns.ClassINET,
				},
				Txt: []string{"This is response data for benchmarking"},
			},
		},
	}

	rawResponse, err := msg.Pack()
	if err != nil {
		b.Fatal(err)
	}

	codec := NewClientCodec("example.com", 1232)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _, err := codec.DecodeResponse(rawResponse)
		if err != nil {
			b.Fatal(err)
		}
	}
}
