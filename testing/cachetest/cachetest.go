// Package cachetest holds test helpers for cache. [Conformance] proves a store honours cache's [cache.Store]
// contract, for store authors. [Fake] stands in for an app's store in its tests: it keeps values within the process,
// as [cache.Memory] does, until a test makes the store fail.
package cachetest
