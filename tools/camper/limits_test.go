package camper

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/benpate/digit"
	"github.com/stretchr/testify/require"
)

/******************************************
 * PopulateTemplate
 ******************************************/

// TestPopulateTemplate_Tokens pins the result for ordinary, repeated, unknown, and malformed tokens
func TestPopulateTemplate_Tokens(t *testing.T) {

	camper := New()
	data := url.Values{
		"a":        {"1"},
		"b":        {"x y+z"},
		"braces":   {"{a}"},
		"multiple": {"first", "second"},
		"percent":  {"100%"},
		"unicode":  {"é"},
		"b{a":      {"nested"},
	}

	// check asserts the result of populating one template
	check := func(template string, expected string) {
		t.Helper()
		require.Equal(t, expected, camper.PopulateTemplate(template, data), template)
	}

	// Ordinary templates
	check("", "")
	check("https://example.com/", "https://example.com/")
	check("https://example.com/?a={a}", "https://example.com/?a=1")
	check("{a}{b}", "1x%20y%2Bz")
	check("{percent}{unicode}", "100%25%C3%A9")
	check("{multiple}", "first")

	// Repeated and unknown tokens
	check("{a}-{a}-{a}", "1-1-1")
	check("{missing}|{a}|{missing}", "|1|")

	// RULE: A value that looks like a token is data, so it is not populated in turn
	check("{braces}{a}", "%7Ba%7D1")
	check("{{braces}}", "}")

	// Malformed tokens
	check("{}", "{}")
	check("{}{a}", "{}1")
	check("{a", "{a")
	check("a}", "a}")
	check("{b{a}", "nested")
	check("{b{a}{a}", "nested1")
	check("{{{{{{", "{{{{{{")
}

// TestPopulateTemplate_LongTemplate verifies that a template is refused when it is longer than the limit
func TestPopulateTemplate_LongTemplate(t *testing.T) {

	camper := New()
	data := url.Values{"a": {"1"}}
	prefix := "https://example.com/?a={a}&pad="

	// The longest permitted template is still populated
	longest := prefix + strings.Repeat("x", 4096-len(prefix))
	require.Equal(t, strings.Replace(longest, "{a}", "1", 1), camper.PopulateTemplate(longest, data))

	// One more byte is too many
	require.Equal(t, "", camper.PopulateTemplate(longest+"x", data))
}

// TestPopulateTemplate_LongResult verifies that repeating a long value cannot build an enormous result
func TestPopulateTemplate_LongResult(t *testing.T) {

	camper := New()
	data := url.Values{"a": {strings.Repeat("x", 100_000)}}

	// A long value is fine when the template uses it once
	require.Len(t, camper.PopulateTemplate("https://example.com/?a={a}", data), 100_000+len("https://example.com/?a="))

	// Repeating it a thousand times would be 100 MB
	require.Equal(t, "", camper.PopulateTemplate("https://example.com/?a="+strings.Repeat("{a}", 1000), data))
}

// BenchmarkPopulateTemplate measures the longest template, filled with as many tokens as it can hold
func BenchmarkPopulateTemplate(b *testing.B) {

	camper := New()
	template := strings.Repeat("{a}", 4096/3)
	data := url.Values{"a": {"1"}}

	b.ReportAllocs()

	for b.Loop() {
		camper.PopulateTemplate(template, data)
	}
}

// FuzzPopulateTemplate verifies that no template or value can exceed the result limit or leave a token behind
func FuzzPopulateTemplate(f *testing.F) {

	f.Add("https://example.com/?a={a}&b={b}", "value")
	f.Add("{a}{a}{a}", "{a}")
	f.Add("{b{a}{{a}}{}", "+ %")
	f.Add("{", "}")

	f.Fuzz(func(t *testing.T, template string, value string) {

		camper := New()
		result := camper.PopulateTemplate(template, url.Values{"a": {value}})

		if len(result) > 1<<20 {
			t.Errorf("result is too long: %d", len(result))
		}

		if strings.Contains(result, "{a}") {
			t.Errorf("a token was not populated: %q", result)
		}
	})
}

/******************************************
 * Remote responses
 ******************************************/

// deadlineRecorder is RoundTripper middleware that records the deadline of every request
type deadlineRecorder struct {
	lock      sync.Mutex
	paths     []string
	deadlines []time.Time
}

