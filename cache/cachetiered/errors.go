package cachetiered

import "errors"

// ErrOpenedAlone is returned by [Connector.Open]: the tiered store only opens over another store, through
// [Connector.OpenOver], as cache does when its mode selects the connector.
var ErrOpenedAlone = errors.New("tiered store opened without a store beneath")
