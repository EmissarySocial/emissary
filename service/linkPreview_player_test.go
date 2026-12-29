package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/sherlock/metadata"
	"github.com/benpate/turbine/queue"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/mongo"
)

// linkPlayerPage is a video page that names its player with Open Graph tags, as YouTube's watch pages do
const linkPlayerPage = `<!doctype html><html><head>
<meta property="og:type" content="video.other">
<meta property="og:title" content="A Good Video">
<meta property="og:image" content="https://cdn.example/poster.jpg">
<meta property="og:video:url" content="https://player.example/embed/abc">
<meta property="og:video:type" content="text/html">
<meta property="og:video:width" content="1280">
<meta property="og:video:height" content="720">
</head><body>Video</body></html>`

// newCountingServer serves a page and counts how often it was read
func newCountingServer(t *testing.T, page string) (*httptest.Server, *atomic.Int32) {

	t.Helper()

	count := &atomic.Int32{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		count.Add(1)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(page))
	}))

	t.Cleanup(server.Close)
	return server, count
}

// TestSetLinkPlayer confirms that only a video or audio page's https frame, or a media file, becomes a player
func TestSetLinkPlayer(t *testing.T) {

	frame := func(kind metadata.Kind, address string) metadata.Preview {
		return metadata.Preview{Kind: kind, Embed: &metadata.Embed{Mode: metadata.EmbedIframe, IframeURL: address, Width: 640, Height: 360}}
	}

	stream := func(kind metadata.Kind, address string) metadata.Preview {
		return metadata.Preview{Kind: kind, Embed: &metadata.Embed{Mode: metadata.EmbedStream, StreamURL: address}}
	}

	tests := []struct {
		name       string
		page       metadata.Preview
		playerType string
		playerURL  string
	}{
		{"video frame", frame(metadata.KindVideo, "https://player.example/embed/abc"), model.LinkPlayerIframe, "https://player.example/embed/abc"},
		{"audio frame", frame(metadata.KindAudio, "https://player.example/embed/abc"), model.LinkPlayerIframe, "https://player.example/embed/abc"},
		{"article frame", frame(metadata.KindArticle, "https://player.example/embed/abc"), model.LinkPlayerNone, ""},
		{"unknown kind frame", frame(metadata.KindUnknown, "https://player.example/embed/abc"), model.LinkPlayerNone, ""},
		{"http frame", frame(metadata.KindVideo, "http://player.example/embed/abc"), model.LinkPlayerNone, ""},
		{"javascript frame", frame(metadata.KindVideo, "javascript:alert(1)"), model.LinkPlayerNone, ""},
		{"video file", stream(metadata.KindVideo, "https://cdn.example/movie.mp4"), model.LinkPlayerVideo, "https://cdn.example/movie.mp4"},
		{"unknown kind file", stream(metadata.KindUnknown, "https://cdn.example/movie.mp4"), model.LinkPlayerVideo, "https://cdn.example/movie.mp4"},
		{"audio file", stream(metadata.KindAudio, "https://cdn.example/song.mp3"), model.LinkPlayerAudio, "https://cdn.example/song.mp3"},
		{"data file", stream(metadata.KindVideo, "data:video/mp4;base64,AAAA"), model.LinkPlayerNone, ""},
		{"provider markup", metadata.Preview{Kind: metadata.KindVideo, Embed: &metadata.Embed{Mode: metadata.EmbedProviderHTML, HTML: "<script>alert(1)</script>"}}, model.LinkPlayerNone, ""},
		{"no embed", metadata.Preview{Kind: metadata.KindVideo}, model.LinkPlayerNone, ""},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			preview := model.LinkPreview{}
			setLinkPlayer(&preview, test.page)
			require.Equal(t, test.playerType, preview.PlayerType)
			require.Equal(t, test.playerURL, preview.PlayerURL)
			require.True(t, preview.KnowsPlayer())
		})
	}

	// The player's size is kept only when both sides are known
	preview := model.LinkPreview{}
	setLinkPlayer(&preview, frame(metadata.KindVideo, "https://player.example/embed/abc"))
	require.Equal(t, 640, preview.PlayerWidth)
	require.Equal(t, 360, preview.PlayerHeight)

	preview = model.LinkPreview{}
	setLinkPlayer(&preview, metadata.Preview{Kind: metadata.KindVideo, Embed: &metadata.Embed{Mode: metadata.EmbedIframe, IframeURL: "https://player.example/embed/abc", Width: 640}})
	require.Zero(t, preview.PlayerWidth)
	require.Zero(t, preview.PlayerHeight)
}

