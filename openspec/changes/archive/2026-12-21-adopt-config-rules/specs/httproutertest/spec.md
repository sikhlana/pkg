## MODIFIED Requirements

### Requirement: One handler can be served without its module
The harness SHALL serve a single handler constructor on a server of its own, built from a zero router spec, an empty config with default settings, and the fx options the test passes, so a handler can be tested without its package's module.

#### Scenario: Single handler
- **WHEN** a test serves one handler constructor with its fake dependency and httpserver's, httprouter's and httpnegotiation's modules, and sends a request to its route
- **THEN** it gets the handler's response, negotiated through the app's codecs
