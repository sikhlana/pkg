# Proposal

## Why

Every module that builds named instances hand-writes the same fx wiring: 18 modules define their own `ErrInvalidName`
for an instance name, 14 carry a near-identical name check, 9 format their own `NameTag`, and about 20 repeat a block
that provides an instance's config privately, builds the instance and tags its result. The rules for operator config
and developer wiring now ask for more of the same in every module: code declares the names that exist (backends,
instances, jobs, queues, limiters), operator config may only name declared ones, `mode` resolves among the declared
backends, and developer settings arrive as one struct. One wiring module, used by the modules and never by their
consumers, keeps that consistent instead of copying it again.

## What Changes

- New module `fx/fxwiring`, which modules use to wire themselves. Their consumers never import it. It owns three
  things:
  - **Names and tags:** one name rule (lowercase letters, digits, `-` and `_`, matched exactly) for instance and
    declared names, with a single `ErrInvalidName`, and builders for the repo's per-instance tags.
  - **Composition:** wiring one named instance from the `Spec` its constructor returns (the operator's Config beside
    the developer's settings), and wiring a singleton module with optional developer `Settings`.
  - **Declared sets:** declaring names per kind, failing startup when operator config names one nothing declared,
    and resolving a `mode` among the declared backends.
- It wires nothing else: runners stay with kernelrun, loading with configloader, validation with configvalidator.
- The constitution's fx-integration rules change with it:
  - modules wire through fxwiring and never expose it;
  - the inputs it tags (an instance's name, spec and extras, a singleton's settings) come positionally before a
    constructor's Params;
  - instance names follow the one name rule.
- **BREAKING** for each module when it adopts fxwiring: instance names narrow to lowercase letters, digits, `-` and
  `_`. A name outside that fails startup, naming it.
- No existing module changes here. Each adopts fxwiring in the later change that reworks its family's config.

## Capabilities

### New Capabilities

- `fxwiring`: checking instance names, building tags, composing named instances and singletons from their spec or
  settings, and checking operator names against what code declared.

### Modified Capabilities

None.

## Impact

- `fx/fxwiring` (new, 0.1.0): a utility package other modules call while wiring. It has no Module, no Config and no
  runner, and depends on fx alone.
- No other module is touched, so no exported API changes elsewhere.
- `openspec/config.yaml`: the Params exception and the instance-name line are rewritten, and a line on using
  fxwiring is added. The exact wording is in design.md Decision 11.
- configloader keeps its own `ErrInvalidName`, which covers the app name under a different rule.
- Docs: the module's README and a root README row. The rationale goes into a docs page when the change is archived.
- This change follows the constitution rewrite of the "Config vs developer-time wiring" block, which lands first as
  its own pull request.
