# httppagination Specification

## Purpose

Paginates list endpoints over caller-written SQL: offset pages with or without a total and keyset cursor pages, with request parsing, a per-endpoint page-size cap, navigation and counts in response headers, and signed, scope-bound cursors whose keys rotate.

## Requirements

### Requirement: Offset page requests

An offset request SHALL read its page number from `page` and its page size from `per_page`. An absent page SHALL mean page 1 and an absent page size SHALL mean the endpoint's default; a value sent, `0` included, SHALL never be read as absent. A page or page size below 1, or a page above 4294967295, SHALL fail validation through http/httpvalidation, as httprouter's `c.Validate` runs it, as a 422 problem with code `validation_failed` naming the field.

#### Scenario: Defaults when absent
- **WHEN** an endpoint with a default page size of 20 receives a request without `page` or `per_page`
- **THEN** it reads page 1 with 20 items, starting at offset 0

#### Scenario: Page below 1
- **WHEN** a request sends `page=0`
- **THEN** validating it fails as a 422 problem with code `validation_failed` naming `page`

#### Scenario: Page size of 0
- **WHEN** a request sends `per_page=0`
- **THEN** validating it fails as a 422 problem with code `validation_failed` naming `per_page`, rather than reading the endpoint's default

### Requirement: Page size capped per endpoint

Each endpoint SHALL set its own largest page size. A request asking for more SHALL fail, matching an exported sentinel, as a 422 problem shaped like http/httpvalidation's: code `validation_failed` and an `errors` member with one entry for `per_page`, in `query`, rule `lte` and the cap as its param. It SHALL NOT be served a smaller page in its place.

#### Scenario: Above the cap
- **WHEN** an endpoint capped at 100 receives `per_page=500`
- **THEN** the response is a 422 problem with code `validation_failed` and an `errors` entry with field `per_page`, in `query`, rule `lte` and param `100`, and the handler reads no rows

#### Scenario: At the cap
- **WHEN** the same endpoint receives `per_page=100`
- **THEN** it reads a page of up to 100 items

### Requirement: Offset pages with a total

Given a page's rows and the total count of matching rows, the response SHALL carry `Pagination-Page`, `Pagination-Per-Page`, `Pagination-Total` and `Pagination-Total-Pages`, plus `Pagination-Prev-Page` and `Pagination-Next-Page` when those pages exist. Its `Link` header SHALL carry `first` and `last`, and `prev` and `next` when those pages exist. The body SHALL be the page's items alone.

#### Scenario: A middle page
- **WHEN** 45 rows match, `per_page=20` and `page=2`
- **THEN** the headers report page 2, 20 per page, total 45, 3 pages, previous page 1 and next page 3, and `Link` carries `first`, `prev`, `next` and `last`

#### Scenario: The only page
- **WHEN** 5 rows match and `per_page=20`
- **THEN** the headers report 1 page and no previous or next page, and `Link` carries only `first` and `last`

#### Scenario: No rows
- **WHEN** no rows match
- **THEN** the body is an empty list and the headers report total 0 and 1 page

### Requirement: Offset page past the last

A request for a page past the last SHALL get an empty list with the total still reported, no next page, and the last page as its previous page, unlike Laravel, which points it at the page before the one requested. A simple offset page past the end has no count, so its previous page SHALL be the page before the one requested.

#### Scenario: Page 9 of 3
- **WHEN** 45 rows match, `per_page=20` and `page=9`
- **THEN** the body is an empty list, the headers report total 45, 3 pages and previous page 3, the `prev` link targets page 3, and there is no next page

#### Scenario: Simple page past the end
- **WHEN** a simple offset request for `page=9` is given no rows
- **THEN** the body is an empty list, its previous page is 8, and there is no next page

### Requirement: Simple offset pages

Given up to one row more than the page size and no total, the paginator SHALL report a next page exactly when that extra row is present, and SHALL drop it from the items. The response SHALL carry `Pagination-Page`, `Pagination-Per-Page` and the previous and next page headers and `Link` relations that exist, and SHALL NOT carry `Pagination-Total`, `Pagination-Total-Pages` or a `last` link.

#### Scenario: Extra row present
- **WHEN** a page of 20 is given 21 rows
- **THEN** the body holds the first 20, the headers report a next page, and no total is reported

#### Scenario: No extra row
- **WHEN** a page of 20 is given 12 rows
- **THEN** the body holds all 12 and there is no next page

### Requirement: Page links keep the request's query

Every `Link` reference SHALL be a query-only relative reference, so it resolves against the path the client requested, whatever prefix a proxy or mount stripped. It SHALL keep the request's other query parameters in their order, page size included, with the page or cursor parameter removed and appended last. The `first` link SHALL carry `page=1`.

#### Scenario: Filters survive
- **WHEN** a request to `/orders?status=open&sort=created&page=2&per_page=10` has a next page
- **THEN** its `next` link is `?status=open&sort=created&per_page=10&page=3` and its `first` link is `?status=open&sort=created&per_page=10&page=1`

#### Scenario: Behind a prefix
- **WHEN** a client requests `/api/orders?page=2` through a proxy that forwards `/orders?page=2`, and a next page exists
- **THEN** the `next` link resolves to `/api/orders?page=3` for the client

### Requirement: Cursor pages

