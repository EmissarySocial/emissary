package mastodon

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestTrendingTagsLimit keeps the limit within Mastodon's bounds
func TestTrendingTagsLimit(t *testing.T) {
	require.Equal(t, trendingTagsDefault, trendingTagsLimit(""))
	require.Equal(t, trendingTagsDefault, trendingTagsLimit("nope"))
	require.Equal(t, trendingTagsDefault, trendingTagsLimit("-3"))
	require.Equal(t, 5, trendingTagsLimit("5"))
	require.Equal(t, trendingTagsMax, trendingTagsLimit("500"))
}

// TestSearchTagToTag names the hashtag by its normalized value and links it on this server
func TestSearchTagToTag(t *testing.T) {

	tag, ok := searchTagToTag(model.SearchTag{Name: "Indie Rock", Value: "indierock"}, "social.example")
	require.True(t, ok)
	require.Equal(t, "indierock", tag.Name)
	require.Equal(t, "https://social.example/tags/indierock", tag.URL)
	require.NotNil(t, tag.History, "history is an empty list, not null")

	_, ok = searchTagToTag(model.SearchTag{Name: "Nothing"}, "social.example")
	require.False(t, ok)
}

// TestStubsRefuseInsteadOfFaking confirms the endpoints for things Emissary lacks refuse instead of answering success
func TestStubsRefuseInsteadOfFaking(t *testing.T) {

	_, err := PostTag_Follow(nil)(model.Authorization{}, txn.PostTag_Follow{})
	require.Equal(t, http.StatusUnprocessableEntity, derp.ErrorCode(err))

	_, err = GetScheduledStatus(nil)(model.Authorization{}, txn.GetScheduledStatus{})
	require.Equal(t, http.StatusNotFound, derp.ErrorCode(err))

	_, err = DeleteScheduledStatus(nil)(model.Authorization{}, txn.DeleteScheduledStatus{})
	require.Equal(t, http.StatusNotFound, derp.ErrorCode(err))

	_, err = PostAnnouncement_Dismiss(nil)(model.Authorization{}, txn.PostAnnouncement_Dismiss{})
	require.Equal(t, http.StatusNotFound, derp.ErrorCode(err))
}

// m2TrendsRequest runs GetTrends_Tags for a host and query string, and returns the answer
func m2TrendsRequest(t *testing.T, live m2Live, host string, query string) (*httptest.ResponseRecorder, error) {

	t.Helper()

	request := httptest.NewRequest(http.MethodGet, "/api/v1/trends/tags"+query, nil)
	request.Host = host
	recorder := httptest.NewRecorder()

	err := GetTrends_Tags(live.server)(echo.New().NewContext(request, recorder))

	return recorder, err
}

// TestTrendingTagsLimit_Shapes covers limits that are not plain small numbers
func TestTrendingTagsLimit_Shapes(t *testing.T) {

	check := func(name string, value string, want int) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, want, trendingTagsLimit(value))
		})
	}

	check("zero is the default", "0", trendingTagsDefault)
	check("one is kept", "1", 1)
	check("the maximum is kept", "20", trendingTagsMax)
	check("one over the maximum is cut", "21", trendingTagsMax)
	check("a plus sign is read", "+7", 7)
	check("padding zeroes are read", "007", 7)
	check("spaces are not trimmed", " 7", trendingTagsDefault)
	check("a fraction is the default", "7.5", trendingTagsDefault)
	check("hex is the default", "0x10", trendingTagsDefault)
	check("a number too large for an int is the default", "99999999999999999999", trendingTagsDefault)
	check("the largest int is cut to the maximum", "9223372036854775807", trendingTagsMax)
	check("the smallest int is the default", "-9223372036854775808", trendingTagsDefault)
	check("full-width digits are the default", "７", trendingTagsDefault)
}

