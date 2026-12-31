# Spec Delta

## ADDED Requirements

### Requirement: Listed names keep their values

A consumer SHALL be able to name the parameters whose values are safe to show. An entry of a query, or a parameter of a
path segment, whose name is listed SHALL be kept as written. In a path parameter, whatever follows an `&` SHALL be
masked, listed or not. Every other entry, and everything else in a URL, SHALL be masked as without a list. With no names
listed the result SHALL be the same as without a list.

#### Scenario: Listed and unlisted names
- **WHEN** the query `page=2&token=abc&lang=en` is masked with `page` and `lang` listed
- **THEN** the result is `page=2&token=***&lang=en`

#### Scenario: A repeated name
- **WHEN** the query `id=1&id=2` is masked with `id` listed
- **THEN** the result is `id=1&id=2`

#### Scenario: A listed name without a value
- **WHEN** the query `page=&draft&tok` is masked with `page` and `draft` listed
- **THEN** the result is `page=&draft&***`

#### Scenario: A path parameter
- **WHEN** a URL with the path `/cart;v=2;jsessionid=8F3A1C` is masked with `v` listed
- **THEN** its path becomes `/cart;v=2;jsessionid=***`

#### Scenario: An ampersand in a path parameter
- **WHEN** URLs with the paths `/cart;id=1&token=SECRET` and `/cart;token=ab&id=cd` are masked with `id` listed
- **THEN** their paths become `/cart;id=1&token=***` and `/cart;token=***&id=***`

#### Scenario: Nothing listed
- **WHEN** the query `page=2&tok` is masked with an empty list
- **THEN** the result is `page=***&***`

### Requirement: Listed names match what a server would read

A name SHALL match a listed one exactly, case included, after its escapes are decoded. An entry whose name can't be
decoded SHALL be masked.

#### Scenario: An escaped name
- **WHEN** the query `pa%67e=2` is masked with `page` listed
- **THEN** the result is `pa%67e=2`

#### Scenario: Another case
- **WHEN** the query `Page=2` is masked with `page` listed
- **THEN** the result is `Page=***`

#### Scenario: An undecodable name
- **WHEN** the query `pa%zz=2` is masked with `page` and `pa%zz` listed
- **THEN** the result is `pa%zz=***`

### Requirement: A path parameter's value is masked whole

A path parameter's value SHALL be masked whole however the path is escaped, a `/` escaped inside it included, even when
the path holds a character that should have been escaped and wasn't.

#### Scenario: A path that isn't validly escaped
- **WHEN** `https://e.com/café;token=ab%2FSECRET` is masked
- **THEN** the result is `https://e.com/caf%C3%A9;token=***`

### Requirement: A single value is masked by its name

A consumer holding a parameter's name and value apart, such as a route's path value, SHALL be able to mask it by the same
list: the value as it is when the name is listed, and `***` when it isn't, an empty value included.

#### Scenario: A listed name
- **WHEN** the value `42` of `id` is masked with `id` listed
- **THEN** the result is `42`

#### Scenario: An unlisted name
- **WHEN** the value `8F3A1C` of `token` is masked with `id` listed
- **THEN** the result is `***`
