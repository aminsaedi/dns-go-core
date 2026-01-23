# dns-go-core Dockerfile
# Multi-stage build for minimal production image

# Build stage
FROM golang:1.22-alpine AS builder

# Version arg for embedding in binary
ARG VERSION=dev
ARG TARGETARCH

# Install build dependencies
RUN apk add --no-cache git ca-certificates

# Set working directory
WORKDIR /build

# Copy go mod files first for better caching
COPY go.mod go.sum ./
RUN go mod download

# Copy source code
COPY . .

# Build binaries with optimizations
RUN CGO_ENABLED=0 GOOS=linux GOARCH=${TARGETARCH} go build -ldflags="-s -w -X main.version=${VERSION}" -o dns-go-client ./cmd/dns-go-client
RUN CGO_ENABLED=0 GOOS=linux GOARCH=${TARGETARCH} go build -ldflags="-s -w -X main.version=${VERSION}" -o dns-go-server ./cmd/dns-go-server

# Client image
FROM alpine:3.19 AS client

# Install runtime dependencies
RUN apk add --no-cache ca-certificates

# Create non-root user
RUN adduser -D -u 1000 dnsgo

# Copy binary
COPY --from=builder /build/dns-go-client /usr/local/bin/

# Use non-root user
USER dnsgo

# Default port for TCP listener
EXPOSE 5201/tcp

ENTRYPOINT ["dns-go-client"]

# Server image
FROM alpine:3.19 AS server

# Install runtime dependencies
RUN apk add --no-cache ca-certificates

# Create non-root user
RUN adduser -D -u 1000 dnsgo

# Copy binary
COPY --from=builder /build/dns-go-server /usr/local/bin/

# Use non-root user (note: port 53 requires root or capabilities)
USER dnsgo

# Default port for DNS listener
EXPOSE 53/udp

ENTRYPOINT ["dns-go-server"]

# Combined image (default)
FROM alpine:3.19

# Install runtime dependencies
RUN apk add --no-cache ca-certificates

# Create non-root user
RUN adduser -D -u 1000 dnsgo

# Copy binaries
COPY --from=builder /build/dns-go-client /usr/local/bin/
COPY --from=builder /build/dns-go-server /usr/local/bin/

# Create directory for certificates
RUN mkdir -p /etc/dns-go && chown dnsgo:dnsgo /etc/dns-go

# Use non-root user
USER dnsgo

WORKDIR /home/dnsgo

# Expose default ports
EXPOSE 5201/tcp
EXPOSE 53/udp
