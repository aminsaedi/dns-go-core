package dns

import (
	"bytes"
	"testing"

	"github.com/miekg/dns"

	"github.com/aminsaedi/dns-go-core/pkg/protocol"
)

func TestNewServerCodec(t *testing.T) {
	codec := NewServerCodec("example.com", 0)

	if codec == nil {
		t.Fatal("NewServerCodec returned nil")
	}

	if codec.domain != "example.com" {
		t.Errorf("expected domain 'example.com', got %q", codec.domain)
	}

	if codec.edns0UDPSize != protocol.EDNS0UDPSize {
		t.Errorf("expected EDNS0 size %d, got %d", protocol.EDNS0UDPSize, codec.edns0UDPSize)
	}
}

func TestNewServerCodecWithConfig(t *testing.T) {
	cfg := &Config{
		Domain:       "test.com",
		EDNS0UDPSize: 1500,
	}
	codec := NewServerCodecWithConfig(cfg)

	if codec.domain != "test.com" {
		t.Errorf("expected domain 'test.com', got %q", codec.domain)
	}

	if codec.edns0UDPSize != 1500 {
		t.Errorf("expected EDNS0 size 1500, got %d", codec.edns0UDPSize)
	}
}

func TestServerCodecDecodeQuery(t *testing.T) {
	serverCodec := NewServerCodec("example.com", 1232)
	clientCodec := NewClientCodec("example.com", 1232)

	// Create a query using client codec
	testData := []byte("Hello from client")
	rawQuery, queryID, err := clientCodec.EncodeQuery(testData)
	if err != nil {
		t.Fatalf("failed to encode query: %v", err)
	}

	// Decode with server codec
	data, decodedID, rcode, err := serverCodec.DecodeQuery(rawQuery)
	if err != nil {
		t.Fatalf("DecodeQuery failed: %v", err)
	}

	if decodedID != queryID {
		t.Errorf("query ID mismatch: got %d, expected %d", decodedID, queryID)
	}

	if rcode != RcodeSuccess {
		t.Errorf("expected rcode %d, got %d", RcodeSuccess, rcode)
	}

	if !bytes.Equal(data, testData) {
		t.Errorf("data mismatch: got %q, expected %q", data, testData)
	}
}

func TestServerCodecDecodeQueryEmpty(t *testing.T) {
	serverCodec := NewServerCodec("example.com", 1232)
	clientCodec := NewClientCodec("example.com", 1232)

	// Create an empty query (poll packet)
	rawQuery, _, err := clientCodec.EncodeQuery([]byte{})
	if err != nil {
		t.Fatalf("failed to encode query: %v", err)
	}

	// Decode with server codec
	data, _, rcode, err := serverCodec.DecodeQuery(rawQuery)
	if err != nil {
		t.Fatalf("DecodeQuery failed: %v", err)
	}

	if rcode != RcodeSuccess {
		t.Errorf("expected rcode %d, got %d", RcodeSuccess, rcode)
	}

	if len(data) != 0 {
		t.Errorf("expected empty data, got %v", data)
	}
}

func TestServerCodecDecodeQueryInvalidDomain(t *testing.T) {
	serverCodec := NewServerCodec("example.com", 1232)

	// Create a query for a different domain
	msg := &dns.Msg{
		MsgHdr: dns.MsgHdr{
			Id:               12345,
			RecursionDesired: true,
		},
		Question: []dns.Question{
			{
				Name:   "test.other.com.",
				Qtype:  dns.TypeTXT,
				Qclass: dns.ClassINET,
			},
		},
	}

	rawQuery, err := msg.Pack()
	if err != nil {
		t.Fatalf("failed to pack query: %v", err)
	}

	_, _, rcode, err := serverCodec.DecodeQuery(rawQuery)
	if err == nil {
		t.Error("expected error for invalid domain")
	}

	if rcode != RcodeNameError {
		t.Errorf("expected NXDOMAIN rcode, got %d", rcode)
	}
}

