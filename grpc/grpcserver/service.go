package grpcserver

import "connectrpc.com/connect/v2"

// Service registers its procedures on a server's [connect.Server], usually by calling its generated register function
// with itself. Register panics as connect does on a procedure registered twice; the [Provider] recovers that, or any
// other panic while registering, into [ErrServiceRegistration].
type Service interface {
	Register(s *connect.Server)
}

// RegisterFunc adapts a function to a [Service]: Register calls it with the server's [connect.Server].
type RegisterFunc func(s *connect.Server)

// Register calls f.
func (f RegisterFunc) Register(s *connect.Server) {
	f(s)
}
