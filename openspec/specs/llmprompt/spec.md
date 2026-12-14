# llmprompt Specification

## Purpose

Renders a package's LLM prompts from markdown template files, so prompt text lives in files versioned with the code and every prompt renders under the same strict, hermetic policy.

## Requirements

### Requirement: Prompt files form one set

Parsing SHALL read every `.md` file at the root of the given file system into one set, each prompt named by its file name, so a prompt can include another by name. Subdirectories SHALL NOT be read. Each file's single final newline SHALL be dropped, and rendering SHALL never trim the output otherwise. A file that fails to parse SHALL fail parsing with an error naming it. A file system with no `.md` file at its root SHALL fail with an exported sentinel.

#### Scenario: A prompt includes a partial
- **WHEN** `answer.md` holds `{{template "rules.md" .}}` and `rules.md` sits beside it
- **THEN** rendering `answer.md` includes the rendered `rules.md`

#### Scenario: Trailing newline
- **WHEN** a prompt file ends with one newline
- **THEN** the rendered prompt doesn't end with it

#### Scenario: Broken template
- **WHEN** `answer.md` holds an unclosed action
- **THEN** parsing fails with an error naming `answer.md`

#### Scenario: No prompts found
- **WHEN** the file system holds only a `prompts/` directory, as an unadjusted `//go:embed prompts/*.md` gives
- **THEN** parsing fails with the no-prompts sentinel

### Requirement: Rendering is hermetic

Prompts SHALL render with an allowlisted function set whose functions give the same output for the same input. The set offers string, list, math, default and conversion helpers. Nothing that reads the clock, randomness, the environment, the network or the local time zone SHALL be in it, and neither SHALL anything that iterates a map in random order. A template calling a function outside the set SHALL fail to parse.

#### Scenario: String helpers available
- **WHEN** a prompt calls `join ", " .Items`
- **THEN** it renders the items joined by commas

#### Scenario: Non-deterministic functions refused
- **WHEN** a prompt calls any of `env`, `now`, `ago`, `randInt`, `shuffle`, `uuidv4` or `genPrivateKey`
- **THEN** parsing fails

### Requirement: Missing data fails

Rendering SHALL fail with an error naming the prompt when the template reads a map key the data lacks, rather than rendering a placeholder. Rendering a prompt name not in the set SHALL fail with an exported sentinel.

#### Scenario: Missing key
- **WHEN** a prompt reads `.Tenant` from a map without that key
- **THEN** rendering fails with an error naming the prompt

#### Scenario: Unknown prompt
- **WHEN** a prompt named `missing.md` is rendered
- **THEN** rendering fails with the unknown-prompt sentinel
