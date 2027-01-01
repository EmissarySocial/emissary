// Package set contains some nifty tools for manipulating sets of data,
// including implementations for slices AND maps.  This package should probably
// make its way into rosetta, once things settle down.
package set

// Set defines the functions that a set must implement
type Set[V Value] interface {
	Len() int
	Keys() []string
	Get(key string) (V, bool)
	GetAll() <-chan V
	Put(value V)
	Delete(key string)
}