A cursor request SHALL read its cursor from `cursor` and its page size from `per_page`, with the same default, validation and cap as offset requests; no cursor SHALL mean the first page. Given up to one row more than the page size, the paginator SHALL drop the extra row and SHALL report a next cursor when it was present, or when the page was read backwards, and a previous cursor on every page read from a cursor that has rows before it.

#### Scenario: First page
- **WHEN** a request without `cursor` and a page of 20 is given 21 rows
- **THEN** the body holds the first 20 and there is a next cursor and no previous cursor

#### Scenario: Following next
- **WHEN** a request sends the next cursor from the first page and the page is given 21 rows
- **THEN** there is both a previous and a next cursor

#### Scenario: Last page
- **WHEN** a request read forward from a cursor is given fewer rows than its page size
- **THEN** there is a previous cursor and no next cursor

### Requirement: Backward cursor pages read in order

A previous cursor SHALL tell the handler to read in reverse sort order, and the paginator SHALL return those rows in forward sort order, so a backward page lists its items exactly as the forward page that covered them did.

#### Scenario: Back and forth agree
- **WHEN** a client follows a next cursor and then that page's previous cursor
- **THEN** the second response lists the same items, in the same order, as the page before it

### Requirement: Empty cursor pages keep a way back

A page read forward from a cursor that returns no rows SHALL have no next cursor, and its previous cursor SHALL point back from the cursor it was read from, so a client whose rows were deleted can still return.

#### Scenario: Rows past the cursor deleted
- **WHEN** a request follows a next cursor and the page is given no rows
- **THEN** the body is an empty list, there is no next cursor, and following its previous cursor returns the rows before the cursor it was read from

### Requirement: Paging back reaches the first page

A page read backwards that is given no extra row SHALL be the first page: it SHALL have no previous cursor and SHALL keep its next cursor. When it is given no rows at all, its next cursor SHALL point forward from the cursor it was read from.

#### Scenario: Back to the start
- **WHEN** a client follows previous cursors until a backward page is given no more rows than its page size
- **THEN** that page has a next cursor and no previous cursor, and lists the same items as the first page

#### Scenario: Rows before the cursor deleted
- **WHEN** a request follows a previous cursor and the page is given no rows
- **THEN** the body is an empty list, there is no previous cursor, and following its next cursor returns the rows after the cursor it was read from

### Requirement: Cursor response headers

A cursor page's response SHALL carry `Pagination-Per-Page`, and `Pagination-Next-Cursor` and `Pagination-Prev-Cursor` with matching `next` and `prev` links when those cursors exist. It SHALL NOT carry page numbers, a total, or `first` or `last` links.

#### Scenario: Middle cursor page
- **WHEN** a cursor page has rows on both sides
- **THEN** the headers carry both cursors and `Link` carries `prev` and `next` and nothing else

### Requirement: Cursors are signed and scope-bound

A cursor SHALL be opaque to clients and signed by the server. Its signature SHALL cover the listing's scope: the request path and its query parameters other than `cursor` and `per_page`, in any order. A cursor that doesn't decode, fails its signature, holds a key the endpoint can't read, or was issued for another scope SHALL fail as a 400 problem with code `invalid_cursor`, matching an exported sentinel, and SHALL NOT be read as the first page.

#### Scenario: Tampered cursor
- **WHEN** a client changes one character of a cursor
- **THEN** the response is a 400 problem with code `invalid_cursor` and the handler reads no rows

#### Scenario: Cursor from another listing
- **WHEN** a cursor issued for `/orders?status=open` is sent to `/orders?status=closed`
- **THEN** the response is a 400 problem with code `invalid_cursor`

#### Scenario: Page size and parameter order may change
- **WHEN** a cursor issued for `/orders?status=open&sort=created&per_page=20` is sent to `/orders?sort=created&status=open&per_page=50`
- **THEN** it is accepted and the page holds up to 50 items

### Requirement: Signing keys rotate

The cursor signer SHALL sign with the first configured key and SHALL accept a cursor signed by any configured key. A key given as a file SHALL be re-read within the reload interval after the file changes, without a restart.

#### Scenario: Old key still listed
- **WHEN** a new key is put first and the old key stays second
- **THEN** cursors signed with the old key are still accepted, and new cursors are signed with the new key

#### Scenario: Old key removed
- **WHEN** the old key is removed from the list
- **THEN** a cursor signed with it fails as `invalid_cursor`

### Requirement: Signing key configuration

The pagination config SHALL require at least one signing key; a config without one SHALL be invalid under the `keys` config key, and a signer built from it without config validation SHALL fail with an error matching an exported sentinel. Every key, given as a literal or read from its file, SHALL hold at least 32 bytes; a shorter one SHALL fail startup with an error matching an exported sentinel. A rotated file holding a shorter key SHALL be rejected, and the keys in use SHALL stay in use.

#### Scenario: No keys
- **WHEN** an app loads a pagination config that sets no keys
- **THEN** loading fails naming the `keys` config key

#### Scenario: No keys without config validation
- **WHEN** a signer is built directly from a config with no keys
- **THEN** building it fails with the no-keys sentinel

#### Scenario: Short key
- **WHEN** a key, as a literal or in its file, holds 16 bytes
- **THEN** startup fails with the short-key sentinel

#### Scenario: Short key rotated in
- **WHEN** a running app's key file is replaced with one holding 16 bytes
- **THEN** cursors are still signed and verified with the keys read before
