package jwt

import "time"

// Config is the jwt section of the app's config: the issuers whose tokens handlers verify.
type Config struct {
	// Issuers names each issuer, matched ignoring case.
	Issuers map[string]IssuerConfig `mapstructure:"issuers" validate:"dive"`
}

// IssuerConfig is one issuer: where its keys are published and what its tokens' registered claims must say.
type IssuerConfig struct {
	// JWKSURL is the URL of the issuer's JWKS. Issuers may share one, which is fetched once.
	JWKSURL string `mapstructure:"jwks_url" validate:"required,url"`

	// Issuer is the iss a token must carry, exactly.
	Issuer string `mapstructure:"issuer" validate:"required"`

	// Audiences lists the aud values a token may carry; it must carry at least one of them.
	Audiences []string `mapstructure:"audiences" validate:"required,min=1,dive,required"`

	// Leeway is how far a token's exp, nbf and iat may be off the server's clock. Zero means none.
	Leeway time.Duration `mapstructure:"leeway" validate:"gte=0"`
}
