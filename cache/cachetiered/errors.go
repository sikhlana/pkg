package cachetiered

import "errors"

// ErrOpenedAlone is returned by [Store.Open]: the tiered store only opens over another store, through
// [Store.OpenOver], as cache does when its mode selects the store.
var ErrOpenedAlone = errors.New("tiered store opened without a store beneath")

// errNotOpen is what a call returns on a store no [Store.OpenOver] has opened yet.
var errNotOpen = errors.New("tiered store not opened")
