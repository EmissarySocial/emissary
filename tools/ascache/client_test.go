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
	"github.com/EmissarySocial/hannibal/property"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/remote"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/benpate/uri"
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

// TestClient_Load_CacheOnlyNeverReachesTheOrigin confirms a cache-only read answers from the cache,
// expired or not, and is a NotFound on a miss, with no request in either case
func TestClient_Load_CacheOnlyNeverReachesTheOrigin(t *testing.T) {

	client, origin := newTestClient()

	// A miss is a NotFound, and writes nothing
	result, err := client.Load("https://remote.example/@alice", WithCacheOnly())
	require.Error(t, err)
	require.True(t, derp.IsNotFound(err))
	require.True(t, result.IsNil())
	require.Zero(t, origin.calls, "a miss does not reach the origin")

	// A normal read fills the cache
	_, err = client.Load("https://remote.example/@alice")
	require.NoError(t, err)
	require.Equal(t, 1, origin.calls)

	// A hit is served from the cache
	result, err = client.Load("https://remote.example/@alice", WithCacheOnly())
	require.NoError(t, err)
	require.Equal(t, "https://remote.example/@alice", result.ID())
	require.Equal(t, 1, origin.calls)

	// An expired copy is still served, and nothing revalidates it
	ageCachedValue(t, client, "https://remote.example/@alice", 30*24*time.Hour)

	result, err = client.Load("https://remote.example/@alice", WithCacheOnly())
	require.NoError(t, err)
	require.Equal(t, "https://remote.example/@alice", result.ID())
	require.Equal(t, 1, origin.calls, "an expired copy is served without contacting the origin")

	// The last mode wins, so CACHE-ONLY after WRITE-ONLY still makes no request
	_, err = client.Load("https://remote.example/@alice", WithWriteOnly(), WithCacheOnly(), WithMinAge(0))
	require.NoError(t, err)
	require.Equal(t, 1, origin.calls, "a cache-only mode given last makes no request")

	// A cache-only miss does not delete, and does not remember a failure
	_, err = client.Load("https://remote.example/@nobody", WithCacheOnly())
	require.True(t, derp.IsNotFound(err))
	_, err = client.Load("https://remote.example/@alice", WithCacheOnly())
	require.NoError(t, err, "a miss on one URL leaves the others in the cache")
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

// toolsActorURL is the document most pinning tests load
const toolsActorURL = "https://remote.example/users/alice"

// toolsActor returns a minimal Actor whose id is the given URL
func toolsActor(url string) map[string]any {
	return map[string]any{"id": url, "type": "Person", "name": "Alice"}
}

// toolsCacheable returns a document for the value, with a header that allows an hour in the cache
func toolsCacheable(value any) streams.Document {
	header := http.Header{}
	header.Set(cacheheader.HeaderCacheControl, "max-age=3600")

	return streams.NewDocument(value, streams.WithHTTPHeader(header))
}

// TestNew pins every field of a new Client, and that the inner client is given the new Client as its root
func TestNew(t *testing.T) {

	origin := toolsNewOrigin()
	server := toolsNewServer()
	taskQueue := queue.New()
	actorID := primitive.NewObjectID()
	memo := NewFailureMemo(time.Minute)

	client := New(origin, taskQueue, server, "User", actorID, "test.example", WithIgnoreHeaders(), WithFailureMemo(memo))

	require.Same(t, origin, client.innerClient)
	require.Same(t, taskQueue, client.queue)
	require.Same(t, server, client.commonDatabase)
	require.Equal(t, "User", client.actorType)
	require.Equal(t, actorID, client.actorID)
	require.Equal(t, "test.example", client.hostname)
	require.False(t, client.obeyHeaders)
	require.Same(t, memo, client.failures)

	// The Client does not record itself as its own root
	require.Nil(t, client.rootClient)
	require.Equal(t, []streams.Client{client}, origin.rootClients)
}

// TestNew_Defaults pins that a Client with no options obeys headers and has no failure memo
func TestNew_Defaults(t *testing.T) {

	client, _, _ := toolsNewClient()

	require.True(t, client.obeyHeaders)
	require.Nil(t, client.failures)
	require.Nil(t, client.queue)
}

// TestNew_NilInnerClient exposes the panic when New is given no inner client
func TestNew_NilInnerClient(t *testing.T) {
	t.Skip("BUG: New calls SetRootClient on a nil inner client (client.go:62), though SetRootClient itself guards one")

	New(nil, nil, toolsNewServer(), "Application", primitive.NilObjectID, "test.example")
}

// TestClient_WithOptions pins that no options change nothing and several apply in order
func TestClient_WithOptions(t *testing.T) {

	client := &Client{obeyHeaders: true}

	client.WithOptions()
	require.Equal(t, &Client{obeyHeaders: true}, client)

	client.WithOptions(WithIgnoreHeaders(), WithObeyHeaders(), WithIgnoreHeaders())
	require.False(t, client.obeyHeaders)
}

// TestClient_SetRootClient pins that the root is stored and passed down to the inner client
func TestClient_SetRootClient(t *testing.T) {

	t.Run("the root is stored and forwarded", func(t *testing.T) {
		client, origin, _ := toolsNewClient()
		root := toolsNewOrigin()

		client.SetRootClient(root)

		require.Same(t, root, client.rootClient)
		require.Equal(t, []streams.Client{client, root}, origin.rootClients)
	})

	t.Run("a nil root is stored and forwarded", func(t *testing.T) {
		client, origin, _ := toolsNewClient()

		client.SetRootClient(nil)

		require.Nil(t, client.rootClient)
		require.Equal(t, []streams.Client{client, nil}, origin.rootClients)
	})

	t.Run("a Client with no inner client stores the root", func(t *testing.T) {
		client := &Client{}
		root := toolsNewOrigin()

		client.SetRootClient(root)

		require.Same(t, root, client.rootClient)
	})

	t.Run("cached documents follow their links through the root", func(t *testing.T) {
		const outboxURL = "https://example.com/users/alice/outbox"

		client, origin, _ := toolsNewClient()
		actor := toolsActor("https://example.com/users/alice")
		actor["outbox"] = outboxURL
		origin.documents["https://example.com/users/alice"] = actor

		root := toolsNewOrigin()
		root.documents[outboxURL] = map[string]any{"id": outboxURL, "type": "OrderedCollection", "totalItems": 7}
		client.SetRootClient(root)

		_, err := client.Load("https://example.com/users/alice")
		require.NoError(t, err)

		cached, err := client.Load("https://example.com/users/alice")
		require.NoError(t, err)
		require.True(t, FromCache(cached))

		require.Equal(t, 7, cached.Outbox().TotalItems())
		require.Equal(t, []string{outboxURL}, root.calls)
		require.Len(t, origin.calls, 1, "the link did not go to this Client's own origin")
	})
}

// TestClient_Load_DatabaseFailures pins each way the opening session can fail
func TestClient_Load_DatabaseFailures(t *testing.T) {

	t.Run("a Client with no database returns an Internal error", func(t *testing.T) {
		origin := toolsNewOrigin()
		client := New(origin, nil, nil, "Application", primitive.NilObjectID, "test.example")

		result, err := client.Load(toolsActorURL)

		require.Error(t, err)
		require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
		require.Contains(t, derp.Message(err), "Connecting to database")
		require.True(t, result.IsNil())
		require.Empty(t, origin.calls, "the origin is never contacted")
	})

	t.Run("a session error is wrapped, and keeps its code", func(t *testing.T) {
		client, origin, server := toolsNewClient()
		server.sessionErr = derp.Teapot("test", "database is down")

		result, err := client.Load(toolsActorURL)

		require.Error(t, err)
		require.Equal(t, http.StatusTeapot, derp.ErrorCode(err))
		require.True(t, result.IsNil())
		require.Empty(t, origin.calls)
	})

	t.Run("a nil session is an Internal error", func(t *testing.T) {
		client, origin, server := toolsNewClient()
		server.nilSession = true

		result, err := client.Load(toolsActorURL)

		require.Error(t, err)
		require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
		require.True(t, result.IsNil())
		require.Empty(t, origin.calls)
	})

	t.Run("a cache read error is treated as a miss", func(t *testing.T) {
		client, origin, server := toolsNewClient()
		origin.documents[toolsActorURL] = toolsActor(toolsActorURL)
		server.loadErr = derp.Internal("test", "read failed")

		result, err := client.Load(toolsActorURL)

		require.NoError(t, err)
		require.Equal(t, toolsActorURL, result.ID())
		require.False(t, FromCache(result))
		require.False(t, SeenBefore(result))
		require.Equal(t, []string{toolsActorURL}, origin.calls)
	})

	t.Run("a cache write error is reported, not returned", func(t *testing.T) {
		client, origin, server := toolsNewClient()
		origin.documents[toolsActorURL] = toolsActor(toolsActorURL)
		server.saveErr = derp.Internal("test", "write failed")

		result, err := client.Load(toolsActorURL)

		require.NoError(t, err)
		require.Equal(t, "Alice", result.Name())
		require.Empty(t, server.values, "nothing was stored")
	})

	t.Run("a failed transaction is reported, not returned", func(t *testing.T) {
		client, origin, server := toolsNewClient()
		origin.documents[toolsActorURL] = toolsActor(toolsActorURL)
		server.transactionErr = derp.Internal("test", "transaction failed")

		result, err := client.Load(toolsActorURL)

		require.NoError(t, err)
		require.Equal(t, toolsActorURL, result.ID())
		require.Empty(t, server.values)
	})
}

// TestClient_Load_Modes pins what each cache mode reads and writes
func TestClient_Load_Modes(t *testing.T) {

	t.Run("a read-only load fetches a miss but stores nothing", func(t *testing.T) {
		client, origin, server := toolsNewClient()
		origin.documents[toolsActorURL] = toolsActor(toolsActorURL)

		for range 3 {
			result, err := client.Load(toolsActorURL, WithReadOnly())
			require.NoError(t, err)
			require.Equal(t, toolsActorURL, result.ID())
			require.False(t, FromCache(result))
		}

		require.Len(t, origin.calls, 3)
		require.Empty(t, server.values)
	})

	t.Run("a read-only load is answered from an existing copy", func(t *testing.T) {
		client, origin, _ := toolsNewClient()
		origin.documents[toolsActorURL] = toolsActor(toolsActorURL)

		_, err := client.Load(toolsActorURL)
		require.NoError(t, err)

		result, err := client.Load(toolsActorURL, WithReadOnly())
		require.NoError(t, err)
		require.True(t, FromCache(result))
		require.Len(t, origin.calls, 1)
	})

	t.Run("an explicit read-write load behaves as the default", func(t *testing.T) {
		client, origin, server := toolsNewClient()
		origin.documents[toolsActorURL] = toolsActor(toolsActorURL)

		_, err := client.Load(toolsActorURL, WithReadWrite())
		require.NoError(t, err)

		result, err := client.Load(toolsActorURL, WithReadWrite())
		require.NoError(t, err)
		require.True(t, FromCache(result))
		require.Len(t, origin.calls, 1)
		require.Len(t, server.values, 1)
	})

	t.Run("a forced reload with no cooldown never reads the cache", func(t *testing.T) {
		client, origin, server := toolsNewClient()
		origin.documents[toolsActorURL] = toolsActor(toolsActorURL)

		_, err := client.Load(toolsActorURL)
		require.NoError(t, err)

		// The read would fail, but it is never attempted
		server.loadErr = derp.Internal("test", "read failed")

		result, err := client.Load(toolsActorURL, WithWriteOnly(), WithMinAge(0))
		require.NoError(t, err)
		require.False(t, FromCache(result))
		require.False(t, SeenBefore(result), "the cache was not consulted, so the copy is not known")
		require.Len(t, origin.calls, 2)
	})

	t.Run("the first load is neither from the cache nor seen before", func(t *testing.T) {
		client, origin, server := toolsNewClient()
		origin.documents[toolsActorURL] = toolsActor(toolsActorURL)

		result, err := client.Load(toolsActorURL)

		require.NoError(t, err)
		require.False(t, FromCache(result))
		require.False(t, SeenBefore(result))
		require.Len(t, server.values, 1)
		require.Equal(t, []string{toolsActorURL}, []string(server.values[0].URLs))
		require.Equal(t, "Alice", server.values[0].Object["name"])
		require.Positive(t, server.values[0].Received)
		require.Equal(t, server.values[0].Received+3600, server.values[0].Expires)
	})
}

// TestClient_Load_OriginFailures pins what an origin error does to the cached copy and to the result
func TestClient_Load_OriginFailures(t *testing.T) {

	// seed returns a Client whose cache already has the Actor, expired so the next read refetches
	seed := func(t *testing.T) (*Client, *toolsOrigin, *toolsServer) {
		t.Helper()

		client, origin, server := toolsNewClient()
		origin.documents[toolsActorURL] = toolsActor(toolsActorURL)

		_, err := client.Load(toolsActorURL)
		require.NoError(t, err)
		require.Len(t, server.values, 1)

		ageCachedValue(t, client, toolsActorURL, 2*time.Hour)
		delete(origin.documents, toolsActorURL)

		return client, origin, server
	}

	t.Run("a NotFound removes the cached copy", func(t *testing.T) {
		client, _, server := seed(t)

		result, err := client.Load(toolsActorURL)

		require.Error(t, err)
		require.True(t, derp.IsNotFound(err))
		require.True(t, result.IsNil())
		require.Empty(t, server.values)
	})

	t.Run("a NotFound on a read-only load keeps the cached copy", func(t *testing.T) {
		client, _, server := seed(t)

		_, err := client.Load(toolsActorURL, WithReadOnly())

		require.True(t, derp.IsNotFound(err))
		require.Len(t, server.values, 1)
	})

	t.Run("a NotFound on a forced reload removes the cached copy", func(t *testing.T) {
		client, _, server := seed(t)

		_, err := client.Load(toolsActorURL, WithWriteOnly(), WithMinAge(0))

		require.True(t, derp.IsNotFound(err))
		require.Empty(t, server.values)
	})

	t.Run("a NotFound with nothing cached is returned as it is", func(t *testing.T) {
		client, _, _ := toolsNewClient()

		_, err := client.Load(toolsActorURL)

		require.True(t, derp.IsNotFound(err))
	})

	t.Run("a Gone answer keeps the cached copy", func(t *testing.T) {
		client, origin, server := seed(t)
		origin.errors[toolsActorURL] = derp.Gone("test", "deleted")

		_, err := client.Load(toolsActorURL)

		require.Equal(t, http.StatusGone, derp.ErrorCode(err))
		require.Len(t, server.values, 1)
	})

	t.Run("a server error keeps the cached copy", func(t *testing.T) {
		client, origin, server := seed(t)
		origin.errors[toolsActorURL] = derp.Internal("test", "origin failed")

		_, err := client.Load(toolsActorURL)

		require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
		require.Len(t, server.values, 1)
	})

	t.Run("a failed removal is returned in place of the NotFound", func(t *testing.T) {
		client, _, server := seed(t)
		server.hardDeleteErr = derp.Internal("test", "delete failed")

		_, err := client.Load(toolsActorURL)

		require.Error(t, err)
		require.False(t, derp.IsNotFound(err), "the caller no longer sees that the document is gone")
		require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
		require.Len(t, server.values, 1)
	})

	t.Run("an expired copy is served when the caller allows stale", func(t *testing.T) {
		client, origin, _ := seed(t)

		result, err := client.Load(toolsActorURL, WithStaleAllowed())

		require.NoError(t, err)
		require.True(t, FromCache(result))
		require.Len(t, origin.calls, 1, "the origin is not contacted again")
	})
}

// TestClient_Load_Revalidates pins when a cache hit queues a background refresh
func TestClient_Load_Revalidates(t *testing.T) {

	// seed returns a Client whose cached Actor is fresh but past its revalidation time
	seed := func(t *testing.T, taskQueue *queue.Queue) (*Client, *toolsOrigin) {
		t.Helper()

		origin := toolsNewOrigin()
		origin.documents[toolsActorURL] = toolsActor(toolsActorURL)
		server := toolsNewServer()
		client := New(origin, taskQueue, server, "Application", primitive.NilObjectID, "test.example")

		_, err := client.Load(toolsActorURL)
		require.NoError(t, err)
		require.Len(t, server.values, 1)

		server.values[0].Revalidates = time.Now().Unix() - 10
		return client, origin
	}

	t.Run("a stale hit queues one refresh, signed with the document id", func(t *testing.T) {
		taskQueue, storage := toolsNewQueue()
		client, origin := seed(t, taskQueue)

		result, err := client.Load(toolsActorURL)

		require.NoError(t, err)
		require.True(t, FromCache(result))
		require.Len(t, origin.calls, 1)

		tasks := storage.saved()
		require.Len(t, tasks, 1)
		require.Equal(t, "ReindexActivityStream", tasks[0].Name)
		require.Equal(t, mapof.Any{"hostname": "test.example", "url": toolsActorURL}, tasks[0].Arguments)
		require.Equal(t, toolsActorURL, tasks[0].Signature)
	})

	t.Run("a stale hit with no queue is still served", func(t *testing.T) {
		client, origin := seed(t, nil)

		result, err := client.Load(toolsActorURL)

		require.NoError(t, err)
		require.True(t, FromCache(result))
		require.Len(t, origin.calls, 1)
	})

	t.Run("a fresh hit queues nothing", func(t *testing.T) {
		taskQueue, storage := toolsNewQueue()
		client, _ := seed(t, taskQueue)
		client.commonDatabase.(*toolsServer).values[0].Revalidates = time.Now().Unix() + 1000

		_, err := client.Load(toolsActorURL)

		require.NoError(t, err)
		require.Empty(t, storage.saved())
	})

	t.Run("a cooldown answer to a forced reload queues nothing", func(t *testing.T) {
		taskQueue, storage := toolsNewQueue()
		client, origin := seed(t, taskQueue)

		result, err := client.Load(toolsActorURL, WithWriteOnly())

		require.NoError(t, err)
		require.True(t, FromCache(result))
		require.Len(t, origin.calls, 1)
		require.Empty(t, storage.saved())
	})
}

// TestClient_revalidate pins the three guards around the queued refresh
func TestClient_revalidate(t *testing.T) {

	stale := NewValue()
	stale.Object = mapof.Any{"id": toolsActorURL}
	stale.URLs = []string{"https://remote.example/alias"}
	stale.Revalidates = time.Now().Unix() - 10

	t.Run("no queue does nothing", func(t *testing.T) {
		client := &Client{hostname: "test.example"}
		client.revalidate(&stale)
	})

	t.Run("a value with no revalidation time queues nothing", func(t *testing.T) {
		taskQueue, storage := toolsNewQueue()
		client := &Client{hostname: "test.example", queue: taskQueue}

		never := NewValue()
		client.revalidate(&never)

		require.Empty(t, storage.saved())
	})

	t.Run("a value with no id is signed with its first URL", func(t *testing.T) {
		taskQueue, storage := toolsNewQueue()
		client := &Client{hostname: "test.example", queue: taskQueue}

		anonymous := NewValue()
		anonymous.URLs = []string{"https://remote.example/alias", "https://remote.example/second"}
		anonymous.Revalidates = 1

		client.revalidate(&anonymous)

		tasks := storage.saved()
		require.Len(t, tasks, 1)
		require.Equal(t, "https://remote.example/alias", tasks[0].Signature)
		require.Equal(t, mapof.Any{"hostname": "test.example", "url": "https://remote.example/alias"}, tasks[0].Arguments)
	})

	t.Run("a value with no id and no URL queues an unsigned task for the empty URL", func(t *testing.T) {
		// Looks wrong: a refresh of "" can never succeed (client.go:513)
		taskQueue, storage := toolsNewQueue()
		client := &Client{hostname: "test.example", queue: taskQueue}

		empty := NewValue()
		empty.Revalidates = 1

		client.revalidate(&empty)

		tasks := storage.saved()
		require.Len(t, tasks, 1)
		require.Equal(t, "", tasks[0].Signature)
		require.Equal(t, mapof.Any{"hostname": "test.example", "url": ""}, tasks[0].Arguments)
	})
}

// TestClient_Save pins the direct write path
func TestClient_Save(t *testing.T) {

	t.Run("a document is stored under its id", func(t *testing.T) {
		client, _, server := toolsNewClient()

		require.NoError(t, client.Save(toolsCacheable(toolsActor(toolsActorURL))))

		require.Len(t, server.values, 1)
		require.Equal(t, []string{toolsActorURL}, []string(server.values[0].URLs))
		require.Equal(t, mapof.Any{"id": toolsActorURL, "type": "Person", "name": "Alice"}, server.values[0].Object)
		require.Equal(t, []string{"Document", "Document"}, server.collections)
	})

	t.Run("saving twice keeps one copy, the newer", func(t *testing.T) {
		client, _, server := toolsNewClient()

		require.NoError(t, client.Save(toolsCacheable(toolsActor(toolsActorURL))))

		renamed := toolsActor(toolsActorURL)
		renamed["name"] = "Alice II"
		require.NoError(t, client.Save(toolsCacheable(renamed)))

		require.Len(t, server.values, 1)
		require.Equal(t, "Alice II", server.values[0].Object["name"])
	})

	t.Run("a saved document is served from the cache", func(t *testing.T) {
		client, origin, _ := toolsNewClient()

		require.NoError(t, client.Save(toolsCacheable(toolsActor(toolsActorURL))))

		result, err := client.Load(toolsActorURL)
		require.NoError(t, err)
		require.True(t, FromCache(result))
		require.Equal(t, "Alice", result.Name())
		require.Empty(t, origin.calls)
	})

	t.Run("a nil document is not stored, and is not an error", func(t *testing.T) {
		client, _, server := toolsNewClient()

		require.NoError(t, client.Save(streams.NilDocument()))
		require.Empty(t, server.values)
	})

	t.Run("a bare URL is stored as a document with only an id", func(t *testing.T) {
		client, _, server := toolsNewClient()

		require.NoError(t, client.Save(toolsCacheable(toolsActorURL)))

		// The id is stored as hannibal's own string type, not a plain string
		require.Len(t, server.values, 1)
		require.Equal(t, mapof.Any{"id": property.String(toolsActorURL)}, server.values[0].Object)
	})

	t.Run("a document with no Cache-Control header is not stored", func(t *testing.T) {
		client, _, server := toolsNewClient()

		require.NoError(t, client.Save(streams.NewDocument(toolsActor(toolsActorURL))))
		require.Empty(t, server.values)
	})

	t.Run("a document with no Cache-Control header is stored by a Client told to ignore headers", func(t *testing.T) {
		client, _, server := toolsNewClient(WithIgnoreHeaders())

		require.NoError(t, client.Save(streams.NewDocument(toolsActor(toolsActorURL))))

		// With no max-age and no Expires header, the copy lasts a week
		require.Len(t, server.values, 1)
		require.InDelta(t, time.Now().AddDate(0, 0, 7).Unix(), server.values[0].Expires, 5)
		require.Equal(t, server.values[0].Expires, server.values[0].Revalidates)
	})

	t.Run("a no-store header is obeyed", func(t *testing.T) {
		client, _, server := toolsNewClient()

		header := http.Header{}
		header.Set(cacheheader.HeaderCacheControl, "no-store")

		require.NoError(t, client.Save(streams.NewDocument(toolsActor(toolsActorURL), streams.WithHTTPHeader(header))))
		require.Empty(t, server.values)
	})

	t.Run("a no-store header is ignored by a Client told to ignore headers", func(t *testing.T) {
		client, _, server := toolsNewClient(WithIgnoreHeaders())

		header := http.Header{}
		header.Set(cacheheader.HeaderCacheControl, "no-store")

		require.NoError(t, client.Save(streams.NewDocument(toolsActor(toolsActorURL), streams.WithHTTPHeader(header))))
		require.Len(t, server.values, 1)
	})

	t.Run("a failed transaction is returned", func(t *testing.T) {
		client, _, server := toolsNewClient()
		server.transactionErr = derp.Teapot("test", "transaction failed")

		err := client.Save(toolsCacheable(toolsActor(toolsActorURL)))

		require.Error(t, err)
		require.Equal(t, http.StatusTeapot, derp.ErrorCode(err))
		require.Contains(t, derp.Message(err), "Putting document into cache")
	})

	t.Run("a failed duplicate sweep is returned, and nothing is stored", func(t *testing.T) {
		client, _, server := toolsNewClient()
		server.hardDeleteErr = derp.Internal("test", "delete failed")

		require.Error(t, client.Save(toolsCacheable(toolsActor(toolsActorURL))))
		require.Empty(t, server.values)
	})

	t.Run("a failed write is returned", func(t *testing.T) {
		client, _, server := toolsNewClient()
		server.saveErr = derp.Internal("test", "write failed")

		require.Error(t, client.Save(toolsCacheable(toolsActor(toolsActorURL))))
		require.Empty(t, server.values)
	})

	t.Run("a document with a relationship is stored", func(t *testing.T) {
		// CalcParentRelationships does nothing and returns nil, so its error branch cannot be reached
		client, _, server := toolsNewClient()

		document := toolsCacheable(toolsActor(toolsActorURL))
		document.Metadata.RelationType = "Reply"
		document.Metadata.RelationHref = "https://remote.example/notes/1"

		require.NoError(t, client.Save(document))
		require.Len(t, server.values, 1)
		require.Equal(t, "Reply", server.values[0].Metadata.RelationType)
	})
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

// TestClient_save pins the write rules that run before and inside the transaction
func TestClient_save(t *testing.T) {

	// newValue returns a cacheable Value for the Actor
	newValue := func() Value {
		value := NewValue()
		value.Object = mapof.Any{"id": toolsActorURL, "type": "Person"}
		value.HTTPHeader.Set(cacheheader.HeaderCacheControl, "max-age=60, stale-while-revalidate=30")
		return value
	}

	t.Run("the id is filed first, then the lookup key", func(t *testing.T) {
		client, _, server := toolsNewClient()
		value := newValue()

		require.NoError(t, client.save(context.Background(), "https://remote.example/@alice", &value))

		require.Len(t, server.values, 1)
		require.Equal(t, []string{toolsActorURL, "https://remote.example/@alice"}, []string(server.values[0].URLs))
	})

	t.Run("the caller's Value is updated with the computed times", func(t *testing.T) {
		client, _, _ := toolsNewClient()
		value := newValue()

		before := time.Now().Unix()
		require.NoError(t, client.save(context.Background(), toolsActorURL, &value))
		after := time.Now().Unix()

		require.GreaterOrEqual(t, value.Received, before)
		require.LessOrEqual(t, value.Received, after)
		require.Equal(t, value.Received+60, value.Expires)
		require.Equal(t, value.Received+30, value.Revalidates)
		require.GreaterOrEqual(t, value.Published, before)
	})

	t.Run("a key on another host writes nothing and is not an error", func(t *testing.T) {
		client, _, server := toolsNewClient()
		value := newValue()

		require.NoError(t, client.save(context.Background(), "https://evil.example/users/alice", &value))
		require.Empty(t, server.values)
		require.Empty(t, server.collections, "the database is never touched")
	})

	t.Run("an empty key writes nothing", func(t *testing.T) {
		client, _, server := toolsNewClient()
		value := newValue()

		require.NoError(t, client.save(context.Background(), "", &value))
		require.Empty(t, server.values)
	})

	t.Run("a NoStore value writes nothing, even with a failing database", func(t *testing.T) {
		client, _, server := toolsNewClient()
		server.transactionErr = derp.Internal("test", "transaction failed")

		value := newValue()
		value.Metadata.NoStore = true

		require.NoError(t, client.save(context.Background(), toolsActorURL, &value))
		require.Empty(t, server.values)
	})

	t.Run("every older copy that shares a URL is replaced", func(t *testing.T) {
		client, _, server := toolsNewClient()

		byID := newValue()
		require.NoError(t, client.save(context.Background(), toolsActorURL, &byID))

		// A second Value, with a different ValueID, filed under an alias of the same document
		byAlias := newValue()
		require.NoError(t, client.save(context.Background(), "https://remote.example/@alice", &byAlias))

		require.Len(t, server.values, 1)
		require.Equal(t, byAlias.ValueID, server.values[0].ValueID)
	})

	t.Run("a private response is written", func(t *testing.T) {
		client, _, server := toolsNewClient()

		value := newValue()
		value.HTTPHeader.Set(cacheheader.HeaderCacheControl, "private, max-age=60")

		require.NoError(t, client.save(context.Background(), toolsActorURL, &value))
		require.Len(t, server.values, 1)
	})

	// check defines one header that keeps a response out of the cache
	check := func(name string, cacheControl string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			client, _, server := toolsNewClient()

			value := newValue()
			value.HTTPHeader.Set(cacheheader.HeaderCacheControl, cacheControl)

			require.NoError(t, client.save(context.Background(), toolsActorURL, &value))
			require.Empty(t, server.values)
			require.Zero(t, value.Received, "the Value is left untouched")
			require.Equal(t, []string{}, []string(value.URLs))
		})
	}

	check("a no-store response is not written", "no-store, max-age=60")
	check("a no-cache response is not written", "no-cache, max-age=60")
	check("a zero max-age is not written", "max-age=0")
	check("a missing max-age is not written", "public")
	check("an empty header is not written", "")
}