// roundTripperFunc adapts a function into an http.RoundTripper
type roundTripperFunc func(*http.Request) (*http.Response, error)

// RoundTrip implements http.RoundTripper
func (function roundTripperFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return function(request)
}

// wrap records the deadline of each request, then sends it on
func (recorder *deadlineRecorder) wrap(next http.RoundTripper) http.RoundTripper {
	return roundTripperFunc(func(request *http.Request) (*http.Response, error) {

		deadline, _ := request.Context().Deadline()

		recorder.lock.Lock()
		recorder.paths = append(recorder.paths, request.URL.Path)
		recorder.deadlines = append(recorder.deadlines, deadline)
		recorder.lock.Unlock()

		return next.RoundTrip(request)
	})
}

// TestGetTemplate_Deadline verifies that every request in one lookup shares a single, short deadline
func TestGetTemplate_Deadline(t *testing.T) {

	serverURL, _ := newSniffedServer(t, "friendster", nil)
	recorder := deadlineRecorder{}
	camper := New(WithAllowPrivateIPs(true), WithRoundTripper(recorder.wrap))

	latest := time.Now().Add(15 * time.Second)
	require.Equal(t, "", camper.GetTemplate("create", serverURL+"/@alice"))

	// WebFinger, both NodeInfo documents, and /share are all covered
	require.Equal(t, []string{"/.well-known/webfinger", "/.well-known/nodeinfo", "/nodeinfo/2.0", "/share"}, recorder.paths)

	for index, deadline := range recorder.deadlines {
		require.True(t, deadline.Equal(recorder.deadlines[0]), "each request has its own deadline: "+recorder.paths[index])
		require.True(t, deadline.Before(latest), "the deadline is too far away: "+recorder.paths[index])
	}

	// RULE: The deadline belongs to one lookup, so a later lookup gets a new one
	camper.GetTemplate("create", serverURL+"/@alice")
	require.Len(t, recorder.deadlines, 8)
	require.True(t, recorder.deadlines[4].After(recorder.deadlines[0]))
}

// TestLookup_Deadline verifies that a plain WebFinger lookup has a short deadline too
func TestLookup_Deadline(t *testing.T) {

	serverURL := newWebFingerServer(t, mastodonLinks)
	recorder := deadlineRecorder{}
	camper := New(WithAllowPrivateIPs(true), WithRoundTripper(recorder.wrap))

	latest := time.Now().Add(15 * time.Second)
	_, err := camper.Lookup(serverURL + "/@alice")

	require.NoError(t, err)
	require.Len(t, recorder.deadlines, 1)
	require.True(t, recorder.deadlines[0].Before(latest))
}

// TestGetTemplate_LargeWebFinger verifies that an oversized WebFinger resource is refused
func TestGetTemplate_LargeWebFinger(t *testing.T) {

	// links returns a Follow intent, followed by an unrelated link of the provided size
	links := func(size int) []digit.Link {
		return []digit.Link{
			{RelationType: IntentTypeFollow, Template: "https://example.com/follow?object={object}"},
			{RelationType: "other", Href: strings.Repeat("x", size)},
		}
	}

	camper := New(WithAllowPrivateIPs(true))

	// A large but plausible resource still works
	large := newWebFingerServer(t, links(100_000)) + "/@alice"
	require.Equal(t, "https://example.com/follow?object={object}", camper.GetTemplate("follow", large))

	// An enormous one does not
	enormous := newWebFingerServer(t, links(300_000)) + "/@alice"
	require.Equal(t, "", camper.GetTemplate("follow", enormous))

	_, err := camper.Lookup(enormous)
	require.Error(t, err)
}

// TestGetTemplate_LargeSharePage verifies that the size of a /share page does not matter, only that it exists
func TestGetTemplate_LargeSharePage(t *testing.T) {

	page := []byte(strings.Repeat("x", 500_000))

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {

		if r.URL.Path != "/share" {
			http.NotFound(w, r)
			return
		}

		// The client may hang up early, so a failed write is not a test failure
		_, _ = w.Write(page)
	}))
	t.Cleanup(server.Close)

	camper := New(WithAllowPrivateIPs(true))
	require.Equal(t, server.URL+"/share?text={content}", camper.GetTemplate("create", server.URL+"/@alice"))
}
