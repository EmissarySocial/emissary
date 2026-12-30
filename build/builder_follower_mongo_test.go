package build

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/stretchr/testify/require"
)

// stubFollowerFactory satisfies the Factory interface by embedding it (nil) and overriding only Follower()
type stubFollowerFactory struct {
	Factory
	follower *service.Follower
}

// Follower returns the Follower service under test. Implements the Factory interface.
func (factory stubFollowerFactory) Follower() *service.Follower {
	return factory.follower
}

// TestBuilder_ImportedFollower confirms that an imported Follower does not read as "Follows You"
func TestBuilder_ImportedFollower(t *testing.T) {

	const active = "https://remote.example/@alice"
	const imported = "https://remote.example/@imported"

	session := newAttachmentTestSession(t)
	followerService := service.NewFollower()
	user := model.NewUser()

	for profileURL, stateID := range map[string]string{
		active:   model.FollowerStateActive,
		imported: model.FollowerStateImportPending,
	} {
		follower := model.NewFollower()
		follower.ParentType = model.FollowerTypeUser
		follower.ParentID = user.UserID
		follower.Method = model.FollowerMethodActivityPub
		follower.StateID = stateID
		follower.Actor.ProfileURL = profileURL
		require.NoError(t, session.Collection("Follower").Save(&follower, "seed"))
	}

	common := Common{
		_factory:       stubFollowerFactory{follower: &followerService},
		_session:       session,
		_authorization: model.Authorization{UserID: user.UserID},
	}

	// The badge on a profile
	require.Equal(t, active, common.FollowerByURL(active).Actor.ProfileURL)
	require.Empty(t, common.FollowerByURL(imported).Actor.ProfileURL)

	// The check behind a reply policy of "people the author follows"
	inbox := Inbox{_user: &user, CommonWithTemplate: CommonWithTemplate{Common: common}}
	require.True(t, inbox.isFollowedBy(active))
	require.False(t, inbox.isFollowedBy(imported))
}
