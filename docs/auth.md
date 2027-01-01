# Auth

Why [http/httpauth](../http/httpauth/README.md) and [http/httpopenapi](../http/httpopenapi/README.md)'s Guarded make the promises they do.

## A guard per route, over the app's own principal

A handler builds a guard over its authenticators in its constructor and attaches the guard's Echo middleware to the routes it protects, as it attaches a rate limiter: the route decides whether it needs a caller, and which kinds of credential it takes. The value the authenticator returns is the app's own type, put on the request's context under a key of that type, so one app's identity shape never has to fit a struct the module chose, and two principal types never collide. Authorisation, such as scopes, roles and tenant membership, stays with the handlers as fields on that type; the module only answers who is calling.

## A token goes to the authenticator that matches it

A guard over several authenticators hands each token to the first whose shape it fits, and to no other. An access key matches by its prefix and exact length; a JWT matches by the issuer its payload names, read before anything is verified. That `iss` only picks the verifier: the token is then verified in full against that issuer's keys and claims, so a forged `iss` buys nothing. Matching by issuer is what lets one guard take user tokens and service tokens, or an old and a new identity provider during a move; matching JWTs on shape alone would have handed every JWT to the first verifier. Trying each authenticator until one accepts was the other option, but it multiplies the work on every bad token, and one authenticator's outage would hide behind the next one's refusal.

## A refusal says nothing, and a failure is never a refusal

Every token a guard can't accept, malformed, mistyped, forged, expired, unknown or revoked, gets the same RFC 6750 401, so a client can't probe which check failed. Operators do need to know, since a wrong audience in the config and a skewed clock both look like bad tokens, so the refusal's message says which check failed, for logs and traces. The error behind it stays out of the chain: httpproblem takes a problem's members from any error there, so an app's own refusal with a detail would hand the client the reason. A request without a token gets the plain `Bearer` challenge, since the client knows it sent nothing.

A token that can't be checked is a different outcome. When the app's lookup fails or an issuer's keys can't be fetched, the request is never let through, and it never gets a 401 either: clients drop a token on a 401, so an outage answered that way would sign every user out. The lookup's own error renders with its own status, or a 500, and an issuer whose keys can't be fetched answers 503 with `Retry-After`. Rate limiting makes the opposite call, letting requests through when its store fails, because an unenforced limit is degraded service, while unenforced authentication is a breach.

## Access keys: a prefix, a checksum and a SHA-256

A key is a prefix the developer picks, 30 random base62 characters, about 178 bits, and a 6-character CRC32 of everything before it: GitHub's layout, and close to Cloudflare's. The prefix and the checksum let secret scanners recognise a leaked key with almost no false positives, and let the server refuse a mistyped key before any lookup.

The checksum isn't a security control, and anyone can compute one. Forging it buys one indexed lookup that finds nothing. A keyed checksum or a signature would stop forged keys reaching the database, but its key could never retire while a long-lived access key it signed is still in use, and scanners couldn't check keys offline any more. A per-IP limiter in front of the guard caps floods of well-formed fakes at no such cost.

The app stores the key's SHA-256 in a unique column and finds the key with one indexed query that also checks revocation and expiry. A slow hash such as argon2id protects secrets people choose; 178 random bits can't be brute-forced anyway, and a slow hash per request would hold tens of megabytes for tens of milliseconds on every API call, turning a flood of fake keys into a free attack on memory and CPU. A salted hash also can't be looked up, forcing a scan of candidates by some stored fragment. A pepper, a server-side key mixed into the hash, adds nothing at this entropy, and rotating it would break the lookup. The lookup is a function the app passes, so the service that owns the keys table passes its query and every other service passes a client of the owner: no service reads another's table, and only the hash crosses the wire.

## Claims reach the app through a function it passes

A verified JWT's claims decode straight into the principal type, or into a claims type the app's resolver function turns into the principal, such as a method that loads the account. The resolver is a function rather than an interface the principal implements, because the module builds the principal from a zero value: nothing the app injects is in it, so reaching a database would need a global or dependencies carried on the context. A function also takes any method, so one service can resolve two issuers' claims with two methods, and Go infers both types from it, so call sites carry no type arguments. Access keys end the same way, in the app's lookup function.

## An identity provider never blocks startup

Startup doesn't wait for any JWKS. Until an issuer's keys are first fetched, its tokens get a 503 and a readiness check the app wires fails, so the platform keeps traffic away until the keys arrive. Blocking startup on the first fetch was the alternative, and it would stop every new replica starting during a provider outage. The first fetch is retried with a backoff of up to 30 seconds, since the underlying cache would otherwise wait its 15-minute minimum interval before trying again. Once fetched, an issuer stays ready through failed refreshes, keeping its last good keys: failing readiness on a provider blip would take every replica out of rotation at once while their cached keys still verify, and a restart never brings a provider back, so the check belongs in readiness, never liveness.

The keys are refreshed as the JWKS response's caching headers say, at least hourly, so a removed key stops verifying within an hour. A token naming a key ID the keys don't hold forces one refresh, at most once a minute per JWKS and shared by every request waiting on it, so made-up key IDs can't turn the service into a way to hammer the provider. The outcome stands for that minute: after a failed refresh, unknown key IDs get a 503, since nothing could be checked; after a successful one, a 401.

## One declaration guards a route and documents it

Echo middleware is a bare function, so a document builder can't see what a route's middleware does. httpopenapi declares the small interface it needs, the guard's middleware, its security schemes as JSON and whether it's optional, and httpauth's guard has those methods without either module importing the other. Given to Guarded, a guard is attached and documented by the same option, so the document can't claim security a route doesn't have, or miss security it does. On a recording group, the guard runs through an Echo subgroup, ahead of the middleware the group and its nested groups add, so their middleware finds the principal already on the context.

Every guard on a route reads the one bearer token a request sends, so a request passes only when every guard accepts that token. The operation's security therefore lists the schemes every guard shares, one requirement each, plus anonymous access when every guard is optional. A cross product of each guard's schemes would list requirements combining two schemes, which means sending both, and one Authorization header can't. A route whose guards share no scheme, one of them required, can pass no request, so it fails startup rather than serving a route nobody can reach.