// TestClient_Delete pins each outcome of removing one cached document
func TestClient_Delete(t *testing.T) {

	// seed returns a Client whose cache has the Actor, filed under its id and one alias
	seed := func(t *testing.T) (*Client, *toolsServer) {
		t.Helper()

		client, _, server := toolsNewClient()

		value := NewValue()
		value.Object = mapof.Any{"id": toolsActorURL, "type": "Person"}
		value.HTTPHeader.Set(cacheheader.HeaderCacheControl, "max-age=3600")
		require.NoError(t, client.save(context.Background(), "https://remote.example/@alice", &value))
		require.Len(t, server.values, 1)

		return client, server
	}

	t.Run("a cached document is removed by its id", func(t *testing.T) {
		client, server := seed(t)

		require.NoError(t, client.Delete(toolsActorURL))
		require.Empty(t, server.values)
	})

	t.Run("a cached document is removed by its alias", func(t *testing.T) {
		client, server := seed(t)

		require.NoError(t, client.Delete("https://remote.example/@alice"))
		require.Empty(t, server.values)
	})

	t.Run("an unknown URL is not an error and removes nothing", func(t *testing.T) {
		client, server := seed(t)

		require.NoError(t, client.Delete("https://remote.example/users/bob"))
		require.Len(t, server.values, 1)
	})

	t.Run("the empty URL is not an error and removes nothing", func(t *testing.T) {
		client, server := seed(t)

		require.NoError(t, client.Delete(""))
		require.Len(t, server.values, 1)
	})

	t.Run("only the named document is removed", func(t *testing.T) {
		client, server := seed(t)

		other := NewValue()
		other.Object = mapof.Any{"id": "https://remote.example/users/bob"}
		other.HTTPHeader.Set(cacheheader.HeaderCacheControl, "max-age=3600")
		require.NoError(t, client.save(context.Background(), "https://remote.example/users/bob", &other))

		require.NoError(t, client.Delete(toolsActorURL))

		require.Len(t, server.values, 1)
		require.Equal(t, "https://remote.example/users/bob", server.values[0].Object["id"])
	})

	t.Run("a session error becomes an Internal error that drops the cause", func(t *testing.T) {
		client, server := seed(t)
		server.sessionErr = derp.Teapot("test", "database is down")

		err := client.Delete(toolsActorURL)

		require.Error(t, err)
		require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
		require.Equal(t, "Unable to connect to ActivityStream cache", derp.Message(err))
	})

	t.Run("a read error is returned, and nothing is removed", func(t *testing.T) {
		client, server := seed(t)
		server.loadErr = derp.Internal("test", "read failed")

		require.Error(t, client.Delete(toolsActorURL))
		require.Len(t, server.values, 1)
	})

	t.Run("a delete error is returned", func(t *testing.T) {
		client, server := seed(t)
		server.hardDeleteErr = derp.Internal("test", "delete failed")

		err := client.Delete(toolsActorURL)

		require.Error(t, err)
		require.Contains(t, derp.Message(err), "Deleting")
		require.Len(t, server.values, 1)
	})

	t.Run("a document with a relationship is removed", func(t *testing.T) {
		// CalcParentRelationships does nothing and returns nil, so its error branch cannot be reached
		client, server := seed(t)
		server.values[0].Metadata.RelationType = "Reply"
		server.values[0].Metadata.RelationHref = "https://remote.example/notes/1"

		require.NoError(t, client.Delete(toolsActorURL))
		require.Empty(t, server.values)
	})

	t.Run("a nil session panics", func(t *testing.T) {
		t.Skip("BUG: Delete does not check for a nil session as timeoutSession does (client.go:250)")

		client, server := seed(t)
		server.nilSession = true

		require.Error(t, client.Delete(toolsActorURL))
	})
}

