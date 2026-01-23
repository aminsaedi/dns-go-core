package dns

import (
	"testing"
	"time"

	"github.com/miekg/dns"
)

func TestDefaultConfig(t *testing.T) {
	cfg := DefaultConfig()

	if cfg == nil {
		t.Fatal("DefaultConfig returned nil")
	}

	if cfg.EDNS0UDPSize != 1232 {
		t.Errorf("expected EDNS0UDPSize 1232, got %d", cfg.EDNS0UDPSize)
	}

	if cfg.Timeout != 2*time.Second {
		t.Errorf("expected Timeout 2s, got %v", cfg.Timeout)
	}

	if cfg.MaxRetries != 3 {
		t.Errorf("expected MaxRetries 3, got %d", cfg.MaxRetries)
	}
}

func TestMessagePool(t *testing.T) {
	pool := NewMessagePool()

	// Get a message
	m := pool.Get()
	if m == nil {
		t.Fatal("pool.Get() returned nil")
	}

	// Verify it's reset
	if m.ID != 0 || m.IsQuery || m.Name != "" || m.Rcode != 0 {
		t.Error("message not properly reset")
	}

	// Set some values
	m.ID = 12345
	m.IsQuery = true
	m.Name = "test.example.com"
	m.Rcode = RcodeSuccess
	m.SetData([]byte("test data"))

	// Put it back
	pool.Put(m)

	// Get another message
	m2 := pool.Get()
	if m2 == nil {
		t.Fatal("pool.Get() returned nil")
	}

	// Should be reset
	if m2.ID != 0 || m2.IsQuery || m2.Name != "" || len(m2.Data) != 0 {
		t.Error("reused message not properly reset")
	}
}

func TestMessageSetData(t *testing.T) {
	m := &Message{
		Data: make([]byte, 0, 512),
	}

	testData := []byte("hello world")
	m.SetData(testData)

	if string(m.Data) != string(testData) {
		t.Errorf("expected %q, got %q", testData, m.Data)
	}

	// Set new data
	newData := []byte("new data")
	m.SetData(newData)

	if string(m.Data) != string(newData) {
		t.Errorf("expected %q, got %q", newData, m.Data)
	}
}

func TestCreateEDNS0OPT(t *testing.T) {
	opt := CreateEDNS0OPT(1232)

	if opt == nil {
		t.Fatal("CreateEDNS0OPT returned nil")
	}

	if opt.Hdr.Name != "." {
		t.Errorf("expected name '.', got %q", opt.Hdr.Name)
	}

	if opt.Hdr.Rrtype != dns.TypeOPT {
		t.Errorf("expected type OPT, got %d", opt.Hdr.Rrtype)
	}

	if opt.UDPSize() != 1232 {
		t.Errorf("expected UDP size 1232, got %d", opt.UDPSize())
	}
}

func TestParseDNSMessage(t *testing.T) {
	// Create a valid DNS query
	msg := &dns.Msg{
		MsgHdr: dns.MsgHdr{
			Id:               12345,
			RecursionDesired: true,
		},
		Question: []dns.Question{
			{
				Name:   "test.example.com.",
				Qtype:  dns.TypeTXT,
				Qclass: dns.ClassINET,
			},
		},
	}

	packed, err := msg.Pack()
	if err != nil {
		t.Fatalf("failed to pack message: %v", err)
	}

	// Parse it back
	parsed, err := ParseDNSMessage(packed)
	if err != nil {
		t.Fatalf("ParseDNSMessage failed: %v", err)
	}

	if parsed.Id != msg.Id {
		t.Errorf("expected ID %d, got %d", msg.Id, parsed.Id)
	}

	if len(parsed.Question) != 1 {
		t.Fatalf("expected 1 question, got %d", len(parsed.Question))
	}

	if parsed.Question[0].Name != msg.Question[0].Name {
		t.Errorf("expected name %q, got %q", msg.Question[0].Name, parsed.Question[0].Name)
	}
}

func TestParseDNSMessageInvalid(t *testing.T) {
	_, err := ParseDNSMessage([]byte{0x00, 0x01, 0x02})
	if err == nil {
		t.Error("expected error for invalid message, got nil")
	}
}

func TestValidateQuery(t *testing.T) {
	tests := []struct {
		name      string
		msg       *dns.Msg
		wantError error
	}{
		{
			name: "valid TXT query",
			msg: &dns.Msg{
				Question: []dns.Question{
					{Name: "test.example.com.", Qtype: dns.TypeTXT, Qclass: dns.ClassINET},
				},
			},
			wantError: nil,
		},
		{
			name: "response instead of query",
			msg: &dns.Msg{
				MsgHdr: dns.MsgHdr{Response: true},
				Question: []dns.Question{
					{Name: "test.example.com.", Qtype: dns.TypeTXT, Qclass: dns.ClassINET},
				},
			},
			wantError: ErrResponseNotQuery,
		},
		{
			name: "wrong question count",
			msg: &dns.Msg{
				Question: []dns.Question{},
			},
			wantError: ErrInvalidQuestionCount,
		},
		{
			name: "wrong query type",
			msg: &dns.Msg{
				Question: []dns.Question{
					{Name: "test.example.com.", Qtype: dns.TypeA, Qclass: dns.ClassINET},
				},
			},
			wantError: ErrInvalidQueryType,
		},
		{
			name: "wrong query class",
			msg: &dns.Msg{
				Question: []dns.Question{
					{Name: "test.example.com.", Qtype: dns.TypeTXT, Qclass: dns.ClassCHAOS},
				},
			},
			wantError: ErrInvalidQueryClass,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateQuery(tt.msg, "example.com")
			if err != tt.wantError {
				t.Errorf("ValidateQuery() error = %v, want %v", err, tt.wantError)
			}
		})
	}
}

