.PHONY: all build clean test test-coverage test-unit test-integration test-e2e test-all bench bench-protocol bench-dns bench-throughput bench-save lint fmt vet install help profile

# Build variables
BINARY_CLIENT=dns-go-client
BINARY_SERVER=dns-go-server
BUILD_DIR=bin
GO=go
GOFLAGS=-v
LDFLAGS=-ldflags="-s -w"

# Coverage
COVERAGE_DIR=coverage
COVERAGE_FILE=$(COVERAGE_DIR)/coverage.out
COVERAGE_HTML=$(COVERAGE_DIR)/coverage.html

# Benchmark
BENCH_DIR=bench_results
BENCH_FILE=$(BENCH_DIR)/bench.txt

all: clean lint test build

help:
	@echo "Available targets:"
	@echo "  build            - Build both client and server binaries"
	@echo "  clean            - Remove build artifacts"
	@echo "  test             - Run all tests (unit + integration)"
	@echo "  test-unit        - Run unit tests only"
	@echo "  test-integration - Run integration tests"
	@echo "  test-e2e         - Run end-to-end tests"
	@echo "  test-all         - Run all tests (unit + integration + e2e)"
	@echo "  test-coverage    - Run tests with coverage report"
	@echo "  bench            - Run all benchmarks"
	@echo "  bench-protocol   - Run protocol benchmarks only"
	@echo "  bench-dns        - Run DNS codec benchmarks only"
	@echo "  bench-throughput - Run throughput benchmarks only"
	@echo "  bench-save       - Run benchmarks and save results"
	@echo "  profile          - Run CPU and memory profiling"
	@echo "  lint             - Run golangci-lint"
	@echo "  fmt              - Format code"
	@echo "  vet              - Run go vet"
	@echo "  install          - Install binaries to $$GOPATH/bin"

build: build-client build-server

build-client:
	@echo "Building $(BINARY_CLIENT)..."
	@mkdir -p $(BUILD_DIR)
	$(GO) build $(GOFLAGS) $(LDFLAGS) -o $(BUILD_DIR)/$(BINARY_CLIENT) ./cmd/dns-go-client

build-server:
	@echo "Building $(BINARY_SERVER)..."
	@mkdir -p $(BUILD_DIR)
	$(GO) build $(GOFLAGS) $(LDFLAGS) -o $(BUILD_DIR)/$(BINARY_SERVER) ./cmd/dns-go-server

clean:
	@echo "Cleaning..."
	@rm -rf $(BUILD_DIR)
	@rm -rf $(COVERAGE_DIR)
	@rm -rf $(BENCH_DIR)
	@$(GO) clean

test: test-unit test-integration

test-all: test-unit test-integration test-e2e

test-unit:
	@echo "Running unit tests..."
	$(GO) test -v -race -short ./pkg/...

test-integration:
	@echo "Running integration tests..."
	$(GO) test -v -race ./test/integration/...

test-e2e:
	@echo "Running E2E tests..."
	$(GO) test -v -race ./test/e2e/...

test-coverage:
	@echo "Running tests with coverage..."
	@mkdir -p $(COVERAGE_DIR)
	$(GO) test -v -race -coverprofile=$(COVERAGE_FILE) -covermode=atomic ./pkg/...
	$(GO) tool cover -html=$(COVERAGE_FILE) -o $(COVERAGE_HTML)
	@echo "Coverage report: $(COVERAGE_HTML)"
	@$(GO) tool cover -func=$(COVERAGE_FILE) | grep total

bench:
	@echo "Running all benchmarks..."
	$(GO) test -bench=. -benchmem -run=^$$ ./test/benchmark/... ./pkg/...

bench-protocol:
	@echo "Running protocol benchmarks..."
	$(GO) test -bench='Dotify|Encode|Decode' -benchmem -run=^$$ ./test/benchmark/...

bench-dns:
	@echo "Running DNS codec benchmarks..."
	$(GO) test -bench='DNS' -benchmem -run=^$$ ./test/benchmark/...

