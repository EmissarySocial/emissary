package handler

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestPostEmailFollower_State confirms that signing up again makes an imported Follower wait for a
// confirmation, and leaves a confirmed one alone
func TestPostEmailFollower_State(t *testing.T) {

	session, _ := hndNewSession(t)
	factory := hndNewFactory(t, "example.com")

	// signUp subscribes one address that already has a Follower, and returns the state stored afterward
	signUp := func(t *testing.T, before string) string {
		t.Helper()

		follower := model.NewFollower()
		follower.ParentType = model.FollowerTypeUser
		follower.ParentID = primitive.NewObjectID()
		follower.Method = model.FollowerMethodEmail
		follower.StateID = before
		follower.Actor.ProfileURL = "sarah@connor.mil"
		require.NoError(t, session.Collection("Follower").Save(&follower, "seed"))

		form := url.Values{
			"parentId": {follower.ParentID.Hex()},
			"type":     {model.FollowerTypeUser},
			"name":     {"Sarah Connor"},
			"email":    {"Sarah@Connor.mil"},
		}

		// The parent User does not exist, so the handler stops after the save and before the email
		ctx, _ := hndContext(http.MethodPost, "/.follower/email", echo.MIMEApplicationForm, form.Encode())
		err := PostEmailFollower(ctx, factory, session)
		require.True(t, derp.IsNotFound(err), "expected the missing parent, but got: %v", err)

		after := model.NewFollower()
		require.NoError(t, session.Collection("Follower").Load(exp.Equal("_id", follower.FollowerID), &after))
		require.NotEmpty(t, after.Data.GetString(model.FollowerDataSecret), "the signup was not saved")

		return after.StateID
	}

	for before, expected := range map[string]string{
		model.FollowerStateImportPending: model.FollowerStatePending,
		model.FollowerStatePending:       model.FollowerStatePending,
		model.FollowerStateActive:        model.FollowerStateActive,
	} {
		t.Run(before, func(t *testing.T) {
			require.Equal(t, expected, signUp(t, before))
		})
	}
}