// TestSearchTagToTag_Addresses covers how the tag's address is built for each kind of host and value
func TestSearchTagToTag_Addresses(t *testing.T) {

	check := func(name string, value string, host string, wantURL string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			tag, ok := searchTagToTag(model.SearchTag{Name: "Shown Name", Value: value}, host)
			require.True(t, ok)
			require.Equal(t, object.Tag{Name: value, URL: wantURL, History: []object.TagHistory{}}, tag)
		})
	}

	check("a public host gets https", "cats", "social.example", "https://social.example/tags/cats")
	check("a local host gets http", "cats", "localhost:8080", "http://localhost:8080/tags/cats")
	check("a value with a slash is escaped", "a/b", "social.example", "https://social.example/tags/a%2Fb")
	check("a value with a space and a question mark is escaped", "a b?c", "social.example", "https://social.example/tags/a%20b%3Fc")
	check("a unicode value is escaped", "日本", "social.example", "https://social.example/tags/%E6%97%A5%E6%9C%AC")
	check("an empty host yields an address with no host", "cats", "", "https:///tags/cats")

	t.Run("a tag with no value is refused whatever its name", func(t *testing.T) {
		tag, ok := searchTagToTag(model.SearchTag{Name: "Has A Name", StateID: model.SearchTagStateFeatured}, "social.example")
		require.False(t, ok)
		require.Equal(t, object.Tag{}, tag)
	})
}

// TestGetTrends_Tags_UnknownHostAndDatabaseFailure covers a host that is not served, and a lost database
func TestGetTrends_Tags_UnknownHostAndDatabaseFailure(t *testing.T) {

	live := m2NewDisconnectedLive(t)

	t.Run("a host this server does not serve is a 421 and nothing is written", func(t *testing.T) {
		recorder, err := m2TrendsRequest(t, live, "not-served.example", "")
		require.Equal(t, http.StatusMisdirectedRequest, derp.ErrorCode(err))
		require.Equal(t, "Unrecognized Domain", derp.Message(err))
		require.Empty(t, recorder.Body.String())
	})

	t.Run("a lost database is an error, not an empty list", func(t *testing.T) {
		recorder, err := m2TrendsRequest(t, live, live.host, "")
		require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
		require.Equal(t, "Listing trending tags", derp.Message(err))
		require.Empty(t, recorder.Body.String())
	})

	t.Run("the helper fails the same way", func(t *testing.T) {
		tags, err := trendingTags(live.factory, live.m2Session(t), 10)
		require.Nil(t, tags)
		require.Equal(t, "Querying featured tags", derp.Message(err))
	})
}

