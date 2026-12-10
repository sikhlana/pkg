package cache

// Waiters returns how many callers wait on key's shared load.
func (c *Cache) Waiters(key string) int {
	c.flightsMu.Lock()
	defer c.flightsMu.Unlock()

	if f := c.flights[key]; f != nil {
		return f.waiters
	}

	return 0
}
