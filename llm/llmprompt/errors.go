package llmprompt

import "errors"

var (
	// ErrNoPrompts reports a file system with no .md file at its root, as passing an embedded
	// prompts/*.md without [io/fs.Sub] gives.
	ErrNoPrompts = errors.New("no prompts")

	// ErrDuplicatePrompt reports a {{define}} in one prompt file named like another prompt file, or
	// like a define in another file, which would silently replace it. The error names both files.
	ErrDuplicatePrompt = errors.New("duplicate prompt")

	// ErrUnknownPrompt reports a prompt name that isn't in the set.
	ErrUnknownPrompt = errors.New("unknown prompt")
)
