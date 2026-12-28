package model

import (
	"strings"
	"testing"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
)

// TestRuleMatchKey_Actor pins ACTOR normalization: the host is lower-cased (so case cannot alias
// past a block) while the path is preserved (some servers route case-sensitive paths).
func TestRuleMatchKey_Actor(t *testing.T) {
	require.Equal(t, "ACTOR:https://example.com/@bob", RuleMatchKey(RuleTypeActor, "https://example.com/@bob"))
	require.Equal(t, "ACTOR:https://example.com/@Bob", RuleMatchKey(RuleTypeActor, "https://Example.COM/@Bob"))
}

// TestRuleMatchKey_Domain pins DOMAIN normalization: lower-cased, port/scheme stripped, and
// Unicode converted to Punycode so an IDN rule matches the ASCII wire host.
func TestRuleMatchKey_Domain(t *testing.T) {
	require.Equal(t, "DOMAIN:evil.com", RuleMatchKey(RuleTypeDomain, "evil.com"))
	require.Equal(t, "DOMAIN:evil.com", RuleMatchKey(RuleTypeDomain, "https://Evil.COM:443/path"))
	require.Equal(t, "DOMAIN:xn--caf-dma.com", RuleMatchKey(RuleTypeDomain, "café.com"))
}

// TestRuleMatchKey_Tag pins TAG normalization: `#` is stripped and the value is tokenized, so
// "#UsPol", "uspol", and "us pol" all key alike.
func TestRuleMatchKey_Tag(t *testing.T) {
	require.Equal(t, "TAG:uspol", RuleMatchKey(RuleTypeTag, "#UsPol"))
	require.Equal(t, "TAG:uspol", RuleMatchKey(RuleTypeTag, "uspol"))
}

// TestRuleMatchKey_Empty confirms an unknown Type or an empty Trigger yields the empty key, which
// matches nothing -- a rule never silently degrades to matching everything.
func TestRuleMatchKey_Empty(t *testing.T) {
	require.Equal(t, "", RuleMatchKey("SOMETHING-NEW", "value"))
	require.Equal(t, "", RuleMatchKey(RuleTypeTag, ""))
	require.Equal(t, "", RuleMatchKey(RuleTypeDomain, ""))
}

// TestActorMatchKeys pins the wire gate's key set: the ACTOR key plus a DOMAIN key for every host
// suffix, and NO tag keys (the gate blocks by who, never by content). A blocked actor rule and a
// blocked domain rule must both be reachable from these keys.
func TestActorMatchKeys(t *testing.T) {
	keys := ActorMatchKeys("https://sub.example.com/@bob")

	require.Contains(t, keys, "ACTOR:https://sub.example.com/@bob")
	require.Contains(t, keys, "DOMAIN:sub.example.com")
	require.Contains(t, keys, "DOMAIN:example.com")
	require.Contains(t, keys, "DOMAIN:com")

	// No TAG keys ever come from the actor gate.
	for _, key := range keys {
		require.False(t, strings.HasPrefix(key, "TAG:"), key)
	}

	// The suffix boundary holds: notevil.com is not a suffix of evil.com.
	require.NotContains(t, ActorMatchKeys("https://notevil.com/@x"), "DOMAIN:evil.com")

	// An empty actor contributes nothing.
	require.Empty(t, ActorMatchKeys(""))
}

// TestActorMatchKeys_HostCase confirms the host is lower-cased on both the ACTOR and DOMAIN keys, so
// a mixed-case delivering actor cannot alias past a block.
func TestActorMatchKeys_HostCase(t *testing.T) {
	keys := ActorMatchKeys("https://Example.COM/@Bob")
	require.Contains(t, keys, "ACTOR:https://example.com/@Bob")
	require.Contains(t, keys, "DOMAIN:example.com")
}

// TestDomainMatchKeys pins the keyId-host key set: DOMAIN keys only, one per suffix, Punycode'd. This
// is what extends a DOMAIN block to the delivering server named in a signature's keyId.
func TestDomainMatchKeys(t *testing.T) {
	keys := DomainMatchKeys("https://relay.example.com/actor#main-key")
	require.Contains(t, keys, "DOMAIN:relay.example.com")
	require.Contains(t, keys, "DOMAIN:example.com")
	require.Empty(t, DomainMatchKeys(""))
}

