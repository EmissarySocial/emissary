package ascache

import (
	"cmp"
	"context"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/tools/asnormalizer"

	"github.com/EmissarySocial/emissary/tools/cacheheader"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/remote"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// countingClient is a streams.Client that stands in for the origin server, counting how many times
// it was actually contacted.
type countingClient struct {
	calls            int           // Number of times Load reached this client
	publicKeyPEM     string        // Value returned as the Actor's key, so a "rotation" can be simulated
	maxAge           int           // Cache-Control max-age (in seconds) stated by the origin
	forgeCacheHeader bool          // Whether this (hostile) origin claims its response came from our cache
	delay            time.Duration // How long this origin takes to answer, simulating a slow server
	receivedOptions  []any         // Options this client was called with, in order
	resolvedID       string        // When set, the id of the returned document, standing in for a resolved handle or redirect
	value            any           // When set, the value returned in place of the Actor, bound to this client
	noStore          bool          // Whether the returned document is marked NoStore, as the normalizer marks its stub
}

// SetRootClient satisfies streams.Client.  This client makes no recursive calls, so it needs no root.
func (client *countingClient) SetRootClient(streams.Client) {}

// Load records the call and returns a minimal, cacheable Actor document.
func (client *countingClient) Load(uri string, options ...any) (streams.Document, error) {

	client.calls++

	client.receivedOptions = options

	// A slow origin spends the caller's clock without sharing it. (BUG-140)
	time.Sleep(client.delay)

	header := make(http.Header)
	header.Set(cacheheader.HeaderCacheControl, "max-age="+strconv.Itoa(client.maxAge))

	// A hostile origin sets our own provenance headers on its response
	if client.forgeCacheHeader {
		header.Set(HeaderHannibalCache, "true")
		header.Set(HeaderHannibalCacheDate, time.Now().Format(time.RFC3339))
		header.Set(HeaderHannibalSeenBefore, "true")
	}

	// A custom value is bound to this client, so any load it triggers is counted as a call
	if client.value != nil {
		result := streams.NewDocument(client.value, streams.WithHTTPHeader(header), streams.WithClient(client))
		result.Metadata.NoStore = client.noStore
		return result, nil
	}

	document := streams.NewDocument(
		mapof.Any{
			"id":           cmp.Or(client.resolvedID, uri),
			"type":         "Person",
			"publicKeyPem": client.publicKeyPEM,
		},
		streams.WithHTTPHeader(header),
	)

	return document, nil
}

// Save satisfies streams.Client.  The origin does not store anything.
func (client *countingClient) Save(streams.Document) error { return nil }

// Delete satisfies streams.Client.  The origin does not store anything.
func (client *countingClient) Delete(string) error { return nil }

// TestClient_Load_BurstCollapse is the amplification fix stated directly: repeated reads of the same
// document contact the origin exactly once.
func TestClient_Load_BurstCollapse(t *testing.T) {

	client, origin := newTestClient()

	for range 25 {
		_, err := client.Load("https://remote.example/@alice")
		require.NoError(t, err)
	}

	require.Equal(t, 1, origin.calls)
}

// TestClient_Load_WriteOnlyIsCappedByDefault is the property that makes the cooldown a default rather
// than an opt-in: a caller that says only WithWriteOnly is bounded anyway.
func TestClient_Load_WriteOnlyIsCappedByDefault(t *testing.T) {

	// Before this default, WithWriteOnly on its own was the amplifier -- every call an outbound
	// request, at a URL the sender chose. A new call site now inherits the cap instead of asking. (BUG-22)
	client, origin := newTestClient()

	for range 5 {
		_, err := client.Load("https://remote.example/@alice", WithWriteOnly())
		require.NoError(t, err)
	}

	require.Equal(t, 1, origin.calls)
}

// TestClient_Load_MinAgeZeroRestoresForcedReload covers the opt-out, which the two import call sites
// and the reindex task depend on: WithMinAge(0) makes every forced reload reach the origin.
func TestClient_Load_MinAgeZeroRestoresForcedReload(t *testing.T) {

	client, origin := newTestClient()

	for range 5 {
		_, err := client.Load("https://remote.example/@alice", WithWriteOnly(), WithMinAge(0))
		require.NoError(t, err)
	}

	require.Equal(t, 5, origin.calls)
}

// TestClient_Load_CooldownDoesNotExtendShortTTL is the guard that makes a global default safe: the
// cooldown must not outrank a TTL shorter than itself on a normal read.
func TestClient_Load_CooldownDoesNotExtendShortTTL(t *testing.T) {

	// Collections are deliberately capped at 60s or less so they stay near-real-time. IsWithinMinAge
	// ignores expiry entirely, so a cooldown that answered here would silently raise the floor under
	// every one of those windows -- which is why it is gated on notReadAllowed().
	client, origin := newTestClient()
	origin.maxAge = 10

	_, err := client.Load("https://remote.example/@alice/followers")
	require.NoError(t, err)
	require.Equal(t, 1, origin.calls)

	// 30 seconds is PAST the document's 10s TTL, but well inside the 1 minute default cooldown
	ageCachedValue(t, client, "https://remote.example/@alice/followers", 30*time.Second)

	_, err = client.Load("https://remote.example/@alice/followers")
	require.NoError(t, err)
	require.Equal(t, 2, origin.calls, "an expired document must be re-fetched, cooldown or not")
}

// TestClient_Load_ForgedCacheHeaderIsStripped confirms the trust boundary: a remote server cannot claim
// that its response came from our cache.
func TestClient_Load_ForgedCacheHeaderIsStripped(t *testing.T) {

	// A believed forgery costs more than it looks like it should. VerifySignature reads this stamp to
	// decide whether a rotation retry is worth attempting, and the context backfill in
	// consumer.ReceiveActivityPub_Add stops walking the moment it sees one.
	client, origin := newTestClient()
	origin.forgeCacheHeader = true

	fromOrigin, err := client.Load("https://evil.example/@mallory")
	require.NoError(t, err)
	require.False(t, FromCache(fromOrigin), "a forged header must not be believed")

	// ...and it must not be persisted either, or the next read would inherit the lie
	session, err := client.commonDatabase.Session(context.Background())
	require.NoError(t, err)

	value := NewValue()
	require.NoError(t, client.loadForActor(session, "https://evil.example/@mallory", &value))
	require.Empty(t, value.HTTPHeader.Get(HeaderHannibalCache))
	require.Empty(t, value.HTTPHeader.Get(HeaderHannibalCacheDate))
}

// TestClient_Load_MinAgeCapsForcedReload is the assertion that the cooldown works: a repeated FORCED
// reload inside the window produces no outbound traffic at all.
func TestClient_Load_MinAgeCapsForcedReload(t *testing.T) {

	// Without this, a repeated bad signature buys the sender one fetch per request, aimed at whatever
	// host their keyId names. (BUG-22 D3)
	client, origin := newTestClient()

	_, err := client.Load("https://remote.example/@alice")
	require.NoError(t, err)
	require.Equal(t, 1, origin.calls)

	for range 100 {
		_, err := client.Load("https://remote.example/@alice", WithWriteOnly(), WithMinAge(time.Minute))
		require.NoError(t, err)
	}

	require.Equal(t, 1, origin.calls)
}

// TestClient_Load_MinAgeExpiredAllowsReload confirms the cooldown is a delay and not a block: once the
// entry is older than minAge, a forced reload reaches the origin again.
func TestClient_Load_MinAgeExpiredAllowsReload(t *testing.T) {

	client, origin := newTestClient()

	_, err := client.Load("https://remote.example/@alice")
	require.NoError(t, err)

	ageCachedValue(t, client, "https://remote.example/@alice", 5*time.Minute)

	_, err = client.Load("https://remote.example/@alice", WithWriteOnly(), WithMinAge(time.Minute))
	require.NoError(t, err)

	require.Equal(t, 2, origin.calls)
}

// TestClient_Load_MinAgeSeesRotatedKey is the rotation property, end to end: a key that changes at the
// origin is picked up by a forced reload once the cooldown has passed.
func TestClient_Load_MinAgeSeesRotatedKey(t *testing.T) {

	client, origin := newTestClient()

	first, err := client.Load("https://remote.example/@alice")
	require.NoError(t, err)
	require.Equal(t, "PEM-ORIGINAL", first.PublicKeyPEM())

	// The remote rotates its key
	origin.publicKeyPEM = "PEM-ROTATED"

	// Inside the cooldown, the reload is suppressed and the OLD key is still served
	suppressed, err := client.Load("https://remote.example/@alice", WithWriteOnly(), WithMinAge(time.Minute))
	require.NoError(t, err)
	require.Equal(t, "PEM-ORIGINAL", suppressed.PublicKeyPEM())

	// Past the cooldown, the reload happens and the NEW key arrives
	ageCachedValue(t, client, "https://remote.example/@alice", 5*time.Minute)

	rotated, err := client.Load("https://remote.example/@alice", WithWriteOnly(), WithMinAge(time.Minute))
	require.NoError(t, err)
	require.Equal(t, "PEM-ROTATED", rotated.PublicKeyPEM())
}

// TestClient_Load_CacheHitIsStamped pins the signal that the signature verifier reads: an answer served
// from the cache is marked as such, on both the normal read path and the cooldown short-circuit.
func TestClient_Load_CacheHitIsStamped(t *testing.T) {

	// service.ActivityStream.VerifySignature refuses to retry a verification unless the key it used
	// came from the cache, so losing this stamp would silently disable the rotation repair.
	client, _ := newTestClient()

	fromOrigin, err := client.Load("https://remote.example/@alice")
	require.NoError(t, err)
	require.False(t, FromCache(fromOrigin))

	fromCache, err := client.Load("https://remote.example/@alice")
	require.NoError(t, err)
	require.True(t, FromCache(fromCache))

	fromCooldown, err := client.Load("https://remote.example/@alice", WithWriteOnly(), WithMinAge(time.Minute))
	require.NoError(t, err)
	require.True(t, FromCache(fromCooldown))
}

// TestClient_Load_SeenBeforeIsStamped pins the signal the news feed reads: a document fetched to
// replace an expired copy is marked, and one this server has never held is not.
func TestClient_Load_SeenBeforeIsStamped(t *testing.T) {

	const url = "https://remote.example/@alice"

	client, origin := newTestClient()

	// A first load is new to this server
	first, err := client.Load(url)
	require.NoError(t, err)
	require.False(t, FromCache(first))
	require.False(t, SeenBefore(first))

	// A cache hit never reached the origin, so it replaced nothing
	cached, err := client.Load(url)
	require.NoError(t, err)
	require.True(t, FromCache(cached))
	require.False(t, SeenBefore(cached))

	// An expired copy is fetched again, and the fetch is marked
	ageCachedValue(t, client, url, 2*time.Hour)

	refetched, err := client.Load(url)
	require.NoError(t, err)
	require.Equal(t, 2, origin.calls)
	require.False(t, FromCache(refetched))
	require.True(t, SeenBefore(refetched))

	// A forced reload past a copy that has left its cooldown is marked too
	ageCachedValue(t, client, url, 2*time.Minute)

	forced, err := client.Load(url, WithWriteOnly())
	require.NoError(t, err)
	require.Equal(t, 3, origin.calls)
	require.True(t, SeenBefore(forced))

	// The stamp is never stored
	session, err := client.commonDatabase.Session(context.Background())
	require.NoError(t, err)

	value := NewValue()
	require.NoError(t, client.loadForActor(session, url, &value))
	require.Empty(t, value.HTTPHeader.Get(HeaderHannibalSeenBefore))

	// Once the copy is deleted, the document is new again
	require.NoError(t, client.Delete(url))

	afterDelete, err := client.Load(url)
	require.NoError(t, err)
	require.False(t, SeenBefore(afterDelete))
}

// TestStampSeenBefore confirms the stamp is written to a copy, and survives a missing header
func TestStampSeenBefore(t *testing.T) {

	// A document with no header gets one
	bare := streams.NewDocument(mapof.Any{"id": "https://remote.example/note/1"})
	stampSeenBefore(&bare)
	require.True(t, SeenBefore(bare))

	// The header the document arrived with is left alone
	original := make(http.Header)
	original.Set("Etag", "abc")

	document := streams.NewDocument(mapof.Any{"id": "https://remote.example/note/2"}, streams.WithHTTPHeader(original))
	stampSeenBefore(&document)

	require.True(t, SeenBefore(document))
	require.Equal(t, "abc", document.HTTPHeader().Get("Etag"))
	require.Empty(t, original.Get(HeaderHannibalSeenBefore))
}

// TestClient_Load_ForgedSeenBeforeHeaderIsStripped confirms a remote server cannot mark its own
// response as already seen, which would keep its thread from ever being crawled
func TestClient_Load_ForgedSeenBeforeHeaderIsStripped(t *testing.T) {

	client, origin := newTestClient()
	origin.forgeCacheHeader = true

	fromOrigin, err := client.Load("https://evil.example/@mallory")
	require.NoError(t, err)
	require.False(t, SeenBefore(fromOrigin), "a forged header must not be believed")
}

// TestClient_save_ExpiredContextFails proves the test database honors its context.  Without this,
// the slow-fetch test below would pass whether or not the write ever had a budget of its own.
func TestClient_save_ExpiredContextFails(t *testing.T) {

	client, _ := newTestClient()

	ctx, cancel := context.WithTimeout(context.Background(), 0)
	defer cancel()

	// The id must match the key, or the write is refused before it reaches the database (BUG-223)
	value := NewValue()
	value.Object = mapof.Any{"id": "https://remote.example/@alice"}
	value.HTTPHeader.Set(cacheheader.HeaderCacheControl, "max-age=3600")

	require.Error(t, client.save(ctx, "https://remote.example/@alice", &value))
}

// TestClient_Load_SlowFetchStillCaches is the defect stated directly: a remote server slower than the
// database budget must still be written to the cache, because the write gets a budget of its own.
func TestClient_Load_SlowFetchStillCaches(t *testing.T) {

	client, origin := newTestClient()

	// The origin takes longer to answer than the whole database budget, so the session
	// context is already spent by the time the cache write begins.
	origin.delay = 250 * time.Millisecond

	_, err := client.Load("https://slow.example/@alice", WithDatabaseTimeout(50*time.Millisecond))
	require.NoError(t, err)

	// A second read is answered from the cache only if the first one actually wrote.
	origin.delay = 0
	_, err = client.Load("https://slow.example/@alice")
	require.NoError(t, err)

	require.Equal(t, 1, origin.calls, "a document fetched slowly must still be cached")
}

// TestClient_Load_PassesFetchContextDown pins the plumbing that bounds the fetch: the inner client
// receives a remote.Option carrying the fetch context, ahead of any option the caller supplied.
func TestClient_Load_PassesFetchContextDown(t *testing.T) {

	client, origin := newTestClient()

	_, err := client.Load("https://remote.example/@alice", WithWriteOnly())
	require.NoError(t, err)
	require.NotEmpty(t, origin.receivedOptions)

	// FIRST position is important: remote applies each hook in turn and WithContext simply
	// assigns, so a caller's own context must be able to land after ours and win.
	_, isRemoteOption := origin.receivedOptions[0].(remote.Option)
	require.True(t, isRemoteOption, "the fetch context option must be passed first")

	// The caller's own options must survive alongside it.
	require.Len(t, remote.Options(origin.receivedOptions...), 1)
	require.Equal(t, CacheModeWriteOnly, NewLoadConfig(origin.receivedOptions...).mode)
}

// TestClient_Load_AliasesSameHostKeyOnly is BUG-01's cache rule stated directly: a lookup key becomes an
// alias only on the document's own host, so a foreign WebFinger server cannot name someone else's actor.
func TestClient_Load_AliasesSameHostKeyOnly(t *testing.T) {

	const bob = "https://good.example/@bob"

	client, origin := newTestClient()
	origin.resolvedID = bob

	// A handle on another host resolves to Bob, but vouches for nothing, so nothing is written (BUG-223)
	_, err := client.Load("@alice@evil.example")
	require.NoError(t, err)
	require.Nil(t, cachedURLs(t, client, bob))
	require.Nil(t, cachedURLs(t, client, "@alice@evil.example"))

	// So the same lookup goes back to the origin instead of being served the cached copy
	_, err = client.Load("@alice@evil.example")
	require.NoError(t, err)
	require.Equal(t, 2, origin.calls, "a cross-host handle must not hit the cache")

	// A handle on Bob's own host IS one of his names
	_, err = client.Load("@bob@good.example")
	require.NoError(t, err)
	require.Equal(t, []string{bob, "@bob@good.example"}, cachedURLs(t, client, "@bob@good.example"))

	// So is a redirecting URL on his own host
	_, err = client.Load("https://good.example/users/bob")
	require.NoError(t, err)
	require.Equal(t, []string{bob, "https://good.example/users/bob"}, cachedURLs(t, client, "https://good.example/users/bob"))

	// And a URL on another host is not, and cannot replace what Bob's own host said
	origin.publicKeyPEM = "PEM-EVIL"

	_, err = client.Load("https://evil.example/users/bob")
	require.NoError(t, err)
	require.Nil(t, cachedURLs(t, client, "https://evil.example/users/bob"))
	require.Equal(t, []string{bob, "https://good.example/users/bob"}, cachedURLs(t, client, bob))

	cached, err := client.Load(bob)
	require.NoError(t, err)
	require.Equal(t, "PEM-ORIGINAL", cached.Get("publicKeyPem").String())
}

// TestClient_Save_DocumentWithNoIDIsNotCached confirms that a document with no id, which no key can
// vouch for, is never written.
func TestClient_Save_DocumentWithNoIDIsNotCached(t *testing.T) {

	const url = "https://remote.example/notes/anonymous"

	client, origin := newTestClient()
	origin.value = map[string]any{"type": "Note", "content": "no id here"}

	_, err := client.Load(url)
	require.NoError(t, err)
	require.Nil(t, cachedURLs(t, client, url))

	_, err = client.Load(url)
	require.NoError(t, err)
	require.Equal(t, 2, origin.calls)
}

// TestClient_Load_StubIsNotCached confirms that the normalizer's stub for a load cycle, marked NoStore,
// is returned to the caller but never written to the cache, even with a cacheable header.
func TestClient_Load_StubIsNotCached(t *testing.T) {

	// BUG-212: a cached stub would be served as the document to every user until it expired.
	const url = "https://remote.example/notes/self"

	client, origin := newTestClient()
	origin.value = map[string]any{"id": url}
	origin.noStore = true

	result, err := client.Load(url)
	require.NoError(t, err)
	require.Equal(t, map[string]any{"id": url}, result.Value())
	require.Nil(t, cachedURLs(t, client, url))

	// So the next load goes back to the origin
	_, err = client.Load(url)
	require.NoError(t, err)
	require.Equal(t, 2, origin.calls)
}

// TestClient_Save_NoStoreIsNotCached confirms that a direct Save of a document marked NoStore
// writes nothing.
func TestClient_Save_NoStoreIsNotCached(t *testing.T) {

	const url = "https://remote.example/notes/self"

	// A cacheable header, so that only NoStore can keep the document out
	header := make(http.Header)
	header.Set(cacheheader.HeaderCacheControl, "max-age=3600")

	client, _ := newTestClient()
	document := streams.NewDocument(map[string]any{"id": url, "type": "Note"}, streams.WithHTTPHeader(header))
	document.Metadata.NoStore = true

	require.NoError(t, client.Save(document))
	require.Nil(t, cachedURLs(t, client, url))

	// The same document, unmarked, is stored, which shows that the check above can fail
	document.Metadata.NoStore = false

	require.NoError(t, client.Save(document))
	require.Equal(t, []string{url}, cachedURLs(t, client, url))
}

// TestClient_Load_UntypedDocumentsAreCached confirms that a document without a type, such as a
// standalone public key, is cached like any other.
func TestClient_Load_UntypedDocumentsAreCached(t *testing.T) {

	const url = "https://remote.example/keys/alice"

	for _, value := range []any{
		map[string]any{"id": url, "owner": "https://remote.example/users/alice", "publicKeyPem": "PEM"},
		map[string]any{"id": url, "type": ""},
		map[string]any{"id": url},
	} {
		client, origin := newTestClient()
		origin.value = value

		_, err := client.Load(url)
		require.NoError(t, err, "loading %#v", value)

		require.Equal(t, 1, origin.calls, "loads for %#v", value)
		require.Equal(t, []string{url}, cachedURLs(t, client, url), "cached %#v", value)
	}
}

// TestClient_Load_RemoteCannotSetNoStore confirms that a remote document naming the NoStore policy
// in its own data is still cached.
func TestClient_Load_RemoteCannotSetNoStore(t *testing.T) {

	const url = "https://remote.example/notes/sneaky"

	client, origin := newTestClient()
	origin.value = map[string]any{
		"id":       url,
		"type":     "Note",
		"NoStore":  true,
		"noStore":  true,
		"metadata": map[string]any{"noStore": true, "NoStore": true},
	}

	_, err := client.Load(url)
	require.NoError(t, err)

	require.Equal(t, []string{url}, cachedURLs(t, client, url))
}

// TestClient_Load_UntypedKeyRefreshIsCooledDown confirms that a forced reload of a standalone public
// key, as a failed signature makes, is answered from the cache inside the cooldown.
func TestClient_Load_UntypedKeyRefreshIsCooledDown(t *testing.T) {

	// BUG-22: the cooldown answers only from a cached copy, so an uncached key would cost a
	// fetch for every forged signature that names it.
	const url = "https://remote.example/keys/alice"

	client, origin := newTestClient()
	origin.value = map[string]any{"id": url, "owner": "https://remote.example/users/alice", "publicKeyPem": "PEM"}

	_, err := client.Load(url)
	require.NoError(t, err)

	refreshed, err := client.Load(url, WithWriteOnly())
	require.NoError(t, err)

	require.True(t, FromCache(refreshed))
	require.Equal(t, 1, origin.calls)
}

// TestClient_Load_ArrayTypeIsCached confirms that a type given as a list still counts as a type.
func TestClient_Load_ArrayTypeIsCached(t *testing.T) {

	const url = "https://remote.example/notes/multi"

	client, origin := newTestClient()
	origin.value = map[string]any{"id": url, "type": []any{"Note", "https://example.com/ns#Extra"}}

	_, err := client.Load(url)
	require.NoError(t, err)

	require.Equal(t, []string{url}, cachedURLs(t, client, url))
}

// cachedURLs returns the alias list stored for a document, or nil when nothing is cached under that key
func cachedURLs(t *testing.T, client *Client, key string) []string {

	t.Helper()

	session, err := client.commonDatabase.Session(context.Background())
	require.NoError(t, err)

	value := NewValue()

	if err := client.loadForActor(session, key, &value); err != nil {
		return nil
	}

	return value.URLs
}

// TestClient_Load_ForeignDocumentCannotClaimAnotherHostsID confirms that a document served by one host,
// claiming an id on another, is never served as the document for that id.
func TestClient_Load_ForeignDocumentCannotClaimAnotherHostsID(t *testing.T) {

	// Cache poisoning: a key planted for Bob's id would be served to signature verification,
	// letting evil.example sign activities as Bob.
	const bob = "https://good.example/@bob"

	client, origin := newTestClient()

	// evil.example answers with a document that claims to be Bob, carrying its own key
	origin.resolvedID = bob
	origin.publicKeyPEM = "PEM-ATTACKER"

	_, err := client.Load("https://evil.example/users/bob")
	require.NoError(t, err)

	// Bob's own server answers with his real key
	origin.resolvedID = ""
	origin.publicKeyPEM = "PEM-GENUINE"

	result, err := client.Load(bob)
	require.NoError(t, err)
	require.Equal(t, "PEM-GENUINE", result.Get("publicKeyPem").String())
}

// TestClient_Load_StaleAllowedServesExpiredCopy confirms an opted-in read answers from an expired entry
func TestClient_Load_StaleAllowedServesExpiredCopy(t *testing.T) {

	client, origin := newTestClient()

	_, err := client.Load("https://remote.example/@alice")
	require.NoError(t, err)

	ageCachedValue(t, client, "https://remote.example/@alice", 2*time.Hour)

	_, err = client.Load("https://remote.example/@alice", WithStaleAllowed())
	require.NoError(t, err)
	require.Equal(t, 1, origin.calls, "the expired copy is served without contacting the origin")

	_, err = client.Load("https://remote.example/@alice")
	require.NoError(t, err)
	require.Equal(t, 2, origin.calls, "a normal read still refuses the expired copy")
}

// newTestClient returns a cache Client backed by an in-memory database, plus the origin it fronts.
func newTestClient() (*Client, *countingClient) {

	inner := &countingClient{publicKeyPEM: "PEM-ORIGINAL", maxAge: 3600}
	client := New(inner, nil, newFakeServer(), "Application", primitive.NilObjectID, "test.example")

	return client, inner
}

// ageCachedValue rewinds all of a cached entry's timestamps, simulating the passage of time.
// All three must move together: rewinding "Received" alone ages the entry past its cooldown while
// leaving it un-expired, which is a state the cache itself can never produce.
func ageCachedValue(t *testing.T, client *Client, url string, age time.Duration) {

	t.Helper()

	session, err := client.commonDatabase.Session(context.Background())
	require.NoError(t, err)

	value := NewValue()
	require.NoError(t, client.loadForActor(session, url, &value))

	seconds := int64(age.Seconds())
	value.Received = value.Received - seconds
	value.Expires = value.Expires - seconds
	value.Revalidates = value.Revalidates - seconds

	require.NoError(t, client.collection(session).Save(&value, "aging for test"))
}

// TestClient_asDocument_FillsMissingHashedID pins that a row cached without a hashed ID is read
// with one, and that a row which has one keeps it (BUG-383)
func TestClient_asDocument_FillsMissingHashedID(t *testing.T) {

	client := &Client{}

	first := NewValue()
	first.Object = map[string]any{"id": "https://example.com/notes/1", "type": "Note"}

	second := NewValue()
	second.Object = map[string]any{"id": "https://example.com/notes/2", "type": "Note"}

	firstID := client.asDocument(first).Metadata.HashedID
	secondID := client.asDocument(second).Metadata.HashedID

	require.Equal(t, asnormalizer.HashedID("https://example.com/notes/1"), firstID)
	require.NotEqual(t, firstID, secondID, "two rows without a hashed ID must not share one")

	// A stored value wins
	first.Metadata.HashedID = "stored"
	require.Equal(t, "stored", client.asDocument(first).Metadata.HashedID)

	// A row with no ID gets nothing, and does not panic
	require.Empty(t, client.asDocument(NewValue()).Metadata.HashedID)
}

// TestClient_NilInnerClient serves cached documents and refuses fetches when there is no inner client,
// instead of panicking
func TestClient_NilInnerClient(t *testing.T) {

	// Fill a shared cache through a Client that has an origin
	database := newFakeServer()
	filler := New(&countingClient{publicKeyPEM: "PEM-ORIGINAL", maxAge: 3600}, nil, database, "Application", primitive.NilObjectID, "test.example")
	_, err := filler.Load("https://remote.example/@alice")
	require.NoError(t, err)

	// A Client with no origin can be built over the same cache
	var client *Client
	require.NotPanics(t, func() {
		client = New(nil, nil, database, "Application", primitive.NilObjectID, "test.example")
	})

	// Cached documents still load
	document, err := client.Load("https://remote.example/@alice")
	require.NoError(t, err)
	require.Equal(t, "https://remote.example/@alice", document.ID())

	// Anything that needs the origin is an error, not a panic
	require.NotPanics(t, func() {
		_, err = client.Load("https://remote.example/@bob")
	})
	require.Error(t, err)

	require.NotPanics(t, func() {
		err = client.Revalidate("https://remote.example/@alice")
	})
	require.Error(t, err)
}

// TestClient_NilDatabase refuses to save or delete when there is no cache database, instead of panicking
func TestClient_NilDatabase(t *testing.T) {

	client := New(&countingClient{publicKeyPEM: "PEM-ORIGINAL", maxAge: 3600}, nil, nil, "Application", primitive.NilObjectID, "test.example")

	// Delete reports the missing database, with its cause
	var err error
	require.NotPanics(t, func() { err = client.Delete("https://remote.example/@alice") })
	require.Error(t, err)
	require.Equal(t, "Common Database is not initialized", derp.RootMessage(err))

	// save refuses a document that would otherwise be written
	value := NewValue()
	value.Object = mapof.Any{"id": "https://remote.example/@alice"}

	require.NotPanics(t, func() { err = client.save(context.Background(), "https://remote.example/@alice", &value) })
	require.Error(t, err)
}

// nilSessionServer is a database that answers every Session request with no session and no error
type nilSessionServer struct{}

// Session returns neither a session nor an error
func (nilSessionServer) Session(context.Context) (data.Session, error) {
	return nil, nil
}

// WithTransaction runs nothing
func (nilSessionServer) WithTransaction(context.Context, data.TransactionCallbackFunc) (any, error) {
	return nil, nil
}

// TestClient_NilSession refuses to delete when the database hands back no session, instead of panicking
func TestClient_NilSession(t *testing.T) {

	client := New(&countingClient{publicKeyPEM: "PEM-ORIGINAL", maxAge: 3600}, nil, nilSessionServer{}, "Application", primitive.NilObjectID, "test.example")

	var err error
	require.NotPanics(t, func() { err = client.Delete("https://remote.example/@alice") })
	require.Error(t, err)
	require.Equal(t, "Database session is nil.  This should never happen.", derp.RootMessage(err))

	// Every other path that opens a session gets the same answer
	_, _, err = client.timeoutSession(time.Second)
	require.Error(t, err)
}

// TestClient_AsCachedDocument_NilHeader stamps a cached row that was saved with no headers, instead of panicking
func TestClient_AsCachedDocument_NilHeader(t *testing.T) {

	client, _ := newTestClient()
	value := NewValue()
	value.Object = mapof.Any{"id": "https://remote.example/@alice"}
	value.HTTPHeader = nil

	var document streams.Document
	require.NotPanics(t, func() { document = client.asCachedDocument(value) })

	require.Equal(t, "https://remote.example/@alice", document.ID())
	require.Equal(t, "true", document.HTTPHeader().Get(HeaderHannibalCache))
}
