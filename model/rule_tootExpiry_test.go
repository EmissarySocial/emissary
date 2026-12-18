package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestRuleToot_Expired stops an expired mute reading as muting, and keeps a current one
func TestRuleToot_Expired(t *testing.T) {

	rule := NewRule()
	rule.Action = RuleActionMute
	rule.Trigger = "https://remote.example/users/ann"

	rule.ExpireDate = time.Now().Add(time.Hour).Unix()
	require.True(t, rule.Toot().Muting, "a mute that runs for another hour")

	rule.ExpireDate = time.Now().Add(-time.Hour).Unix()
	require.False(t, rule.Toot().Muting, "a mute that ran out an hour ago")

	rule.ExpireDate = 0
	require.True(t, rule.Toot().Muting, "a mute with no end")
}

// TestRuleOrigin_NoOverlap gives every Rule exactly one origin
func TestRuleOrigin_NoOverlap(t *testing.T) {

	admin := NewRule()
	user := NewRule()
	user.UserID = primitive.NewObjectID()
	remote := NewRule()
	remote.UserID = primitive.NewObjectID()
	remote.FollowingID = primitive.NewObjectID()

	for name, rule := range map[string]Rule{"admin": admin, "user": user, "remote": remote} {
		count := 0
		for _, matches := range []bool{rule.OriginAdmin(), rule.OriginUser(), rule.OriginRemote()} {
			if matches {
				count++
			}
		}
		require.Equal(t, 1, count, name)
	}

	require.Equal(t, RuleOriginAdmin, admin.Origin())
	require.Equal(t, RuleOriginUser, user.Origin())
	require.Equal(t, RuleOriginRemote, remote.Origin())
}