// TestDocumentMatchKeys_Actor confirms an actor contributes its own ACTOR key plus a DOMAIN key for
// every suffix of its host -- which is how a DOMAIN block reaches an actor on a subdomain.
func TestDocumentMatchKeys_Actor(t *testing.T) {

	document := streams.NewDocument(mapof.Any{
		vocab.PropertyActor: "https://mastodon.social/@alice",
	})

	keys := DocumentMatchKeys(document)

	require.Contains(t, keys, "ACTOR:https://mastodon.social/@alice")
	require.Contains(t, keys, "DOMAIN:mastodon.social")
	require.Contains(t, keys, "DOMAIN:social")
}

// TestDocumentMatchKeys_AttributedTo confirms an Object's author (`attributedTo`) contributes ACTOR
// and DOMAIN keys just like an Activity's `actor` -- Objects name their author with attributedTo, so
// an ACTOR/DOMAIN rule must reach a document that carries no `actor` property at all.
func TestDocumentMatchKeys_AttributedTo(t *testing.T) {

	// A bare-string attributedTo (the common wire form)
	document := streams.NewDocument(mapof.Any{
		vocab.PropertyAttributedTo: "https://mastodon.social/@alice",
	})

	keys := DocumentMatchKeys(document)

	require.Contains(t, keys, "ACTOR:https://mastodon.social/@alice")
	require.Contains(t, keys, "DOMAIN:mastodon.social")

	// An object-valued attributedTo keys off its `id`
	document = streams.NewDocument(mapof.Any{
		vocab.PropertyAttributedTo: mapof.Any{vocab.PropertyID: "https://mastodon.social/@bob"},
	})

	require.Contains(t, DocumentMatchKeys(document), "ACTOR:https://mastodon.social/@bob")
}

// TestDocumentMatchKeys_ActorAndAuthor confirms a document carrying BOTH identities keys them both --
// and that a self-attributed document (actor == attributedTo) does not duplicate its keys.
func TestDocumentMatchKeys_ActorAndAuthor(t *testing.T) {

	// Distinct identities: both are keyed.
	document := streams.NewDocument(mapof.Any{
		vocab.PropertyActor:        "https://relay.example/@booster",
		vocab.PropertyAttributedTo: "https://origin.example/@author",
	})

	keys := DocumentMatchKeys(document)

	require.Contains(t, keys, "ACTOR:https://relay.example/@booster")
	require.Contains(t, keys, "ACTOR:https://origin.example/@author")

	// Identical identities: keyed exactly once.
	document = streams.NewDocument(mapof.Any{
		vocab.PropertyActor:        "https://origin.example/@author",
		vocab.PropertyAttributedTo: "https://origin.example/@author",
	})

	actorKeyCount := 0
	for _, key := range DocumentMatchKeys(document) {
		if key == "ACTOR:https://origin.example/@author" {
			actorKeyCount++
		}
	}

	require.Equal(t, 1, actorKeyCount)
}

// TestDocumentMatchKeys_HashtagsOnly confirms Hashtags produce TAG keys while Mentions do not --
// the guard that keeps a TAG rule for "alice" from matching a post that mentions @alice.
func TestDocumentMatchKeys_HashtagsOnly(t *testing.T) {

	document := streams.NewDocument(mapof.Any{
		vocab.PropertyActor: "https://example.com/@bob",
		vocab.PropertyTag: []any{
			mapof.Any{vocab.PropertyType: vocab.LinkTypeHashtag, vocab.PropertyName: "#uspol"},
			mapof.Any{vocab.PropertyType: vocab.LinkTypeMention, vocab.PropertyName: "alice"},
		},
	})

	keys := DocumentMatchKeys(document)

	require.Contains(t, keys, "TAG:uspol")
	require.NotContains(t, keys, "TAG:alice")
}

// TestDocumentMatchKeys_HashtagAfterMention confirms that every Hashtag is keyed, not only one
// that happens to be the document's first tag.
func TestDocumentMatchKeys_HashtagAfterMention(t *testing.T) {

	document := streams.NewDocument(mapof.Any{
		vocab.PropertyActor: "https://example.com/@bob",
		vocab.PropertyTag: []any{
			mapof.Any{vocab.PropertyType: vocab.LinkTypeMention, vocab.PropertyName: "alice"},
			mapof.Any{vocab.PropertyType: vocab.LinkTypeHashtag, vocab.PropertyName: "#uspol"},
			mapof.Any{vocab.PropertyType: vocab.LinkTypeHashtag, vocab.PropertyName: "#news"},
		},
	})

	keys := DocumentMatchKeys(document)

	require.Contains(t, keys, "TAG:uspol")
	require.Contains(t, keys, "TAG:news")
	require.NotContains(t, keys, "TAG:alice")
}

