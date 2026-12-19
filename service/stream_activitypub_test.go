package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
)

// TestStream_RefusesReply pins the check the inbox makes before a reply is notified or recorded: a local,
// public Stream with closed replies refuses every reply, and a remote or private parent refuses nothing.
func TestStream_RefusesReply(t *testing.T) {

	const host = "https://local.example"
	const author = host + "/@author"

	// The in-memory mock cannot find a Stream by token or ID, so this runs against the local replica set
	_, session := newReplicaSetSession(t)

	locator := NewLocator()
	locator.host = host
	service := NewStream()
	service.host = host
	service.locatorService = &locator

	// saveParent stores a Stream with the provided token, policy, and audience, and returns its URL
	saveParent := func(token string, policy string, audience model.Permissions) string {
		parent := model.NewStream()
		parent.Token.Set(token)
		parent.ReplyPolicy = policy
		parent.DefaultAllow = audience
		parent.AttributedTo = model.PersonLink{ProfileURL: author}
		require.NoError(t, session.Collection("Stream").Save(&parent, "test"))
		return host + "/" + token
	}

	public := model.Permissions{model.MagicGroupIDAnonymous}
	private := model.Permissions{model.MagicGroupIDAuthenticated}

	closed := saveParent("closed", model.ReplyPolicyNobody, public)
	open := saveParent("open", model.ReplyPolicyEveryone, public)
	closedPrivate := saveParent("closed-private", model.ReplyPolicyNobody, private)

	testCases := []struct {
		name      string
		inReplyTo string
		expected  bool
	}{
		{"closed", closed, true},
		{"open", open, false},
		{"private", closedPrivate, false},
		{"remote parent", "https://remote.example/notes/1", false},
		{"missing local parent", host + "/missing", false},
		{"not a reply", "", false},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			refused, err := service.RefusesReply(session, testCase.inReplyTo)
			require.NoError(t, err)
			require.Equal(t, testCase.expected, refused)
		})
	}
}

// TestStream_CalcContext_ErrorsNameOnlyTheStreamID confirms that a Context collection that cannot be
// saved or filled names the Stream by its ID
func TestStream_CalcContext_ErrorsNameOnlyTheStreamID(t *testing.T) {

	// newPublicStream returns a public Stream with no context, which is the one that CalcContext writes
	newPublicStream := func() model.Stream {
		stream := newPrivateStream()
		stream.DefaultAllow = model.Permissions{model.MagicGroupIDAnonymous}
		return stream
	}

	t.Run("saving the collection", func(t *testing.T) {
		stream := newPublicStream()
		service := &Stream{collectionService: &Collection{}}

		err := service.CalcContext(brokenSession{}, &stream)
		requireStreamNamedByID(t, err, stream.StreamID)
		require.Equal(t, "Saving context collection", derp.Message(err))
		require.Empty(t, stream.Context, "a collection that was never saved is not the Stream's context")
	})

	t.Run("adding the Stream", func(t *testing.T) {
		stream := newPublicStream()
		service := &Stream{collectionService: &Collection{collectionItemService: &CollectionItem{}}}
		session := brokenSession{writable: map[string]bool{"Collection": true}}

		err := service.CalcContext(session, &stream)
		requireStreamNamedByID(t, err, stream.StreamID)
		require.Equal(t, "Adding Stream to context collection", derp.Message(err))
	})
}
