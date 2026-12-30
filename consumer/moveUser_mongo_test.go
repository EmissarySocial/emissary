package consumer

import (
	"context"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/postcommit"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/stretchr/testify/require"
)

// TestMoveUser_SkipsImportedFollowers confirms that a moving User tells the people who follow them, and
// not a Follower who was imported and never followed this account
func TestMoveUser_SkipsImportedFollowers(t *testing.T) {

	fixture := newDeleteFixture(t)

	user := model.NewUser()
	user.ProfileURL = "https://example.com/@" + user.UserID.Hex()
	fixture.save(t, "User", &user)

	for profileURL, stateID := range map[string]string{
		"https://remote.example/@alice":    model.FollowerStateActive,
		"https://remote.example/@imported": model.FollowerStateImportPending,
	} {
		follower := model.NewFollower()
		follower.ParentType = model.FollowerTypeUser
		follower.ParentID = user.UserID
		follower.Method = model.FollowerMethodActivityPub
		follower.StateID = stateID
		follower.Actor.ProfileURL = profileURL
		fixture.save(t, "Follower", &follower)
	}

	// Keep the tasks instead of sending them
	tasks := postcommit.NewTasks()
	session, err := fixture.factory.Server().Session(postcommit.WithContext(context.Background(), tasks))
	require.NoError(t, err)

	result := MoveUser(fixture.factory, session, &user, mapof.Any{"actor": "https://new.example.com/@me"})
	require.Equal(t, queue.ResultStatusSuccess, result.Status)

	recipients := make([]string, 0)
	for _, task := range tasks.Drain() {
		if task.Arguments.GetString(vocab.PropertyType) == vocab.ActivityTypeMove {
			recipients = append(recipients, task.Arguments.GetSliceOfString(vocab.PropertyTo)...)
		}
	}

	require.ElementsMatch(t, []string{"https://new.example.com/@me", "https://remote.example/@alice"}, recipients)
}