bench-throughput:
	@echo "Running throughput benchmarks..."
	$(GO) test -bench='Throughput|Latency' -benchmem -run=^$$ ./test/benchmark/...

bench-save:
	@echo "Running benchmarks and saving results..."
	@mkdir -p $(BENCH_DIR)
	$(GO) test -bench=. -benchmem -run=^$$ ./test/benchmark/... | tee $(BENCH_FILE)
	@echo "Benchmark results saved to: $(BENCH_FILE)"

profile:
	@echo "Running CPU and memory profiling..."
	@mkdir -p $(COVERAGE_DIR)
	$(GO) test -bench=BenchmarkDNSRoundTrip -benchmem -cpuprofile=$(COVERAGE_DIR)/cpu.prof -memprofile=$(COVERAGE_DIR)/mem.prof ./test/benchmark/...
	@echo "CPU profile: $(COVERAGE_DIR)/cpu.prof"
	@echo "Memory profile: $(COVERAGE_DIR)/mem.prof"
	@echo "View with: go tool pprof $(COVERAGE_DIR)/cpu.prof"

lint:
	@echo "Running golangci-lint..."
	@which golangci-lint > /dev/null || (echo "golangci-lint not installed. Run: curl -sSfL https://raw.githubusercontent.com/golangci/golangci-lint/master/install.sh | sh -s -- -b $$(go env GOPATH)/bin v1.55.2" && exit 1)
	golangci-lint run ./...

fmt:
	@echo "Formatting code..."
	$(GO) fmt ./...

vet:
	@echo "Running go vet..."
	$(GO) vet ./...

install:
	@echo "Installing binaries..."
	$(GO) install $(LDFLAGS) ./cmd/dns-go-client
	$(GO) install $(LDFLAGS) ./cmd/dns-go-server

# Development helpers
dev-deps:
	@echo "Installing development dependencies..."
	$(GO) install github.com/golangci/golangci-lint/cmd/golangci-lint@latest
	$(GO) install github.com/securego/gosec/v2/cmd/gosec@latest

# Quick development cycle
dev: fmt vet test-unit

# CI target
ci: lint test test-coverage

# Generate test certificates
gen-certs:
	@echo "Generating test certificates..."
	@mkdir -p test/certs
	openssl req -x509 -newkey rsa:4096 -keyout test/certs/key.pem -out test/certs/cert.pem -days 365 -nodes -subj "/CN=test.example.com"

# Verify coverage threshold
check-coverage:
	@echo "Checking coverage threshold (80%)..."
	@mkdir -p $(COVERAGE_DIR)
	$(GO) test -coverprofile=$(COVERAGE_FILE) -covermode=atomic ./pkg/... 2>/dev/null
	@coverage=$$($(GO) tool cover -func=$(COVERAGE_FILE) | grep total | awk '{print $$3}' | sed 's/%//'); \
	echo "Total coverage: $${coverage}%"; \
	if [ $$(echo "$${coverage} < 80" | bc -l) -eq 1 ]; then \
		echo "ERROR: Coverage $${coverage}% is below 80% threshold"; \
		exit 1; \
	else \
		echo "OK: Coverage meets 80% threshold"; \
	fi

# Run tests with verbose output and timing
test-verbose:
	@echo "Running tests with verbose output..."
	$(GO) test -v -race -count=1 ./pkg/... ./test/...

# Run specific package tests
test-pkg:
	@echo "Usage: make test-pkg PKG=client"
	@echo "Running tests for pkg/$(PKG)..."
	$(GO) test -v -race ./pkg/$(PKG)/...

# Fuzz testing
fuzz:
	@echo "Running fuzz tests (30 seconds each)..."
	$(GO) test -fuzz=FuzzDotify -fuzztime=30s ./pkg/protocol/...
	$(GO) test -fuzz=FuzzEncodeData -fuzztime=30s ./pkg/protocol/...
