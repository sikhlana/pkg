// Package jwt verifies JWTs from identity providers the operator names: each named issuer has a JWKS URL, the iss its
// tokens carry, the audiences they must hold and a leeway. A handler takes a named [Verifier] from [Verifiers] in its
// constructor and turns it into an httpauth.Authenticator with [Claims] or [Resolve] for its guard. Each JWKS is
// fetched once its issuer is asked for, refreshed in the background, and refreshed at once, at most once a minute, for
// a token whose key ID it doesn't hold. Until it's first fetched, its tokens get a 503 and [Verifiers.Ready] fails.
package jwt
