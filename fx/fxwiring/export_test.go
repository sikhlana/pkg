package fxwiring

// SpecTag exposes the private tag w provides the instance name's spec under.
func SpecTag(w Wiring, name string) string {
	return w.specTag(name)
}
