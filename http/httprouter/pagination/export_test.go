package pagination

// Check runs p's page size check for helper.
func (p Pages) Check(helper string) {
	p.check(helper)
}

// BodyOf returns the response body opts build from items.
func BodyOf[Row any](items []Row, opts ...Option[Row]) any {
	return body(items, opts)
}
