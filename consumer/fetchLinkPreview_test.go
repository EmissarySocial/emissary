package consumer

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

// TestFetchLinkPreview_Priority confirms a page read waits in storage, behind work a person is watching
func TestFetchLinkPreview_Priority(t *testing.T) {

	task := queue.NewTask(service.TaskFetchLinkPreview, mapof.Any{"hostname": "example.com", "url": "https://news.example/"})
	task.Priority = -1

	require.NoError(t, PreProcessor(&task))

	// RULE: Assert the EXACT value.  A name that matches no case leaves Priority at the -1 sentinel.
	require.Equal(t, 64, task.Priority)
}

// TestFetchLinkPreview_RefusesBadLinks confirms a task whose link can never be read fails at once
func TestFetchLinkPreview_RefusesBadLinks(t *testing.T) {

	for _, link := range []string{"", "/relative", "javascript:alert(1)"} {
		result := FetchLinkPreview(nil, mapof.Any{"url": link})
		require.Equal(t, queue.ResultStatusFailure, result.Status, link)
	}
}

// TestFetchLinkPreview_RefusedLinkNamesTheLink confirms that a refused task is a BadRequest carrying its link
func TestFetchLinkPreview_RefusedLinkNamesTheLink(t *testing.T) {

	check := func(name string, args mapof.Any) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			// The nil Factory is the proof: a link that passed the check would reach for it
			result := FetchLinkPreview(nil, args)
			require.Equal(t, queue.ResultStatusFailure, result.Status)
			require.Equal(t, http.StatusBadRequest, derp.ErrorCode(result.Error))
			require.Equal(t, "Link must be an absolute http or https address", derp.Message(result.Error))
		})
	}

	check("nil arguments", nil)
	check("no url argument", mapof.Any{"hostname": "example.com"})
	check("a url that is a number", mapof.Any{"url": 42})
	check("an ftp link", mapof.Any{"url": "ftp://example.com/file"})
	check("a link with no host", mapof.Any{"url": "https://"})
	check("a link with leading whitespace", mapof.Any{"url": " https://example.com"})
	check("a link longer than the limit", mapof.Any{"url": "https://example.com/" + strings.Repeat("a", 2000)})
}

// TestFetchLinkPreview_NoCommonDatabase confirms that a task is retried while the common database is disconnected
func TestFetchLinkPreview_NoCommonDatabase(t *testing.T) {

	server := hndNewServer(t, "example.com")

	result := FetchLinkPreview(server.factory, mapof.Any{"url": "https://news.example/story"})
	require.Equal(t, queue.ResultStatusError, result.Status)
	require.Equal(t, "Checking cached preview", derp.Message(result.Error))
	require.Equal(t, "Common database is not connected", derp.RootMessage(result.Error))
}

// TestFetchLinkPreview_UsesTheCachedPreview confirms that a fresh cached record ends the task without a read
func TestFetchLinkPreview_UsesTheCachedPreview(t *testing.T) {

	server := hndNewServer(t, "example.com")
	database := hndNewDatabase(t)
	server.commonDatabase = func() *mongo.Database { return database }

	const link = "https://news.example/story"
	cached := bson.M{"_id": link, "status": model.LinkPreviewStatusReady, "title": "Cached", "playerType": model.LinkPlayerNone, "expiresAt": time.Now().Add(time.Hour)}
	_, err := database.Collection("LinkPreview").InsertOne(context.Background(), cached)
	require.NoError(t, err)

	result := FetchLinkPreview(server.factory, mapof.Any{"url": link})
	require.Equal(t, queue.ResultStatusSuccess, result.Status)
	require.NoError(t, result.Error)

	// The record is the one that was seeded, so nothing was fetched or written
	stored := model.LinkPreview{}
	require.NoError(t, database.Collection("LinkPreview").FindOne(context.Background(), bson.M{"_id": link}).Decode(&stored))
	require.Equal(t, "Cached", stored.Title)
	require.Equal(t, model.LinkPreviewStatusReady, stored.Status)
}

