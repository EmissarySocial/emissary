package handler

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"testing"

	tootecho "github.com/benpate/toot-echo"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
)

// mastodonUnwiredHandlers lists every toot.API handler that Mastodon leaves nil
func mastodonUnwiredHandlers() []string {
	return []string{
		"PostCollection",
		"GetCollection",
		"GetAccount_InCollections",
		"PatchCollection",
		"DeleteCollection",
		"PostCollection_Item",
		"DeleteCollection_Item",
		"PostCollection_Item_Revoke",
		"GetInstance_TranslationLanguages", // server.go answers this route with GetTranslationLanguages
		"PatchNotificationPolicy",
		"GetNotificationRequest",
		"GetNotificationRequests_Merged",
		"GetGroupedNotifications",
		"GetNotificationGroup",
		"PostNotificationGroup_Dismiss",
		"GetGroupedNotifications_UnreadCount",
		"PostGroupedNotifications_Clear",
		"GetOAuth_Authorize",
		"PostOAuth_Token",
		"PostOAuth_Revoke",
	}
}

// mastodonRoutes lists every route that toot-echo registers for the API that Mastodon returns, sorted
func mastodonRoutes() []string {
	return []string{
		"DELETE /api/v1/announcements/:id/reactions/:name",
		"DELETE /api/v1/conversations/:id",
		"DELETE /api/v1/domain_blocks",
		"DELETE /api/v1/featured_tags/:id",
		"DELETE /api/v1/filters/:id",
		"DELETE /api/v1/lists/:id",
		"DELETE /api/v1/lists/:id/accounts",
		"DELETE /api/v1/profile/avatar",
		"DELETE /api/v1/profile/header",
		"DELETE /api/v1/push/subscription",
		"DELETE /api/v1/scheduled_statuses/:id",
		"DELETE /api/v1/statuses/:id",
		"DELETE /api/v1/suggestions/:account_id",
		"DELETE /api/v2/filters/:id",
		"DELETE /api/v2/filters/keywords/:id",
		"DELETE /api/v2/filters/statuses/:id",
		"GET /api/oembed",
		"GET /api/v1/accounts",
		"GET /api/v1/accounts/:account_id/collections",
		"GET /api/v1/accounts/:id",
		"GET /api/v1/accounts/:id/endorsements",
		"GET /api/v1/accounts/:id/featured_tags",
		"GET /api/v1/accounts/:id/followers",
		"GET /api/v1/accounts/:id/following",
		"GET /api/v1/accounts/:id/lists",
		"GET /api/v1/accounts/:id/statuses",
		"GET /api/v1/accounts/familiar_followers",
		"GET /api/v1/accounts/lookup",
		"GET /api/v1/accounts/relationships",
		"GET /api/v1/accounts/search",
		"GET /api/v1/accounts/verify_credentials",
		"GET /api/v1/announcements",
		"GET /api/v1/apps/verify_credentials",
		"GET /api/v1/blocks",
		"GET /api/v1/bookmarks",
		"GET /api/v1/conversations",
		"GET /api/v1/custom_emojis",
		"GET /api/v1/directory",
		"GET /api/v1/domain_blocks",
		"GET /api/v1/endorsements",
		"GET /api/v1/favourites",
		"GET /api/v1/featured_tags",
		"GET /api/v1/featured_tags/suggestions",
		"GET /api/v1/filters",
		"GET /api/v1/filters/:id",
		"GET /api/v1/follow_requests",
		"GET /api/v1/followed_tags",
		"GET /api/v1/instance",
		"GET /api/v1/instance/activity",
		"GET /api/v1/instance/domain_blocks",
		"GET /api/v1/instance/extended_description",
		"GET /api/v1/instance/peers",
		"GET /api/v1/instance/rules",
		"GET /api/v1/lists",
		"GET /api/v1/lists/:id",
		"GET /api/v1/lists/:id/accounts",
		"GET /api/v1/markers",
		"GET /api/v1/media/:id",
		"GET /api/v1/mutes",
		"GET /api/v1/notifications",
		"GET /api/v1/notifications/:id",
		"GET /api/v1/notifications/requests",
		"GET /api/v1/notifications/unread_count",
		"GET /api/v1/polls/:id",
		"GET /api/v1/preferences",
		"GET /api/v1/push/subscription",
		"GET /api/v1/scheduled_statuses",
		"GET /api/v1/scheduled_statuses/:id",
		"GET /api/v1/statuses/:id",
		"GET /api/v1/statuses/:id/context",
		"GET /api/v1/statuses/:id/favourited_by",
		"GET /api/v1/statuses/:id/history",
		"GET /api/v1/statuses/:id/reblogged_by",
		"GET /api/v1/statuses/:id/source",
		"GET /api/v1/tags/:id",
		"GET /api/v1/timelines/home",
		"GET /api/v1/timelines/list/:list_id",
		"GET /api/v1/timelines/public",
		"GET /api/v1/timelines/tag/:hashtag",
		"GET /api/v1/trends",
		"GET /api/v1/trends/links",
		"GET /api/v1/trends/statuses",
		"GET /api/v2/filters",
		"GET /api/v2/filters/:filter_id/keywords",
		"GET /api/v2/filters/:filter_id/statuses",
		"GET /api/v2/filters/:id",
		"GET /api/v2/filters/keywords/:id",
		"GET /api/v2/filters/statuses/:id",
		"GET /api/v2/instance",
		"GET /api/v2/notifications/policy",
		"GET /api/v2/search",
		"GET /api/v2/suggestions",
		"HEAD /api/oembed",
		"HEAD /api/v1/accounts",
		"HEAD /api/v1/accounts/:account_id/collections",
		"HEAD /api/v1/accounts/:id",
		"HEAD /api/v1/accounts/:id/endorsements",
		"HEAD /api/v1/accounts/:id/featured_tags",
		"HEAD /api/v1/accounts/:id/followers",
		"HEAD /api/v1/accounts/:id/following",
		"HEAD /api/v1/accounts/:id/lists",
		"HEAD /api/v1/accounts/:id/statuses",
		"HEAD /api/v1/accounts/familiar_followers",
		"HEAD /api/v1/accounts/lookup",
		"HEAD /api/v1/accounts/relationships",
		"HEAD /api/v1/accounts/search",
		"HEAD /api/v1/accounts/verify_credentials",
		"HEAD /api/v1/announcements",
		"HEAD /api/v1/apps/verify_credentials",
		"HEAD /api/v1/blocks",
		"HEAD /api/v1/bookmarks",
		"HEAD /api/v1/conversations",
		"HEAD /api/v1/custom_emojis",
		"HEAD /api/v1/directory",
		"HEAD /api/v1/domain_blocks",
		"HEAD /api/v1/endorsements",
		"HEAD /api/v1/favourites",
		"HEAD /api/v1/featured_tags",
		"HEAD /api/v1/featured_tags/suggestions",
		"HEAD /api/v1/filters",
		"HEAD /api/v1/filters/:id",
		"HEAD /api/v1/follow_requests",
		"HEAD /api/v1/followed_tags",
		"HEAD /api/v1/instance",
		"HEAD /api/v1/instance/activity",
		"HEAD /api/v1/instance/domain_blocks",
		"HEAD /api/v1/instance/extended_description",
		"HEAD /api/v1/instance/peers",
		"HEAD /api/v1/instance/rules",
		"HEAD /api/v1/lists",
		"HEAD /api/v1/lists/:id",
		"HEAD /api/v1/lists/:id/accounts",
		"HEAD /api/v1/markers",
		"HEAD /api/v1/media/:id",
		"HEAD /api/v1/mutes",
		"HEAD /api/v1/notifications",
		"HEAD /api/v1/notifications/:id",
		"HEAD /api/v1/notifications/requests",
		"HEAD /api/v1/notifications/unread_count",
		"HEAD /api/v1/polls/:id",
		"HEAD /api/v1/preferences",
		"HEAD /api/v1/push/subscription",
		"HEAD /api/v1/scheduled_statuses",
		"HEAD /api/v1/scheduled_statuses/:id",
		"HEAD /api/v1/statuses/:id",
		"HEAD /api/v1/statuses/:id/context",
		"HEAD /api/v1/statuses/:id/favourited_by",
		"HEAD /api/v1/statuses/:id/history",
		"HEAD /api/v1/statuses/:id/reblogged_by",
		"HEAD /api/v1/statuses/:id/source",
		"HEAD /api/v1/tags/:id",
		"HEAD /api/v1/timelines/home",
		"HEAD /api/v1/timelines/list/:list_id",
		"HEAD /api/v1/timelines/public",
		"HEAD /api/v1/timelines/tag/:hashtag",
		"HEAD /api/v1/trends",
		"HEAD /api/v1/trends/links",
		"HEAD /api/v1/trends/statuses",
		"HEAD /api/v2/filters",
		"HEAD /api/v2/filters/:filter_id/keywords",
		"HEAD /api/v2/filters/:filter_id/statuses",
		"HEAD /api/v2/filters/:id",
		"HEAD /api/v2/filters/keywords/:id",
		"HEAD /api/v2/filters/statuses/:id",
		"HEAD /api/v2/instance",
		"HEAD /api/v2/notifications/policy",
		"HEAD /api/v2/search",
		"HEAD /api/v2/suggestions",
		"PATCH /api/v1/accounts/update_credentials",
		"POST /api/v1/accounts",
		"POST /api/v1/accounts/:id/block",
		"POST /api/v1/accounts/:id/follow",
		"POST /api/v1/accounts/:id/mute",
		"POST /api/v1/accounts/:id/note",
		"POST /api/v1/accounts/:id/pin",
		"POST /api/v1/accounts/:id/remove_from_followers",
		"POST /api/v1/accounts/:id/unblock",
		"POST /api/v1/accounts/:id/unfollow",
		"POST /api/v1/accounts/:id/unmute",
		"POST /api/v1/accounts/:id/unpin",
		"POST /api/v1/announcements/:id/dismiss",
		"POST /api/v1/apps",
		"POST /api/v1/conversations/:id/read",
		"POST /api/v1/domain_blocks",
		"POST /api/v1/email/confirmation",
		"POST /api/v1/featured_tags",
		"POST /api/v1/filters",
		"POST /api/v1/follow_requests/:account_id/authorize",
		"POST /api/v1/follow_requests/:account_id/reject",
		"POST /api/v1/lists",
		"POST /api/v1/lists/:id/accounts",
		"POST /api/v1/markers",
		"POST /api/v1/notifications/clear",
		"POST /api/v1/notifications/dismiss",
		"POST /api/v1/notifications/requests/:id/accept",
		"POST /api/v1/notifications/requests/:id/dismiss",
		"POST /api/v1/notifications/requests/accept",
		"POST /api/v1/notifications/requests/dismiss",
		"POST /api/v1/polls/:id/votes",
		"POST /api/v1/push/subscription",
		"POST /api/v1/reports",
		"POST /api/v1/statuses",
		"POST /api/v1/statuses/:id/bookmark",
		"POST /api/v1/statuses/:id/favourite",
		"POST /api/v1/statuses/:id/mute",
		"POST /api/v1/statuses/:id/pin",
		"POST /api/v1/statuses/:id/reblog",
		"POST /api/v1/statuses/:id/translate",
		"POST /api/v1/statuses/:id/unbookmark",
		"POST /api/v1/statuses/:id/unfavourite",
		"POST /api/v1/statuses/:id/unmute",
		"POST /api/v1/statuses/:id/unpin",
		"POST /api/v1/statuses/:id/unreblog",
		"POST /api/v1/tags/:id/follow",
		"POST /api/v1/tags/:id/unfollow",
		"POST /api/v2/filters",
		"POST /api/v2/filters/:filter_id/keywords",
		"POST /api/v2/filters/:filter_id/statuses",
		"POST /api/v2/media",
		"PUT /api/v1/announcements/:id/reactions/:name",
		"PUT /api/v1/filters/:id",
		"PUT /api/v1/lists/:id",
		"PUT /api/v1/media/:id",
		"PUT /api/v1/push/subscription",
		"PUT /api/v1/scheduled_statuses/:id",
		"PUT /api/v1/statuses/:id",
		"PUT /api/v2/filters/:id",
		"PUT /api/v2/filters/keywords/:id",
	}
}

