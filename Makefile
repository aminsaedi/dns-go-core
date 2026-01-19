.PHONY: all build clean test test-coverage test-unit test-integration test-e2e bench lint fmt vet install help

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

all: clean lint test build

help:
	@echo "Available targets:"
	@echo "  build            - Build both client and server binaries"
	@echo "  clean            - Remove build artifacts"
	@echo "  test             - Run all tests"
	@echo "  test-unit        - Run unit tests only"
	@echo "  test-integration - Run integration tests"
	@echo "  test-e2e         - Run end-to-end tests"
	@echo "  test-coverage    - Run tests with coverage report"
	@echo "  bench            - Run benchmarks"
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
	@$(GO) clean

test: test-unit test-integration

test-unit:
	@echo "Running unit tests..."
	$(GO) test -v -race -short ./...

test-integration:
	@echo "Running integration tests..."
	$(GO) test -v -race -run Integration ./test/integration/...

test-e2e:
	@echo "Running E2E tests..."
	$(GO) test -v -race ./test/e2e/...

test-coverage:
	@echo "Running tests with coverage..."
	@mkdir -p $(COVERAGE_DIR)
	$(GO) test -v -race -coverprofile=$(COVERAGE_FILE) -covermode=atomic ./...
	$(GO) tool cover -html=$(COVERAGE_FILE) -o $(COVERAGE_HTML)
	@echo "Coverage report: $(COVERAGE_HTML)"
	@$(GO) tool cover -func=$(COVERAGE_FILE) | grep total

bench:
	@echo "Running benchmarks..."
	$(GO) test -bench=. -benchmem -run=^$$ ./...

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
