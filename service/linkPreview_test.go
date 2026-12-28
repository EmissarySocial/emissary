package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/sherlock/metadata"
	mockdb "github.com/benpate/data-mock"
	"github.com/benpate/derp"
	"github.com/benpate/turbine/queue"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

// linkPreviewPage is a page that describes itself with Open Graph tags
const linkPreviewPage = `<!doctype html><html><head>
<title>Fallback title</title>
<meta property="og:title" content="A Good Story">
<meta property="og:description" content="What happened, in brief.">
<meta property="og:image" content="https://cdn.example/story.jpg">
<meta property="og:image:width" content="1200">
<meta property="og:image:height" content="630">
<meta property="og:site_name" content="The Example Times">
</head><body>Story</body></html>`

// newLinkPageServer serves linkPreviewPage on a loopback address
func newLinkPageServer(t *testing.T) *httptest.Server {

	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(linkPreviewPage))
	}))

	t.Cleanup(server.Close)
	return server
}

// TestLinkPreview_Fetch_RefusesPrivateAddresses confirms no server reads a page on its own network,
// a local one included, because the cache it writes is shared with every domain
func TestLinkPreview_Fetch_RefusesPrivateAddresses(t *testing.T) {

	page := newLinkPageServer(t)
	now := time.Now()

	for _, hostname := range []string{"social.example", "localhost"} {

		refused := NewLinkPreview(nil, nil, hostname, "0.9.0").Fetch(context.Background(), page.URL, now)

		require.Equal(t, model.LinkPreviewStatusFailed, refused.Status, hostname)
		require.Nil(t, refused.Card(), hostname)
		require.Equal(t, now.Add(linkPreviewFailedLifetime), refused.ExpiresAt, hostname)
	}
}

// TestLinkPreview_Fetch_ReadsPage confirms a page's own metadata becomes the preview
func TestLinkPreview_Fetch_ReadsPage(t *testing.T) {

	page := newLinkPageServer(t)
	now := time.Now()

	// The test page is on loopback, which only a test may read
	local := NewLinkPreview(nil, nil, "social.example", "0.9.0")
	local.allowPrivateIPs = true
	read := local.Fetch(context.Background(), page.URL, now)

	require.Equal(t, model.LinkPreviewStatusReady, read.Status)
	require.Equal(t, "A Good Story", read.Title)
	require.Equal(t, "https://cdn.example/story.jpg", read.Image)
	require.Equal(t, 1200, read.ImageWidth)
	require.Equal(t, "The Example Times", read.ProviderName)
	require.Equal(t, now.Add(linkPreviewReadyLifetime), read.ExpiresAt)
}

// TestLinkPreview_Fetch_RefusesNonWebLinks confirms only http and https links are read
func TestLinkPreview_Fetch_RefusesNonWebLinks(t *testing.T) {

	service := NewLinkPreview(nil, nil, "social.example", "0.9.0")
	service.allowPrivateIPs = true

	tooLong := "https://news.example/" + strings.Repeat("a", linkPreviewMaxURL)

	for _, link := range []string{"", "/relative", "file:///etc/passwd", "javascript:alert(1)", "ftp://files.example/x", tooLong} {
		require.Equal(t, model.LinkPreviewStatusFailed, service.Fetch(context.Background(), link, time.Now()).Status, link)
	}
}

// TestLinkPreviewFromPage confirms what a page's metadata contributes to a card, and what it may not
func TestLinkPreviewFromPage(t *testing.T) {

	now := time.Now()
	published := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)

	page := metadata.Preview{
		URL:         "https://news.example/story",
		Title:       "  " + strings.Repeat("t", linkPreviewMaxTitle+50) + "  ",
		Description: "Summary",
		Thumbnail:   &metadata.Thumbnail{URL: "javascript:alert(1)"},
		Provider:    &metadata.Provider{Name: "", URL: "data:text/html,x"},
		Authors:     []metadata.Author{{Name: "Pat", URL: "https://news.example/pat"}},
		PublishedAt: &published,
	}

	result := linkPreviewFromPage("https://news.example/story?ref=feed", page, now)

	require.Equal(t, model.LinkPreviewStatusReady, result.Status)
	require.Len(t, []rune(result.Title), linkPreviewMaxTitle, "long titles are cut")
	require.Equal(t, "https://news.example/story", result.CardURL, "the canonical address is used")
	require.Empty(t, result.Image, "an image that is not http or https is dropped")
	require.Equal(t, "news.example", result.ProviderName, "a page that names no site is attributed to its host")
	require.Equal(t, "https://news.example", result.ProviderURL, "a provider address that is not http or https is replaced")
	require.Equal(t, "Pat", result.AuthorName)
	require.Equal(t, model.MastodonDate(published), result.PublishedAt)

	// A page with no title has nothing to show
	untitled := linkPreviewFromPage("https://news.example/blank", metadata.Preview{Description: "only this"}, now)
	require.Equal(t, model.LinkPreviewStatusFailed, untitled.Status)
}

