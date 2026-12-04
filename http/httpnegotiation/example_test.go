package httpnegotiation_test

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/sikhlana/pkg/http/httpnegotiation"
)

// handlerExchange adapts a net/http handler's arguments to an Exchange.
type handlerExchange struct {
	w http.ResponseWriter
	r *http.Request
}

func (x handlerExchange) Request() *http.Request {
	return x.r
}

func (x handlerExchange) Response() http.ResponseWriter {
	return x.w
}

// fail answers with the status err carries, or 500.
func fail(w http.ResponseWriter, err error) {
	code := http.StatusInternalServerError

	if s, ok := errors.AsType[interface {
		error
		StatusCode() int
	}](err); ok {
		code = s.StatusCode()
	}

	http.Error(w, http.StatusText(code), code)
}

// A plain net/http handler binds through a Negotiator built from the standard codecs, and responds through it
// once it's on the request's context.
func Example() {
	n, err := httpnegotiation.NewNegotiator(httpnegotiation.JSON{}, httpnegotiation.Text{})
	if err != nil {
		panic(err)
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = r.WithContext(httpnegotiation.NewContext(r.Context(), n))

		var order struct {
			Name string `json:"name"`
		}

		if _, bindErr := n.Bind(r, &order); bindErr != nil {
			fail(w, bindErr)

			return
		}

		if respondErr := httpnegotiation.Respond(
			handlerExchange{w: w, r: r},
			http.StatusCreated,
			order,
		); respondErr != nil {
			fail(w, respondErr)
		}
	})

	r := httptest.NewRequest(http.MethodPost, "/orders", strings.NewReader(`{"name":"a"}`))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json")

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, r)

	fmt.Println(rec.Code, rec.Header().Get("Content-Type"))
	fmt.Print(rec.Body.String())
	// Output:
	// 201 application/json; charset=utf-8
	// {"name":"a"}
}
