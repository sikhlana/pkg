package rediscache

// PipelineFailed exposes pipelineFailed, and Entry entry, for tests that can't time a reply to land at a context's end
// or in a key's last millisecond.
var (
	PipelineFailed = pipelineFailed
	Entry          = entry
)