// TestClient_timeoutSession pins the session, the cancel function, and each failure
func TestClient_timeoutSession(t *testing.T) {

	t.Run("a session's context ends when its budget is spent", func(t *testing.T) {
		client, _, _ := toolsNewClient()

		session, cancel, err := client.timeoutSession(20 * time.Millisecond)
		require.NoError(t, err)
		require.NotNil(t, session)
		defer cancel()

		deadline, hasDeadline := session.Context().Deadline()
		require.True(t, hasDeadline)
		require.WithinDuration(t, time.Now().Add(20*time.Millisecond), deadline, 500*time.Millisecond)

		<-session.Context().Done()
		require.ErrorIs(t, session.Context().Err(), context.DeadlineExceeded)
	})

	t.Run("cancel ends the session's context at once", func(t *testing.T) {
		client, _, _ := toolsNewClient()

		session, cancel, err := client.timeoutSession(time.Hour)
		require.NoError(t, err)

		cancel()
		require.ErrorIs(t, session.Context().Err(), context.Canceled)
	})

	t.Run("a zero budget yields a session that is already spent", func(t *testing.T) {
		client, _, _ := toolsNewClient()

		session, cancel, err := client.timeoutSession(0)
		require.NoError(t, err)
		defer cancel()

		require.Error(t, session.Context().Err())
	})

	t.Run("no database is an error with no session and no cancel", func(t *testing.T) {
		client := &Client{}

		session, cancel, err := client.timeoutSession(time.Second)

		require.Error(t, err)
		require.Nil(t, session)
		require.Nil(t, cancel)
		require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
	})

	t.Run("a session error is wrapped", func(t *testing.T) {
		client, _, server := toolsNewClient()
		server.sessionErr = derp.Teapot("test", "database is down")

		session, cancel, err := client.timeoutSession(time.Second)

		require.Nil(t, session)
		require.Nil(t, cancel)
		require.Equal(t, http.StatusTeapot, derp.ErrorCode(err))
	})

	t.Run("a nil session is an Internal error", func(t *testing.T) {
		client, _, server := toolsNewClient()
		server.nilSession = true

		session, cancel, err := client.timeoutSession(time.Second)

		require.Nil(t, session)
		require.Nil(t, cancel)
		require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
	})
}

