package build

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/stretchr/testify/require"
)

// TestFollower asserts that builder.Follower implements the Builder interface
func TestFollower(t *testing.T) {
	builder := Builder(Follower{})
	require.NotNil(t, builder)
}

// TestFollower_Label confirms the label falls back from name, to profile URL, to email address
func TestFollower_Label(t *testing.T) {

	label := func(actor model.PersonLink) string {
		follower := model.NewFollower()
		follower.Actor = actor
		return Follower{_follower: &follower}.Label()
	}

	require.Equal(t, "Alice", label(model.PersonLink{Name: "Alice", ProfileURL: "https://remote.social/@alice", EmailAddress: "alice@remote.social"}))
	require.Equal(t, "https://remote.social/@alice", label(model.PersonLink{ProfileURL: "https://remote.social/@alice", EmailAddress: "alice@remote.social"}))
	require.Equal(t, "alice@remote.social", label(model.PersonLink{EmailAddress: "alice@remote.social"}))
	require.Equal(t, "", label(model.PersonLink{}))
}