func TestValidateResponse(t *testing.T) {
	tests := []struct {
		name      string
		msg       *dns.Msg
		wantError error
	}{
		{
			name: "valid response",
			msg: &dns.Msg{
				MsgHdr: dns.MsgHdr{Response: true},
			},
			wantError: nil,
		},
		{
			name:      "query instead of response",
			msg:       &dns.Msg{},
			wantError: ErrResponseNotQuery,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateResponse(tt.msg)
			if err != tt.wantError {
				t.Errorf("ValidateResponse() error = %v, want %v", err, tt.wantError)
			}
		})
	}
}

func TestIsDomainMatch(t *testing.T) {
	tests := []struct {
		queryName string
		domain    string
		want      bool
	}{
		{"test.example.com", "example.com", true},
		{"test.example.com.", "example.com", true},
		{"test.example.com", "example.com.", true},
		{"example.com", "example.com", true},
		{"sub.test.example.com", "example.com", true},
		{"test.other.com", "example.com", false},
		{"example.com.evil.com", "example.com", false},
		{"notexample.com", "example.com", false},
		{"", "example.com", false},
		{"test.example.com", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.queryName+"/"+tt.domain, func(t *testing.T) {
			got := IsDomainMatch(tt.queryName, tt.domain)
			if got != tt.want {
				t.Errorf("IsDomainMatch(%q, %q) = %v, want %v", tt.queryName, tt.domain, got, tt.want)
			}
		})
	}
}

func TestExtractTXTData(t *testing.T) {
	tests := []struct {
		name    string
		msg     *dns.Msg
		want    []byte
		wantErr error
	}{
		{
			name: "single TXT record",
			msg: &dns.Msg{
				Answer: []dns.RR{
					&dns.TXT{
						Hdr: dns.RR_Header{Rrtype: dns.TypeTXT},
						Txt: []string{"hello world"},
					},
				},
			},
			want:    []byte("hello world"),
			wantErr: nil,
		},
		{
			name: "multiple strings in TXT",
			msg: &dns.Msg{
				Answer: []dns.RR{
					&dns.TXT{
						Hdr: dns.RR_Header{Rrtype: dns.TypeTXT},
						Txt: []string{"hello", " ", "world"},
					},
				},
			},
			want:    []byte("hello world"),
			wantErr: nil,
		},
		{
			name: "no answers",
			msg: &dns.Msg{
				Answer: []dns.RR{},
			},
			want:    nil,
			wantErr: ErrNoData,
		},
		{
			name: "wrong record type",
			msg: &dns.Msg{
				Answer: []dns.RR{
					&dns.A{Hdr: dns.RR_Header{Rrtype: dns.TypeA}},
				},
			},
			want:    nil,
			wantErr: ErrInvalidAnswerCount,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ExtractTXTData(tt.msg)
			if err != tt.wantErr {
				t.Errorf("ExtractTXTData() error = %v, want %v", err, tt.wantErr)
				return
			}
			if string(got) != string(tt.want) {
				t.Errorf("ExtractTXTData() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestGetQueryType(t *testing.T) {
	if GetQueryType(dns.TypeTXT) != "TXT" {
		t.Error("GetQueryType(TXT) should return 'TXT'")
	}
	if GetQueryType(dns.TypeA) != "A" {
		t.Error("GetQueryType(A) should return 'A'")
	}
}

func TestUnescapeTXTString(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  []byte
	}{
		{
			name:  "plain text",
			input: "hello world",
			want:  []byte("hello world"),
		},
		{
			name:  "escaped CR LF",
			input: "HTTP/1.0 200 OK\\013\\010Server: Test",
			want:  []byte("HTTP/1.0 200 OK\r\nServer: Test"),
		},
		{
			name:  "escaped backslash",
			input: "path\\\\to\\\\file",
			want:  []byte("path\\to\\file"),
		},
		{
			name:  "escaped quote",
			input: `{\"status\":\"ok\"}`,
			want:  []byte(`{"status":"ok"}`),
		},
		{
			name:  "mixed escapes",
			input: "line1\\013\\010{\\\"key\\\":\\\"value\\\"}",
			want:  []byte("line1\r\n{\"key\":\"value\"}"),
		},
		{
			name:  "null byte",
			input: "before\\000after",
			want:  []byte("before\x00after"),
		},
		{
			name:  "high byte value",
			input: "byte\\255here",
			want:  []byte("byte\xffhere"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := unescapeTXTString(tt.input)
			if string(got) != string(tt.want) {
				t.Errorf("unescapeTXTString(%q) = %q (hex: %x), want %q (hex: %x)",
					tt.input, got, got, tt.want, tt.want)
			}
		})
	}
}

func TestGetRcodeString(t *testing.T) {
	if GetRcodeString(RcodeSuccess) != "NOERROR" {
		t.Error("GetRcodeString(Success) should return 'NOERROR'")
	}
	if GetRcodeString(RcodeNameError) != "NXDOMAIN" {
		t.Error("GetRcodeString(NameError) should return 'NXDOMAIN'")
	}
}
