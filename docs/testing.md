# Testing Guide

## Overview

dns-go-core maintains a comprehensive test suite with >80% code coverage. This document describes the testing strategy, how to run tests, and guidelines for writing new tests.

## Test Pyramid

```
        /\
       /E2E\        (10% - End-to-end tests)
      /------\
     /  Int   \     (20% - Integration tests)
    /----------\
   /   Unit     \   (70% - Unit tests)
  /--------------\
```

## Running Tests

### Quick Commands

```bash
# Run all tests (unit + integration)
make test

# Run only unit tests
make test-unit

# Run integration tests
make test-integration

# Run end-to-end tests
make test-e2e

# Run all tests including E2E
make test-all

# Run tests with coverage report
make test-coverage

# Run tests for a specific package
make test-pkg PKG=client

# Run tests with verbose output
make test-verbose
```

### Coverage Report

```bash
# Generate coverage report
make test-coverage

# View HTML coverage report
open coverage/coverage.html

# Check coverage meets 80% threshold
make check-coverage
```

### Running Specific Tests

```bash
# Run a specific test
go test -v ./pkg/protocol/... -run TestDotify

# Run tests matching a pattern
go test -v ./pkg/... -run "Test.*Encode"

# Run with race detector
go test -race ./pkg/...
```

## Unit Tests

### Location

Unit tests are co-located with the code they test:

```
pkg/
├── protocol/
│   ├── encoding.go
│   ├── encoding_test.go     # Tests for encoding.go
│   ├── inline_dots.go
│   └── inline_dots_test.go  # Tests for inline_dots.go
```

### Writing Unit Tests

Follow table-driven test patterns:

```go
func TestDotify(t *testing.T) {
    tests := []struct {
        name  string
        input string
        want  string
    }{
        {"empty", "", ""},
        {"short", "ABC", "ABC"},
        {"exact_57", strings.Repeat("A", 57), strings.Repeat("A", 57)},
        {"58_chars", strings.Repeat("A", 58), strings.Repeat("A", 57) + ".A"},
    }

    for _, tt := range tests {
        t.Run(tt.name, func(t *testing.T) {
            got := Dotify(tt.input)
            if got != tt.want {
                t.Errorf("Dotify(%q) = %q, want %q", tt.input, got, tt.want)
            }
        })
    }
}
```

### Mocking

Use interfaces for mockable dependencies:

```go
// Define interface
type DNSCodec interface {
    Encode(data []byte) ([]byte, error)
    Decode(data []byte) ([]byte, error)
}

// Mock implementation for tests
type mockCodec struct {
    encodeFunc func([]byte) ([]byte, error)
    decodeFunc func([]byte) ([]byte, error)
}

func (m *mockCodec) Encode(data []byte) ([]byte, error) {
    return m.encodeFunc(data)
}
```

### Test Utilities

Use helpers from `internal/testutil`:

```go
import "github.com/aminsaedi/dns-go-core/internal/testutil"

func TestSomething(t *testing.T) {
    // Create test certificates
    cert, key := testutil.GenerateTestCert(t)

    // Create test config
    config := testutil.DefaultTestConfig()
}
```

## Integration Tests

### Location

```
test/
└── integration/
    └── integration_test.go
```

### Running Integration Tests

```bash
make test-integration
```

### Writing Integration Tests

Integration tests verify component interactions:

```go
func TestClientServerIntegration(t *testing.T) {
    if testing.Short() {
        t.Skip("skipping integration test in short mode")
    }

    // Start server
    server, err := startTestServer(t)
    require.NoError(t, err)
    defer server.Stop()

    // Start client
    client, err := startTestClient(t, server.Addr())
    require.NoError(t, err)
    defer client.Stop()

    // Verify communication
    // ...
}
```

## End-to-End Tests

### Location

```
test/
└── e2e/
    └── e2e_test.go
```

### Running E2E Tests

```bash
make test-e2e
```

### E2E Test Infrastructure

E2E tests require:
1. Test certificates (`test/certs/`)
2. Echo server (`test/scripts/echo_server.go`)

```bash
# Generate test certificates
make gen-certs

# Certificates are located at:
# test/certs/server.crt
# test/certs/server.key
```

## Benchmarks

### Location

```
test/
└── benchmark/
    └── benchmark_test.go
```

### Running Benchmarks

