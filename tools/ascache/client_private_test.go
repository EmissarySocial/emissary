package ascache

import (
	"testing"

	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestIsPrivateDocument confirms a document is private when it names someone and not the public,
// in each form that a stored or fetched document writes its addressing
func TestIsPrivateDocument(t *testing.T) {

	bob := "https://remote.social/users/bob"

	table := []struct {
		name     string
		document mapof.Any
		expected bool
	}{
		{"an actor has no addressing", mapof.Any{vocab.PropertyType: vocab.ActorTypePerson}, false},
		{"a public note", mapof.Any{vocab.PropertyTo: []any{vocab.NamespaceActivityStreamsPublic}}, false},
		{"an unlisted note", mapof.Any{vocab.PropertyTo: []any{bob}, vocab.PropertyCC: []any{vocab.NamespaceASPublic}}, false},
		{"a direct note", mapof.Any{vocab.PropertyTo: []any{bob}}, true},
		{"a direct note addressed as one string", mapof.Any{vocab.PropertyTo: bob}, true},
		{"a direct note read from the database", mapof.Any{vocab.PropertyTo: primitive.A{bob}}, true},
		{"a followers-only note", mapof.Any{vocab.PropertyTo: []string{bob + "/followers"}}, true},
		{"an empty address list", mapof.Any{vocab.PropertyTo: []any{}}, false},
		{"a Create is as private as its object", mapof.Any{vocab.PropertyType: vocab.ActivityTypeCreate, vocab.PropertyObject: map[string]any{vocab.PropertyTo: []any{bob}}}, true},
		{"a Like is counted from the shared cache", mapof.Any{vocab.PropertyType: vocab.ActivityTypeLike, vocab.PropertyTo: []any{bob}}, false},
	}

	for _, test := range table {
		t.Run(test.name, func(t *testing.T) {
			require.Equal(t, test.expected, isPrivateDocument(test.document))
		})
	}
}