// TestDocumentMatchKeys_TagsLoadNothing confirms that reading a document's tags fetches nothing,
// whether a tag names a "next" document or is itself a bare URL.
func TestDocumentMatchKeys_TagsLoadNothing(t *testing.T) {

	client := &refusingClient{}

	document := streams.NewDocument(mapof.Any{
		vocab.PropertyActor: "https://example.com/@bob",
		vocab.PropertyTag: []any{
			mapof.Any{
				vocab.PropertyType: vocab.LinkTypeHashtag,
				vocab.PropertyName: "#uspol",
				vocab.PropertyNext: "https://example.com/loop",
			},
			"https://example.com/tag-by-reference",
			mapof.Any{vocab.PropertyType: vocab.LinkTypeHashtag, vocab.PropertyName: "#news"},
		},
	}, streams.WithClient(client))

	keys := DocumentMatchKeys(document)

	require.Zero(t, client.loads, "a tag was fetched")
	require.Contains(t, keys, "TAG:uspol")
	require.Contains(t, keys, "TAG:news")
}

// TestMatchKey_RoundTrip is the important test: for each type, a Rule's key must appear among the
// keys of a document it should match, across exactly the variations that fail silently -- host case
// (ACTOR), subdomain and IDN (DOMAIN), and the `#` prefix (TAG). If the two producers ever disagree,
// a block quietly stops blocking, and this is what catches it.
func TestMatchKey_RoundTrip(t *testing.T) {

	// ACTOR: a mixed-case rule trigger matches a lower-case wire actor.
	{
		document := streams.NewDocument(mapof.Any{vocab.PropertyActor: "https://example.com/@bob"})
		require.Contains(t, DocumentMatchKeys(document), RuleMatchKey(RuleTypeActor, "https://Example.com/@bob"))
	}

	// DOMAIN: a rule on the registrable domain matches an actor on a subdomain...
	{
		document := streams.NewDocument(mapof.Any{vocab.PropertyActor: "https://sub.evil.com/@spammer"})
		require.Contains(t, DocumentMatchKeys(document), RuleMatchKey(RuleTypeDomain, "evil.com"))
	}

	// ...but NOT a look-alike domain that merely ends in the same string.
	{
		document := streams.NewDocument(mapof.Any{vocab.PropertyActor: "https://notevil.com/@innocent"})
		require.NotContains(t, DocumentMatchKeys(document), RuleMatchKey(RuleTypeDomain, "evil.com"))
	}

	// DOMAIN (IDN): a Unicode rule matches the Punycode wire host.
	{
		document := streams.NewDocument(mapof.Any{vocab.PropertyActor: "https://xn--caf-dma.com/@x"})
		require.Contains(t, DocumentMatchKeys(document), RuleMatchKey(RuleTypeDomain, "café.com"))
	}

	// TAG: a bare rule trigger matches a `#`-prefixed wire hashtag.
	{
		document := streams.NewDocument(mapof.Any{
			vocab.PropertyActor: "https://example.com/@bob",
			vocab.PropertyTag:   mapof.Any{vocab.PropertyType: vocab.LinkTypeHashtag, vocab.PropertyName: "#uspol"},
		})
		require.Contains(t, DocumentMatchKeys(document), RuleMatchKey(RuleTypeTag, "uspol"))
	}
}

// TestDocumentMatchKeys_LaterHashtags confirms every Hashtag is keyed, not only the first one
func TestDocumentMatchKeys_LaterHashtags(t *testing.T) {

	document := streams.NewDocument(mapof.Any{
		vocab.PropertyActor: "https://example.com/@bob",
		vocab.PropertyTag: []any{
			mapof.Any{vocab.PropertyType: vocab.LinkTypeHashtag, vocab.PropertyName: "#cats"},
			mapof.Any{vocab.PropertyType: vocab.LinkTypeMention, vocab.PropertyName: "alice"},
			mapof.Any{vocab.PropertyType: vocab.LinkTypeHashtag, vocab.PropertyName: "#uspol"},
		},
	})

	keys := DocumentMatchKeys(document)

	require.Contains(t, keys, "TAG:cats")
	require.Contains(t, keys, "TAG:uspol")
}

/******************************************
 * Helpers
 ******************************************/

// refusingClient is a streams.Client that counts each Load and refuses it
type refusingClient struct {
	loads int
}

