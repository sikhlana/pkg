## ADDED Requirements

### Requirement: Paginated offset handlers

A paginated offset handler SHALL resolve the page from the request's bound offset query with the endpoint's default page size and cap, run the handler's count, and then run its list for that page. It SHALL respond with status 200, the rows as the body and the pagination headers http/httppagination defines for an offset page with a total.

#### Scenario: A middle page
- **WHEN** the count returns 45 and a request asks for `page=2&per_page=20`
- **THEN** the list runs for page 2 with 20 rows at offset 20, and the response is a 200 whose body is the listed rows and whose headers report page 2 of 3 with previous page 1 and next page 3

#### Scenario: Defaults applied
- **WHEN** an endpoint with a default page size of 20 receives a request without `page` or `per_page`
- **THEN** the list runs for page 1 with 20 rows

### Requirement: Offset handlers skip the list past the last page

A paginated offset handler SHALL NOT run the list when the requested page starts at or past the count, and SHALL respond with an empty list and the headers of a page past the last.

#### Scenario: Page past the last
- **WHEN** the count returns 45 and a request asks for `page=9&per_page=20`
- **THEN** the list doesn't run, and the response is a 200 with an empty list and previous page 3

#### Scenario: Nothing matches
- **WHEN** the count returns 0
- **THEN** the list doesn't run, and the response is a 200 with an empty list reporting total 0

### Requirement: Paginated simple handlers

A paginated simple handler SHALL resolve the page from the request's bound offset query, pass it to the handler's list with a fetch size one more than the page size, run no count, and report a next page exactly when the list returns more rows than the page size. It SHALL respond with status 200, at most a page of rows as the body and the pagination headers http/httppagination defines for a simple offset page.

#### Scenario: Extra row present
- **WHEN** a page of 20 is requested and the list returns 21 rows
- **THEN** the body holds the first 20 rows and the headers report a next page and no total

#### Scenario: Exactly a page
- **WHEN** a page of 20 is requested and the list returns exactly 20 rows
- **THEN** the body holds the 20 rows and the headers report no next page

### Requirement: Paginated cursor handlers

A paginated cursor handler SHALL resolve the cursor page from the request's bound cursor query with the endpoint's signer, default page size and cap, run the handler's fetch for that page, build the neighbouring cursors from the rows with the handler's key function, and respond with status 200, the page's rows in forward sort order as the body and the pagination headers http/httppagination defines for a cursor page.

#### Scenario: First page
- **WHEN** a request without a cursor asks for a page of 20 and the fetch returns 21 rows
- **THEN** the body holds the first 20 rows and the headers carry a next cursor and no previous cursor

#### Scenario: Following the next link
- **WHEN** a request follows the first page's `next` link
- **THEN** the fetch receives the cursor page past the first page's last row, and the response carries both a previous and a next cursor

#### Scenario: Following the prev link
- **WHEN** a request follows a later page's `prev` link and the fetch returns its rows in reverse sort order, as a backward query does
- **THEN** the fetch receives a backward cursor page, and the body lists the rows in forward sort order

### Requirement: Cursor handlers need a signer

A paginated cursor handler run with endpoint settings that have no signer SHALL panic with a message naming the package and the helper, before resolving the page, so the wiring mistake surfaces on the first request; the router's panic recovery renders it as a 500 problem.

#### Scenario: No signer
- **WHEN** a cursor handler runs with settings whose signer is unset
- **THEN** it panics with a message starting `pagination: Cursor:`, and a request through a router gets a 500 problem

### Requirement: Handlers need usable page sizes

A paginated handler run with endpoint settings whose default page size is below 1, or whose cap is below the default, SHALL panic with a message naming the package and the helper, before resolving the page; the router's panic recovery renders it as a 500 problem.

#### Scenario: Sizes left unset
- **WHEN** an offset handler runs with settings that set neither a default page size nor a cap
- **THEN** it panics with a message starting `pagination: Offset:`, and no count or list runs

#### Scenario: Default above the cap
- **WHEN** a cursor handler runs with a default page size of 50 and a cap of 20
- **THEN** it panics with a message starting `pagination: Cursor:`

### Requirement: Response body options

A paginated handler SHALL respond with the page's rows as the body when given no body option. Given a page body option, it SHALL respond with what that option builds from the page's rows; given an item mapping option, it SHALL respond with the rows mapped one by one, in order. Given several body options, the last SHALL apply.

#### Scenario: Rows as they are
- **WHEN** a handler is given no body option
- **THEN** the body is the page's rows

#### Scenario: Whole-page body
- **WHEN** a handler is given a page body option building a list message from the rows
- **THEN** the body is that message, encoded by the codec the request negotiates

#### Scenario: Rows mapped
- **WHEN** a handler is given an item mapping option
- **THEN** the body is the page's rows, each mapped, in the page's order, and an empty page encodes as an empty list

#### Scenario: Last option applies
- **WHEN** a handler is given an item mapping option and then a page body option
- **THEN** the body is what the page body option builds

### Requirement: Paginated handler errors pass through

A paginated handler SHALL return, unchanged and without responding, every error from resolving the page, from the handler's count, list or fetch, and from building the paginator, so each renders as httprouter renders it today, without pagination headers. It SHALL NOT run the count, list or fetch when resolving the page fails. An error from responding, such as no codec able to encode the body, SHALL also be returned unchanged; the pagination headers already written stay on that problem response.

#### Scenario: Page size above the cap
- **WHEN** a request asks for more than the endpoint's cap
- **THEN** the response is http/httppagination's 422 `validation_failed` problem and the count, list and fetch don't run

#### Scenario: Invalid cursor
- **WHEN** a request sends a tampered cursor
- **THEN** the response is a 400 problem with code `invalid_cursor` and the fetch doesn't run

#### Scenario: Query fails
- **WHEN** the handler's list returns an error
- **THEN** the handler returns that error, no pagination headers are written, and it renders as a 500 problem
