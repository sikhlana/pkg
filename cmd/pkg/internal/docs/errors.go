package docs

import "errors"

var (
	// ErrUnknownModule is a name no module of this repository has.
	ErrUnknownModule = errors.New("no module of this repository is named")
	// ErrResolve is a failure the go command reports in finding a module's version or directory.
	ErrResolve = errors.New("resolving the module")
	// ErrUnknownTopic is a topic no heading under a README's Usage names.
	ErrUnknownTopic = errors.New("no heading under Usage names the topic")
	// ErrUnknownSection is a --section value that isn't Configuration, Exported Members or Test Helpers.
	ErrUnknownSection = errors.New("unknown section")
	// ErrNoSection is a README without the section asked for.
	ErrNoSection = errors.New("the README has no such section")
	// ErrTopicAndSection is a topic asked for together with a section.
	ErrTopicAndSection = errors.New("a topic and --section can't be combined")
)
