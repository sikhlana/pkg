# Spec Delta

## MODIFIED Requirements

### Requirement: Paginated cursor handlers

A paginated cursor handler SHALL resolve the cursor page from the request's bound cursor query with the endpoint's crypt keyring, default page size and cap, run the handler's fetch for that page, build the neighbouring cursors from the rows with the handler's key function, and respond with status 200, the page's rows in forward sort order as the body and the pagination headers http/httppagination defines for a cursor page.

#### Scenario: First page
- **WHEN** a request without a cursor asks for a page of 20 and the fetch returns 21 rows
- **THEN** the body holds the first 20 rows and the headers carry a next cursor and no previous cursor

#### Scenario: Following the next link
- **WHEN** a request follows the first page's `next` link
- **THEN** the fetch receives the cursor page past the first page's last row, and the response carries both a previous and a next cursor

#### Scenario: Following the prev link
- **WHEN** a request follows a later page's `prev` link and the fetch returns its rows in reverse sort order, as a backward query does
- **THEN** the fetch receives a backward cursor page, and the body lists the rows in forward sort order

## REMOVED Requirements

### Requirement: Cursor handlers need a signer
**Reason**: Endpoint settings hold a crypt keyring instead of a signer; the same guard now checks the keyring.
**Migration**: Set `Pages.Keyring` to the app's `*crypt.Keyring` where `Pages.Signer` was set. See "Cursor handlers need a keyring".

## ADDED Requirements

### Requirement: Cursor handlers need a keyring

A paginated cursor handler run with endpoint settings that have no keyring SHALL panic with a message naming the package and the helper, before resolving the page, so the wiring mistake surfaces on the first request; the router's panic recovery renders it as a 500 problem.

#### Scenario: No keyring
- **WHEN** a cursor handler runs with settings whose keyring is unset
- **THEN** it panics with a message starting `pagination: Cursor:`, and a request through a router gets a 500 problem
