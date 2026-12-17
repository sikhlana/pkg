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

// OnMemory reports whether s is an instance the memory store built.
func OnMemory(s Store) bool {
	_, ok := s.(*memoryInstance)

	return ok
}

// StoreOf returns the store the declared instance name resolved to in c, or nil when it isn't declared.
func StoreOf(c *Caches, name string) Store {
	return c.stores[name].store
}
