package jwt

import (
	"fmt"
	"slices"
	"time"

	"go.uber.org/fx"

	"go.saifmahmud.name/pkg/config/configvalidator"
)

// issuerKind is the kind issuers are declared under, which [Config.Issuers] is checked against.
const issuerKind = "issuer"

// declaredTag names the declared issuers' settings, by name, which [Params.Declared] takes.
const declaredTag = `name:"httpauth/jwt:issuers::declared"`

// declarationGroup is the group each [DeclareIssuer] adds its declaration to.
const declarationGroup = `group:"httpauth/jwt:declaration::supplied"`

// IssuerSettings is the developer's settings of one issuer, given with its declaration. Zero fields mean the defaults.
type IssuerSettings struct {
	// Leeway is how far a token's exp, nbf and iat may be off the server's clock, which bounds how stale an expired
	// token may be. Zero means none; a negative leeway fails asking for the issuer's verifier, naming
	// IssuerSettings.Leeway.
	Leeway time.Duration `validate:"gte=0"`
}

// check returns every problem with s's validate tags, each under its field path, such as IssuerSettings.Leeway.
func (s IssuerSettings) check() error {
	return configvalidator.Validate(&struct{ IssuerSettings IssuerSettings }{s})
}

// declaration is one issuer [DeclareIssuer] declared.
type declaration struct {
	name     string
	settings IssuerSettings
}

// DeclareIssuer declares the issuer name with its settings, so [Config.Issuers] may hold an entry for it and handlers
// may ask [Verifiers] for its verifier. Every declared issuer needs an entry. An empty name, or one holding anything
// but lowercase letters, digits, "-" and "_", fails startup with [ErrInvalidName], and a name declared twice, with
// the same settings or not, with [ErrDuplicateIssuer].
func DeclareIssuer(name string, s IssuerSettings) fx.Option {
	if err := wiring.CheckName(name); err != nil {
		return fx.Error(err)
	}

	return wiring.Module(
		wiring.Declare(issuerKind, name),
		fx.Supply(fx.Annotate(declaration{name: name, settings: s}, fx.ResultTags(declarationGroup))),
	)
}

// declarationsParams is the input of collectDeclarations.
type declarationsParams struct {
	fx.In

	// Declarations are the issuers DeclareIssuer declared.
	Declarations []declaration `group:"httpauth/jwt:declaration::supplied"`
}

// collectDeclarations returns the declared issuers' settings by name, failing with [ErrDuplicateIssuer] for the first
// name, in sorted order, declared twice.
func collectDeclarations(p declarationsParams) (map[string]IssuerSettings, error) {
	names := make([]string, 0, len(p.Declarations))

	for _, d := range p.Declarations {
		names = append(names, d.name)
	}

	slices.Sort(names)

	for i := 1; i < len(names); i++ {
		if names[i] == names[i-1] {
			return nil, fmt.Errorf("%w: %q", ErrDuplicateIssuer, names[i])
		}
	}

	declared := make(map[string]IssuerSettings, len(p.Declarations))

	for _, d := range p.Declarations {
		declared[d.name] = d.settings
	}

	return declared, nil
}
