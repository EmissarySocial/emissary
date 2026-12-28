package activitypub_application

import (
	"testing"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
)

// TestReceiveAnswer_NamesNoFollow confirms that an Accept or a Reject that names no Follow
// changes nothing and returns no error, so that its sender gets the same 202 as a blocked one
func TestReceiveAnswer_NamesNoFollow(t *testing.T) {

	for _, activityType := range []string{vocab.ActivityTypeAccept, vocab.ActivityTypeReject} {

		for name, object := range map[string]any{
			"NoObject":         nil,
			"EmptyObject":      "",
			"ObjectWithoutID":  mapof.Any{vocab.PropertyType: vocab.ActivityTypeFollow},
			"ObjectWithBlank":  mapof.Any{vocab.PropertyType: vocab.ActivityTypeFollow, vocab.PropertyID: ""},
			"ListOfNothing":    []any{},
			"ObjectIsANumber":  7,
			"ObjectIsABoolean": true,
		} {
			t.Run(activityType+"/"+name, func(t *testing.T) {

				value := mapof.Any{
					vocab.PropertyType:  activityType,
					vocab.PropertyActor: "https://relay.example/actor",
				}

				if object != nil {
					value[vocab.PropertyObject] = object
				}

				activity := streams.NewDocument(value, streams.WithClient(streams.NewNilClient()))

				// RULE: The Context holds no factory, so a handler that went on to look anything
				// up would panic here
				context := Context{senderID: "https://relay.example/actor"}

				require.NotPanics(t, func() {
					require.NoError(t, inboxRouter.Handle(context, activity))
				})
			})
		}
	}
}