func TestServerCodecDecodeQueryInvalidType(t *testing.T) {
	serverCodec := NewServerCodec("example.com", 1232)

	// Create an A record query
	msg := &dns.Msg{
		MsgHdr: dns.MsgHdr{
			Id:               12345,
			RecursionDesired: true,
		},
		Question: []dns.Question{
			{
				Name:   "test.example.com.",
				Qtype:  dns.TypeA,
				Qclass: dns.ClassINET,
			},
		},
	}

	rawQuery, err := msg.Pack()
	if err != nil {
		t.Fatalf("failed to pack query: %v", err)
	}

	_, _, rcode, err := serverCodec.DecodeQuery(rawQuery)
	if err == nil {
		t.Error("expected error for invalid query type")
	}

	if rcode != RcodeNameError {
		t.Errorf("expected NXDOMAIN rcode, got %d", rcode)
	}
}

func TestServerCodecDecodeQueryInvalidMessage(t *testing.T) {
	serverCodec := NewServerCodec("example.com", 1232)

	_, _, rcode, err := serverCodec.DecodeQuery([]byte{0x00, 0x01, 0x02})
	if err == nil {
		t.Error("expected error for invalid message")
	}

	if rcode != RcodeFormatError {
		t.Errorf("expected FORMAT_ERROR rcode, got %d", rcode)
	}
}

func TestServerCodecDecodeQueryToMessage(t *testing.T) {
	serverCodec := NewServerCodec("example.com", 1232)
	clientCodec := NewClientCodec("example.com", 1232)

	testData := []byte("test data")
	rawQuery, queryID, err := clientCodec.EncodeQuery(testData)
	if err != nil {
		t.Fatalf("failed to encode query: %v", err)
	}

	msg, rcode, err := serverCodec.DecodeQueryToMessage(rawQuery)
	if err != nil {
		t.Fatalf("DecodeQueryToMessage failed: %v", err)
	}

	if msg == nil {
		t.Fatal("DecodeQueryToMessage returned nil")
	}

	if !msg.IsQuery {
		t.Error("expected IsQuery to be true")
	}

	if msg.ID != queryID {
		t.Errorf("expected ID %d, got %d", queryID, msg.ID)
	}

	if rcode != RcodeSuccess {
		t.Errorf("expected rcode %d, got %d", RcodeSuccess, rcode)
	}

	if !bytes.Equal(msg.Data, testData) {
		t.Errorf("data mismatch: got %q, expected %q", msg.Data, testData)
	}

	serverCodec.ReleaseMessage(msg)
}

func TestServerCodecEncodeResponse(t *testing.T) {
	serverCodec := NewServerCodec("example.com", 1232)

	queryID := uint16(12345)
	queryName := "test.example.com."
	responseData := []byte("response from server")

	rawResponse, err := serverCodec.EncodeResponse(queryID, queryName, responseData, RcodeSuccess)
	if err != nil {
		t.Fatalf("EncodeResponse failed: %v", err)
	}

	// Parse the response
	msg, err := ParseDNSMessage(rawResponse)
	if err != nil {
		t.Fatalf("failed to parse response: %v", err)
	}

	if !msg.Response {
		t.Error("expected response flag to be true")
	}

	if msg.Id != queryID {
		t.Errorf("expected ID %d, got %d", queryID, msg.Id)
	}

	if msg.Rcode != RcodeSuccess {
		t.Errorf("expected rcode %d, got %d", RcodeSuccess, msg.Rcode)
	}

	if len(msg.Answer) != 1 {
		t.Fatalf("expected 1 answer, got %d", len(msg.Answer))
	}

	txt, ok := msg.Answer[0].(*dns.TXT)
	if !ok {
		t.Fatal("expected TXT record in answer")
	}

	// TXT data is split into strings, concatenate them
	var data []byte
	for _, s := range txt.Txt {
		data = append(data, []byte(s)...)
	}

	if !bytes.Equal(data, responseData) {
		t.Errorf("response data mismatch: got %q, expected %q", data, responseData)
	}
}

