package asstrict

import (
	"github.com/EmissarySocial/hannibal/property"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/deep"
)

// deepClone returns a deep copy of a value as a property.Value, or an error if deep cannot copy it.
func deepClone[T property.Value](value T) (property.Value, error) {

	const location = "tools.asstrict.deepClone"

	result, err := deep.Clone(value)

	if err != nil {
		return property.Nil{}, derp.Wrap(err, location, "Unable to copy value")
	}

	// Send in the clones
	return result, nil
}