// SetRootClient does nothing, because this client wraps no other
func (client *refusingClient) SetRootClient(streams.Client) {}

// Load counts the attempt, then refuses it
func (client *refusingClient) Load(url string, _ ...any) (streams.Document, error) {
	client.loads++
	return streams.NilDocument(), derp.Internal("model.refusingClient.Load", "Loading is not allowed in this test", url)
}

// Save does nothing, because nothing in these tests writes to a cache
func (client *refusingClient) Save(streams.Document) error {
	return nil
}

// Delete does nothing, because nothing in these tests writes to a cache
func (client *refusingClient) Delete(string) error {
	return nil
}

// TestHashtagMatchKeys confirms TAG keys normalize through ToToken, the same as a TAG Rule's key,
// and that a name that normalizes to nothing contributes no key.
func TestHashtagMatchKeys(t *testing.T) {

	keys := HashtagMatchKeys([]string{"#QATest", "uspol", "#", ""})

	require.Equal(t, []string{"TAG:qatest", "TAG:uspol"}, keys)
	require.Contains(t, keys, RuleMatchKey(RuleTypeTag, "#qatest"))
}

// TestActivityMatchKeys_Create confirms a Create is judged by its sender and by the hashtags and
// author of the object it carries.
func TestActivityMatchKeys_Create(t *testing.T) {

	activity := streams.NewDocument(mapof.Any{
		vocab.PropertyType:  vocab.ActivityTypeCreate,
		vocab.PropertyActor: "https://sender.example.com/@bob",
		vocab.PropertyObject: mapof.Any{
			vocab.PropertyType:         vocab.ObjectTypeNote,
			vocab.PropertyAttributedTo: "https://author.example.com/@carol",
			vocab.PropertyTag: []any{
				mapof.Any{vocab.PropertyType: vocab.LinkTypeHashtag, vocab.PropertyName: "#qatest"},
				mapof.Any{vocab.PropertyType: vocab.LinkTypeMention, vocab.PropertyName: "alice"},
				"https://example.com/tag-by-reference",
			},
		},
	})

	keys := ActivityMatchKeys(activity)

	require.Contains(t, keys, "ACTOR:https://sender.example.com/@bob")
	require.Contains(t, keys, "ACTOR:https://author.example.com/@carol")
	require.Contains(t, keys, "TAG:qatest")
	require.NotContains(t, keys, "TAG:alice")
}

// TestActivityMatchKeys_AnnounceOfCreate confirms an Announce wrapping a Create (as Lemmy sends)
// reaches the hashtags of the innermost object.
func TestActivityMatchKeys_AnnounceOfCreate(t *testing.T) {

	activity := streams.NewDocument(mapof.Any{
		vocab.PropertyType:  vocab.ActivityTypeAnnounce,
		vocab.PropertyActor: "https://group.example.com/c/news",
		vocab.PropertyObject: mapof.Any{
			vocab.PropertyType:  vocab.ActivityTypeCreate,
			vocab.PropertyActor: "https://author.example.com/@carol",
			vocab.PropertyObject: mapof.Any{
				vocab.PropertyType:         vocab.ObjectTypePage,
				vocab.PropertyAttributedTo: "https://author.example.com/@carol",
				vocab.PropertyTag:          mapof.Any{vocab.PropertyType: vocab.LinkTypeHashtag, vocab.PropertyName: "#qatest"},
			},
		},
	})

	keys := ActivityMatchKeys(activity)

	require.Contains(t, keys, "ACTOR:https://group.example.com/c/news")
	require.Contains(t, keys, "ACTOR:https://author.example.com/@carol")
	require.Contains(t, keys, "TAG:qatest")
}

// TestActivityMatchKeys_BareObjectLoadsNothing confirms an activity whose object is a bare URL is
// judged by its sender alone, and nothing is fetched to find more.
func TestActivityMatchKeys_BareObjectLoadsNothing(t *testing.T) {

	client := &refusingClient{}

	activity := streams.NewDocument(mapof.Any{
		vocab.PropertyType:   vocab.ActivityTypeAnnounce,
		vocab.PropertyActor:  "https://sender.example.com/@bob",
		vocab.PropertyObject: "https://author.example.com/notes/1",
	}, streams.WithClient(client))

	keys := ActivityMatchKeys(activity)

	require.Zero(t, client.loads, "the object was fetched")
	require.Equal(t, ActorMatchKeys("https://sender.example.com/@bob"), keys)
}