func TestServerCodecEncodeResponseEmpty(t *testing.T) {
	serverCodec := NewServerCodec("example.com", 1232)

	queryID := uint16(12345)
	queryName := "test.example.com."

	// Encode response with no data
	rawResponse, err := serverCodec.EncodeResponse(queryID, queryName, nil, RcodeNameError)
	if err != nil {
		t.Fatalf("EncodeResponse failed: %v", err)
	}

	msg, err := ParseDNSMessage(rawResponse)
	if err != nil {
		t.Fatalf("failed to parse response: %v", err)
	}

	if !msg.Response {
		t.Error("expected response flag to be true")
	}

	if msg.Rcode != RcodeNameError {
		t.Errorf("expected rcode %d, got %d", RcodeNameError, msg.Rcode)
	}

	if len(msg.Answer) != 0 {
		t.Errorf("expected 0 answers, got %d", len(msg.Answer))
	}
}

func TestServerCodecEncodeResponseFromQuery(t *testing.T) {
	serverCodec := NewServerCodec("example.com", 1232)
	clientCodec := NewClientCodec("example.com", 1232)

	// Create a query
	testData := []byte("query data")
	rawQuery, queryID, err := clientCodec.EncodeQuery(testData)
	if err != nil {
		t.Fatalf("failed to encode query: %v", err)
	}

	// Create response from query
	responseData := []byte("response data")
	rawResponse, err := serverCodec.EncodeResponseFromQuery(rawQuery, responseData, RcodeSuccess)
	if err != nil {
		t.Fatalf("EncodeResponseFromQuery failed: %v", err)
	}

	msg, err := ParseDNSMessage(rawResponse)
	if err != nil {
		t.Fatalf("failed to parse response: %v", err)
	}

	if msg.Id != queryID {
		t.Errorf("expected ID %d, got %d", queryID, msg.Id)
	}
}

func TestServerCodecEncodeErrorResponses(t *testing.T) {
	serverCodec := NewServerCodec("example.com", 1232)

	tests := []struct {
		name          string
		encodeFunc    func() ([]byte, error)
		expectedRcode int
	}{
		{
			name: "NXDOMAIN",
			encodeFunc: func() ([]byte, error) {
				return serverCodec.EncodeNXDomainResponse(12345, "test.example.com.")
			},
			expectedRcode: RcodeNameError,
		},
		{
			name: "Server Failure",
			encodeFunc: func() ([]byte, error) {
				return serverCodec.EncodeServerFailureResponse(12345, "test.example.com.")
			},
			expectedRcode: RcodeServerFailure,
		},
		{
			name: "Format Error",
			encodeFunc: func() ([]byte, error) {
				return serverCodec.EncodeFormatErrorResponse(12345, "test.example.com.")
			},
			expectedRcode: RcodeFormatError,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rawResponse, err := tt.encodeFunc()
			if err != nil {
				t.Fatalf("encode failed: %v", err)
			}

			msg, err := ParseDNSMessage(rawResponse)
			if err != nil {
				t.Fatalf("failed to parse response: %v", err)
			}

			if msg.Rcode != tt.expectedRcode {
				t.Errorf("expected rcode %d, got %d", tt.expectedRcode, msg.Rcode)
			}
		})
	}
}

func TestServerCodecEncodeResponseToMessage(t *testing.T) {
	serverCodec := NewServerCodec("example.com", 1232)

	queryID := uint16(12345)
	queryName := "test.example.com."
	responseData := []byte("response")

	msg, err := serverCodec.EncodeResponseToMessage(queryID, queryName, responseData, RcodeSuccess)
	if err != nil {
		t.Fatalf("EncodeResponseToMessage failed: %v", err)
	}

	if msg == nil {
		t.Fatal("EncodeResponseToMessage returned nil")
	}

	if msg.IsQuery {
		t.Error("expected IsQuery to be false")
	}

	if msg.ID != queryID {
		t.Errorf("expected ID %d, got %d", queryID, msg.ID)
	}

	if msg.Name != queryName {
		t.Errorf("expected name %q, got %q", queryName, msg.Name)
	}

	if msg.Rcode != RcodeSuccess {
		t.Errorf("expected rcode %d, got %d", RcodeSuccess, msg.Rcode)
	}

	if !bytes.Equal(msg.Data, responseData) {
		t.Errorf("data mismatch")
	}

	serverCodec.ReleaseMessage(msg)
}

