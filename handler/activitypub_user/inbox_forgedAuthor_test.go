package activitypub_user

import (
	"testing"

	"github.com/benpate/hannibal/streams"
	"github.com/benpate/hannibal/vocab"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
)

// TestInbox_IsForgedAuthor confirms a Create or Update is refused only when its inline object
// names authors and its actor is not one of them
func TestInbox_IsForgedAuthor(t *testing.T) {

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
			require.Equal(t, test.expected, inbox_IsForgedAuthor(test.activity))
		})
	}
}
