package jwt

// Config is the jwt section of the app's config: an entry for each issuer code declares with [DeclareIssuer].
type Config struct {
	// Issuers holds each declared issuer's entry under its declared name, matched exactly. An entry naming no declared
	// issuer, or a declared issuer without one, fails startup.
	Issuers map[string]IssuerConfig `mapstructure:"issuers" validate:"dive"`
}

// IssuerConfig is one issuer's entry: where its keys are published and what its tokens' registered claims must say.
type IssuerConfig struct {
	// JWKSURL is the URL of the issuer's JWKS. Issuers may share one, which is fetched once.
	JWKSURL string `mapstructure:"jwks_url" validate:"required,url"`

	// Issuer is the iss a token must carry, exactly.
	Issuer string `mapstructure:"issuer" validate:"required"`

	// Audiences lists the aud values a token may carry; it must carry at least one of them.
	Audiences []string `mapstructure:"audiences" validate:"required,min=1,dive,required"`
}