func TestServerCodecProcessQuery(t *testing.T) {
	serverCodec := NewServerCodec("example.com", 1232)
	clientCodec := NewClientCodec("example.com", 1232)

	// Create a query
	testData := []byte("incoming query")
	rawQuery, _, err := clientCodec.EncodeQuery(testData)
	if err != nil {
		t.Fatalf("failed to encode query: %v", err)
	}

	// Process with a handler that echoes the data
	responseData := []byte("outgoing response")
	handler := func(quicData []byte) ([]byte, error) {
		if !bytes.Equal(quicData, testData) {
			t.Errorf("handler received wrong data: got %q, expected %q", quicData, testData)
		}
		return responseData, nil
	}

	rawResponse, err := serverCodec.ProcessQuery(rawQuery, handler)
	if err != nil {
		t.Fatalf("ProcessQuery failed: %v", err)
	}

	// Decode the response
	clientData, rcode, err := clientCodec.DecodeResponse(rawResponse)
	if err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if rcode != RcodeSuccess {
		t.Errorf("expected success rcode, got %d", rcode)
	}

	if !bytes.Equal(clientData, responseData) {
		t.Errorf("response data mismatch: got %q, expected %q", clientData, responseData)
	}
}

func TestServerCodecProcessQueryNoData(t *testing.T) {
	serverCodec := NewServerCodec("example.com", 1232)
	clientCodec := NewClientCodec("example.com", 1232)

	// Create a query
	rawQuery, _, err := clientCodec.EncodeQuery([]byte("query"))
	if err != nil {
		t.Fatalf("failed to encode query: %v", err)
	}

	// Handler returns no data (NXDOMAIN)
	handler := func(quicData []byte) ([]byte, error) {
		return nil, nil
	}

	rawResponse, err := serverCodec.ProcessQuery(rawQuery, handler)
	if err != nil {
		t.Fatalf("ProcessQuery failed: %v", err)
	}

	_, rcode, err := clientCodec.DecodeResponse(rawResponse)
	if err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if rcode != RcodeNameError {
		t.Errorf("expected NXDOMAIN rcode, got %d", rcode)
	}
}

func TestSplitTXTData(t *testing.T) {
	tests := []struct {
		name      string
		data      []byte
		minChunks int // minimum expected chunks (may be more due to escaping)
	}{
		{"empty", nil, 0},
		{"small", []byte("hello"), 1},
		{"printable_255", bytes.Repeat([]byte("A"), 255), 1},
		{"printable_256", bytes.Repeat([]byte("A"), 256), 2},
		{"printable_510", bytes.Repeat([]byte("A"), 510), 2},
		{"printable_1000", bytes.Repeat([]byte("A"), 1000), 4},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			chunks := splitTXTData(tt.data)
			if len(chunks) < tt.minChunks {
				t.Errorf("expected at least %d chunks, got %d", tt.minChunks, len(chunks))
			}

			// For printable ASCII (no escaping needed), check length preservation
			if tt.data != nil && isAllPrintable(tt.data) {
				totalLen := 0
				for _, chunk := range chunks {
					totalLen += len(chunk)
				}
				if totalLen != len(tt.data) {
					t.Errorf("total length mismatch for printable data: got %d, expected %d", totalLen, len(tt.data))
				}
			}
		})
	}
}

func isAllPrintable(data []byte) bool {
	for _, b := range data {
		if b < 32 || b > 126 || b == '\\' || b == '"' {
			return false
		}
	}
	return true
}

