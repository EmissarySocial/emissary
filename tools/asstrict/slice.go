package asstrict

import (
	"reflect"

	"github.com/EmissarySocial/hannibal/property"
	"github.com/benpate/rosetta/convert"
	"github.com/benpate/rosetta/deep"
)

// Slice is a strictly-typed list of property values, all of the same type
type Slice[T property.Value] []T

// NewSlice converts an arbitrary value into a Slice, mapping each item through the provided function
func NewSlice[T property.Value](fn func(any) T, value any) Slice[T] {

	items := sliceOfValues(value)

	result := make(Slice[T], 0, len(items))

	for _, item := range items {
		result = append(result, fn(item))
	}

	return result
}

// sliceOfValues returns the items in value, treating a lone object as a list of one
func sliceOfValues(value any) []any {

	// RULE: ActivityStreams allows one object where a list is expected, as in "tag": {...}
	if value != nil && reflect.ValueOf(value).Kind() == reflect.Map {
		return []any{value}
	}

	return convert.SliceOfAny(value)
}

// Get returns a value of the given property
func (slice Slice[T]) Get(name string) property.Value {
	return slice.Head().Get(name)
}

// Set returns the value with the given property set
func (slice Slice[T]) Set(name string, value any) property.Value {
	return slice.SetSlice(name, value)
}

// SetSlice is a more strongly typed version of Set
func (slice Slice[T]) SetSlice(name string, value any) Slice[T] {

	if slice.IsNil() {
		return slice
	}

	head := slice.Head().Set(name, value)

	if match, isMatch := head.(T); isMatch {
		slice[0] = match
	}

	return slice
}

// Head returns the first value in a slices, or the value itself if it is not a slice
func (slice Slice[T]) Head() property.Value {
	if slice.IsNil() {
		return property.Nil{}
	}

	return slice[0]
}

// Tail returns all values in a slice except the first
func (slice Slice[T]) Tail() property.Value {
	if slice.IsNil() {
		return property.Nil{}
	}

	return slice[1:]
}

// Len returns the number of elements in the value
func (slice Slice[T]) Len() int {
	return len(slice)
}

// IsNil returns TRUE if the value is empty
func (slice Slice[T]) IsNil() bool {
	return slice.Len() == 0
}

// Map returns the map representation of this value
func (slice Slice[T]) Map() map[string]any {
	return slice.Head().Map()
}

// Raw returns the raw, unwrapped value being stored
func (slice Slice[T]) Raw() any {
	return slice
}

// Clone returns a deep copy of this value, which shares no slice with the original.
func (slice Slice[T]) Clone() (property.Value, error) {
	return deepClone(slice)
}

// DeepClone returns a deep copy of this value to deep.Clone, one level below the Counter.
func (slice Slice[T]) DeepClone(counter deep.Counter) (any, error) {

	// RULE: Clone the underlying slice, because deep would call this method again on a Slice
	result, err := deep.CloneWith([]T(slice), counter.Next())

	// The error is returned as it is, because deep.Clone wraps it once at the top of the walk
	if err != nil {
		return nil, err
	}

	return Slice[T](result), nil
}

// SliceOfMap returns the map representation of every value in this Slice
func (slice Slice[T]) SliceOfMap() []map[string]any {

	result := make([]map[string]any, 0, slice.Len())

	for index := range slice {
		result = append(result, slice[index].Map())
	}

	return result
}