// hndMastodonRouteTable registers the Mastodon API on a bare Echo instance and returns its routes, sorted
func hndMastodonRouteTable() []string {

	// The nil Factory is safe: every handler closes over it, and reads it only when a request arrives
	e := echo.New()
	tootecho.Register(e, Mastodon(nil))

	result := make([]string, 0)

	for _, route := range e.Routes() {
		result = append(result, route.Method+" "+route.Path)
	}

	sort.Strings(result)
	return result
}

// TestMastodon_WiresEveryHandlerButTheListed confirms which toot.API handlers are set, field by field
func TestMastodon_WiresEveryHandlerButTheListed(t *testing.T) {

	api := reflect.ValueOf(Mastodon(nil))
	unwired := make([]string, 0)

	for index := range api.NumField() {

		field := api.Field(index)
		require.Equal(t, reflect.Func, field.Kind(), api.Type().Field(index).Name)

		if field.IsNil() {
			unwired = append(unwired, api.Type().Field(index).Name)
		}
	}

	// A handler that toot adds lands in this list until Mastodon wires it
	require.Equal(t, mastodonUnwiredHandlers(), unwired)
	require.Equal(t, 173, api.NumField())
	require.False(t, api.FieldByName("Authorize").IsNil(), "every route asks the Authorizer who is calling")
}

