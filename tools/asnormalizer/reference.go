package asnormalizer

import (
	"time"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
)

// Reference normalizes a wrapper whose object lives on another host: the wrapper keeps its own
// identity, and the object is reduced to its id.
func Reference(wrapper streams.Document, object streams.Document) map[string]any {

	return map[string]any{
		vocab.PropertyType:      wrapper.Type(),
		vocab.PropertyID:        wrapper.ID(),
		vocab.PropertyActor:     wrapper.ActorID(),
		vocab.PropertyObject:    object.ID(),
		vocab.PropertyPublished: first(wrapper.Published(), time.Now()),
	}
}
