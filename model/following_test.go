package model

import (
	"testing"

	"github.com/benpate/rosetta/schema"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestFollowingSchema returns the rosetta schema that describes a TestFollowing
func TestFollowingSchema(t *testing.T) {

	following := NewFollowing()
	s := schema.New(FollowingSchema())

	table := []tableTestItem{
		{"followingId", "123456781234567812345678", nil},
		{"userId", "876543218765432187654321", nil},
		{"folderId", "876543218765432187654321", nil},
		{"label", "LABEL", nil},
		{"username", "USERNAME", nil},
		{"url", "http://url.url", nil},
		{"profileUrl", "https://other.url", nil},
		{"iconUrl", "https://other.url/image.png", nil},
		{"behavior", "POSTS+REPLIES", nil},
		{"isPublic", "true", true},
		{"method", FollowingMethodActivityPub, nil},
		{"status", FollowingStatusSuccess, nil},
		{"statusMessage", "STATUS-MESSAGE", nil},
		{"lastPolled", "123", int64(123)},
		{"nextPoll", 424242, int64(424242)},
		{"purgeDuration", "1", 1},
		{"errorCount", int64(7), 7},
		{"notes", "FOLLOWING-NOTES", nil},
	}

	tableTest_Schema(t, &s, &following, table)
}

// TestFollowing_ActorURL pins which address loads a Following's actor
func TestFollowing_ActorURL(t *testing.T) {

	// check defines one Following, and the address its actor is loaded from
	check := func(name string, method string, url string, profileURL string, want string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			following := Following{Method: method, URL: url, ProfileURL: profileURL}
			require.Equal(t, want, following.ActorURL())
		})
	}

	check("a feed found on a page", FollowingMethodPoll, "https://a.example/blog", "https://a.example/feed.xml", "https://a.example/feed.xml")
	check("a Following that is not connected yet", "", "https://a.example/blog", "https://a.example/feed.xml", "https://a.example/feed.xml")
	check("a Following with no resolved address", FollowingMethodPoll, "https://a.example/feed.xml", "", "https://a.example/feed.xml")
	check("an ActivityPub Following resolves its handle again", FollowingMethodActivityPub, "@name@a.example", "https://a.example/users/name", "@name@a.example")
	check("an empty Following", "", "", "", "")
}

// TestFollowing_LabelKeepsAngleBrackets confirms that a feed title with a bare `>` is stored and validates as written
func TestFollowing_LabelKeepsAngleBrackets(t *testing.T) {

	s := schema.New(FollowingSchema())
	following := NewFollowing()
	following.FolderID.Set(primitive.NewObjectID())
	following.URL = "https://rss.example.com/feed.xml"

	require.NoError(t, s.Set(&following, "label", "NYT > Top Stories"))
	require.Equal(t, "NYT > Top Stories", following.Label)
	require.NoError(t, s.Validate(&following))
}
