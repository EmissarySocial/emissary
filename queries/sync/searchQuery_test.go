package sync

import (
	"reflect"
	"testing"

	"github.com/EmissarySocial/emissary/model"
)

// TestSearchQueryIndexKeysExist guards every index key and partial-filter field on the
// SearchQuery collection against the model it indexes (BUG-005901).
func TestSearchQueryIndexKeysExist(t *testing.T) {
	assertIndexKeysExist(t, searchQueryIndexes(), reflect.TypeOf(model.SearchQuery{}))
}