// TestLinkPreview_SaveAndLoad runs the cache against a real MongoDB: one record per link, and expiry honored
func TestLinkPreview_SaveAndLoad(t *testing.T) {

	database := newDomainTestDatabase(t)
	service := NewLinkPreview(func() *mongo.Database { return database }, func() *queue.Queue { return nil }, "social.example", "0.9.0")
	ctx := context.Background()
	now := time.Now()

	// Nothing cached yet
	_, err := service.LoadByURL(ctx, "https://news.example/story")
	require.True(t, derp.IsNotFound(err))

	// Two servers saving the same link leave one record, the last one written
	first := model.LinkPreview{URL: "https://news.example/story", Status: model.LinkPreviewStatusFailed, FetchedAt: now, ExpiresAt: now.Add(time.Hour)}
	second := model.LinkPreview{URL: "https://news.example/story", Status: model.LinkPreviewStatusReady, Title: "A Good Story", FetchedAt: now, ExpiresAt: now.Add(time.Hour)}

	require.NoError(t, service.Save(ctx, first))
	require.NoError(t, service.Save(ctx, second))

	count, err := database.Collection(linkPreviewCollection).CountDocuments(ctx, bson.M{})
	require.NoError(t, err)
	require.Equal(t, int64(1), count)

	loaded, err := service.LoadByURL(ctx, "https://news.example/story")
	require.NoError(t, err)
	require.Equal(t, "A Good Story", loaded.Card().Title)

	// An expired record reads as missing, before MongoDB's TTL monitor deletes it
	expired := model.LinkPreview{URL: "https://news.example/old", Status: model.LinkPreviewStatusReady, Title: "Old", FetchedAt: now.Add(-2 * time.Hour), ExpiresAt: now.Add(-time.Hour)}
	require.NoError(t, service.Save(ctx, expired))

	_, err = service.LoadByURL(ctx, "https://news.example/old")
	require.True(t, derp.IsNotFound(err))
}

// TestLinkPreview_DisconnectedDatabase confirms a missing common database is an error, not a panic
func TestLinkPreview_DisconnectedDatabase(t *testing.T) {

	service := NewLinkPreview(func() *mongo.Database { return nil }, func() *queue.Queue { return nil }, "social.example", "0.9.0")

	_, err := service.LoadByURL(context.Background(), "https://news.example/story")
	require.Error(t, err)
	require.False(t, derp.IsNotFound(err), "a disconnected database must not read as an uncached link")

	require.Error(t, service.Save(context.Background(), model.LinkPreview{URL: "https://news.example/story"}))
}

// TestIsLinkPreviewURL covers every class of address the cache is asked about
func TestIsLinkPreviewURL(t *testing.T) {

	// check defines one address and whether it may be read and cached
	check := func(name string, address string, want bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, want, IsLinkPreviewURL(address))
		})
	}

	longest := "https://news.example/" + strings.Repeat("a", linkPreviewMaxURL-len("https://news.example/"))

	check("an https address is accepted", "https://news.example/story", true)
	check("an http address is accepted", "http://news.example", true)
	check("a port and a query are accepted", "https://news.example:8443/a?b=c#d", true)
	check("an IPv6 host is accepted", "http://[::1]:8080/", true)
	check("a unicode host is accepted", "https://例え.example/", true)
	check("credentials in the address are accepted", "https://user:pass@news.example/", true)
	check("an address of the maximum length is accepted", longest, true)
	check("an address one byte over the maximum is refused", longest+"a", false)
	check("an empty address is refused", "", false)
	check("a relative address is refused", "/relative", false)
	check("a protocol-relative address is refused", "//news.example/story", false)
	check("an upper-case scheme is accepted, because url.Parse lowers it", "HTTPS://news.example", true)
	check("a scheme with no host is refused", "https://", false)
	check("a scheme with only a path is refused", "https:///path", false)
	check("an opaque https address is refused", "https:news.example", false)
	check("a file address is refused", "file:///etc/passwd", false)
	check("a javascript address is refused", "javascript:alert(1)", false)
	check("a data address is refused", "data:text/html,x", false)
	check("an ftp address is refused", "ftp://files.example/x", false)
	check("a mailto address is refused", "mailto:a@b.example", false)
	check("a control character is refused", "https://news.example/\x7f", false)
	check("a bad percent escape is refused", "https://news.example/%zz", false)
	check("a leading space is refused", " https://news.example", false)
	check("a bare host is refused", "news.example", false)
}