// TestClient_session pins the three outcomes of opening a session
func TestClient_session(t *testing.T) {

	t.Run("no database is an Internal error", func(t *testing.T) {
		session, err := (&Client{}).session(context.Background())

		require.Nil(t, session)
		require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
		require.Equal(t, "Common Database is not initialized", derp.Message(err))
	})

	t.Run("a session error is wrapped", func(t *testing.T) {
		client, _, server := toolsNewClient()
		server.sessionErr = derp.Teapot("test", "database is down")

		session, err := client.session(context.Background())

		require.Nil(t, session)
		require.Equal(t, http.StatusTeapot, derp.ErrorCode(err))
	})

	t.Run("the session keeps the caller's context", func(t *testing.T) {
		client, _, _ := toolsNewClient()

		type contextKey struct{}
		ctx := context.WithValue(context.Background(), contextKey{}, "marker")

		session, err := client.session(ctx)

		require.NoError(t, err)
		require.Equal(t, "marker", session.Context().Value(contextKey{}))
	})
}

// TestClient_removeDuplicates pins which stored values a list of URLs removes
func TestClient_removeDuplicates(t *testing.T) {

	// seed returns a Client with three stored values, and an open session
	seed := func(t *testing.T) (*Client, *toolsServer, data.Session) {
		t.Helper()

		client, _, server := toolsNewClient()

		for _, urls := range [][]string{{"https://a.example/1", "https://a.example/alias"}, {"https://a.example/2"}, {"https://a.example/3"}} {
			value := NewValue()
			value.URLs = urls
			server.values = append(server.values, value)
		}

		session, err := client.session(context.Background())
		require.NoError(t, err)

		return client, server, session
	}

	// remaining lists the first URL of every value still stored
	remaining := func(server *toolsServer) []string {
		result := make([]string, 0, len(server.values))
		for _, value := range server.values {
			result = append(result, value.URLs.First())
		}
		return result
	}

	t.Run("a value is removed by any of its URLs", func(t *testing.T) {
		client, server, session := seed(t)

		require.NoError(t, client.removeDuplicates(session, primitive.NilObjectID, "https://a.example/alias", "https://a.example/3"))
		require.Equal(t, []string{"https://a.example/2"}, remaining(server))
	})

	t.Run("no URLs remove nothing", func(t *testing.T) {
		client, server, session := seed(t)

		require.NoError(t, client.removeDuplicates(session, primitive.NilObjectID))
		require.Len(t, server.values, 3)
	})

	t.Run("unknown and empty URLs remove nothing", func(t *testing.T) {
		client, server, session := seed(t)

		require.NoError(t, client.removeDuplicates(session, primitive.NilObjectID, "", "https://a.example/missing"))
		require.Len(t, server.values, 3)
	})

	t.Run("a delete error is wrapped", func(t *testing.T) {
		client, server, session := seed(t)
		server.hardDeleteErr = derp.Teapot("test", "delete failed")

		err := client.removeDuplicates(session, primitive.NilObjectID, "https://a.example/1")

		require.Equal(t, http.StatusTeapot, derp.ErrorCode(err))
		require.Len(t, server.values, 3)
	})
}

