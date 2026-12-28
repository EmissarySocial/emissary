package service

import (
	"context"
	"net/http"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	querysync "github.com/EmissarySocial/emissary/queries/sync"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/sliceof"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// newOnboardingTest returns an Onboarding service wired to a fresh database, with Starter Packs switched on or off
func newOnboardingTest(t *testing.T, starterPacks bool) (*Onboarding, data.Session) {

	t.Helper()

	database := newDomainTestDatabase(t)
	require.NoError(t, querysync.TagFollow(context.Background(), database))
	require.NoError(t, querysync.StarterPack(context.Background(), database))
	session := newStreamTokenSession(t, database)

	domain := model.NewWritableDomain()
	domain.Label = "Qwerty"
	domain.StarterPacks = starterPacks

	domainService := NewDomain()
	domainService.cache.Store(&domain)

	searchTagService := NewSearchTag()
	starterPackService := NewStarterPack()
	tagFollowService := NewTagFollow()
	userService := NewUser()

	onboarding := &Onboarding{
		domainService:      &domainService,
		searchTagService:   &searchTagService,
		starterPackService: &starterPackService,
		tagFollowService:   &tagFollowService,
		userService:        &userService,
		hostname:           "qwerty.social",
	}

	return onboarding, session
}

// saveTestSearchTag saves a SearchTag in the provided state
func saveTestSearchTag(t *testing.T, session data.Session, name string, stateID int) {
	t.Helper()
	searchTag := model.NewSearchTag()
	searchTag.Name = name
	searchTag.Value = model.ToToken(name)
	searchTag.StateID = stateID
	require.NoError(t, session.Collection("SearchTag").Save(&searchTag, "test"))
}

// saveTestStarterPack saves a StarterPack with the provided interests, synced or not
func saveTestStarterPack(t *testing.T, session data.Session, name string, interests string, rank int, synced bool) model.StarterPack {

	t.Helper()

	starterPack := model.NewStarterPack()
	starterPack.URL = "https://fedidevs.com/s/" + name + "/"
	starterPack.Name = name
	starterPack.Rank = rank
	starterPack.SetInterests(interests)
	starterPack.Accounts = sliceof.Object[model.StarterPackAccount]{{ActorID: "https://djs.social/users/" + name}}

	if synced {
		starterPack.SyncDate = 1
	}

	require.NoError(t, session.Collection("StarterPack").Save(&starterPack, "test"))
	return starterPack
}

// TestOnboarding_Interests offers only FEATURED tags, and saving follows the picked ones and unfollows the rest
func TestOnboarding_Interests(t *testing.T) {

	onboarding, session := newOnboardingTest(t, false)
	userID := primitive.NewObjectID()

	saveTestSearchTag(t, session, "Tech", model.SearchTagStateFeatured)
	saveTestSearchTag(t, session, "Music", model.SearchTagStateFeatured)
	saveTestSearchTag(t, session, "Gossip", model.SearchTagStateAllowed)

	require.True(t, onboarding.IsAvailable(session))

	interests, err := onboarding.Interests(session)
	require.NoError(t, err)
	require.Len(t, interests, 2)

	// A tag the User followed some other way is left alone
	require.NoError(t, onboarding.tagFollowService.Follow(session, userID, "cats"))

	// Picking an interest that was not offered does nothing
	require.NoError(t, onboarding.SaveInterests(session, userID, []string{"tech", "music", "gossip"}))

	followed, err := onboarding.FollowedInterests(session, userID)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"tech", "music", "cats"}, followed)

	// Going Back and unpicking one unfollows it
	require.NoError(t, onboarding.SaveInterests(session, userID, []string{"tech"}))

	followed, err = onboarding.FollowedInterests(session, userID)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"tech", "cats"}, followed)
}

// TestOnboarding_NotAvailable skips the welcome pages when no tag is featured
func TestOnboarding_NotAvailable(t *testing.T) {
	onboarding, session := newOnboardingTest(t, true)
	saveTestSearchTag(t, session, "Tech", model.SearchTagStateAllowed)
	require.False(t, onboarding.IsAvailable(session))
}

