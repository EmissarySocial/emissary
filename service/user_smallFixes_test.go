package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/stretchr/testify/require"
)

// TestUser_Refresh_SetsSearchTagService wires the SearchTag service that CalculateTags uses
func TestUser_Refresh_SetsSearchTagService(t *testing.T) {

	factory := Factory{serverFactory: &lifecycleServerFactory{}}
	factory.config.Hostname = "example.com"

	userService := User{}
	userService.Refresh(&factory)

	require.Same(t, factory.SearchTag(), userService.searchTagService)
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
