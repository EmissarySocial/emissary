package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestSearchActors confirms that cached profiles are found by name and by username, and that posts,
// server actors, and one User's private copies are not found.
func TestSearchActors(t *testing.T) {

	service := newLikesTestService(t)

	actor := func(id string, actorType string, username string, name string) streams.Document {
		return streams.NewDocument(map[string]any{
			vocab.PropertyID:                id,
			vocab.PropertyType:              actorType,
			vocab.PropertyPreferredUsername: username,
			vocab.PropertyName:              name,
		})
	}

	// Save profiles, a post, and a private copy
	require.NoError(t, service.Save(actor("https://remote.test/users/1", vocab.ActorTypePerson, "jsmith", "Joanne Smith")))
	require.NoError(t, service.Save(actor("https://remote.test/users/2", vocab.ActorTypeService, "newsbot", "Daily News")))
	require.NoError(t, service.Save(actor("https://remote.test/actor", vocab.ActorTypeApplication, "remote.test", "Joanne's Server")))
	require.NoError(t, service.Save(streams.NewDocument(map[string]any{vocab.PropertyID: "https://remote.test/notes/1", vocab.PropertyType: vocab.ObjectTypeNote, vocab.PropertyName: "Joanne"})))

	private := actor("https://remote.test/users/3", vocab.ActorTypePerson, "joprivate", "Joanne Private")
	private.SetProperty(vocab.PropertyTo, "https://localhost/@alice")
	require.NoError(t, service.SaveForUser(primitive.NewObjectID(), private))

	search := func(text string) []model.PersonLink {
		result, err := service.SearchActors(text, text, false, 10)
		require.NoError(t, err)
		return result
	}

	// Half of a name finds the person, in any case
	result := search("JOAN")
	require.Len(t, result, 1)
	require.Equal(t, "https://remote.test/users/1", result[0].ProfileURL)
	require.Equal(t, "Joanne Smith", result[0].Name)
	require.Equal(t, "@jsmith@remote.test", result[0].Username)

	// So does the start of a username, but not the middle of one
	require.Len(t, search("newsb"), 1)
	require.Empty(t, search("sbot"))

	// An exact search finds only a whole name or username, in any case
	for text, expected := range map[string]int{"JSMITH": 1, "joanne smith": 1, "joanne": 0, "jsm": 0} {
		exact, err := service.SearchActors(text, text, true, 10)
		require.NoError(t, err)
		require.Len(t, exact, expected, text)
	}

	// Text is matched as it is typed, never as a pattern
	require.Empty(t, search(".*"))
}
