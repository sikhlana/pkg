package httpproblem_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"

	"github.com/sikhlana/pkg/http/httpproblem"
)

// unauthorizedError is a 401 with a stable code, written by the auth middleware below.
type unauthorizedError struct{}

func (unauthorizedError) Error() string   { return "missing bearer token" }
func (unauthorizedError) StatusCode() int { return http.StatusUnauthorized }
func (unauthorizedError) Code() string    { return "missing_token" }
func (unauthorizedError) Detail() string  { return "Send a bearer token in the Authorization header." }

// A plain net/http auth middleware, running outside any router, rejects a request with a problem.
func Example() {
	region := func(context.Context) map[string]any { return map[string]any{"region": "eu"} }
	w := httpproblem.NewWriter(region)

	auth := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") == "" {
				w.WriteError(rw, r, unauthorizedError{})

				return
			}

			next.ServeHTTP(rw, r)
		})
	}

	handler := auth(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		rw.WriteHeader(http.StatusNoContent)
	}))

	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/orders/123", http.NoBody))

	fmt.Println(rec.Code, rec.Header().Get("Content-Type"))
	fmt.Println(rec.Body.String())
	// Output:
	// 401 application/problem+json
	// {"type":"about:blank","code":"missing_token","title":"Unauthorized","status":401,"detail":"Send a bearer token in the Authorization header.","instance":"/orders/123","region":"eu"}
}