```bash
# Run all benchmarks
make bench

# Run protocol benchmarks
make bench-protocol

# Run DNS benchmarks
make bench-dns

# Run throughput benchmarks
make bench-throughput

# Save benchmark results
make bench-save
```

### Writing Benchmarks

```go
func BenchmarkDotify(b *testing.B) {
    data := strings.Repeat("A", 1000)
    b.ResetTimer()

    for i := 0; i < b.N; i++ {
        _ = Dotify(data)
    }
}

func BenchmarkEncodeDecode(b *testing.B) {
    data := make([]byte, 1024)
    rand.Read(data)
    b.ResetTimer()

    for i := 0; i < b.N; i++ {
        encoded := Encode(data)
        _, _ = Decode(encoded)
    }
}
```

### Benchmark Memory

```bash
go test -bench=. -benchmem ./test/benchmark/...
```

## Fuzzing

### Running Fuzz Tests

```bash
# Run all fuzz tests (30 seconds each)
make fuzz

# Run specific fuzz test
go test -fuzz=FuzzDotify -fuzztime=1m ./pkg/protocol/...
```

### Writing Fuzz Tests

```go
func FuzzDotify(f *testing.F) {
    // Seed corpus
    f.Add("")
    f.Add("A")
    f.Add(strings.Repeat("A", 57))
    f.Add(strings.Repeat("A", 114))

    f.Fuzz(func(t *testing.T, input string) {
        // Test round-trip
        dotified := Dotify(input)
        undotified := Undotify(dotified)

        if undotified != input {
            t.Errorf("round-trip failed: input=%q, got=%q", input, undotified)
        }
    })
}
```

## Profiling

### CPU and Memory Profiling

```bash
# Run profiling
make profile

# View CPU profile
go tool pprof coverage/cpu.prof

# View memory profile
go tool pprof coverage/mem.prof
```

### Interactive Profiling

```bash
# Start pprof web UI
go tool pprof -http=:8080 coverage/cpu.prof
```

## Test Coverage

### Coverage Requirements

- Minimum overall coverage: 80%
- All new code must include tests
- Critical paths (encoding, QUIC) should have >90% coverage

### Checking Coverage

```bash
# Generate and check coverage
make check-coverage

# View detailed coverage by function
go tool cover -func=coverage/coverage.out

# View coverage in browser
go tool cover -html=coverage/coverage.out
```

## CI/CD Pipeline

The GitHub Actions CI pipeline runs:

1. **Lint** - `golangci-lint run ./...`
2. **Test** - Unit tests on Linux, macOS, Windows
3. **Coverage** - Coverage report uploaded to Codecov
4. **Integration** - Integration tests
5. **Build** - Cross-platform binaries

### Running CI Locally

```bash
# Run the same checks as CI
make ci
```

## Test Best Practices

### Do

- Use table-driven tests for comprehensive coverage
- Test edge cases (empty input, max values, nil)
- Use subtests (`t.Run`) for better organization
- Clean up resources with `defer`
- Use `testing.Short()` to skip slow tests
- Use parallel tests when safe (`t.Parallel()`)
- Test error conditions, not just happy paths

### Don't

- Don't test implementation details
- Don't rely on timing (use synchronization)
- Don't leave test resources running
- Don't ignore race detector warnings
- Don't hardcode ports (use port 0)

### Race Detection

Always run tests with the race detector:

```bash
go test -race ./...
```

Fix all race conditions before merging code.

### Test Naming

Follow Go conventions:
- `TestFunctionName` for function tests
- `TestType_Method` for method tests
- Descriptive subtest names: `t.Run("empty_input", ...)`

## Troubleshooting

### Port Already in Use

Use port 0 for automatic assignment:
```go
config.ListenAddr = "127.0.0.1:0"
```

### Flaky Tests

1. Check for race conditions (`-race`)
2. Use proper synchronization (channels, WaitGroups)
3. Increase timeouts if needed
4. Use `t.Helper()` for better error locations

### Slow Tests

1. Use `-short` flag to skip slow tests
2. Profile tests: `go test -cpuprofile=cpu.prof`
3. Parallelize independent tests

## Example Test Session

```bash
# Full test workflow
make clean                  # Clean artifacts
make lint                   # Check code quality
make test                   # Run all tests
make test-coverage          # Generate coverage
make check-coverage         # Verify 80% threshold
make bench-save             # Save benchmarks
```
