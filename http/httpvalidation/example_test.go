package httpvalidation_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/go-playground/validator/v10"

	"go.saifmahmud.name/pkg/http/httpproblem"
	"go.saifmahmud.name/pkg/http/httpvalidation"
)

// createOrder is the body the handler below takes.
type createOrder struct {
	SKU   string `json:"sku"   validate:"required,sku"`
	Items []struct {
		Qty int `json:"qty" validate:"gte=1"`
	} `json:"items" validate:"required,dive"`
}

// A plain net/http handler validates a decoded body through a Set holding the struct validator, and writes the
// failure as a problem.
func Example() {
	sku := httpvalidation.FieldRule("sku", func(_ context.Context, fl validator.FieldLevel) bool {
		return strings.HasPrefix(fl.Field().String(), "SKU-")
	})

	structs, err := httpvalidation.NewStructValidator(sku)
	if err != nil {
		panic(err)
	}

	set := httpvalidation.NewSet(structs)

	problems := httpproblem.NewWriter()

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req createOrder

		if json.NewDecoder(r.Body).Decode(&req) != nil {
			http.Error(w, "malformed body", http.StatusBadRequest)

			return
		}

		if verr := set.Validate(r.Context(), &req); verr != nil {
			problems.WriteError(w, r, verr)

			return
		}

		w.WriteHeader(http.StatusCreated)
	})

	body := strings.NewReader(`{"sku":"abc","items":[{"qty":1},{"qty":0}]}`)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/orders", body))

	fmt.Println(rec.Code)
	fmt.Println(rec.Body.String())
	// Output:
	// 422
	// {"type":"about:blank","code":"validation_failed","title":"Unprocessable Entity","status":422,"instance":"/orders","errors":[{"path":["items",1,"qty"],"in":"body","rule":"gte","param":"1"},{"path":["sku"],"in":"body","rule":"sku"}]}
}
