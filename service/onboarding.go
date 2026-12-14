package service

import (
	"slices"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/sliceof"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

/******************************************
 * Onboarding
 *
 * The welcome pages a new User sees after signing up:
 * pick interests (FEATURED SearchTags, followed as tags),
 * then follow collections that match them -- local Users
 * first, then the admin's Starter Packs, if switched on.
 ******************************************/

// OnboardingLocalPackID is the ID that the welcome pages use for the collection of local Users
const OnboardingLocalPackID = "local"

// onboardingMaxInterests caps how many interests the first welcome page offers
const onboardingMaxInterests = 48

// onboardingMaxLocalUsers caps how many local Users the local collection lists
const onboardingMaxLocalUsers = 40

// Onboarding builds the welcome pages that a new User sees after signing up
type Onboarding struct {
	domainService      *Domain
	searchTagService   *SearchTag
	starterPackService *StarterPack
	tagFollowService   *TagFollow
	userService        *User
	hostname           string
}

// NewOnboarding returns a fully initialized Onboarding service
func NewOnboarding() Onboarding {
	return Onboarding{}
}

// Refresh updates any stateful data that is cached inside this service
func (service *Onboarding) Refresh(factory *Factory) {
	service.domainService = factory.Domain()
	service.searchTagService = factory.SearchTag()
	service.starterPackService = factory.StarterPack()
	service.tagFollowService = factory.TagFollow()
	service.userService = factory.User()
	service.hostname = factory.Hostname()
}

// IsAvailable returns TRUE if there are featured interests for a new User to pick from
func (service *Onboarding) IsAvailable(session data.Session) bool {

	// Signing up skips the welcome pages when there is nothing to pick
	count, err := service.searchTagService.Count(session, exp.Equal("stateId", model.SearchTagStateFeatured))

	if err != nil {
		derp.Report(derp.Wrap(err, "service.Onboarding.IsAvailable", "Counting featured tags"))
		return false
	}

	return count > 0
}

// Interests returns the FEATURED SearchTags that new Users choose from, in rank order
func (service *Onboarding) Interests(session data.Session) ([]model.SearchTag, error) {

	criteria := exp.Equal("stateId", model.SearchTagStateFeatured)
	result, err := service.searchTagService.Query(session, criteria, option.SortAsc("rank"), option.SortAsc("name"), option.MaxRows(onboardingMaxInterests))

	if err != nil {
		return nil, derp.Wrap(err, "service.Onboarding.Interests", "Loading featured tags")
	}

	// Something for everyone
	return result, nil
}

// FollowedInterests returns the normalized values of the interests this User follows
func (service *Onboarding) FollowedInterests(session data.Session, userID primitive.ObjectID) (sliceof.String, error) {

	// Load the tags this User follows
	tagFollows, err := service.tagFollowService.QueryByUser(session, userID, onboardingMaxInterests)

	if err != nil {
		return nil, derp.Wrap(err, "service.Onboarding.FollowedInterests", "Loading followed tags", userID)
	}

	// Keep only their values
	result := make(sliceof.String, 0, len(tagFollows))

	for _, tagFollow := range tagFollows {
		result = append(result, tagFollow.Value)
	}

	// You like what you like
	return result, nil
}

// SaveInterests makes the User follow the offered interests they picked, and unfollow the offered ones
// they left unpicked.  Values that were not offered are ignored, and other followed tags are untouched.
func (service *Onboarding) SaveInterests(session data.Session, userID primitive.ObjectID, picked []string) error {

	const location = "service.Onboarding.SaveInterests"

	// Load what was offered, and what the User already follows
	offered, err := service.Interests(session)

	if err != nil {
		return derp.Wrap(err, location, "Loading interests")
	}

	followed, err := service.FollowedInterests(session, userID)

	if err != nil {
		return derp.Wrap(err, location, "Loading followed interests", userID)
	}

	// Follow or unfollow each offered interest
	for _, searchTag := range offered {

		switch isPicked, isFollowed := slices.Contains(picked, searchTag.Value), slices.Contains(followed, searchTag.Value); {

		case isPicked && !isFollowed:
			if err := service.tagFollowService.Follow(session, userID, searchTag.Name); err != nil {
				return derp.Wrap(err, location, "Following interest", searchTag.Value)
			}

		case !isPicked && isFollowed:
			if err := service.tagFollowService.Unfollow(session, userID, searchTag.Name); err != nil {
				return derp.Wrap(err, location, "Unfollowing interest", searchTag.Value)
			}
		}
	}

	// Tastes noted
	return nil
}

// Collections returns the collections that match this User's interests: local Users first, then
// the admin's Starter Packs when they are switched on
func (service *Onboarding) Collections(session data.Session, userID primitive.ObjectID) ([]model.StarterPack, error) {

	const location = "service.Onboarding.Collections"

	interests, err := service.FollowedInterests(session, userID)

	if err != nil {
		return nil, derp.Wrap(err, location, "Loading interests", userID)
	}

	// Widen the interests with their synonyms
	interests, err = service.matchValues(session, interests)

	if err != nil {
		return nil, derp.Wrap(err, location, "Loading synonyms", userID)
	}

	result := make([]model.StarterPack, 0)

	// Local Users who share an interest
	localPack, err := service.LocalPack(session, userID, interests)

	if err != nil {
		return nil, derp.Wrap(err, location, "Loading local Users", userID)
	}

	if localPack.AccountCount() > 0 {
		result = append(result, localPack)
	}

	// RULE: Starter Packs only when the admin switched them on
	if !service.domainService.Cached().StarterPacks {
		return result, nil
	}

	starterPacks, err := service.starterPackService.QueryByInterests(session, interests)

	if err != nil {
		return nil, derp.Wrap(err, location, "Loading Starter Packs", userID)
	}

	// Locals first, then the world
	return append(result, starterPacks...), nil
}

// matchValues returns the interests plus every tag that shares a synonym group with one of them.
// A group is a SearchTag and the tags its admin listed as related.
func (service *Onboarding) matchValues(session data.Session, interests sliceof.String) (sliceof.String, error) {

	const location = "service.Onboarding.matchValues"

	// RULE: No interests, nothing to widen
	if len(interests) == 0 {
		return interests, nil
	}

	// Load the interests' own tags, and every tag that lists related tags.  `$gt ""` skips a
	// missing or empty field, where `$ne ""` would match every tag without one.
	criteria := exp.And(
		exp.Or(exp.In("value", []string(interests)), exp.GreaterThan("related", "")),
		exp.NotEqual("stateId", model.SearchTagStateBlocked),
	)

	searchTags, err := service.searchTagService.Query(session, criteria, option.Fields("value", "related"))

	if err != nil {
		return nil, derp.Wrap(err, location, "Loading related tags")
	}

	// Add every group that holds one of the interests.  One hop only, so groups never chain.
	result := make(sliceof.String, 0, len(interests))
	result = append(result, interests...)

	for _, searchTag := range searchTags {

		group := sliceof.String{searchTag.Value}

		for _, name := range searchTag.RelatedTags() {
			group = append(group, model.ToToken(name))
		}

		if !slices.ContainsFunc(group, interests.Contains) {
			continue
		}

		for _, value := range group {
			if (value != "") && !result.Contains(value) {
				result = append(result, value)
			}
		}
	}

	// RULE: Never match on a tag the admin blocked, even when a group lists it
	added := result[len(interests):]

	if len(added) == 0 {
		return result, nil
	}

	blocked, err := service.searchTagService.Query(session, exp.In("value", []string(added)).AndEqual("stateId", model.SearchTagStateBlocked), option.Fields("value"))

	if err != nil {
		return nil, derp.Wrap(err, location, "Loading blocked tags")
	}

	for _, searchTag := range blocked {
		result = slices.DeleteFunc(result, func(value string) bool { return value == searchTag.Value })
	}

	// Birds of a feather
	return result, nil
}

// LocalPack returns a collection of the public local Users who share one of the provided interests.
// Its StarterPackID is zero, since it is never saved.
func (service *Onboarding) LocalPack(session data.Session, userID primitive.ObjectID, interests sliceof.String) (model.StarterPack, error) {

	result := model.NewStarterPack()
	result.StarterPackID = primitive.NilObjectID
	result.URL = "https://" + service.hostname
	result.Name = "People on " + service.domainService.Cached().Label
	result.InterestValues = interests

	// RULE: No interests, no matches
	if len(interests) == 0 {
		return result, nil
	}

	// Collation makes the match ignore case, so #Tech finds a User who wrote "tech"
	criteria := exp.Equal("isPublic", true).AndIn("hashtags", []string(interests)).AndNotEqual("_id", userID)
	users, err := service.userService.Query(session, criteria, option.SortDesc("followerCount"), option.MaxRows(onboardingMaxLocalUsers), option.CaseSensitive(false))

	if err != nil {
		return result, derp.Wrap(err, "service.Onboarding.LocalPack", "Loading local Users")
	}

	for _, user := range users {
		result.Accounts = append(result.Accounts, model.StarterPackAccount{
			ActorID:  user.ActivityPubURL(),
			Name:     user.DisplayName,
			Username: "@" + user.Username + "@" + service.hostname,
			IconURL:  user.ActivityPubIconURL(),
		})
	}

	// Neighbors, assembled
	return result, nil
}

// FollowAll queues follows for every account in one collection, and returns how many were queued.
// The collection is named by StarterPackID, or by OnboardingLocalPackID for local Users.
func (service *Onboarding) FollowAll(session data.Session, userID primitive.ObjectID, packID string) (int, error) {

	const location = "service.Onboarding.FollowAll"

	// Load the collection
	starterPack, err := service.loadPack(session, userID, packID)

	if err != nil {
		return 0, derp.Wrap(err, location, "Loading collection", packID)
	}

	// Queue one follow per account
	service.starterPackService.QueueFollowAll(session, userID, &starterPack)
	return starterPack.AccountCount(), nil
}

// FollowOne queues a follow for a single account in one collection.
// The collection is named the same way as in FollowAll.
func (service *Onboarding) FollowOne(session data.Session, userID primitive.ObjectID, packID string, actorID string) error {

	const location = "service.Onboarding.FollowOne"

	// Load the collection
	starterPack, err := service.loadPack(session, userID, packID)

	if err != nil {
		return derp.Wrap(err, location, "Loading collection", packID)
	}

	// RULE: Only accounts listed in the collection can be followed from here
	if !slices.Contains(starterPack.ActorIDs(), actorID) {
		return derp.NotFound(location, "Account is not in this collection", packID, actorID)
	}

	// Queue the follow
	service.starterPackService.QueueFollow(session, userID, actorID)
	return nil
}

// loadPack returns the collection named by packID: the local Users who share the User's
// interests for OnboardingLocalPackID, or a StarterPack otherwise
func (service *Onboarding) loadPack(session data.Session, userID primitive.ObjectID, packID string) (model.StarterPack, error) {

	const location = "service.Onboarding.loadPack"

	if packID == OnboardingLocalPackID {

		// Rebuild the local collection, rather than trusting a list from the browser
		interests, err := service.FollowedInterests(session, userID)

		if err != nil {
			return model.NewStarterPack(), derp.Wrap(err, location, "Loading interests", userID)
		}

		// Widen them the same way Collections does, so the pack matches the one on the page
		interests, err = service.matchValues(session, interests)

		if err != nil {
			return model.NewStarterPack(), derp.Wrap(err, location, "Loading synonyms", userID)
		}

		return service.LocalPack(session, userID, interests)
	}

	// RULE: Starter Packs can be followed only while the admin has them switched on
	if !service.domainService.Cached().StarterPacks {
		return model.NewStarterPack(), derp.NotFound(location, "Starter Packs are switched off", packID)
	}

	// RULE: The ID must be a real ObjectID
	starterPackID, err := primitive.ObjectIDFromHex(packID)

	if err != nil {
		return model.NewStarterPack(), derp.BadRequest(location, "Invalid Starter Pack ID", packID)
	}

	// Load the Starter Pack
	starterPack := model.NewStarterPack()

	if err := service.starterPackService.LoadByID(session, starterPackID, &starterPack); err != nil {
		return model.NewStarterPack(), derp.Wrap(err, location, "Loading Starter Pack", starterPackID)
	}

	// Pack it up, pack it in
	return starterPack, nil
}
