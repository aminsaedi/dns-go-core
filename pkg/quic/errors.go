package quic

import (
	"errors"
	"fmt"
)

// Common QUIC errors.
var (
	// ErrConnectionClosed indicates the connection was closed.
	ErrConnectionClosed = errors.New("quic: connection closed")

	// ErrStreamClosed indicates the stream was closed.
	ErrStreamClosed = errors.New("quic: stream closed")

	// ErrHandshakeTimeout indicates the handshake timed out.
	ErrHandshakeTimeout = errors.New("quic: handshake timeout")

	// ErrIdleTimeout indicates the connection timed out due to inactivity.
	ErrIdleTimeout = errors.New("quic: idle timeout")

	// ErrConnectionRejected indicates the connection was rejected by the server.
	ErrConnectionRejected = errors.New("quic: connection rejected")

	// ErrTLSHandshakeFailed indicates the TLS handshake failed.
	ErrTLSHandshakeFailed = errors.New("quic: TLS handshake failed")

	// ErrMaxPathsReached indicates the maximum number of paths has been reached.
	ErrMaxPathsReached = errors.New("quic: maximum number of paths reached")

	// ErrPathValidationFailed indicates path validation failed.
	ErrPathValidationFailed = errors.New("quic: path validation failed")

	// ErrNoAvailablePaths indicates no paths are available for sending.
	ErrNoAvailablePaths = errors.New("quic: no available paths")

	// ErrTransportNotReady indicates the transport is not ready.
	ErrTransportNotReady = errors.New("quic: transport not ready")

	// ErrServerClosed indicates the server was closed.
	ErrServerClosed = errors.New("quic: server closed")

	// ErrClientClosed indicates the client was closed.
	ErrClientClosed = errors.New("quic: client closed")
)

// ErrInvalidConfig represents a configuration validation error.
type ErrInvalidConfig struct {
	Field  string
	Reason string
}

func (e ErrInvalidConfig) Error() string {
	return fmt.Sprintf("quic: invalid config for %s: %s", e.Field, e.Reason)
}

// ApplicationError represents a QUIC application-level error.
type ApplicationError struct {
	Code    uint64
	Message string
	Remote  bool
}

func (e *ApplicationError) Error() string {
	direction := "local"
	if e.Remote {
		direction = "remote"
	}
	if e.Message != "" {
		return fmt.Sprintf("quic: %s application error 0x%x: %s", direction, e.Code, e.Message)
	}
	return fmt.Sprintf("quic: %s application error 0x%x", direction, e.Code)
}

// TransportError represents a QUIC transport-level error.
type TransportError struct {
	Code    uint64
	Message string
	Remote  bool
}

func (e *TransportError) Error() string {
	direction := "local"
	if e.Remote {
		direction = "remote"
	}
	if e.Message != "" {
		return fmt.Sprintf("quic: %s transport error 0x%x: %s", direction, e.Code, e.Message)
	}
	return fmt.Sprintf("quic: %s transport error 0x%x", direction, e.Code)
}

// IsConnectionClosed returns true if the error indicates a closed connection.
func IsConnectionClosed(err error) bool {
	return errors.Is(err, ErrConnectionClosed)
}

// IsStreamClosed returns true if the error indicates a closed stream.
func IsStreamClosed(err error) bool {
	return errors.Is(err, ErrStreamClosed)
}

// IsTimeout returns true if the error indicates a timeout.
func IsTimeout(err error) bool {
	return errors.Is(err, ErrHandshakeTimeout) || errors.Is(err, ErrIdleTimeout)
}

// IsApplicationError returns true if the error is an application-level error.
func IsApplicationError(err error) bool {
	var appErr *ApplicationError
	return errors.As(err, &appErr)
}

// IsTransportError returns true if the error is a transport-level error.
func IsTransportError(err error) bool {
	var transportErr *TransportError
	return errors.As(err, &transportErr)
}

// GetApplicationError extracts the ApplicationError from an error, if present.
func GetApplicationError(err error) *ApplicationError {
	var appErr *ApplicationError
	if errors.As(err, &appErr) {
		return appErr
	}
	return nil
}

// GetTransportError extracts the TransportError from an error, if present.
func GetTransportError(err error) *TransportError {
	var transportErr *TransportError
	if errors.As(err, &transportErr) {
		return transportErr
	}
	return nil
}
