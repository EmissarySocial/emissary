package activitypub

import (
	"testing"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
)

// TestIsForgedAuthor confirms a Create or Update is refused only when its inline object
// names authors and its actor is not one of them
func TestIsForgedAuthor(t *testing.T) {

	alice := "https://remote.social/users/alice"
	bob := "https://remote.social/users/bob"

	activity := func(activityType string, object any) streams.Document {
		return streams.NewDocument(mapof.Any{
			vocab.PropertyType:   activityType,
			vocab.PropertyActor:  alice,
			vocab.PropertyObject: object,
		})
	}

	note := func(attributedTo any) mapof.Any {
		return mapof.Any{vocab.PropertyType: vocab.ObjectTypeNote, vocab.PropertyAttributedTo: attributedTo}
	}

	table := []struct {
		name     string
		activity streams.Document
		expected bool
	}{
		{"the actor's own note", activity(vocab.ActivityTypeCreate, note(alice)), false},
		{"another author's note", activity(vocab.ActivityTypeCreate, note(bob)), true},
		{"another author's edit", activity(vocab.ActivityTypeUpdate, note(bob)), true},
		{"the actor among several authors", activity(vocab.ActivityTypeCreate, note([]any{bob, alice})), false},
		{"an object with no author", activity(vocab.ActivityTypeUpdate, mapof.Any{vocab.PropertyType: vocab.ActorTypePerson}), false},
		{"an object delivered as a link", activity(vocab.ActivityTypeCreate, "https://remote.social/notes/1"), false},
		{"a boost of another author's note", activity(vocab.ActivityTypeAnnounce, note(bob)), false},
	}

	for _, test := range table {
		t.Run(test.name, func(t *testing.T) {
			require.Equal(t, test.expected, IsForgedAuthor(test.activity))
		})
	}
}