// TestLinkPreviewFromPage_EdgeCases covers the metadata shapes that TestLinkPreviewFromPage leaves out
func TestLinkPreviewFromPage_EdgeCases(t *testing.T) {

	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	const link = "https://news.example/story"

	t.Run("a zero page is remembered as a failure", func(t *testing.T) {
		result := linkPreviewFromPage(link, metadata.Preview{}, now)
		require.Equal(t, model.LinkPreview{URL: link, Status: model.LinkPreviewStatusFailed, PlayerType: model.LinkPlayerNone, FetchedAt: now, ExpiresAt: now.Add(linkPreviewFailedLifetime)}, result)
	})

	t.Run("a title of only spaces is remembered as a failure", func(t *testing.T) {
		result := linkPreviewFromPage(link, metadata.Preview{Title: " \t\n "}, now)
		require.Equal(t, model.LinkPreviewStatusFailed, result.Status)
		require.Empty(t, result.CardURL)
	})

	t.Run("a title alone makes a card attributed to the host", func(t *testing.T) {
		result := linkPreviewFromPage(link, metadata.Preview{Title: "Title"}, now)
		require.Equal(t, model.LinkPreview{
			URL:          link,
			Status:       model.LinkPreviewStatusReady,
			CardURL:      link,
			Title:        "Title",
			ProviderName: "news.example",
			ProviderURL:  "https://news.example",
			PlayerType:   model.LinkPlayerNone,
			FetchedAt:    now,
			ExpiresAt:    now.Add(linkPreviewReadyLifetime),
		}, result)
	})

	t.Run("every usable value is copied", func(t *testing.T) {

		published := time.Date(2026, 11, 1, 9, 0, 0, 0, time.FixedZone("EST", -5*3600))

		result := linkPreviewFromPage(link, metadata.Preview{
			URL:         "http://canonical.example/story",
			Title:       "Title",
			Description: "  " + strings.Repeat("d", linkPreviewMaxDescription+1) + "  ",
			Thumbnail:   &metadata.Thumbnail{URL: "https://cdn.example/a.jpg", Width: 10, Height: 20, Alt: strings.Repeat("é", linkPreviewMaxDescription+1)},
			Provider:    &metadata.Provider{Name: strings.Repeat("n", linkPreviewMaxTitle+1), URL: "https://provider.example"},
			Authors:     []metadata.Author{{Name: strings.Repeat("a", linkPreviewMaxTitle+1), URL: "javascript:alert(1)"}, {Name: "Second", URL: "https://second.example"}},
			PublishedAt: &published,
		}, now)

		require.Equal(t, "http://canonical.example/story", result.CardURL)
		require.Equal(t, strings.Repeat("d", linkPreviewMaxDescription), result.Description)
		require.Equal(t, "https://cdn.example/a.jpg", result.Image)
		require.Equal(t, 10, result.ImageWidth)
		require.Equal(t, 20, result.ImageHeight)
		require.Equal(t, strings.Repeat("é", linkPreviewMaxDescription), result.ImageDescription)
		require.Equal(t, strings.Repeat("n", linkPreviewMaxTitle), result.ProviderName)
		require.Equal(t, "https://provider.example", result.ProviderURL)
		require.Equal(t, strings.Repeat("a", linkPreviewMaxTitle), result.AuthorName, "only the first author is used")
		require.Empty(t, result.AuthorURL, "an author address that is not http or https is dropped")
		require.Equal(t, "2026-11-01T14:00:00.000Z", result.PublishedAt, "the date is written in UTC")
	})

	t.Run("a zero publish date is left out", func(t *testing.T) {
		result := linkPreviewFromPage(link, metadata.Preview{Title: "Title", PublishedAt: &time.Time{}}, now)
		require.Empty(t, result.PublishedAt)
	})

	t.Run("a canonical address that is not http or https is ignored", func(t *testing.T) {
		result := linkPreviewFromPage(link, metadata.Preview{Title: "Title", URL: "javascript:alert(1)"}, now)
		require.Equal(t, link, result.CardURL)
	})

	t.Run("a named provider keeps its name, and gets the host's address", func(t *testing.T) {
		result := linkPreviewFromPage(link, metadata.Preview{Title: "Title", Provider: &metadata.Provider{Name: "The Times"}}, now)
		require.Equal(t, "The Times", result.ProviderName)
		require.Equal(t, "https://news.example", result.ProviderURL)
	})

	// Fetch checks the link first, so only a direct call reaches the next two cases
	t.Run("a link that does not parse makes a card with no provider", func(t *testing.T) {
		result := linkPreviewFromPage("https://news.example/%zz", metadata.Preview{Title: "Title"}, now)
		require.Equal(t, model.LinkPreviewStatusReady, result.Status)
		require.Empty(t, result.ProviderName)
		require.Empty(t, result.ProviderURL)
	})

	t.Run("a link with no host gets a provider address of only a separator", func(t *testing.T) {
		// This looks wrong: the provider address is "://", which is no address
		result := linkPreviewFromPage("not-a-link", metadata.Preview{Title: "Title"}, now)
		require.Empty(t, result.ProviderName)
		require.Equal(t, "://", result.ProviderURL)
	})
}

