package mastodon

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// fakeNewsItemLoader records which lookup a status ID was sent to
type fakeNewsItemLoader struct {
	byID  primitive.ObjectID
	byURL string
}

// LoadByID records the NewsItemID it was asked for
func (loader *fakeNewsItemLoader) LoadByID(_ data.Session, _ primitive.ObjectID, newsItemID primitive.ObjectID, _ *model.NewsItem) error {
	loader.byID = newsItemID
	return nil
}

// LoadByURL records the URL it was asked for
func (loader *fakeNewsItemLoader) LoadByURL(_ data.Session, _ primitive.ObjectID, url string, _ *model.NewsItem) error {
	loader.byURL = url
	return nil
}

// TestLoadNewsItemFrom sends a timeline ID to LoadByID, and an encoded or plain URL to LoadByURL
func TestLoadNewsItemFrom(t *testing.T) {

	userID := primitive.NewObjectID()
	newsItemID := primitive.NewObjectID()
	postURL := "https://remote.example/posts/1"

	// load runs one status ID through the lookup
	load := func(statusID string) *fakeNewsItemLoader {
		loader := &fakeNewsItemLoader{}
		newsItem := model.NewNewsItem()
		require.NoError(t, loadNewsItemFrom(loader, nil, userID, statusID, &newsItem))
		return loader
	}

	// The ID a timeline hands out is the NewsItemID
	loader := load(newsItemID.Hex())
	require.Equal(t, newsItemID, loader.byID)
	require.Empty(t, loader.byURL)

	// An encoded remote status is decoded to its URL
	loader = load(model.EncodeRemoteStatusID(postURL))
	require.Equal(t, postURL, loader.byURL)
	require.True(t, loader.byID.IsZero())

	// A plain URL is looked up as itself
	loader = load(postURL)
	require.Equal(t, postURL, loader.byURL)
	require.True(t, loader.byID.IsZero())
}

// TestUnwrapBoostID reads a boost wrapper's ID back to its post, and leaves every other ID alone
func TestUnwrapBoostID(t *testing.T) {

	newsItemID := primitive.NewObjectID().Hex()

	// What the timeline hands out unwraps to the post
	require.Equal(t, newsItemID, unwrapBoostID(boostWrapperID(newsItemID)))

	// Nothing else changes
	for _, id := range []string{
		newsItemID,
		"https://remote.example/b/" + newsItemID,
		model.EncodeRemoteStatusID("https://remote.example/posts/1"),
		"b",
		"bnot-an-object-id",
		"b" + newsItemID + "0",
		"",
	} {
		require.Equal(t, id, unwrapBoostID(id), id)
	}
}

// TestLoadNewsItemFrom_BoostWrapper finds the post behind a boost wrapper's ID
func TestLoadNewsItemFrom_BoostWrapper(t *testing.T) {

	newsItemID := primitive.NewObjectID()
	loader := &fakeNewsItemLoader{}
	newsItem := model.NewNewsItem()

	require.NoError(t, loadNewsItemFrom(loader, nil, primitive.NewObjectID(), boostWrapperID(newsItemID.Hex()), &newsItem))
	require.Equal(t, newsItemID, loader.byID)
	require.Empty(t, loader.byURL)
}