// TestClient_asCachedDocument pins the two stamps and the metadata of a cache answer
func TestClient_asCachedDocument(t *testing.T) {

	root := toolsNewOrigin()
	client := &Client{rootClient: root}

	value := NewValue()
	value.Object = mapof.Any{"id": toolsActorURL, "type": "Person", "name": "Alice"}
	value.HTTPHeader.Set("Etag", "abc")
	value.Metadata.HashedID = "stored-hash"

	before := time.Now().Add(-time.Second)
	result := client.asCachedDocument(value)

	require.Equal(t, toolsActorURL, result.ID())
	require.Equal(t, "Alice", result.Name())
	require.Equal(t, "true", result.HTTPHeader().Get(HeaderHannibalCache))
	require.Equal(t, "abc", result.HTTPHeader().Get("Etag"))
	require.Equal(t, "stored-hash", result.Metadata.HashedID)
	require.True(t, FromCache(result))
	require.False(t, SeenBefore(result))

	stamped, err := time.Parse(time.RFC3339, result.HTTPHeader().Get(HeaderHannibalCacheDate))
	require.NoError(t, err)
	require.False(t, stamped.Before(before))
	require.False(t, stamped.After(time.Now().Add(time.Second)))

	// The header is a map, so the stamp also lands on the Value the caller passed in
	require.Equal(t, "true", value.HTTPHeader.Get(HeaderHannibalCache))
}

