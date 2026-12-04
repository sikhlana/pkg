## ADDED Requirements

### Requirement: Handlers validate through the app's validators

`c.Validate` and `c.ValidateCtx` on every router SHALL validate through httpvalidation with the app's custom rules and plugged-in validators, with no per-server wiring, and a failure returned from a handler SHALL render as httpvalidation's 422 problem. `c.ValidateCtx` SHALL hand the request's context to custom rules. Binding SHALL NOT validate.

#### Scenario: An invalid body
- **WHEN** a handler binds a JSON body into a struct whose `name` field is tagged `validate:"required"`, calls `c.Validate` and returns its error, and the body has no `name`
- **THEN** the response is a 422 problem with code `validation_failed` and an entry for `name`

#### Scenario: Binding alone
- **WHEN** a handler binds that same body and doesn't call `c.Validate`
- **THEN** the handler runs with `name` empty and no validation failure

#### Scenario: A custom rule on two servers
- **WHEN** an app provides a rule for tag `sku`, declares routers `api` and `admin`, and handlers on both validate a struct whose field fails `sku`
- **THEN** both respond with a 422 problem with an entry with rule `sku`

#### Scenario: The request's context
- **WHEN** a handler calls `c.ValidateCtx` on a struct with a custom rule that reads a value the request's context carries
- **THEN** the rule sees that value

#### Scenario: A duplicate rule
- **WHEN** an app provides two rules for tag `sku` and declares a router
- **THEN** startup fails with an error naming the tag

### Requirement: Routers without fx take validators and rules

A router built without fx SHALL validate with the custom rules and validators it's given, and with the built-in struct validator alone when given none. Two rules for one tag SHALL fail the build.

#### Scenario: Standalone with a rule
- **WHEN** a router is built without fx with a rule for tag `sku`, and a handler validates a struct whose field fails it
- **THEN** the response is a 422 problem with an entry with rule `sku`

#### Scenario: Standalone without rules or validators
- **WHEN** a router is built without fx with no rules or validators, and a handler validates a struct with a field failing `validate:"required"`
- **THEN** the response is a 422 problem with an entry for that field
