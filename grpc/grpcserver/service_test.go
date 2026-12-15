package grpcserver_test

import (
	"context"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"

	"go.saifmahmud.name/pkg/grpc/grpcserver"
)

var (
	_ grpcserver.Service = (*readmeSites)(nil)
	_ grpcserver.Service = grpcserver.RegisterFunc(nil)
)

// readmeSites has the README's service shape, against this package's generated SitesService: it embeds the generated
// unimplemented handler, implements Register with the generated register function, and answers a coded error with a
// public message.
type readmeSites struct {
	UnimplementedSitesServiceHandler

	store map[string]string
}

func newReadmeSites(store map[string]string) *readmeSites {
	return &readmeSites{store: store}
}

func (s *readmeSites) Register(srv *connect.Server) {
	RegisterSitesServiceHandler(srv, s)
}

func (s *readmeSites) Get(_ context.Context, req *GetRequest) (*GetResponse, error) {
	name, ok := s.store[req.GetName()]

	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, "site not found")
	}

	return &GetResponse{Name: name}, nil
}

func TestTheREADMEsServiceShapeIsServed(t *testing.T) {
	t.Parallel()

	s := started(t, grpcserver.ProvideServer("grpc", plain, func() *readmeSites {
		return newReadmeSites(map[string]string{"acme": "Acme Corp"})
	}))
	conn := h2c(t, serving(t, s.GRPC))

	res, err := get(t.Context(), conn, "acme")
	require.NoError(t, err)
	assert.Equal(t, "Acme Corp", res.GetName())

	_, err = get(t.Context(), conn, "missing")

	code, message := codeOf(t, err)
	assert.Equal(t, codes.NotFound, code)
	assert.Equal(t, "site not found", message)
}

func TestRegisterFuncRegistersAService(t *testing.T) {
	t.Parallel()

	r := serve(t, plain(), []grpcserver.Service{grpcserver.RegisterFunc(func(s *connect.Server) {
		RegisterUsersServiceHandler(s, users{})
	})})

	var res LookupResponse

	require.NoError(t, h2c(t, r).Invoke(t.Context(), UsersServiceLookupProcedure, &LookupRequest{Name: "ada"}, &res))
	assert.Equal(t, "user ada", res.GetName())
}