func TestServerCodecClientCodecRoundTrip(t *testing.T) {
	serverCodec := NewServerCodec("example.com", 1232)
	clientCodec := NewClientCodec("example.com", 1232)

	// Create medium-sized data with printable ASCII characters
	// Note: miekg/dns escapes control characters (bytes < 32) and certain special characters
	// in TXT records, so we use printable ASCII for reliable round-trip testing.
	// For binary data transport, consider base64 encoding the payload.
	mediumData := make([]byte, 100)
	for i := range mediumData {
		mediumData[i] = byte('A' + (i % 26)) // Printable ASCII letters
	}

	testCases := []struct {
		name         string
		queryData    []byte
		responseData []byte
	}{
		{"small", []byte("hello"), []byte("world")},
		{"medium", mediumData, mediumData},
		{"empty query", nil, []byte("response only")},
		{"empty response", []byte("query only"), nil},
		{"alphanumeric", []byte("Test123ABC"), []byte("Response456XYZ")},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			// Client encodes query
			rawQuery, queryID, err := clientCodec.EncodeQuery(tc.queryData)
			if err != nil {
				t.Fatalf("EncodeQuery failed: %v", err)
			}

			// Server decodes query
			decodedData, decodedID, rcode, err := serverCodec.DecodeQuery(rawQuery)
			if err != nil {
				t.Fatalf("DecodeQuery failed: %v", err)
			}

			if decodedID != queryID {
				t.Errorf("query ID mismatch")
			}

			if rcode != RcodeSuccess {
				t.Errorf("unexpected rcode: %d", rcode)
			}

			if !bytes.Equal(decodedData, tc.queryData) {
				t.Errorf("query data mismatch: got %v, expected %v", decodedData, tc.queryData)
			}

			// Server encodes response
			var respRcode int
			if tc.responseData == nil {
				respRcode = RcodeNameError
			} else {
				respRcode = RcodeSuccess
			}

			rawResponse, err := serverCodec.EncodeResponseFromQuery(rawQuery, tc.responseData, respRcode)
			if err != nil {
				t.Fatalf("EncodeResponseFromQuery failed: %v", err)
			}

			// Client decodes response
			clientData, clientRcode, err := clientCodec.DecodeResponse(rawResponse)
			if err != nil {
				t.Fatalf("DecodeResponse failed: %v", err)
			}

			if clientRcode != respRcode {
				t.Errorf("response rcode mismatch: got %d, expected %d", clientRcode, respRcode)
			}

			if respRcode == RcodeSuccess && !bytes.Equal(clientData, tc.responseData) {
				t.Errorf("response data mismatch: got %v, expected %v", clientData, tc.responseData)
			}
		})
	}
}

func BenchmarkServerCodecDecodeQuery(b *testing.B) {
	serverCodec := NewServerCodec("example.com", 1232)
	clientCodec := NewClientCodec("example.com", 1232)

	testData := []byte("This is test data for benchmarking the DNS decoding")
	rawQuery, _, err := clientCodec.EncodeQuery(testData)
	if err != nil {
		b.Fatal(err)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _, _, err := serverCodec.DecodeQuery(rawQuery)
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkServerCodecEncodeResponse(b *testing.B) {
	serverCodec := NewServerCodec("example.com", 1232)
	responseData := []byte("This is response data for benchmarking the DNS encoding")

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, err := serverCodec.EncodeResponse(12345, "test.example.com.", responseData, RcodeSuccess)
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkServerCodecProcessQuery(b *testing.B) {
	serverCodec := NewServerCodec("example.com", 1232)
	clientCodec := NewClientCodec("example.com", 1232)

	testData := []byte("test query data")
	rawQuery, _, err := clientCodec.EncodeQuery(testData)
	if err != nil {
		b.Fatal(err)
	}

	responseData := []byte("test response data")
	handler := func(quicData []byte) ([]byte, error) {
		return responseData, nil
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, err := serverCodec.ProcessQuery(rawQuery, handler)
		if err != nil {
			b.Fatal(err)
		}
	}
}