// TestGetTrends_Tags_Live lists a real domain's featured tags, with no sign-in at all
func TestGetTrends_Tags_Live(t *testing.T) {

	live := m2NewLive(t)
	session := live.m2Session(t)

	// list runs the handler and decodes the tags it answers with
	list := func(t *testing.T, query string) []object.Tag {
		t.Helper()
		recorder, err := m2TrendsRequest(t, live, live.host, query)
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, recorder.Code)
		require.Contains(t, recorder.Header().Get("Content-Type"), "application/json")
		tags := []object.Tag{}
		require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &tags))
		return tags
	}

	// names lists the names of tags, in order
	names := func(tags []object.Tag) []string {
		result := make([]string, 0, len(tags))
		for _, tag := range tags {
			result = append(result, tag.Name)
		}
		return result
	}

	// saveTag stores a SearchTag in a state, at a rank
	saveTag := func(t *testing.T, name string, stateID int, rank int) {
		t.Helper()
		searchTag := model.NewSearchTag()
		searchTag.Name = name
		searchTag.StateID = stateID
		searchTag.Rank = rank
		require.NoError(t, live.factory.SearchTag().Save(session, &searchTag, "test"))
	}

	t.Run("a domain with no featured tags answers an empty list, not null", func(t *testing.T) {
		recorder, err := m2TrendsRequest(t, live, live.host, "")
		require.NoError(t, err)
		require.Equal(t, "[]\n", recorder.Body.String())
	})

	saveTag(t, "Indie Rock", model.SearchTagStateFeatured, 2)
	saveTag(t, "Cats", model.SearchTagStateFeatured, 1)
	saveTag(t, "allowed", model.SearchTagStateAllowed, 0)
	saveTag(t, "waiting", model.SearchTagStateWaiting, 0)
	saveTag(t, "blocked", model.SearchTagStateBlocked, 0)

	t.Run("only featured tags are listed, in the admin's order, named by their normalized value", func(t *testing.T) {

		tags := list(t, "")
		require.Equal(t, []string{"cats", "indie-rock"}, names(tags))
		require.Equal(t, live.factory.Host()+"/tags/indie-rock", tags[1].URL)
		require.Len(t, tags[0].History, hashtagHistoryDays)
		require.False(t, tags[0].Following)
	})

	t.Run("the limit parameter cuts the list, and a bad one is ignored", func(t *testing.T) {
		require.Equal(t, []string{"cats"}, names(list(t, "?limit=1")))
		require.Equal(t, []string{"cats", "indie-rock"}, names(list(t, "?limit=0")))
		require.Equal(t, []string{"cats", "indie-rock"}, names(list(t, "?limit=-1")))
		require.Equal(t, []string{"cats", "indie-rock"}, names(list(t, "?limit=lots")))
		require.Equal(t, []string{"cats"}, names(list(t, "?limit=1&limit=2")), "the first of two limits is read")
	})

	t.Run("the history counts only the posts an anonymous visitor could see", func(t *testing.T) {

		// hashtagHistory reads "today" from the server's local date, so post at noon of that date
		now := time.Now()
		noon := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.UTC).Unix()

		live.m2Post(t, noon, "cats")
		restricted := live.m2Post(t, noon, "cats")
		restricted.DefaultAllow = model.Permissions{primitive.NewObjectID()}
		live.m2Save(t, "Stream", &restricted)

		tags := list(t, "")
		require.Equal(t, "cats", tags[0].Name)
		require.Equal(t, "1", tags[0].History[0].Uses)
		require.Equal(t, "1", tags[0].History[0].Accounts)
		require.Equal(t, "0", tags[1].History[0].Uses)
	})

	t.Run("the domain is taken from the Host header, and a forwarded host is not trusted", func(t *testing.T) {

		request := httptest.NewRequest(http.MethodGet, "/api/v1/trends/tags", nil)
		request.Host = "WWW." + strings.ToUpper(live.host) + ":443"
		request.Header.Set("X-Forwarded-Host", "not-served.example")
		recorder := httptest.NewRecorder()

		require.NoError(t, GetTrends_Tags(live.server)(echo.New().NewContext(request, recorder)))
		require.Equal(t, http.StatusOK, recorder.Code)
	})

	t.Run("more than twenty featured tags are cut to twenty", func(t *testing.T) {

		for index := range trendingTagsMax + 5 {
			saveTag(t, fmt.Sprintf("extra%02d", index), model.SearchTagStateFeatured, 100+index)
		}

		require.Len(t, list(t, "?limit=500"), trendingTagsMax)
		require.Len(t, list(t, ""), trendingTagsDefault)
	})
}

// FuzzTrendingTagsLimit confirms any limit parameter yields a limit from 1 to the maximum
func FuzzTrendingTagsLimit(f *testing.F) {

	for _, seed := range []string{"", "nope", "-3", "5", "500", "0", "+7", " 7", "99999999999999999999", "\xff"} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, value string) {
		limit := trendingTagsLimit(value)
		require.GreaterOrEqual(t, limit, 1)
		require.LessOrEqual(t, limit, trendingTagsMax)
	})
}

// FuzzSearchTagToTag confirms any tag value yields an address whose last segment decodes back to the value
func FuzzSearchTagToTag(f *testing.F) {

	f.Add("indierock", "social.example")
	f.Add("a/b c?d#e", "localhost:8080")
	f.Add("", "")
	f.Add("\xff%zz", "social.example")

	f.Fuzz(func(t *testing.T, value string, host string) {

		tag, ok := searchTagToTag(model.SearchTag{Value: value}, host)

		if value == "" {
			require.False(t, ok)
			return
		}

		require.True(t, ok)
		require.Equal(t, value, tag.Name)

		_, escaped, found := strings.Cut(tag.URL, host+"/tags/")
		require.True(t, found)
		require.NotContains(t, escaped, "/")

		decoded, err := url.PathUnescape(escaped)
		require.NoError(t, err)
		require.Equal(t, value, decoded)
	})
}