// TestClient_asCachedDocument_NilHeader exposes the panic on a stored row with no header
func TestClient_asCachedDocument_NilHeader(t *testing.T) {
	t.Skip("BUG: asCachedDocument writes to a nil HTTPHeader map (client.go:453)")

	client := &Client{}
	result := client.asCachedDocument(Value{Object: mapof.Any{"id": toolsActorURL}})

	require.True(t, FromCache(result))
}

// TestClient_load pins the lookup by any URL and the wrapped NotFound
func TestClient_load(t *testing.T) {

	client, _, server := toolsNewClient()

	stored := NewValue()
	stored.URLs = []string{toolsActorURL, "https://remote.example/@alice"}
	stored.Object = mapof.Any{"id": toolsActorURL}
	server.values = append(server.values, stored)

	session, err := client.session(context.Background())
	require.NoError(t, err)

	t.Run("a value is found by its first URL", func(t *testing.T) {
		value := NewValue()
		require.NoError(t, client.loadForActor(session, toolsActorURL, &value))
		require.Equal(t, stored.ValueID, value.ValueID)
	})

	t.Run("a value is found by a later URL", func(t *testing.T) {
		value := NewValue()
		require.NoError(t, client.loadForActor(session, "https://remote.example/@alice", &value))
		require.Equal(t, stored.ValueID, value.ValueID)
	})

	t.Run("a missing URL is a NotFound, and the target is untouched", func(t *testing.T) {
		value := NewValue()
		untouched := value.ValueID

		err := client.loadForActor(session, "https://remote.example/missing", &value)

		require.True(t, derp.IsNotFound(err))
		require.Equal(t, untouched, value.ValueID)
	})

	t.Run("URLs are matched whole and case sensitively", func(t *testing.T) {
		value := NewValue()
		require.True(t, derp.IsNotFound(client.loadForActor(session, "https://remote.example/users/ALICE", &value)))
		require.True(t, derp.IsNotFound(client.loadForActor(session, toolsActorURL+"/", &value)))
		require.True(t, derp.IsNotFound(client.loadForActor(session, "", &value)))
	})

	t.Run("the Document collection is the one read", func(t *testing.T) {
		server.collections = nil

		value := NewValue()
		require.NoError(t, client.loadForActor(session, toolsActorURL, &value))
		require.Equal(t, []string{"Document"}, server.collections)
	})
}

