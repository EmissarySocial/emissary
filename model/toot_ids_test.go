package model

import (
	"testing"

	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/stretchr/testify/require"
)

// TestStreamToot_LeavesReplyIDToCaller never sends a parent's raw URL as in_reply_to_id
func TestStreamToot_LeavesReplyIDToCaller(t *testing.T) {
	stream := NewStream()
	stream.InReplyTo = "https://remote.example/notes/1"
	require.Empty(t, stream.Toot("https://example.com").InReplyToID)
}

// TestResponseToot_EncodesIDs names the status and account the way every other surface does
func TestResponseToot_EncodesIDs(t *testing.T) {

	response := NewResponse()
	response.Type = vocab.ActivityTypeLike
	response.Actor = "https://remote.example/users/ann"
	response.Object = "https://example.com/notes/1"

	status := response.Toot("https://example.com")

	postURL, ok := DecodeRemoteStatusID(status.ID)
	require.True(t, ok, "the status ID is encoded, not a raw URL")
	require.Equal(t, status.URI, postURL)

	actorURL, ok := DecodeRemoteAccountID(status.Account.ID)
	require.True(t, ok, "the account ID is encoded, not a raw URL")
	require.Equal(t, response.Actor, actorURL)
}