// TestOnboarding_Collections_SwitchedOn lists local Users first, then matching synced Starter Packs in rank order
func TestOnboarding_Collections_SwitchedOn(t *testing.T) {

	onboarding, session := newOnboardingTest(t, true)
	userID := primitive.NewObjectID()

	require.NoError(t, onboarding.tagFollowService.Follow(session, userID, "Tech"))

	// Two public local Users share the interest, in another case; one private User and the new User do not count
	for _, user := range []model.User{
		{UserID: primitive.NewObjectID(), Username: "ada", DisplayName: "Ada", ProfileURL: "https://qwerty.social/@ada", Hashtags: sliceof.String{"TECH"}, IsPublic: true},
		{UserID: primitive.NewObjectID(), Username: "hidden", ProfileURL: "https://qwerty.social/@hidden", Hashtags: sliceof.String{"tech"}, IsPublic: false},
		{UserID: userID, Username: "me", ProfileURL: "https://qwerty.social/@me", Hashtags: sliceof.String{"tech"}, IsPublic: true},
	} {
		require.NoError(t, session.Collection("User").Save(&user, "test"))
	}

	saveTestStarterPack(t, session, "second", "tech", 2, true)
	saveTestStarterPack(t, session, "first", "#Tech music", 1, true)
	saveTestStarterPack(t, session, "unsynced", "tech", 0, false)
	saveTestStarterPack(t, session, "elsewhere", "food", 0, true)

	collections, err := onboarding.Collections(session, userID)
	require.NoError(t, err)
	require.Len(t, collections, 3)

	// Local Users first, built on demand
	require.True(t, collections[0].IsLocal())
	require.Equal(t, "People on Qwerty", collections[0].Name)
	require.Len(t, collections[0].Accounts, 1)
	require.Equal(t, "https://qwerty.social/@ada", collections[0].Accounts[0].ActorID)
	require.Equal(t, "@ada@qwerty.social", collections[0].Accounts[0].Username)

	// Then Starter Packs, in rank order
	require.Equal(t, "first", collections[1].Name)
	require.Equal(t, "second", collections[2].Name)

	// Following the local collection queues one follow per local User
	count, err := onboarding.FollowAll(session, userID, OnboardingLocalPackID)
	require.NoError(t, err)
	require.Equal(t, 1, count)

	// Following a Starter Pack works while switched on
	count, err = onboarding.FollowAll(session, userID, collections[1].StarterPackID.Hex())
	require.NoError(t, err)
	require.Equal(t, 1, count)

	// A malformed ID is refused
	_, err = onboarding.FollowAll(session, userID, "nope")
	require.Equal(t, http.StatusBadRequest, derp.ErrorCode(err))

	// One account from each kind of collection can be followed on its own
	require.NoError(t, onboarding.FollowOne(session, userID, OnboardingLocalPackID, collections[0].Accounts[0].ActorID))
	require.NoError(t, onboarding.FollowOne(session, userID, collections[1].StarterPackID.Hex(), collections[1].Accounts[0].ActorID))

	// An account that is not in the collection is refused
	err = onboarding.FollowOne(session, userID, collections[1].StarterPackID.Hex(), "https://elsewhere.social/users/mallory")
	require.Equal(t, http.StatusNotFound, derp.ErrorCode(err))
}

// TestOnboarding_Collections_SwitchedOff shows no Starter Packs, and refuses to follow one
func TestOnboarding_Collections_SwitchedOff(t *testing.T) {

	onboarding, session := newOnboardingTest(t, false)
	userID := primitive.NewObjectID()

	require.NoError(t, onboarding.tagFollowService.Follow(session, userID, "tech"))
	starterPack := saveTestStarterPack(t, session, "pack", "tech", 0, true)

	collections, err := onboarding.Collections(session, userID)
	require.NoError(t, err)
	require.Empty(t, collections)

	_, err = onboarding.FollowAll(session, userID, starterPack.StarterPackID.Hex())
	require.Equal(t, http.StatusNotFound, derp.ErrorCode(err))

	err = onboarding.FollowOne(session, userID, starterPack.StarterPackID.Hex(), "https://djs.social/users/a")
	require.Equal(t, http.StatusNotFound, derp.ErrorCode(err))
}

// saveTestRelatedTag saves a SearchTag in the provided state, listing other tags as related
func saveTestRelatedTag(t *testing.T, session data.Session, name string, stateID int, related string) {
	t.Helper()
	searchTag := model.NewSearchTag()
	searchTag.Name = name
	searchTag.Value = model.ToToken(name)
	searchTag.StateID = stateID
	searchTag.Related = related
	require.NoError(t, session.Collection("SearchTag").Save(&searchTag, "test"))
}

// TestOnboarding_MatchValues widens interests with each synonym group, in both directions, one hop deep
func TestOnboarding_MatchValues(t *testing.T) {

	onboarding, session := newOnboardingTest(t, true)

	saveTestRelatedTag(t, session, "Cat", model.SearchTagStateFeatured, "#Kitten #Cats #Spam")
	saveTestRelatedTag(t, session, "Kitten", model.SearchTagStateAllowed, "#Lion")
	saveTestRelatedTag(t, session, "Dog", model.SearchTagStateFeatured, "#Puppy")
	saveTestRelatedTag(t, session, "Spam", model.SearchTagStateBlocked, "")
	saveTestRelatedTag(t, session, "Gone", model.SearchTagStateBlocked, "#Fish")

	match := func(interests ...string) []string {
		result, err := onboarding.matchValues(session, interests)
		require.NoError(t, err)
		return result
	}

	// A tag brings in the tags it lists, but never a blocked one
	require.ElementsMatch(t, []string{"cat", "kitten", "cats"}, match("cat"))

	// A listed tag brings in its group too, plus its own one-hop group
	require.ElementsMatch(t, []string{"kitten", "lion", "cat", "cats"}, match("kitten"))

	// Groups stay apart, and a blocked tag's list counts for nothing
	require.ElementsMatch(t, []string{"dog", "puppy"}, match("dog"))
	require.ElementsMatch(t, []string{"fish"}, match("fish"))

	// No interests, no work
	require.Empty(t, match())
}

// TestOnboarding_Collections_Synonyms matches a Starter Pack through a synonym the admin listed
func TestOnboarding_Collections_Synonyms(t *testing.T) {

	onboarding, session := newOnboardingTest(t, true)
	userID := primitive.NewObjectID()

	saveTestRelatedTag(t, session, "Cat", model.SearchTagStateFeatured, "#Kitten")
	require.NoError(t, onboarding.tagFollowService.Follow(session, userID, "Kitten"))

	saveTestStarterPack(t, session, "cats", "cat", 1, true)
	saveTestStarterPack(t, session, "dogs", "dog", 2, true)

	collections, err := onboarding.Collections(session, userID)
	require.NoError(t, err)
	require.Len(t, collections, 1)
	require.Equal(t, "cats", collections[0].Name)
}
