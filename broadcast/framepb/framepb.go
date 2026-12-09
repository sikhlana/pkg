// Package framepb holds the protobuf frame every broadcast travels in, generated from
// saifmahmud/pkg/broadcast/v1/frame.proto. The broadcast core frames and unframes messages itself; connectors carry a
// frame's bytes without reading them.
package framepb

//go:generate buf generate