// TestLinkPreview_QueueFetch verifies that one signed task is queued for a link worth reading, and none otherwise
func TestLinkPreview_QueueFetch(t *testing.T) {

	session := svcaMemory(t)
	service := NewLinkPreview(func() *mongo.Database { return nil }, func() *queue.Queue { return nil }, "social.example", "0.9.0")

	// A link that is not http or https queues nothing
	service.QueueFetch(session, "javascript:alert(1)")
	service.QueueFetch(session, "")
	require.Empty(t, session.drainTasks())

	// A web link queues one task, signed so that repeats collapse
	service.QueueFetch(session, "https://news.example/story")
	tasks := session.drainTasks()
	require.Len(t, tasks, 1)
	require.Equal(t, TaskFetchLinkPreview, tasks[0].Name)
	require.Equal(t, "FetchLinkPreview:https://news.example/story", tasks[0].Signature)
	require.Equal(t, "social.example", tasks[0].Arguments["hostname"])
	require.Equal(t, "https://news.example/story", tasks[0].Arguments["url"])

	// With no transaction and no queue, the task is dropped without a panic
	plain, err := mockdb.New().Session(context.Background())
	require.NoError(t, err)
	service.QueueFetch(plain, "https://news.example/story")
}

// TestLinkPreview_DatabaseErrors verifies that a failed read or write is an error, and never reads as "not cached"
func TestLinkPreview_DatabaseErrors(t *testing.T) {

	database := newDomainTestDatabase(t)
	service := NewLinkPreview(func() *mongo.Database { return database }, func() *queue.Queue { return nil }, "social.example", "0.9.0")

	// A cancelled context fails every call before it reaches the server
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := service.LoadByURL(ctx, "https://news.example/story")
	require.Error(t, err)
	require.False(t, derp.IsNotFound(err))
	require.Equal(t, "service.LinkPreview.LoadByURL", derp.Location(err))

	err = service.Save(ctx, model.LinkPreview{URL: "https://news.example/story"})
	require.Error(t, err)
	require.Equal(t, "service.LinkPreview.Save", derp.Location(err))
}