// TestMastodon_RouteTable pins every method and path that the Mastodon API answers
func TestMastodon_RouteTable(t *testing.T) {

	expected := mastodonRoutes()
	actual := hndMastodonRouteTable()

	require.Len(t, actual, len(expected))
	require.Equal(t, expected, actual)
}

// TestMastodon_RouteTableHasNoDuplicates confirms that no method and path is registered twice
func TestMastodon_RouteTableHasNoDuplicates(t *testing.T) {

	seen := map[string]bool{}

	for _, route := range hndMastodonRouteTable() {
		require.False(t, seen[route], "route %q is registered twice", route)
		seen[route] = true
	}
}

// TestMastodon_EveryGETAnswersHEAD confirms that each GET route has a HEAD route beside it
func TestMastodon_EveryGETAnswersHEAD(t *testing.T) {

	routes := map[string]bool{}

	for _, route := range hndMastodonRouteTable() {
		routes[route] = true
	}

	for route := range routes {
		if path, isGet := cutMethod(route, http.MethodGet); isGet {
			require.True(t, routes[http.MethodHead+" "+path], "GET %s has no HEAD route", path)
		}
	}
}

// cutMethod returns the path of a "METHOD path" route, and TRUE if its method is the one given
func cutMethod(route string, method string) (string, bool) {

	prefix := method + " "

	if len(route) <= len(prefix) || route[:len(prefix)] != prefix {
		return "", false
	}

	return route[len(prefix):], true
}

