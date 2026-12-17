package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestUser_Refresh_SetsSearchTagService wires the SearchTag service that CalculateTags uses
func TestUser_Refresh_SetsSearchTagService(t *testing.T) {

	factory := Factory{serverFactory: &lifecycleServerFactory{}}
	factory.config.Hostname = "example.com"

	userService := User{}
	userService.Refresh(&factory)

	require.Same(t, factory.SearchTag(), userService.searchTagService)
}

// TestUser_CalcFollowingCount_ZeroID does nothing for a zero UserID, before any database call
func TestUser_CalcFollowingCount_ZeroID(t *testing.T) {
	require.NoError(t, (&User{}).CalcFollowingCount(unreadableSession{}, primitive.NilObjectID))
}

// TestUser_CalcNewUsername_NameThatCleansToNothing falls back to the User's ID, never an empty username
func TestUser_CalcNewUsername_NameThatCleansToNothing(t *testing.T) {

	database := newDomainTestDatabase(t)
	session := newOAuthClientSession(t, database)
	service := &User{}

	for _, displayName := range []string{"...", "@ann", " . "} {
		user := model.NewUser()
		user.DisplayName = displayName

		require.NoError(t, service.CalcNewUsername(session, &user), displayName)
		require.Equal(t, user.UserID.Hex(), user.Username, displayName)
	}
}