// TestClient_Load_FailureMemoEdges pins the memo rules that the existing tests leave out
func TestClient_Load_FailureMemoEdges(t *testing.T) {

	t.Run("a remembered failure answers BadGateway and names the URL", func(t *testing.T) {
		memo := NewFailureMemo(time.Minute)
		client, origin, _ := toolsNewClient(WithFailureMemo(memo))
		memo.remember(toolsActorURL)

		result, err := client.Load(toolsActorURL)

		require.Equal(t, http.StatusBadGateway, derp.ErrorCode(err))
		require.True(t, result.IsNil())
		require.Empty(t, origin.calls)
	})

	t.Run("a cached copy is served even while its URL is remembered as failed", func(t *testing.T) {
		memo := NewFailureMemo(time.Minute)
		client, origin, _ := toolsNewClient(WithFailureMemo(memo))
		origin.documents[toolsActorURL] = toolsActor(toolsActorURL)

		_, err := client.Load(toolsActorURL)
		require.NoError(t, err)

		memo.remember(toolsActorURL)

		result, err := client.Load(toolsActorURL)
		require.NoError(t, err)
		require.True(t, FromCache(result))
	})

	t.Run("a success forgets the failure", func(t *testing.T) {
		memo := NewFailureMemo(time.Minute)
		client, origin, _ := toolsNewClient(WithFailureMemo(memo))
		origin.documents[toolsActorURL] = toolsActor(toolsActorURL)
		memo.remember(toolsActorURL)

		_, err := client.Load(toolsActorURL, WithWriteOnly(), WithMinAge(0))

		require.NoError(t, err)
		require.False(t, memo.failedRecently(toolsActorURL))
	})

	t.Run("a network error with no code is remembered", func(t *testing.T) {
		memo := NewFailureMemo(time.Minute)
		client, origin, _ := toolsNewClient(WithFailureMemo(memo))
		origin.errors[toolsActorURL] = derp.Internal("test", "no connection", derp.WithCode(0))

		_, err := client.Load(toolsActorURL)

		require.Error(t, err)
		require.True(t, memo.failedRecently(toolsActorURL))
	})

	t.Run("a memo is shared by every Client that is given it", func(t *testing.T) {
		memo := NewFailureMemo(time.Minute)
		first, firstOrigin, _ := toolsNewClient(WithFailureMemo(memo))
		second, secondOrigin, _ := toolsNewClient(WithFailureMemo(memo))
		firstOrigin.errors[toolsActorURL] = derp.Internal("test", "origin failed")
		secondOrigin.documents[toolsActorURL] = toolsActor(toolsActorURL)

		_, err := first.Load(toolsActorURL)
		require.Error(t, err)

		_, err = second.Load(toolsActorURL)
		require.Equal(t, http.StatusBadGateway, derp.ErrorCode(err))
		require.Empty(t, secondOrigin.calls)
	})
}

