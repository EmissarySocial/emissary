package mastodon

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
)

// TestHideSentMessages removes a conversation's sent messages from the list without deleting them,
// and lets a later message start it again
func TestHideSentMessages(t *testing.T) {

	// Step 1: A domain, and one message the User sent to both Bob and Carol
	factory, session, auth := newSearchTestFactory(t)

	const bob = "https://remote.example/users/bob"
	const carol = "https://remote.example/users/carol"

	send := func(recipients ...string) model.Object {
		object := model.NewObject()
		object.UserID = auth.UserID
		object.Permissions = recipients
		object.Value = mapof.Any{vocab.PropertyType: vocab.ObjectTypeNote}
		require.NoError(t, factory.Object().Save(session, &object, "Fixture"))
		return object
	}

	recipients := func() []string {
		sent, err := sentDirectMessages(factory, session, auth.UserID)
		require.NoError(t, err)

		result := make([]string, 0, len(sent))
		for _, message := range sent {
			result = append(result, message.RecipientURL)
		}

		return result
	}

	shared := send(bob, carol)
	require.ElementsMatch(t, []string{bob, carol}, recipients())

	// Step 2: Removing Bob's conversation hides the message from Bob's conversation only
	require.NoError(t, hideSentMessages(factory, session, auth.UserID, bob))
	require.ElementsMatch(t, []string{carol}, recipients())

	// Step 3: RULE: The message itself is still published for the people who received it
	loaded := model.NewObject()
	require.NoError(t, factory.Object().LoadByID(session, auth.UserID, shared.ObjectID, &loaded))
	require.Equal(t, []string{bob}, []string(loaded.HiddenConversations))

	// Step 4: Hiding again changes nothing
	require.NoError(t, hideSentMessages(factory, session, auth.UserID, bob))
	require.NoError(t, factory.Object().LoadByID(session, auth.UserID, shared.ObjectID, &loaded))
	require.Len(t, loaded.HiddenConversations, 1)

	// Step 5: A later message to Bob starts the conversation again
	send(bob)
	require.ElementsMatch(t, []string{bob, carol}, recipients())

	// New phone, who dis
}
