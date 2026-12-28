package model

import (
	"reflect"
	"testing"
	"time"

	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
)

// requireNoSharedMemory fails if any map, slice, or pointer inside duplicate is also inside original
func requireNoSharedMemory(t *testing.T, original any, duplicate any) {

	t.Helper()

	if path, isShared := sharedMemory(reflect.ValueOf(original), reflect.ValueOf(duplicate), "value"); isShared {
		require.Failf(t, "shared memory", "%s is shared between the original and the copy", path)
	}
}

// requireEveryFieldSet fails if any top-level field of value is zero, so a fixture keeps up with new fields
func requireEveryFieldSet(t *testing.T, value any) {

	t.Helper()

	reflected := reflect.ValueOf(value)

	for index := range reflected.NumField() {
		require.False(t, reflected.Field(index).IsZero(), "the fixture must populate %s", reflected.Type().Field(index).Name)
	}
}

// sharedMemory walks two values of one type in step, and returns the path of the first memory they share
func sharedMemory(original reflect.Value, duplicate reflect.Value, path string) (string, bool) {

	// RULE: Only values of one type can be walked in step
	if !original.IsValid() || !duplicate.IsValid() || (original.Type() != duplicate.Type()) {
		return "", false
	}

	// A time.Time holds a *Location, but no method changes one in place
	if original.Type() == reflect.TypeFor[time.Time]() {
		return "", false
	}

	switch original.Kind() {

	case reflect.Map:
		if original.IsNil() || duplicate.IsNil() {
			return "", false
		}

		if original.Pointer() == duplicate.Pointer() {
			return path, true
		}

		iterator := original.MapRange()
		for iterator.Next() {
			childPath := path + "[" + iterator.Key().String() + "]"
			if childPath, isShared := sharedMemory(iterator.Value(), duplicate.MapIndex(iterator.Key()), childPath); isShared {
				return childPath, true
			}
		}

	case reflect.Slice:

		// A slice with no capacity has no elements to share, and slices.Clone keeps its pointer
		if (original.Cap() == 0) || (duplicate.Cap() == 0) {
			return "", false
		}

		if original.Pointer() == duplicate.Pointer() {
			return path, true
		}

		for index := range min(original.Len(), duplicate.Len()) {
			if childPath, isShared := sharedMemory(original.Index(index), duplicate.Index(index), path+"[]"); isShared {
				return childPath, true
			}
		}

	case reflect.Pointer:
		if original.IsNil() || duplicate.IsNil() {
			return "", false
		}

		if original.Pointer() == duplicate.Pointer() {
			return path, true
		}

		return sharedMemory(original.Elem(), duplicate.Elem(), path)

	case reflect.Interface:
		if original.IsNil() || duplicate.IsNil() {
			return "", false
		}

		return sharedMemory(original.Elem(), duplicate.Elem(), path)

	case reflect.Struct:
		for index := range original.NumField() {
			childPath := path + "." + original.Type().Field(index).Name
			if childPath, isShared := sharedMemory(original.Field(index), duplicate.Field(index), childPath); isShared {
				return childPath, true
			}
		}
	}

	// Nothing shared here
	return "", false
}

// TestSharedMemory pins that the walker finds memory shared at any depth, and nothing else
func TestSharedMemory(t *testing.T) {

	shared := func(original any, duplicate any) bool {
		_, isShared := sharedMemory(reflect.ValueOf(original), reflect.ValueOf(duplicate), "value")
		return isShared
	}

	nested := mapof.Any{"key": "value"}
	list := []string{"one"}
	pointer := &Vault{}

	t.Run("SameMap", func(t *testing.T) {
		require.True(t, shared(nested, nested))
	})

	t.Run("MapInsideACopiedMap", func(t *testing.T) {
		require.True(t, shared(mapof.Any{"child": nested}, mapof.Any{"child": nested}))
	})

	t.Run("SameSlice", func(t *testing.T) {
		require.True(t, shared(list, list))
	})

	t.Run("SamePointer", func(t *testing.T) {
		require.True(t, shared(pointer, pointer))
	})

	t.Run("UnexportedField", func(t *testing.T) {
		original := Vault{plaintext: mapof.String{"key": "value"}}
		require.True(t, shared(original, Vault{plaintext: original.plaintext}))
	})

	t.Run("SeparateCopies", func(t *testing.T) {
		require.False(t, shared(mapof.Any{"child": mapof.Any{"key": "value"}}, mapof.Any{"child": mapof.Any{"key": "value"}}))
	})

	t.Run("NilAndEmpty", func(t *testing.T) {
		require.False(t, shared(mapof.Any(nil), mapof.Any(nil)))
		require.False(t, shared([]string{}, []string{}))
		require.False(t, shared((*Vault)(nil), (*Vault)(nil)))
	})

	t.Run("SharedTimeLocation", func(t *testing.T) {
		now := time.Now()
		require.False(t, shared(now, now))
	})
}
