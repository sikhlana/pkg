package httpbroadcast

import (
	"errors"
	"fmt"
)

var (
	// ErrNoAuthentication fails opening the subscribe half when the server neither requires and verifies client
	// certificates nor accepts any pre-shared key, since it would accept frames from anyone who can reach it.
	ErrNoAuthentication = errors.New("no peer authentication configured")

	// ErrNoPeers fails a broadcast whose service name resolves to no address. The error carries the name.
	ErrNoPeers = errors.New("no peers found")

	// ErrPeerRefused is a peer's failure to accept a frame: it answered with a status other than 202 Accepted, or
	// still answered 503 Service Unavailable once the retries ran out. The error carries the peer and the status.
	ErrPeerRefused = errors.New("peer refused the frame")

	// ErrNoPeerName fails opening the subscribe half when peers authenticate by client certificate alone and
	// subscribe.peer_name is empty, since any certificate the client CA issued, another workload's included, would
	// then do.
	ErrNoPeerName = errors.New("no peer name for client certificates")

	// ErrPortMismatch fails validation, under http.subscribe.port, for a subscribe.port other than publish.port: peers
	// are dialled on publish.port, so a server listening elsewhere never receives a frame.
	ErrPortMismatch = errors.New("subscribe.port differs from publish.port")
)

// statusError is a peer's answer other than 202 Accepted. It matches ErrPeerRefused, and keeps the status code so a
// failure can be told apart by cause.
type statusError struct {
	code   int
	status string
}

// Error returns ErrPeerRefused's message followed by the status.
func (e *statusError) Error() string {
	return fmt.Sprintf("%s: %s", ErrPeerRefused, e.status)
}

// Unwrap returns ErrPeerRefused.
func (*statusError) Unwrap() error {
	return ErrPeerRefused
}
