package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/exp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestUser_QueryBlockedActors returns the local Users that a User has blocked, against a real MongoDB
func TestUser_QueryBlockedActors(t *testing.T) {

	database := newDomainTestDatabase(t)
	session := newOAuthClientSession(t, database)

	ruleService := NewRule()
	service := &User{host: "https://example.com", ruleService: &ruleService}

	// Three local Users: one blocked by ID, one by username, one left alone
	saveUser := func(username string) model.User {
		user := model.NewUser()
		user.Username = username
		user.DisplayName = username
		require.NoError(t, service.collection(session).Save(&user, "test"))
		return user
	}

	byID := saveUser("blockedbyid")
	byName := saveUser("blockedbyname")
	saveUser("friend")

	// The blocking User's rules, including one for an actor on another server
	ownerID := primitive.NewObjectID()

	saveBlock := func(actorURL string) {
		rule := model.NewRule()
		rule.UserID = ownerID
		rule.Type = model.RuleTypeActor
		rule.Action = model.RuleActionBlock
		rule.Trigger = actorURL
		rule.MatchKey = model.RuleMatchKey(model.RuleTypeActor, actorURL)
		require.NoError(t, ruleService.collection(session).Save(&rule, "test"))
	}

	saveBlock("https://example.com/@" + byID.UserID.Hex())
	saveBlock("https://example.com/@blockedbyname")
	saveBlock("https://remote.example/@stranger")

	users, err := service.QueryBlockedActors(session, ownerID, exp.All())
	require.NoError(t, err)

	found := []primitive.ObjectID{}
	for _, user := range users {
		found = append(found, user.UserID)
	}

	require.ElementsMatch(t, []primitive.ObjectID{byID.UserID, byName.UserID}, found)
}

// TestUser_QueryBlockedActors_NoBlocks returns no one for a User with no block rules
func TestUser_QueryBlockedActors_NoBlocks(t *testing.T) {

	database := newDomainTestDatabase(t)
	session := newOAuthClientSession(t, database)

	ruleService := NewRule()
	service := &User{host: "https://example.com", ruleService: &ruleService}

	users, err := service.QueryBlockedActors(session, primitive.NewObjectID(), exp.All())
	require.NoError(t, err)
	require.Empty(t, users)
}