// FuzzClient_Load loads a fuzzed key that resolves to a fuzzed id, and checks the cache's host rule
func FuzzClient_Load(f *testing.F) {

	f.Add("https://remote.example/users/alice", "https://remote.example/users/alice", "max-age=3600")
	f.Add("@alice@remote.example", "https://remote.example/users/alice", "")
	f.Add("https://evil.example/users/alice", "https://remote.example/users/alice", "max-age=3600")
	f.Add("https://remote.example/a", "", "no-store")
	f.Add("", "https://remote.example/a", "private")
	f.Add("https://REMOTE.example:443/a", "https://remote.example/b", "max-age=0, stale-while-revalidate=99999999999999999999")
	f.Add("\xff\x00", "urn:uuid:1", "max-age=-1")
	f.Add("https://remote.example/a#frag", "https://remote.example/a", "max-age=1")

	f.Fuzz(func(t *testing.T, key string, documentID string, cacheControl string) {

		client, origin, server := toolsNewClient()
		origin.cacheControl = cacheControl
		origin.documents[key] = map[string]any{"id": documentID, "type": "Note"}

		first, err := client.Load(key)

		require.NoError(t, err)
		require.False(t, FromCache(first), "the first load cannot be a cache hit")
		require.False(t, SeenBefore(first))
		require.LessOrEqual(t, len(server.values), 1)

		// RULE: Whatever is stored was vouched for by the host of its own id
		for _, value := range server.values {
			require.False(t, uri.NotSameHost(key, documentID), "key %q stored a document with id %q", key, documentID)
			require.Contains(t, []string(value.URLs), documentID)
			require.NotContains(t, []string(value.URLs), "")
		}

		// A second load never fails, and is a cache hit only when something was stored
		second, err := client.Load(key)

		require.NoError(t, err)

		if FromCache(second) {
			require.NotEmpty(t, server.values)
			require.Len(t, origin.calls, 1)
		}

		// Removing the key leaves nothing that answers to it
		require.NoError(t, client.Delete(key))

		if key != "" {
			require.Empty(t, cachedURLs(t, client, key))
		}
	})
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
