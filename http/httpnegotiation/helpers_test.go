package httpnegotiation_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/sikhlana/pkg/http/httpnegotiation"
)

// message is the one type testCodec supports, standing in for a protobuf message. Its JSON goes through its own
// methods, as a generated message's does.
type message struct {
	Name string
}

func (m *message) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]string{"messageName": m.Name})
}

func (m *message) UnmarshalJSON(b []byte) error {
	var v map[string]string

	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}

	m.Name = v["messageName"]

	return nil
}

// errBadTestBody is testCodec's decoding failure.
var errBadTestBody = errors.New("bad test body")

// testCodec claims application/x-test and application/vnd.test, writes application/x-test, and takes *message alone,
// encoding it as "test:" followed by its name. It declares no order, standing in for a codec an app writes.
type testCodec struct{}

func (testCodec) MediaTypes() []string {
	return []string{"application/x-test", "application/vnd.test"}
}

func (testCodec) ContentType() string {
	return "application/x-test"
}

func (testCodec) CanDecode(target any) bool {
	_, ok := target.(*message)

	return ok
}

func (testCodec) CanEncode(v any) bool {
	_, ok := v.(*message)

	return ok
}

func (testCodec) Decode(r io.Reader, target any) error {
	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}

	name, ok := strings.CutPrefix(string(b), "test:")

	if !ok {
		return errBadTestBody
	}

	target.(*message).Name = name

	return nil
}

func (testCodec) Encode(w io.Writer, v any) error {
	_, err := fmt.Fprintf(w, "test:%s", v.(*message).Name)

	return err
}

// protoLike stands in for protobuf's JSONCodec: it claims application/json at order 20, writes
// application/json; charset=utf-8, and takes *message alone, encoding it as {"proto":name}.
type protoLike struct{}

func (protoLike) MediaTypes() []string {
	return []string{"application/json"}
}

func (protoLike) ContentType() string {
	return "application/json; charset=utf-8"
}

func (protoLike) Order() int {
	return 20
}

func (protoLike) CanDecode(target any) bool {
	_, ok := target.(*message)

	return ok
}

func (protoLike) CanEncode(v any) bool {
	_, ok := v.(*message)

	return ok
}

func (protoLike) Decode(r io.Reader, target any) error {
	var v map[string]string

	if err := json.NewDecoder(r).Decode(&v); err != nil {
		return err
	}

	target.(*message).Name = "proto:" + v["proto"]

	return nil
}

func (protoLike) Encode(w io.Writer, v any) error {
	return json.NewEncoder(w).Encode(map[string]string{"proto": v.(*message).Name})
}

// record is a target recording which claimingCodec decoded into it. Its JSON field lets the standard JSON codec fill
// it too.
type record struct {
	By string `json:"by"`
}

// claimingCodec claims the given media types, writes contentType, and takes anything. Decoding records name in a
// *record target without reading the body; encoding writes name.
type claimingCodec struct {
	name        string
	claims      []string
	contentType string
}

func (c claimingCodec) MediaTypes() []string {
	return c.claims
}

func (c claimingCodec) ContentType() string {
	return c.contentType
}

func (claimingCodec) CanDecode(any) bool {
	return true
}

func (claimingCodec) CanEncode(any) bool {
	return true
}

func (c claimingCodec) Decode(_ io.Reader, target any) error {
	if r, ok := target.(*record); ok {
		r.By = c.name
	}

	return nil
}

func (c claimingCodec) Encode(w io.Writer, _ any) error {
	_, err := io.WriteString(w, c.name)

	return err
}

// core returns the codecs httpnegotiation.Module plugs in.
func core() []httpnegotiation.Codec {
	return []httpnegotiation.Codec{httpnegotiation.JSON{}, httpnegotiation.Text{}}
}

// newNegotiator builds a Negotiator from codecs, failing the test on an error.
func newNegotiator(t *testing.T, codecs ...httpnegotiation.Codec) *httpnegotiation.Negotiator {
	t.Helper()

	n, err := httpnegotiation.NewNegotiator(codecs...)
	require.NoError(t, err)

	return n
}

// newRequest returns a POST with body and, when non-empty, the Content-Type contentType.
func newRequest(t *testing.T, contentType, body string) *http.Request {
	t.Helper()

	var r *http.Request

	if body == "" {
		r = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
	} else {
		r = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader(body))
	}

	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}

	return r
}

// exchange is an Exchange over a request and a recorder.
type exchange struct {
	r *http.Request
	w http.ResponseWriter
}

func (x exchange) Request() *http.Request {
	return x.r
}

func (x exchange) Response() http.ResponseWriter {
	return x.w
}

// newExchange returns an Exchange for a GET with the Accept header accept, when non-empty, and its recorder.
func newExchange(t *testing.T, accept string) (exchange, *httptest.ResponseRecorder) {
	t.Helper()

	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)

	if accept != "" {
		r.Header.Set("Accept", accept)
	}

	rec := httptest.NewRecorder()

	return exchange{r: r, w: rec}, rec
}

// untouched is a ResponseWriter recording whether anything was written to it.
type untouched struct {
	header  http.Header
	written bool
}

func (u *untouched) Header() http.Header {
	if u.header == nil {
		u.header = http.Header{}
	}

	return u.header
}

func (u *untouched) Write([]byte) (int, error) {
	u.written = true

	return 0, nil
}

func (u *untouched) WriteHeader(int) {
	u.written = true
}

// statusCode returns the status err carries, or 0.
func statusCode(err error) int {
	if s, ok := errors.AsType[interface {
		error
		StatusCode() int
	}](err); ok {
		return s.StatusCode()
	}

	return 0
}

// failingReader fails every read with err.
type failingReader struct {
	err error
}

func (f failingReader) Read([]byte) (int, error) {
	return 0, f.err
}
