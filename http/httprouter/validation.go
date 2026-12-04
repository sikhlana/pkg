package httprouter

import (
	"context"

	"github.com/sikhlana/pkg/http/httpvalidation"
)

// validator is the router's echo.Validator: c.Validate and c.ValidateCtx validate through the app's httpvalidation
// set, and a failure renders as its 422 problem through the error handler.
type validator struct {
	set *httpvalidation.Set
}

// Validate validates i with no request context, for c.Validate. A rule reading the request's context needs
// c.ValidateCtx.
func (v validator) Validate(i any) error {
	return v.set.Validate(context.Background(), i)
}

// ValidateCtx validates i with ctx, the request's context when c.ValidateCtx calls it.
func (v validator) ValidateCtx(ctx context.Context, i any) error {
	return v.set.Validate(ctx, i)
}