// TestLinkPreview_Fetch_Failures verifies that a page that cannot be read, or has no title, is cached as a failure
func TestLinkPreview_Fetch_Failures(t *testing.T) {

	now := time.Now()
	service := NewLinkPreview(nil, nil, "social.example", "0.9.0")
	service.allowPrivateIPs = true

	// A page with no title
	untitled := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<!doctype html><html><head></head><body>nothing</body></html>"))
	}))
	t.Cleanup(untitled.Close)

	result := service.Fetch(context.Background(), untitled.URL, now)
	require.Equal(t, model.LinkPreviewStatusFailed, result.Status)
	require.Equal(t, untitled.URL, result.URL)
	require.Equal(t, now.Add(linkPreviewFailedLifetime), result.ExpiresAt)

	// A server that has stopped answering
	stopped := httptest.NewServer(http.NotFoundHandler())
	stoppedURL := stopped.URL
	stopped.Close()

	result = service.Fetch(context.Background(), stoppedURL, now)
	require.Equal(t, model.LinkPreview{URL: stoppedURL, Status: model.LinkPreviewStatusFailed, PlayerType: model.LinkPlayerNone, FetchedAt: now, ExpiresAt: now.Add(linkPreviewFailedLifetime)}, result)
}

// FuzzIsLinkPreviewURL verifies that every accepted address is a short http or https address with a host
func FuzzIsLinkPreviewURL(f *testing.F) {

	for _, seed := range []string{"", "https://news.example/story", "http://[::1]:8080/", "//news.example", "javascript:alert(1)", "https://", "https://news.example/%zz", "HTTPS://A.EXAMPLE", "https:news.example", "\x00"} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, address string) {

		if !IsLinkPreviewURL(address) {
			return
		}

		require.LessOrEqual(t, len(address), linkPreviewMaxURL)

		parsed, err := url.Parse(address)
		require.NoError(t, err)
		require.NotEmpty(t, parsed.Host)
		require.Contains(t, []string{"http", "https"}, parsed.Scheme)
	})
}

// FuzzLinkPreviewFromPage verifies that a card never exceeds its limits or hands out an address that is not http or https
func FuzzLinkPreviewFromPage(f *testing.F) {

	f.Add("https://news.example/story", "Title", "Description", "https://news.example/canonical", "https://cdn.example/a.jpg", "Site", "https://site.example", "Pat", "https://pat.example")
	f.Add("", "", "", "", "", "", "", "", "")
	f.Add("not-a-link", "  ", "\xff", "javascript:alert(1)", "data:x", "", "ftp://x", "", "//x")
	f.Add("https://news.example/%zz", strings.Repeat("é", 400), strings.Repeat("d", 600), "", "", "", "", "", "")

	f.Fuzz(func(t *testing.T, link string, title string, description string, canonical string, image string, providerName string, providerURL string, authorName string, authorURL string) {

		now := time.Unix(1700000000, 0)

		result := linkPreviewFromPage(link, metadata.Preview{
			URL:         canonical,
			Title:       title,
			Description: description,
			Thumbnail:   &metadata.Thumbnail{URL: image, Alt: description},
			Provider:    &metadata.Provider{Name: providerName, URL: providerURL},
			Authors:     []metadata.Author{{Name: authorName, URL: authorURL}},
		}, now)

		require.Equal(t, link, result.URL)
		require.Equal(t, now, result.FetchedAt)

		// A page with no title is a failure with nothing else in it
		if strings.TrimSpace(title) == "" {
			require.Equal(t, model.LinkPreviewStatusFailed, result.Status)
			require.Empty(t, result.CardURL)
			return
		}

		require.Equal(t, model.LinkPreviewStatusReady, result.Status)
		require.LessOrEqual(t, utf8.RuneCountInString(result.Title), linkPreviewMaxTitle)
		require.LessOrEqual(t, utf8.RuneCountInString(result.Description), linkPreviewMaxDescription)
		require.LessOrEqual(t, utf8.RuneCountInString(result.ImageDescription), linkPreviewMaxDescription)
		require.LessOrEqual(t, utf8.RuneCountInString(result.ProviderName), max(linkPreviewMaxTitle, len(link)+len(canonical)))
		require.LessOrEqual(t, utf8.RuneCountInString(result.AuthorName), linkPreviewMaxTitle)

		// The image and the author's address come only from the page, so each is empty or a web address
		require.True(t, result.Image == "" || IsLinkPreviewURL(result.Image), result.Image)
		require.True(t, result.AuthorURL == "" || IsLinkPreviewURL(result.AuthorURL), result.AuthorURL)
		require.True(t, result.CardURL == link || IsLinkPreviewURL(result.CardURL), result.CardURL)
	})
}
