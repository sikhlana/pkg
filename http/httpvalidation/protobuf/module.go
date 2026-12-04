package protobuf

import (
	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/http/httpvalidation"
)

// Module plugs Validator into httpvalidation.ValidatorGroup, for every router in the app. List it once.
var Module = fx.Module("httpvalidation/protobuf",
	httpvalidation.ProvideValidator(NewValidator),
)