// TestMastodon_UnwiredRoutesAnswerNotFound confirms that a route whose handler is nil is not registered
func TestMastodon_UnwiredRoutesAnswerNotFound(t *testing.T) {

	e := echo.New()
	tootecho.Register(e, Mastodon(nil))

	// The OAuth endpoints are Emissary's own (server.go), and the others are not built
	for _, target := range []string{"/oauth/authorize", "/api/v2/notifications", "/api/v2/notifications/unread_count"} {
		recorder := httptest.NewRecorder()
		e.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, target, nil))
		require.Equal(t, http.StatusNotFound, recorder.Code, target)
	}

	recorder := httptest.NewRecorder()
	e.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/oauth/token", nil))
	require.Equal(t, http.StatusNotFound, recorder.Code)
}

// TestMastodon_EachCallBuildsItsOwnAPI confirms that two calls return two complete sets of handlers
func TestMastodon_EachCallBuildsItsOwnAPI(t *testing.T) {

	first := reflect.ValueOf(Mastodon(nil))
	second := reflect.ValueOf(Mastodon(nil))

	for index := range first.NumField() {
		require.Equal(t, first.Field(index).IsNil(), second.Field(index).IsNil(), first.Type().Field(index).Name)
	}
}

// TestMastodon_HandlersOutsideToot confirms that the three handlers toot has no field for are built
func TestMastodon_HandlersOutsideToot(t *testing.T) {

	// Each handler closes over the nil Factory, and is only checked for presence here.
	// Calling one needs a live domain, which handler/mastodon's own tests supply.
	require.NotNil(t, MastodonStreaming(nil))
	require.NotNil(t, MastodonTrendsTags(nil))
	require.NotNil(t, MastodonSuggestionsV1(nil))
}
