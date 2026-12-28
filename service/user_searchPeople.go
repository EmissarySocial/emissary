package service

import (
	"slices"
	"strings"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// PeopleSearchScan is the most records read from each place that people are searched for
const PeopleSearchScan = 200

// SearchPeople finds people by name or username, best matches first. With following, only people the
// User follows are searched.
func (service *User) SearchPeople(session data.Session, userID primitive.ObjectID, query string, following bool) ([]model.PersonLink, error) {

	const location = "service.User.SearchPeople"

	sources := []func(data.Session, primitive.ObjectID, string) ([]model.PersonLink, error){}

	// RULE: An anonymous caller follows nobody, and sees only the people on this server
	if !userID.IsZero() {
		sources = append(sources, service.searchFollowing)
	}

	if !userID.IsZero() && !following {
		sources = append(sources, service.searchFollowers)
	}

	if !following {
		sources = append(sources, service.searchUsers)
	}

	if !userID.IsZero() && !following {
		sources = append(sources, service.searchSavedProfiles)
	}

	// Collect people from each place, closest to the User first
	people := []model.PersonLink{}

	for _, source := range sources {

		found, err := source(session, userID, query)

		if err != nil {
			return nil, derp.Wrap(err, location, "Searching people", query)
		}

		people = append(people, found...)
	}

	// RULE: People the User blocks are left out
	result, err := service.withoutBlocked(session, userID, rankPeople(query, people))

	if err != nil {
		return nil, derp.Wrap(err, location, "Checking rules", query)
	}

	// Found some friends
	return result, nil
}

// searchFollowing finds people the User follows
func (service *User) searchFollowing(session data.Session, userID primitive.ObjectID, query string) ([]model.PersonLink, error) {

	return scanPeople(func(exact bool) ([]model.PersonLink, error) {

		criteria := exp.Equal("userId", userID).And(personCriteria("username", "label", query, exact))
		records, err := service.followingService.Query(session, criteria, option.MaxRows(PeopleSearchScan))

		if err != nil {
			return nil, derp.Wrap(err, "service.User.searchFollowing", "Querying followings", query)
		}

		result := make([]model.PersonLink, 0, len(records))

		for _, following := range records {
			result = append(result, model.PersonLink{
				Name:       following.Label,
				Username:   following.Username,
				ProfileURL: following.ProfileURL,
				IconURL:    following.IconURL,
			})
		}

		return result, nil
	})
}

// searchFollowers finds people who follow the User
func (service *User) searchFollowers(session data.Session, userID primitive.ObjectID, query string) ([]model.PersonLink, error) {

	return scanPeople(func(exact bool) ([]model.PersonLink, error) {

		criteria := exp.And(personCriteria("actor.username", "actor.name", query, exact))
		records, err := service.followerService.QueryProfilesByUser(session, userID, criteria, PeopleSearchScan)

		if err != nil {
			return nil, derp.Wrap(err, "service.User.searchFollowers", "Querying followers", query)
		}

		result := make([]model.PersonLink, 0, len(records))

		for _, follower := range records {
			result = append(result, follower.Actor)
		}

		return result, nil
	})
}

// searchUsers finds people on this server whose profile is public
func (service *User) searchUsers(session data.Session, _ primitive.ObjectID, query string) ([]model.PersonLink, error) {

	return scanPeople(func(exact bool) ([]model.PersonLink, error) {

		criteria := exp.Equal("isPublic", true).And(personCriteria("username", "displayName", query, exact))
		users, err := service.Query(session, criteria, option.MaxRows(PeopleSearchScan))

		if err != nil {
			return nil, derp.Wrap(err, "service.User.searchUsers", "Querying users", query)
		}

		result := make([]model.PersonLink, 0, len(users))

		for index := range users {
			result = append(result, model.PersonLink{
				Name:       users[index].DisplayName,
				Username:   users[index].Username,
				ProfileURL: users[index].ActivityPubURL(),
			})
		}

		return result, nil
	})
}

// searchSavedProfiles finds people on other servers whose profiles are in the cache
func (service *User) searchSavedProfiles(_ data.Session, _ primitive.ObjectID, query string) ([]model.PersonLink, error) {

	username, _, _ := strings.Cut(query, "@")

	people, err := scanPeople(func(exact bool) ([]model.PersonLink, error) {
		return service.activityService.SearchActors(query, username, exact, PeopleSearchScan)
	})

	// Without the cache, the people found elsewhere are still worth showing
	if err != nil {
		derp.Report(derp.Wrap(err, "service.User.searchSavedProfiles", "Searching the cache"))
		return nil, nil
	}

	// RULE: A saved copy of a local profile is skipped, because it may have been hidden since
	return slices.DeleteFunc(people, func(person model.PersonLink) bool {
		return service.isLocalProfile(person.ProfileURL)
	}), nil
}

// scanPeople reads one place that people are searched for. When there are more matches than it may read,
// the exact ones are read again on their own, so that none is cut off.
func scanPeople(read func(exact bool) ([]model.PersonLink, error)) ([]model.PersonLink, error) {

	people, err := read(false)

	if err != nil || len(people) < PeopleSearchScan {
		return people, err
	}

	// There can be only one (hundred)
	exact, err := read(true)
	return append(exact, people...), err
}

// personCriteria matches people whose username starts with the query, or whose name contains it. With
// exact, only a whole username, handle or name matches.
func personCriteria(usernameField string, nameField string, query string, exact bool) exp.Expression {

	// RULE: A username is stored with or without its leading "@", so look for both
	if !exact {
		return exp.Or(
			exp.BeginsWith(usernameField, query),
			exp.BeginsWith(usernameField, "@"+query),
			exp.Contains(nameField, query),
		)
	}

	// Equal would miss a difference in case.  Text that both starts and ends with the query is close
	// enough to whole, because rankPeople makes the final decision.
	whole := func(field string, value string) exp.Expression {
		return exp.And(exp.BeginsWith(field, value), exp.EndsWith(field, value))
	}

	return exp.Or(
		whole(usernameField, query),
		whole(usernameField, "@"+query),
		exp.BeginsWith(usernameField, query+"@"),
		exp.BeginsWith(usernameField, "@"+query+"@"),
		whole(nameField, query),
	)
}

// rankPeople keeps the people who match the query, exact matches first and otherwise in the order
// given. Nobody is listed twice.
func rankPeople(query string, people []model.PersonLink) []model.PersonLink {

	exact, partial := []model.PersonLink{}, []model.PersonLink{}
	seen := map[string]bool{}

	for _, person := range people {

		matches, isExact := matchPerson(query, person)

		if !matches || person.ProfileURL == "" || seen[person.ProfileURL] {
			continue
		}

		seen[person.ProfileURL] = true

		if isExact {
			exact = append(exact, person)
		} else {
			partial = append(partial, person)
		}
	}

	return append(exact, partial...)
}

// matchPerson returns TRUE if the query starts a person's username or a word in their name, and
// whether it is the whole of either one
func matchPerson(query string, person model.PersonLink) (bool, bool) {

	query = strings.ToLower(query)
	name := strings.ToLower(strings.TrimSpace(person.Name))
	handle := strings.ToLower(strings.TrimPrefix(person.Username, "@"))
	if username, _, _ := strings.Cut(handle, "@"); query == handle || query == username || query == name {
		return true, true
	}

	return strings.HasPrefix(handle, query) || model.StartsWord(name, query), false
}

// withoutBlocked removes the people that the User, or this server, blocks
func (service *User) withoutBlocked(session data.Session, userID primitive.ObjectID, people []model.PersonLink) ([]model.PersonLink, error) {

	profileURLs := make([]string, len(people))

	for index := range people {
		profileURLs[index] = people[index].ProfileURL
	}

	blocked, err := service.ruleService.BlockedProfiles(session, userID, profileURLs)

	if err != nil {
		return nil, derp.Wrap(err, "service.User.withoutBlocked", "Checking rules")
	}

	return slices.DeleteFunc(people, func(person model.PersonLink) bool {
		return blocked[person.ProfileURL]
	}), nil
}

// isLocalProfile returns TRUE if a profile address is on this server
func (service *User) isLocalProfile(profileURL string) bool {
	return strings.HasPrefix(profileURL, service.host+"/")
}