// TestFetchLinkPreview_ReadsARecordWithNoPlayer confirms that a record written before players were
// recorded is read again, so its silence is never taken for "nothing to play"
func TestFetchLinkPreview_ReadsARecordWithNoPlayer(t *testing.T) {

	server := hndNewServer(t, "example.com")
	database := hndNewDatabase(t)
	server.commonDatabase = func() *mongo.Database { return database }

	// The reserved .example domain never resolves, so the read fails without reaching anyone
	const link = "https://news.example/story"
	older := bson.M{"_id": link, "status": model.LinkPreviewStatusReady, "title": "Cached", "expiresAt": time.Now().Add(time.Hour)}
	_, err := database.Collection("LinkPreview").InsertOne(context.Background(), older)
	require.NoError(t, err)

	result := FetchLinkPreview(server.factory, mapof.Any{"url": link})
	require.Equal(t, queue.ResultStatusSuccess, result.Status)

	stored := model.LinkPreview{}
	require.NoError(t, database.Collection("LinkPreview").FindOne(context.Background(), bson.M{"_id": link}).Decode(&stored))
	require.Equal(t, model.LinkPlayerNone, stored.PlayerType)
	require.Equal(t, model.LinkPreviewStatusFailed, stored.Status)
}

// TestFetchLinkPreview_CachesAFailedRead confirms that a page that cannot be read is saved as FAILED,
// and that the task still succeeds
func TestFetchLinkPreview_CachesAFailedRead(t *testing.T) {

	server := hndNewServer(t, "example.com")
	database := hndNewDatabase(t)
	server.commonDatabase = func() *mongo.Database { return database }

	var requestCount atomic.Int32

	page := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		requestCount.Add(1)
		_, _ = writer.Write([]byte(`<html><head><title>Hello</title></head></html>`))
	}))
	t.Cleanup(page.Close)

	// An expired record for the same link is no longer fresh, so the page is read again
	expired := bson.M{"_id": page.URL, "status": model.LinkPreviewStatusReady, "title": "Expired", "expiresAt": time.Now().Add(-time.Hour)}
	_, err := database.Collection("LinkPreview").InsertOne(context.Background(), expired)
	require.NoError(t, err)

	before := time.Now()
	result := FetchLinkPreview(server.factory, mapof.Any{"url": page.URL})
	require.Equal(t, queue.ResultStatusSuccess, result.Status)
	require.NoError(t, result.Error)

	// RULE: The service's private-address guard is always on, so a loopback page is never requested
	require.Zero(t, requestCount.Load())

	stored := model.LinkPreview{}
	require.NoError(t, database.Collection("LinkPreview").FindOne(context.Background(), bson.M{"_id": page.URL}).Decode(&stored))
	require.Equal(t, page.URL, stored.URL)
	require.Equal(t, model.LinkPreviewStatusFailed, stored.Status)
	require.Empty(t, stored.Title, "the failed record replaces the expired one")
	require.WithinDuration(t, before, stored.FetchedAt, 5*time.Second)
	require.True(t, stored.ExpiresAt.After(stored.FetchedAt))

	// NOT COVERED HERE: a page that is read. FetchLinkPreview builds its own LinkPreview service,
	// whose guard refuses the loopback address of every httptest server.
}

// TestFetchLinkPreview_SaveFails confirms that a task is retried when the preview cannot be saved
func TestFetchLinkPreview_SaveFails(t *testing.T) {

	server := hndNewServer(t, "example.com")
	database := hndNewDatabase(t)

	// The database answers the cache check, and is disconnected by the time of the save
	var callCount atomic.Int32

	server.commonDatabase = func() *mongo.Database {

		if callCount.Add(1) == 1 {
			return database
		}

		return nil
	}

	result := FetchLinkPreview(server.factory, mapof.Any{"url": "http://127.0.0.1:1/page"})
	require.Equal(t, queue.ResultStatusError, result.Status)
	require.Equal(t, "Saving preview", derp.Message(result.Error))
	require.Equal(t, int32(2), callCount.Load())
}

// FuzzFetchLinkPreview_RefusesBadLinks confirms that any link the service refuses fails without a panic
func FuzzFetchLinkPreview_RefusesBadLinks(f *testing.F) {

	for _, link := range []string{"", "/relative", "javascript:alert(1)", "ftp://example.com", "https://", " https://example.com", "https://example.com/\xff", "http://[::1", "//example.com"} {
		f.Add(link)
	}

	f.Fuzz(func(t *testing.T, link string) {

		// RULE: A link the service would read needs a Factory, which this fuzz does not have
		if service.IsLinkPreviewURL(link) {
			t.Skip()
		}

		result := FetchLinkPreview(nil, mapof.Any{"url": link})
		require.Equal(t, queue.ResultStatusFailure, result.Status)
		require.Equal(t, http.StatusBadRequest, derp.ErrorCode(result.Error))
	})
}
