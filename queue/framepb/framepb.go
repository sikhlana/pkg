// Package framepb holds the protobuf frame a queue message travels in on a broker without properties of its own,
// generated from saifmahmud/pkg/queue/v1/frame.proto. Backends use it through queue.Message.MarshalFrame and
// queue.UnmarshalFrame.
package framepb

//go:generate buf generate