// TestLinkPreview_Fetch_ReadsPlayer confirms that a video page's Open Graph player is recorded, and an article's absence of one
func TestLinkPreview_Fetch_ReadsPlayer(t *testing.T) {

	service := NewLinkPreview(func() *mongo.Database { return nil }, func() *queue.Queue { return nil }, "social.example", "0.9.0")
	service.allowPrivateIPs = true

	video, _ := newCountingServer(t, linkPlayerPage)
	preview := service.Fetch(context.Background(), video.URL, time.Now())
	require.Equal(t, model.LinkPreviewStatusReady, preview.Status)
	require.Equal(t, model.LinkPlayerIframe, preview.PlayerType)
	require.Equal(t, "https://player.example/embed/abc", preview.PlayerURL)
	require.Equal(t, 1280, preview.PlayerWidth)
	require.Equal(t, 720, preview.PlayerHeight)

	article := newLinkPageServer(t)
	preview = service.Fetch(context.Background(), article.URL, time.Now())
	require.Equal(t, model.LinkPlayerNone, preview.PlayerType)

	// A page that cannot be read is known to have nothing to play
	preview = service.Fetch(context.Background(), "javascript:alert(1)", time.Now())
	require.Equal(t, model.LinkPlayerNone, preview.PlayerType)
}

// TestLinkPreview_LoadOrFetch confirms that a cached player is returned as it is, and a record read before players were recorded is read again
func TestLinkPreview_LoadOrFetch(t *testing.T) {

	database := newDomainTestDatabase(t)
	service := NewLinkPreview(func() *mongo.Database { return database }, func() *queue.Queue { return nil }, "social.example", "0.9.0")
	service.allowPrivateIPs = true
	ctx := context.Background()
	now := time.Now()

	video, count := newCountingServer(t, linkPlayerPage)

	// An older record knows nothing of players, so the page is read and the record replaced
	older := model.LinkPreview{URL: video.URL, Status: model.LinkPreviewStatusReady, Title: "A Good Video", FetchedAt: now, ExpiresAt: now.Add(time.Hour)}
	require.NoError(t, service.Save(ctx, older))

	preview, err := service.LoadOrFetch(ctx, video.URL)
	require.NoError(t, err)
	require.True(t, preview.PlaysInFrame())
	require.Equal(t, int32(1), count.Load())

	stored, err := service.LoadByURL(ctx, video.URL)
	require.NoError(t, err)
	require.Equal(t, model.LinkPlayerIframe, stored.PlayerType)

	// The next click reads the cache, not the page
	preview, err = service.LoadOrFetch(ctx, video.URL)
	require.NoError(t, err)
	require.True(t, preview.PlaysInFrame())
	require.Equal(t, int32(1), count.Load())
}

// TestLinkPreview_MayPlay confirms when the browse modal offers Play, and that only a feed item's unknown link is read in the background
func TestLinkPreview_MayPlay(t *testing.T) {

	database := newDomainTestDatabase(t)
	service := NewLinkPreview(func() *mongo.Database { return database }, func() *queue.Queue { return nil }, "social.example", "0.9.0")
	session := svcaMemory(t)
	ctx := context.Background()
	now := time.Now()

	playable := model.LinkPreview{URL: "https://video.example/watch/1", Status: model.LinkPreviewStatusReady, Title: "Video", PlayerType: model.LinkPlayerIframe, PlayerURL: "https://video.example/embed/1", FetchedAt: now, ExpiresAt: now.Add(time.Hour)}
	silent := model.LinkPreview{URL: "https://news.example/story", Status: model.LinkPreviewStatusReady, Title: "Story", PlayerType: model.LinkPlayerNone, FetchedAt: now, ExpiresAt: now.Add(time.Hour)}
	require.NoError(t, service.Save(ctx, playable))
	require.NoError(t, service.Save(ctx, silent))

	// A known answer is used for any document
	require.True(t, service.MayPlay(ctx, session, playable.URL, false))
	require.False(t, service.MayPlay(ctx, session, silent.URL, true))

	// A feed item on a known oEmbed provider is offered Play before its page is read
	require.True(t, service.MayPlay(ctx, session, "https://www.youtube.com/watch?v=dQw4w9WgXcQ", true))
	require.Empty(t, session.drainTasks())

	// Any other unknown feed link is read in the background, for the next view
	require.False(t, service.MayPlay(ctx, session, "https://unknown.example/video/2", true))
	tasks := session.drainTasks()
	require.Len(t, tasks, 1)
	require.Equal(t, "https://unknown.example/video/2", tasks[0].Arguments["url"])

	// Nothing is guessed or read for any other document
	require.False(t, service.MayPlay(ctx, session, "https://www.youtube.com/watch?v=dQw4w9WgXcQ", false))
	require.False(t, service.MayPlay(ctx, session, "https://unknown.example/video/2", false))
	require.Empty(t, session.drainTasks())

	// A link that is not on the web is never offered
	require.False(t, service.MayPlay(ctx, session, "javascript:alert(1)", true))
	require.Empty(t, session.drainTasks())
}
