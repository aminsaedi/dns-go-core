# Contributing to dns-go-core

Thank you for your interest in contributing to dns-go-core! This document provides guidelines and instructions for contributing.

## Code of Conduct

Please be respectful and constructive in all interactions. We're building software together.

## Getting Started

### Prerequisites

- Go 1.21 or later
- Git
- Make (optional, but recommended)

### Development Setup

1. **Fork and clone the repository**
   ```bash
   git clone https://github.com/YOUR_USERNAME/dns-go-core.git
   cd dns-go-core
   ```

2. **Install dependencies**
   ```bash
   go mod download
   ```

3. **Install development tools**
   ```bash
   make dev-deps
   ```

4. **Run tests to verify setup**
   ```bash
   make test
   ```

5. **Generate test certificates** (for integration tests)
   ```bash
   make gen-certs
   ```

## Development Workflow

### 1. Create a Branch

Create a feature branch from `master`:

```bash
git checkout -b feature/your-feature-name
```

Use descriptive branch names:
- `feature/multipath-scheduling`
- `fix/race-condition-stream-close`
- `docs/architecture-update`

### 2. Make Changes

Follow our coding standards (see below). Run the development workflow frequently:

```bash
make dev  # Format, vet, and run unit tests
```

### 3. Write Tests

All new code must include tests:
- Unit tests for individual functions
- Integration tests for component interactions
- Update existing tests if behavior changes

Aim for >80% coverage on new code.

### 4. Run All Checks

Before committing, run the full CI suite:

```bash
make ci  # Lint, test, and coverage check
```

### 5. Commit Changes

Write clear, descriptive commit messages:

```
Add multipath scheduler with round-robin selection

- Implement PathManager for tracking resolver paths
- Add round-robin path selection algorithm
- Include path health monitoring
- Add comprehensive unit tests

Fixes #42
```

### 6. Submit Pull Request

1. Push your branch to your fork
2. Open a PR against `master`
3. Fill out the PR template
4. Wait for CI to pass
5. Request review

## Coding Standards

### Go Style

- Follow [Effective Go](https://golang.org/doc/effective_go)
- Use `gofmt` for formatting (run `make fmt`)
- Use meaningful variable and function names
- Keep functions focused and small

### Code Organization

- Keep related code together
- Use packages to organize by functionality
- Avoid circular dependencies
- Export only what's necessary

### Error Handling

```go
// Good: Wrap errors with context
if err != nil {
    return fmt.Errorf("failed to connect to %s: %w", addr, err)
}

// Bad: Losing error context
if err != nil {
    return errors.New("connection failed")
}
```

### Comments

```go
// Good: Explain why, not what
// Use atomic operations because stats are updated
// from multiple goroutines without holding the lock.
count := atomic.LoadUint64(&s.stats.Count)

// Bad: Stating the obvious
// Increment counter by 1
counter++
```

### Documentation

All exported types, functions, and methods must have doc comments:

```go
// Client represents a DNS tunnel client that manages TCP connections
// and forwards data through DNS queries to the tunnel server.
type Client struct {
    // ...
}

// Start begins accepting TCP connections and forwarding data.
// It returns an error if the client is already running or
// if the TCP listener fails to start.
func (c *Client) Start() error {
    // ...
}
```

## Testing Guidelines

### Unit Tests

Use table-driven tests:

```go
func TestEncode(t *testing.T) {
    tests := []struct {
        name    string
        input   []byte
        want    string
        wantErr bool
    }{
        {"empty", []byte{}, "", false},
        {"simple", []byte("hello"), "NBSWY3DP", false},
    }

    for _, tt := range tests {
        t.Run(tt.name, func(t *testing.T) {
            got, err := Encode(tt.input)
            if (err != nil) != tt.wantErr {
                t.Errorf("Encode() error = %v, wantErr %v", err, tt.wantErr)
            }
            if got != tt.want {
                t.Errorf("Encode() = %v, want %v", got, tt.want)
            }
        })
    }
}
```

### Integration Tests

Use the `testing.Short()` flag for slow tests:

```go
func TestIntegration(t *testing.T) {
    if testing.Short() {
        t.Skip("skipping integration test in short mode")
    }
    // ...
}
```

### Race Detection

Always run tests with the race detector:

```bash
go test -race ./...
```

## Pull Request Process

### PR Requirements

- [ ] All CI checks pass
- [ ] Code follows style guidelines
- [ ] Tests added/updated
- [ ] Documentation updated (if applicable)
- [ ] Commit messages are clear
- [ ] PR description explains the change

### PR Template

When opening a PR, include:

1. **Summary**: Brief description of changes
2. **Motivation**: Why is this change needed?
3. **Testing**: How was this tested?
4. **Breaking Changes**: Any breaking changes?

### Review Process

1. Maintainers will review within a few days
2. Address feedback and push updates
3. Once approved, maintainer will merge
4. Delete your branch after merge

## Reporting Issues

### Bug Reports

Include:
- Go version (`go version`)
- Operating system
- Steps to reproduce
- Expected vs actual behavior
- Error messages/logs

### Feature Requests

Include:
- Use case description
- Proposed solution (if any)
- Alternatives considered

## Project Structure

```
dns-go-core/
├── cmd/                 # CLI applications
├── pkg/                 # Public packages
│   ├── client/         # Client implementation
│   ├── server/         # Server implementation
│   ├── protocol/       # Protocol layer
│   ├── dns/            # DNS integration
│   ├── quic/           # QUIC transport
│   └── sockloop/       # Socket event loop
├── internal/           # Internal packages
├── test/               # Test suites
├── docs/               # Documentation
└── Makefile            # Build automation
```

## Makefile Targets

```bash
make help           # Show all available targets
make build          # Build binaries
make test           # Run tests
make test-coverage  # Generate coverage report
make lint           # Run linter
make fmt            # Format code
make clean          # Clean artifacts
make dev            # Quick dev cycle (fmt, vet, test)
make ci             # Full CI checks
```

## Questions?

- Open an issue for questions
- Check existing issues first
- Be patient - maintainers are volunteers

## License

By contributing, you agree that your contributions will be licensed under the MIT License.
