package service

import (
	"crypto/rsa"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/id"
	"github.com/EmissarySocial/emissary/tools/set"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/geo"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/schema"
	"github.com/benpate/rosetta/sliceof"
	"github.com/benpate/rosetta/translate"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestStream_RefusesReply pins the check the inbox makes before a reply is notified or recorded: a local,
// public Stream with closed replies refuses every reply, and a remote or private parent refuses nothing.
func TestStream_RefusesReply(t *testing.T) {

	const host = "https://local.example"
	const author = host + "/@author"

	// The in-memory mock cannot find a Stream by token or ID, so this runs against the local replica set
	_, session := newReplicaSetSession(t)

	locator := NewLocator()
	locator.host = host
	service := NewStream()
	service.host = host
	service.locatorService = &locator

	// saveParent stores a Stream with the provided token, policy, and audience, and returns its URL
	saveParent := func(token string, policy string, audience model.Permissions) string {
		parent := model.NewStream()
		parent.Token.Set(token)
		parent.ReplyPolicy = policy
		parent.DefaultAllow = audience
		parent.AttributedTo = model.PersonLink{ProfileURL: author}
		require.NoError(t, session.Collection("Stream").Save(&parent, "test"))
		return host + "/" + token
	}

	public := model.Permissions{model.MagicGroupIDAnonymous}
	private := model.Permissions{model.MagicGroupIDAuthenticated}

	closed := saveParent("closed", model.ReplyPolicyNobody, public)
	open := saveParent("open", model.ReplyPolicyEveryone, public)
	closedPrivate := saveParent("closed-private", model.ReplyPolicyNobody, private)

	testCases := []struct {
		name      string
		inReplyTo string
		expected  bool
	}{
		{"closed", closed, true},
		{"open", open, false},
		{"private", closedPrivate, false},
		{"remote parent", "https://remote.example/notes/1", false},
		{"missing local parent", host + "/missing", false},
		{"not a reply", "", false},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			refused, err := service.RefusesReply(session, testCase.inReplyTo)
			require.NoError(t, err)
			require.Equal(t, testCase.expected, refused)
		})
	}
}

/******************************************
 * Against a real MongoDB
 ******************************************/

// svcaStreamTest contains a Stream service wired for replies, responses, and actor keys, and the author of its Streams
type svcaStreamTest struct {
	outboxSyncTest
	session svcaSession
}

// newSvcaStreamTest returns the outbox test service with the collection, key, and follower services added
func newSvcaStreamTest(t *testing.T) svcaStreamTest {

	t.Helper()

	base := newOutboxSyncTest(t)
	const host = "https://example.test"

	// Deleting a CollectionItem reaches back up to its Collection and its Stream
	collectionItemService := &CollectionItem{}
	collectionService := &Collection{locatorService: base.service.locatorService, collectionItemService: collectionItemService, host: host}
	collectionItemService.collectionService = collectionService
	collectionItemService.streamService = base.service

	base.service.collectionService = collectionService
	base.service.collectionItemService = collectionItemService
	base.service.keyService = &EncryptionKey{masterKey: ed25519TestMasterKey}
	base.service.followerService = &Follower{}

	return svcaStreamTest{outboxSyncTest: base, session: svcaWrap(base.session)}
}

// saved stores a public Stream by the test's author, and returns it as it was stored
func (test svcaStreamTest) saved(t *testing.T, mutate func(*model.Stream)) model.Stream {

	t.Helper()

	stream := test.newPublicStream("default")

	if mutate != nil {
		mutate(&stream)
	}

	require.NoError(t, test.service.SaveWithoutOutbox(test.session, &stream, "test setup"))
	return stream
}

// reload returns the Stream as it is stored now
func (test svcaStreamTest) reload(t *testing.T, stream model.Stream) model.Stream {
	t.Helper()
	return storedStream(t, test.service, test.session, stream.StreamID)
}

// itemURIs returns the URIs in a Stream's collection of the given type, in no fixed order
func (test svcaStreamTest) itemURIs(t *testing.T, stream model.Stream, collectionType string) []string {

	t.Helper()

	items := make([]model.CollectionItem, 0)
	criteria := exp.Equal("parentId", stream.StreamID).AndEqual("collectionType", collectionType).AndEqual("deleteDate", 0)
	require.NoError(t, test.session.Collection("CollectionItem").Query(&items, criteria))

	result := make([]string, 0, len(items))

	for _, item := range items {
		result = append(result, item.URI)
	}

	return result
}

// TestStream_JSONLD verifies each property of the object that a Stream publishes
func TestStream_JSONLD(t *testing.T) {

	const host = "https://example.test"
	session := svcaMongo(t)

	rules, err := translate.NewFromMap(
		map[string]any{"path": "label", "target": "summary"},
		map[string]any{"value": "fixed", "target": "name"},
	)
	require.NoError(t, err)

	broken, err := translate.NewFromMap(
		map[string]any{"value": "kept", "target": "name"},
		map[string]any{"value": "x", "target": "url.href"},
		map[string]any{"value": "never written", "target": "summary"},
	)
	require.NoError(t, err)

	// newTemplate returns a Stream Template with the given social role and rules
	newTemplate := func(templateID string, socialRole string, socialRules translate.Pipeline) model.Template {
		template := model.NewTemplate(templateID, nil)
		template.SocialRole = socialRole
		template.SocialRules = socialRules
		template.TagURL = "/tags"
		template.Schema = schema.New(template.BaseSchema())
		return template
	}

	// An album sells the files in its "paid" category
	album := newTemplate("album", vocab.ObjectTypeAudio, nil)
	album.AccessRoles = mapof.Object[model.Role]{"paid": {RoleID: "paid", IsPrivileged: true}}

	templates := set.Map[model.Template]{}
	for _, template := range []model.Template{
		album,
		newTemplate("note", vocab.ObjectTypeNote, nil),
		newTemplate("mapped", vocab.ObjectTypeArticle, rules),
		newTemplate("broken", vocab.ObjectTypeArticle, broken),
		newTemplate("audio", vocab.ObjectTypeAudio, nil),
	} {
		templates[template.TemplateID] = template
	}

	service := &Stream{
		host:              host,
		templateService:   &Template{templates: templates},
		attachmentService: &Attachment{},
		locatorService:    &Locator{host: host},
	}

	authorID := primitive.NewObjectID()

	// newStream returns an unsaved public Stream on the named Template
	newStream := func(templateID string) model.Stream {
		stream := model.NewStream()
		stream.TemplateID = templateID
		stream.URL = host + "/" + stream.StreamID.Hex()
		stream.SocialRole = "Page"
		stream.DefaultAllow = model.Permissions{model.MagicGroupIDAnonymous}
		stream.AttributedTo = model.PersonLink{UserID: authorID, ProfileURL: host + "/@" + authorID.Hex()}
		return stream
	}

	// attach stores one attachment on a Stream
	attach := func(stream model.Stream, category string, label string, rank int) model.Attachment {
		attachment := model.NewAttachment(model.AttachmentObjectTypeStream, stream.StreamID)
		attachment.Category = category
		attachment.Label = label
		attachment.Rank = rank
		attachment.Original = label + ".mp3"
		attachment.URL = host + "/" + stream.StreamID.Hex() + "/attachments/" + attachment.AttachmentID.Hex()
		require.NoError(t, session.Collection("Attachment").Save(&attachment, "test setup"))
		return attachment
	}

	t.Run("a bare Stream publishes only what it has", func(t *testing.T) {
		stream := newStream("note")
		result := service.JSONLD(session, &stream)

		require.Equal(t, sliceof.Any{vocab.ContextTypeActivityStreams, vocab.ContextTypeSecurity, vocab.ContextTypeToot, vocab.ContextTypeGoToSocial}, result[vocab.AtContext])
		require.Equal(t, stream.ActivityPubURL(), result[vocab.PropertyID])
		require.Equal(t, vocab.ObjectTypeNote, result[vocab.PropertyType], "the Template's social role replaces the Stream's")
		require.Equal(t, stream.URL, result[vocab.PropertyURL])
		require.Equal(t, stream.ActivityPubRepliesURL(), result[vocab.PropertyReplies])
		require.Equal(t, stream.AttributedTo.ProfileURL, result[vocab.PropertyAttributedTo])
		require.Equal(t, []string{vocab.NamespaceActivityStreamsPublic}, result[vocab.PropertyTo])
		require.Equal(t, []string{host + "/@" + authorID.Hex() + "/pub/followers"}, result[vocab.PropertyCC])
		require.Equal(t, []mapof.Any{}, result[vocab.PropertyAttachment], "an empty list is published, not left out")
		require.Equal(t, stream.InteractionPolicyJSONLD(), result[vocab.PropertyInteractionPolicy])

		for _, absent := range []string{vocab.PropertyPublished, vocab.PropertyUpdated, vocab.PropertyName, vocab.PropertySummary, vocab.PropertyContent, vocab.PropertyContext, vocab.PropertyInReplyTo, vocab.PropertyTag, vocab.PropertyLocation} {
			require.NotContains(t, result, absent)
		}
	})

	t.Run("every optional property is published when it is set", func(t *testing.T) {
		stream := newStream("note")
		stream.PublishDate = 1700000000
		stream.EditDate = 1700003600
		stream.Label = "A Label"
		stream.Summary = "A summary that is never published"
		stream.Content.HTML = "<p>Body</p>"
		stream.Context = host + "/contexts/1"
		stream.InReplyTo = "https://remote.example/notes/1"
		stream.Location = geo.Address{Name: "Cyberdyne", Latitude: 34.05, Longitude: -118.24}
		stream.Tags = []model.Tag{
			{Type: vocab.LinkTypeHashtag, Name: "Food2024"},
			{Type: vocab.LinkTypeMention, Name: "bob@remote.example", Href: "https://remote.example/@bob"},
			{Type: vocab.LinkTypeMention, Name: "typo@nowhere.example"},
			{Type: vocab.LinkTypeMention, Name: "gone@nowhere.example", Href: model.TagHrefUnresolvable},
			{Type: "Emoji", Name: "blobcat"},
		}

		result := service.JSONLD(session, &stream)

		require.Equal(t, "2023-11-14T22:13:20Z", result[vocab.PropertyPublished])
		require.Equal(t, "2023-11-14T23:13:20Z", result[vocab.PropertyUpdated])
		require.Equal(t, "A Label", result[vocab.PropertyName])
		require.NotContains(t, result, vocab.PropertySummary, "Mastodon reads a summary as a content warning")
		require.Equal(t, "<p>Body</p>", result[vocab.PropertyContent])
		require.Equal(t, host+"/contexts/1", result[vocab.PropertyContext])
		require.Equal(t, "https://remote.example/notes/1", result[vocab.PropertyInReplyTo])
		require.Equal(t, stream.Location.JSONLD(), result[vocab.PropertyLocation])

		// Only the hashtag and the resolved mention are published, and the mention is also addressed
		require.Equal(t, []mapof.String{
			{vocab.PropertyType: vocab.LinkTypeHashtag, vocab.PropertyName: "#Food2024", vocab.PropertyHref: host + "/tags%23Food2024"},
			{vocab.PropertyType: vocab.LinkTypeMention, vocab.PropertyName: "@bob@remote.example", vocab.PropertyHref: "https://remote.example/@bob"},
		}, result[vocab.PropertyTag])
		require.Contains(t, result[vocab.PropertyCC], "https://remote.example/@bob")
	})

	t.Run("a file that only buyers may read is not published", func(t *testing.T) {
		stream := newStream("album")
		cover := attach(stream, "cover", "Cover", 1)
		attach(stream, "paid", "Bonus Track", 2)

		result := service.JSONLD(session, &stream)
		require.Equal(t, []mapof.Any{cover.JSONLD()}, result[vocab.PropertyAttachment])
	})

	t.Run("a shared web page is published as a Link after the files", func(t *testing.T) {
		stream := newStream("note")
		stream.SharedURL = "https://blog.example/articles/1"
		file := attach(stream, "cover", "Cover", 1)

		result := service.JSONLD(session, &stream)
		require.Equal(t, []mapof.Any{file.JSONLD(), stream.SharedLinkJSONLD()}, result[vocab.PropertyAttachment])
		require.NotContains(t, result, vocab.PropertyInReplyTo, "a share is not a reply")
	})

	t.Run("a Stream that only signed-in visitors may view is addressed to no one", func(t *testing.T) {
		stream := newStream("note")
		stream.DefaultAllow = model.Permissions{model.MagicGroupIDAuthenticated}
		stream.AttributedTo = model.PersonLink{}

		result := service.JSONLD(session, &stream)
		require.NotContains(t, result, vocab.PropertyTo)
		require.NotContains(t, result, vocab.PropertyCC)
		require.NotContains(t, result, vocab.PropertyAttributedTo)
	})

	t.Run("a Template that does not load is reported, and the Stream keeps its own role", func(t *testing.T) {
		stream := newStream("missing-template")
		stream.Tags = []model.Tag{{Type: vocab.LinkTypeHashtag, Name: "Food2024"}}

		result := service.JSONLD(session, &stream)
		require.Equal(t, "Page", result[vocab.PropertyType])
		require.Equal(t, []mapof.String{{vocab.PropertyType: vocab.LinkTypeHashtag, vocab.PropertyName: "#Food2024"}}, result[vocab.PropertyTag], "a hashtag with no Template has no link")
	})

	t.Run("social rules read the Stream and write the object", func(t *testing.T) {
		stream := newStream("mapped")
		stream.Label = "A Label"

		result := service.JSONLD(session, &stream)
		require.Equal(t, vocab.ObjectTypeArticle, result[vocab.PropertyType])
		require.Equal(t, "A Label", result[vocab.PropertySummary])
		require.Equal(t, "fixed", result[vocab.PropertyName], "a rule may replace what JSONLD wrote")
	})

	t.Run("a failed social rule is reported, and keeps what the earlier rules wrote", func(t *testing.T) {
		stream := newStream("broken")
		result := service.JSONLD(session, &stream)

		require.Equal(t, "kept", result[vocab.PropertyName])
		require.Equal(t, stream.URL, result[vocab.PropertyURL])
		require.NotContains(t, result, vocab.PropertySummary)
	})

	t.Run("an audio Stream with one audio file publishes it as its url", func(t *testing.T) {
		stream := newStream("audio")
		stream.SocialRole = vocab.ObjectTypeAudio
		audio := attach(stream, vocab.ObjectTypeAudio, "Track One", 1)
		attach(stream, "cover", "Cover", 2)

		result := service.JSONLD(session, &stream)
		require.Equal(t, mapof.Any{
			vocab.PropertyType:      vocab.CoreTypeLink,
			vocab.PropertyHref:      stream.ActivityPubURL() + "/attachments/" + audio.AttachmentID.Hex() + ".mpg",
			vocab.PropertyMediaType: "audio/mpeg",
			vocab.PropertyName:      "Track One",
		}, result[vocab.PropertyURL])

		// Every attachment is listed, the audio file included
		attachments, ok := result[vocab.PropertyAttachment].([]mapof.Any)
		require.True(t, ok)
		require.Len(t, attachments, 2)
		require.Equal(t, "Track One", attachments[0][vocab.PropertyName])
		require.Equal(t, "Cover", attachments[1][vocab.PropertyName])
	})

	t.Run("an audio Stream with several audio files publishes a list, in rank order", func(t *testing.T) {
		stream := newStream("audio")
		stream.SocialRole = vocab.ObjectTypeAudio
		second := attach(stream, vocab.ObjectTypeAudio, "", 2)
		first := attach(stream, vocab.ObjectTypeAudio, "First", 1)

		result := service.JSONLD(session, &stream)
		links, ok := result[vocab.PropertyURL].([]mapof.Any)
		require.True(t, ok)
		require.Len(t, links, 2)
		require.Equal(t, stream.ActivityPubURL()+"/attachments/"+first.AttachmentID.Hex()+".mpg", links[0][vocab.PropertyHref])
		require.Equal(t, stream.ActivityPubURL()+"/attachments/"+second.AttachmentID.Hex()+".mpg", links[1][vocab.PropertyHref])
		require.Equal(t, vocab.ObjectTypeAudio, links[1][vocab.PropertyName], "a file with no label is named by its category")
	})

	t.Run("an audio Stream with no audio file keeps its page as its url", func(t *testing.T) {
		stream := newStream("audio")
		stream.SocialRole = vocab.ObjectTypeAudio
		attach(stream, "cover", "Cover", 1)

		result := service.JSONLD(session, &stream)
		require.Equal(t, stream.URL, result[vocab.PropertyURL])
	})

	t.Run("failed attachment queries leave the url alone, and the attachments out", func(t *testing.T) {
		stream := newStream("audio")
		stream.SocialRole = vocab.ObjectTypeAudio
		attach(stream, vocab.ObjectTypeAudio, "Track One", 1)

		session.fail("Attachment.Query")
		defer session.heal()

		result := service.JSONLD(session, &stream)
		require.Equal(t, stream.URL, result[vocab.PropertyURL])
		require.NotContains(t, result, vocab.PropertyAttachment)
	})

	t.Run("the audio branch follows the Stream's own role, not the Template's", func(t *testing.T) {
		// This looks wrong: the Template makes the object an Audio, and the Stream's role decides whether its files are linked
		stream := newStream("audio")
		attach(stream, vocab.ObjectTypeAudio, "Track One", 1)
		require.Equal(t, "Page", stream.SocialRole)

		result := service.JSONLD(session, &stream)
		require.Equal(t, vocab.ObjectTypeAudio, result[vocab.PropertyType])
		require.Equal(t, stream.URL, result[vocab.PropertyURL])
	})

	t.Run("Activity and JSONLDGetter return the same object", func(t *testing.T) {
		stream := newStream("note")
		stream.Label = "A Label"

		document := service.Activity(session, &stream)
		require.Equal(t, stream.ActivityPubURL(), document.ID())
		require.Equal(t, "A Label", document.Name())
		require.Equal(t, vocab.ObjectTypeNote, document.Type())

		getter := service.JSONLDGetter(session, &stream)
		require.Equal(t, NewStreamJSONLDGetter(session, service, &stream), getter)
	})

	t.Run("the same Stream always publishes the same object", func(t *testing.T) {
		stream := newStream("mapped")
		stream.Label = "A Label"
		stream.Tags = []model.Tag{{Type: vocab.LinkTypeHashtag, Name: "b"}, {Type: vocab.LinkTypeHashtag, Name: "a"}}
		require.Equal(t, service.JSONLD(session, &stream), service.JSONLD(session, &stream))
	})
}

// TestStream_ActorKeys verifies the key and the actor that a Stream signs with
func TestStream_ActorKeys(t *testing.T) {

	test := newSvcaStreamTest(t)
	streamID := primitive.NewObjectID()

	require.Equal(t, "https://example.test/"+streamID.Hex(), test.service.ActivityPubURL(streamID))
	require.Equal(t, "https://example.test/"+streamID.Hex()+"#main-key", test.service.PublicKeyID(streamID))
	require.Equal(t, "https://example.test/000000000000000000000000", test.service.ActivityPubURL(primitive.NilObjectID))

	// The key is made on first use, and the same key is returned every time after
	privateKey, err := test.service.PrivateKey(test.session, streamID)
	require.NoError(t, err)

	rsaKey, ok := privateKey.(*rsa.PrivateKey)
	require.True(t, ok)
	require.NoError(t, rsaKey.Validate())

	again, err := test.service.PrivateKey(test.session, streamID)
	require.NoError(t, err)
	require.True(t, rsaKey.Equal(again))

	count, err := test.session.Collection("EncryptionKey").Count(exp.Equal("parentId", streamID))
	require.NoError(t, err)
	require.Equal(t, int64(1), count)

	// Followers by ActivityPub are the actor's followers, and blocked or email followers are not
	follower := func(profileURL string, mutate func(*model.Follower)) {
		record := model.NewFollower()
		record.ParentID = streamID
		record.ParentType = model.FollowerTypeStream
		record.Method = model.FollowerMethodActivityPub
		record.Actor.ProfileURL = profileURL
		if mutate != nil {
			mutate(&record)
		}
		require.NoError(t, test.session.Collection("Follower").Save(&record, "test setup"))
	}

	follower("https://remote.example/@alice", nil)
	follower("https://remote.example/@bob", nil)
	follower("https://remote.example/@blocked", func(record *model.Follower) { record.StateID = model.FollowerStateBlocked })
	follower("https://remote.example/@imported", func(record *model.Follower) { record.StateID = model.FollowerStateImportPending })
	follower("mailto:carol@remote.example", func(record *model.Follower) { record.Method = model.FollowerMethodEmail })
	follower("https://remote.example/@user-follower", func(record *model.Follower) { record.ParentType = model.FollowerTypeUser })
	follower("https://remote.example/@elsewhere", func(record *model.Follower) { record.ParentID = primitive.NewObjectID() })

	followers := slices.Collect(test.service.RangeActivityPubFollowers(test.session, streamID))
	require.ElementsMatch(t, []string{"https://remote.example/@alice", "https://remote.example/@bob"}, followers)

	// A range that stops early yields no more
	seen := 0
	for range test.service.RangeActivityPubFollowers(test.session, streamID) {
		seen++
		break
	}
	require.Equal(t, 1, seen)

	// The actor is named by the Stream's URL
	actor, err := test.service.ActivityPubActor(test.session, streamID)
	require.NoError(t, err)
	require.Equal(t, "https://example.test/"+streamID.Hex(), actor.ActorID())

	t.Run("a failed key lookup is wrapped", func(t *testing.T) {
		test.session.fail("EncryptionKey.Load")
		defer test.session.heal()

		key, err := test.service.PrivateKey(test.session, streamID)
		svcaRequireFault(t, err)
		require.Equal(t, "service.Stream.PrivateKey", derp.Location(err))
		require.Nil(t, key)

		_, err = test.service.ActivityPubActor(test.session, streamID)
		svcaRequireFault(t, err)
		require.Equal(t, "service.Stream.ActivityPubActor", derp.Location(err))
	})

	t.Run("a key that the master key cannot open is an error, and is not replaced", func(t *testing.T) {
		other := *test.service
		other.keyService = &EncryptionKey{masterKey: strings.Repeat("ab", 32)}

		key, err := other.PrivateKey(test.session, streamID)
		require.Error(t, err)
		require.Equal(t, "Extracting private key", derp.Message(err))
		require.Nil(t, key)

		_, err = other.ActivityPubActor(test.session, streamID)
		require.Error(t, err)
		require.Equal(t, "Extracting private key", derp.Message(err))

		count, err := test.session.Collection("EncryptionKey").Count(exp.Equal("parentId", streamID))
		require.NoError(t, err)
		require.Equal(t, int64(1), count)
	})
}

// TestStream_CalcContext verifies where a Stream's context comes from
func TestStream_CalcContext(t *testing.T) {

	test := newSvcaStreamTest(t)
	const remote = "https://remote.example/notes/"

	// cache stores a remote object in the cache that the Stream service's client reads
	cache := func(noteID string, properties mapof.Any) {
		properties[vocab.PropertyID] = remote + noteID
		properties[vocab.PropertyType] = vocab.ObjectTypeNote
		require.NoError(t, test.service.activityService.Save(streams.NewDocument(properties)))
	}

	// public returns an unsaved public Stream that has its address, as a Stream being saved does
	public := func() model.Stream {
		stream := test.newStream("default")
		stream.URL = "https://example.test/" + stream.StreamID.Hex()
		stream.DefaultAllow = model.Permissions{model.MagicGroupIDAnonymous}
		return stream
	}

	// contexts returns every Context collection stored for a Stream
	contexts := func(stream model.Stream) []model.Collection {
		result := make([]model.Collection, 0)
		criteria := exp.Equal("parentId", stream.StreamID).AndEqual("collectionType", model.CollectionTypeContext)
		require.NoError(t, test.session.Collection("Collection").Query(&result, criteria))
		return result
	}

	t.Run("a Stream that is not public gets no context", func(t *testing.T) {
		stream := test.newStream("default")
		stream.DefaultAllow = model.Permissions{model.MagicGroupIDAuthenticated}
		require.NoError(t, test.service.CalcContext(test.session.fail("Collection.Save"), &stream))
		test.session.heal()
		require.Empty(t, stream.Context)
	})

	t.Run("a context that is already set is kept", func(t *testing.T) {
		stream := public()
		stream.Context = "https://remote.example/contexts/kept"
		stream.InReplyTo = remote + "never-loaded"
		require.NoError(t, test.service.CalcContext(test.session, &stream))
		require.Equal(t, "https://remote.example/contexts/kept", stream.Context)
		require.Empty(t, contexts(stream))
	})

	t.Run("an original post starts a Context collection that lists it", func(t *testing.T) {
		stream := public()
		require.NoError(t, test.service.CalcContext(test.session, &stream))

		collections := contexts(stream)
		require.Len(t, collections, 1)
		require.Equal(t, test.author.UserID, collections[0].UserID)
		require.Equal(t, model.CollectionParentTypeStream, collections[0].ParentType)
		require.Equal(t, sliceof.String{vocab.NamespacePublic}, collections[0].Read)
		require.Equal(t, sliceof.String{vocab.NamespacePublic}, collections[0].Write)
		require.Equal(t, "https://example.test/@"+test.author.UserID.Hex()+"/pub/collections/"+collections[0].CollectionID.Hex(), stream.Context)
		require.Equal(t, []string{stream.ActivityPubURL()}, test.itemURIs(t, stream, model.CollectionTypeContext))
	})

	t.Run("a reply takes the context of the post it answers", func(t *testing.T) {
		cache("with-context", mapof.Any{vocab.PropertyContext: "https://remote.example/contexts/1"})

		stream := public()
		stream.InReplyTo = remote + "with-context"
		require.NoError(t, test.service.CalcContext(test.session, &stream))

		require.Equal(t, "https://remote.example/contexts/1", stream.Context)
		require.Empty(t, contexts(stream), "a reply that joins a thread starts no collection")
	})

	t.Run("a reply climbs the thread to the first post that has a context", func(t *testing.T) {
		cache("root", mapof.Any{vocab.PropertyContext: "https://remote.example/contexts/root"})
		cache("middle", mapof.Any{vocab.PropertyInReplyTo: remote + "root"})
		cache("leaf", mapof.Any{vocab.PropertyInReplyTo: remote + "middle"})

		stream := public()
		stream.InReplyTo = remote + "leaf"
		require.NoError(t, test.service.CalcContext(test.session, &stream))
		require.Equal(t, "https://remote.example/contexts/root", stream.Context)
	})

	t.Run("a thread with no context anywhere gets a new one", func(t *testing.T) {
		cache("lonely", mapof.Any{vocab.PropertyContent: "no context, and no parent"})

		stream := public()
		stream.InReplyTo = remote + "lonely"
		require.NoError(t, test.service.CalcContext(test.session, &stream))

		collections := contexts(stream)
		require.Len(t, collections, 1)
		require.Contains(t, stream.Context, collections[0].CollectionID.Hex())
	})

	t.Run("a context more than five posts up is not found, and a new one is started", func(t *testing.T) {
		cache("deep-0", mapof.Any{vocab.PropertyContext: "https://remote.example/contexts/too-far"})
		for depth := 1; depth <= 5; depth++ {
			cache("deep-"+strconv.Itoa(depth), mapof.Any{vocab.PropertyInReplyTo: remote + "deep-" + strconv.Itoa(depth-1)})
		}

		stream := public()
		stream.InReplyTo = remote + "deep-5"
		require.NoError(t, test.service.CalcContext(test.session, &stream))

		require.NotEqual(t, "https://remote.example/contexts/too-far", stream.Context)
		require.Len(t, contexts(stream), 1)
	})

	t.Run("a post that cannot be loaded fails the call", func(t *testing.T) {

		// The author blocks this domain, so the client refuses the address before any fetch
		rule := model.NewRule()
		rule.UserID = test.author.UserID
		rule.Type = model.RuleTypeDomain
		rule.Action = model.RuleActionBlock
		rule.Trigger = "blocked.example"
		rule.MatchKey = model.RuleMatchKey(model.RuleTypeDomain, "blocked.example")
		require.NoError(t, test.session.Collection("Rule").Save(&rule, "test setup"))

		stream := public()
		stream.InReplyTo = "https://blocked.example/notes/1"

		err := test.service.CalcContext(test.session, &stream)
		require.Error(t, err)
		require.Equal(t, "service.Stream.CalcContext", derp.Location(err))
		require.Equal(t, "Loading InReplyTo document", derp.Message(err))
		require.Empty(t, stream.Context)
	})

	// checkErr defines one failed method while a new context is stored, the message it is wrapped in,
	// and how many collections were stored before it failed
	checkErr := func(name string, fault string, wantMessage string, wantStored int) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			stream := public()

			test.session.fail(fault)
			defer test.session.heal()

			err := test.service.CalcContext(test.session, &stream)
			svcaRequireFault(t, err)
			require.Equal(t, "service.Stream.CalcContext", derp.Location(err))
			require.Equal(t, wantMessage, derp.Message(err))

			// RULE: The Stream names a collection only when that collection was stored
			require.Len(t, contexts(stream), wantStored)
			require.Equal(t, wantStored == 1, stream.Context != "")
		})
	}

	checkErr("a failed collection save", "Collection.Save", "Saving context collection", 0)
	checkErr("a failed item save", "CollectionItem.Save", "Adding Stream to context collection", 1)
}

// TestStream_Replies verifies how a reply is recorded in, and removed from, its parent's Replies collection
func TestStream_Replies(t *testing.T) {

	test := newSvcaStreamTest(t)
	const replyOne = "https://remote.example/notes/reply-1"
	const replyTwo = "https://remote.example/notes/reply-2"

	parent := test.saved(t, nil)
	parentURL := parent.ActivityPubURL()

	// Two replies are recorded and counted, and a repeat is recorded once
	require.NoError(t, test.service.AddReply(test.session, parentURL, replyOne))
	require.NoError(t, test.service.AddReply(test.session, parentURL, replyTwo))
	require.NoError(t, test.service.AddReply(test.session, parentURL, replyOne))
	require.ElementsMatch(t, []string{replyOne, replyTwo}, test.itemURIs(t, parent, model.CollectionTypeReplies))
	require.Equal(t, 2, test.reload(t, parent).ReplyCount)

	// Nothing is queued: a count is not sent to followers
	require.Empty(t, test.session.taskNames())

	// Removing one reply leaves the other, and removing it again changes nothing
	require.NoError(t, test.service.RemoveReply(test.session, parentURL, replyOne))
	require.NoError(t, test.service.RemoveReply(test.session, parentURL, replyOne))
	require.Equal(t, []string{replyTwo}, test.itemURIs(t, parent, model.CollectionTypeReplies))
	require.Equal(t, 1, test.reload(t, parent).ReplyCount)

	// RefreshReplyCount repairs a count that has drifted
	drifted := test.reload(t, parent)
	drifted.ReplyCount = 99
	require.NoError(t, test.session.Collection("Stream").Save(&drifted, "test setup"))
	require.NoError(t, test.service.RefreshReplyCount(test.session, parent.StreamID))
	require.Equal(t, 1, test.reload(t, parent).ReplyCount)

	// checkSkipped defines one parent whose replies are never recorded
	checkSkipped := func(name string, build func() string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			before, err := test.session.Collection("CollectionItem").Count(exp.All())
			require.NoError(t, err)

			inReplyTo := build()
			require.NoError(t, test.service.AddReply(test.session, inReplyTo, replyOne))
			require.NoError(t, test.service.RemoveReply(test.session, inReplyTo, replyOne))

			after, err := test.session.Collection("CollectionItem").Count(exp.All())
			require.NoError(t, err)
			require.Equal(t, before, after)
		})
	}

	checkSkipped("no parent", func() string { return "" })
	checkSkipped("a parent on another server", func() string { return "https://remote.example/notes/1" })
	checkSkipped("a parent that does not exist", func() string { return "https://example.test/" + primitive.NewObjectID().Hex() })
	checkSkipped("a parent that is a User", func() string { return "https://example.test/@" + test.author.UserID.Hex() })
	checkSkipped("a parent that is not public", func() string {
		private := test.saved(t, func(stream *model.Stream) { stream.Groups = mapof.NewObject[id.Slice]() })
		return private.ActivityPubURL()
	})
	checkSkipped("a parent with closed replies", func() string {
		closed := test.saved(t, func(stream *model.Stream) { stream.ReplyPolicy = model.ReplyPolicyNobody })
		return closed.ActivityPubURL()
	})

	t.Run("RefreshReplyCount does nothing for a Stream that is gone, or was never replied to", func(t *testing.T) {
		require.NoError(t, test.service.RefreshReplyCount(test.session, primitive.NewObjectID()))

		quiet := test.saved(t, nil)
		require.NoError(t, test.service.RefreshReplyCount(test.session.fail("Stream.Save"), quiet.StreamID))
		test.session.heal()
	})

	t.Run("RefreshReplyCount refuses a zero ID", func(t *testing.T) {
		err := test.service.RefreshReplyCount(test.session, primitive.NilObjectID)
		require.True(t, derp.IsBadRequest(err))
		require.Equal(t, "service.Stream.RefreshReplyCount", derp.Location(err))
	})

	t.Run("ReindexReplies records every reply Stream again, and is safe to repeat", func(t *testing.T) {
		thread := test.saved(t, nil)
		first := test.saved(t, func(stream *model.Stream) { stream.InReplyTo = thread.ActivityPubURL() })
		second := test.saved(t, func(stream *model.Stream) { stream.InReplyTo = thread.ActivityPubURL() })
		test.saved(t, func(stream *model.Stream) { stream.InReplyTo = "https://remote.example/notes/1" })

		require.Empty(t, test.itemURIs(t, thread, model.CollectionTypeReplies))

		require.NoError(t, test.service.ReindexReplies(test.session))
		require.NoError(t, test.service.ReindexReplies(test.session))

		require.ElementsMatch(t, []string{first.ActivityPubURL(), second.ActivityPubURL()}, test.itemURIs(t, thread, model.CollectionTypeReplies))
		require.Equal(t, 2, test.reload(t, thread).ReplyCount)
	})

	t.Run("ReindexReplies reports a reply that fails, and continues", func(t *testing.T) {
		test.session.fail("CollectionItem.Save", "CollectionItem.Load")
		defer test.session.heal()
		require.NoError(t, test.service.ReindexReplies(test.session))
	})

	t.Run("ReindexReplies wraps a failed iterator", func(t *testing.T) {
		test.session.fail("Stream.Iterator")
		defer test.session.heal()
		err := test.service.ReindexReplies(test.session)
		svcaRequireFault(t, err)
		require.Equal(t, "service.Stream.ReindexReplies", derp.Location(err))
	})
}

// TestStream_Replies_DatabaseErrors verifies that each database failure while a reply is recorded is wrapped and returned
func TestStream_Replies_DatabaseErrors(t *testing.T) {

	test := newSvcaStreamTest(t)
	const reply = "https://remote.example/notes/reply-1"

	parent := test.saved(t, nil)
	parentURL := parent.ActivityPubURL()
	require.NoError(t, test.service.AddReply(test.session, parentURL, reply))

	// checkErr defines one failed method, and the location and message of the error a call must return
	checkErr := func(name string, fault string, wantLocation string, wantMessage string, call func() error) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			test.session.fail(fault)
			defer test.session.heal()

			err := call()
			svcaRequireFault(t, err)
			require.Equal(t, wantLocation, derp.Location(err))
			require.Equal(t, wantMessage, derp.Message(err))
		})
	}

	addReply := func() error {
		return test.service.AddReply(test.session, parentURL, "https://remote.example/notes/new")
	}
	removeReply := func() error { return test.service.RemoveReply(test.session, parentURL, reply) }
	refresh := func() error { return test.service.RefreshReplyCount(test.session, parent.StreamID) }

	checkErr("RefusesReply reports a failed load", "Stream.Load", "service.Stream.RefusesReply", "Loading parent Stream", func() error {
		refused, err := test.service.RefusesReply(test.session, parentURL)
		require.False(t, refused)
		return err
	})

	checkErr("AddReply reports a failed load", "Stream.Load", "service.Stream.AddReply", "Loading parent Stream", addReply)
	checkErr("AddReply reports a failed collection lookup", "Collection.Load", "service.Stream.AddReply", "Loading/Creating replies collection", addReply)
	checkErr("AddReply reports a failed item save", "CollectionItem.Save", "service.Stream.AddReply", "Adding reply to collection", addReply)
	checkErr("AddReply reports a failed Stream save", "Stream.Save", "service.Stream.AddReply", "Refreshing reply count", addReply)

	checkErr("RemoveReply reports a failed load", "Stream.Load", "service.Stream.RemoveReply", "Loading parent Stream", removeReply)
	checkErr("RemoveReply reports a failed collection lookup", "Collection.Load", "service.Stream.RemoveReply", "Loading Replies collection", removeReply)
	checkErr("RemoveReply reports a failed item lookup", "CollectionItem.Load", "service.Stream.RemoveReply", "Removing reply from collection", removeReply)

	checkErr("RefreshReplyCount reports a failed load", "Stream.Load", "service.Stream.RefreshReplyCount", "Loading Stream", refresh)
	checkErr("RefreshReplyCount reports a failed collection lookup", "Collection.Load", "service.Stream.RefreshReplyCount", "Loading Replies collection", refresh)
	checkErr("RefreshReplyCount reports a failed count", "CollectionItem.Count", "service.Stream.RefreshReplyCount", "Refreshing reply count", refresh)
	checkErr("RefreshReplyCount reports a failed Stream save", "Stream.Save", "service.Stream.RefreshReplyCount", "Refreshing reply count", refresh)

	t.Run("RemoveReply reports a failed Stream save, after the reply is gone", func(t *testing.T) {
		test.session.fail("Stream.Save")
		defer test.session.heal()

		err := removeReply()
		svcaRequireFault(t, err)
		require.Equal(t, "Refreshing reply count", derp.Message(err))
	})
}

// TestStream_ResponseCollections verifies how an inbound Like, Dislike, or Announce is recorded and counted
func TestStream_ResponseCollections(t *testing.T) {

	test := newSvcaStreamTest(t)

	target := test.saved(t, nil)
	targetURL := target.ActivityPubURL()

	// check defines one response type, the collection it lands in, and the count it moves
	check := func(activityType string, collectionType string, count func(model.Stream) int) {
		t.Helper()
		t.Run("a "+activityType+" is recorded in "+collectionType, func(t *testing.T) {
			first := "https://remote.example/" + activityType + "/1"
			second := "https://remote.example/" + activityType + "/2"

			require.NoError(t, test.service.AddResponseCollectionItem(test.session, targetURL, activityType, first))
			require.NoError(t, test.service.AddResponseCollectionItem(test.session, targetURL, activityType, second))
			require.NoError(t, test.service.AddResponseCollectionItem(test.session, targetURL, activityType, first))

			require.ElementsMatch(t, []string{first, second}, test.itemURIs(t, target, collectionType))
			require.Equal(t, 2, count(test.reload(t, target)))

			require.NoError(t, test.service.RemoveResponseCollectionItem(test.session, targetURL, activityType, first))
			require.NoError(t, test.service.RemoveResponseCollectionItem(test.session, targetURL, activityType, first))
			require.Equal(t, []string{second}, test.itemURIs(t, target, collectionType))
			require.Equal(t, 1, count(test.reload(t, target)))
		})
	}

	check(vocab.ActivityTypeLike, model.CollectionTypeLikes, func(stream model.Stream) int { return stream.LikeCount })
	check(vocab.ActivityTypeDislike, model.CollectionTypeDislikes, func(stream model.Stream) int { return stream.DislikeCount })
	check(vocab.ActivityTypeAnnounce, model.CollectionTypeShares, func(stream model.Stream) int { return stream.ShareCount })

	// Each count moved on its own
	final := test.reload(t, target)
	require.Equal(t, []int{1, 1, 1}, []int{final.LikeCount, final.DislikeCount, final.ShareCount})
	require.Empty(t, test.session.taskNames())

	// checkSkipped defines one response that is neither recorded nor removed
	checkSkipped := func(name string, targetURL string, activityType string, activityURL string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			before, err := test.session.Collection("CollectionItem").Count(exp.All())
			require.NoError(t, err)

			require.NoError(t, test.service.AddResponseCollectionItem(test.session, targetURL, activityType, activityURL))
			require.NoError(t, test.service.RemoveResponseCollectionItem(test.session, targetURL, activityType, activityURL))

			after, err := test.session.Collection("CollectionItem").Count(exp.All())
			require.NoError(t, err)
			require.Equal(t, before, after)
		})
	}

	const likeURL = "https://remote.example/likes/9"
	untouched := test.saved(t, nil)
	private := test.saved(t, func(stream *model.Stream) { stream.Groups = mapof.NewObject[id.Slice]() })

	checkSkipped("no target", "", vocab.ActivityTypeLike, likeURL)
	checkSkipped("no activity URL", targetURL, vocab.ActivityTypeLike, "")
	checkSkipped("a target on another server", "https://remote.example/notes/1", vocab.ActivityTypeLike, likeURL)
	checkSkipped("a target that does not exist", "https://example.test/"+primitive.NewObjectID().Hex(), vocab.ActivityTypeLike, likeURL)
	checkSkipped("a type that is not a response", untouched.ActivityPubURL(), vocab.ActivityTypeFollow, likeURL)
	checkSkipped("an empty type", untouched.ActivityPubURL(), "", likeURL)
	checkSkipped("a target that is not public", private.ActivityPubURL(), vocab.ActivityTypeLike, likeURL)
	checkSkipped("a removal from a Stream with no such collection", untouched.ActivityPubURL(), vocab.ActivityTypeDislike, likeURL)

	t.Run("a private Stream still gives up a response it recorded", func(t *testing.T) {
		// The Stream was public when it was liked, and has been made private since
		stream := test.saved(t, nil)
		require.NoError(t, test.service.AddResponseCollectionItem(test.session, stream.ActivityPubURL(), vocab.ActivityTypeLike, likeURL))

		closed := test.reload(t, stream)
		closed.Groups = mapof.NewObject[id.Slice]()
		require.NoError(t, test.service.SaveWithoutOutbox(test.session, &closed, "made private"))

		require.NoError(t, test.service.RemoveResponseCollectionItem(test.session, stream.ActivityPubURL(), vocab.ActivityTypeLike, likeURL))
		require.Empty(t, test.itemURIs(t, stream, model.CollectionTypeLikes))
		require.Zero(t, test.reload(t, stream).LikeCount)
	})

	t.Run("refreshResponseCount refuses a collection type that has no count", func(t *testing.T) {
		stream := test.reload(t, target)
		collection := model.NewCollection()
		collection.ParentID = stream.StreamID

		for _, collectionType := range []string{model.CollectionTypeReplies, model.CollectionTypeContext, model.CollectionTypeQuotes, "", "likes"} {
			err := test.service.refreshResponseCount(test.session, &stream, &collection, collectionType)
			require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err), collectionType)
			require.Equal(t, "Unexpected collection type", derp.Message(err), collectionType)
		}

		require.Equal(t, 1, test.reload(t, target).LikeCount, "nothing was saved")
	})

	// checkErr defines one failed method, and the location and message of the error a call must return
	checkErr := func(name string, fault string, wantLocation string, wantMessage string, call func() error) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			test.session.fail(fault)
			defer test.session.heal()

			err := call()
			svcaRequireFault(t, err)
			require.Equal(t, wantLocation, derp.Location(err))
			require.Equal(t, wantMessage, derp.Message(err))
		})
	}

	const held = "https://remote.example/Like/2"
	add := func() error {
		return test.service.AddResponseCollectionItem(test.session, targetURL, vocab.ActivityTypeLike, "https://remote.example/likes/new")
	}
	remove := func() error {
		return test.service.RemoveResponseCollectionItem(test.session, targetURL, vocab.ActivityTypeLike, held)
	}

	checkErr("Add reports a failed load", "Stream.Load", "service.Stream.AddResponseCollectionItem", "Loading target Stream", add)
	checkErr("Add reports a failed projection", "Collection.Load", "service.Stream.AddResponseCollectionItem", "Projecting response into collection", add)
	checkErr("Add reports a failed count", "CollectionItem.Count", "service.Stream.AddResponseCollectionItem", "Projecting response into collection", add)
	checkErr("Add reports a failed Stream save", "Stream.Save", "service.Stream.AddResponseCollectionItem", "Refreshing response count", add)

	checkErr("Remove reports a failed load", "Stream.Load", "service.Stream.RemoveResponseCollectionItem", "Loading target Stream", remove)
	checkErr("Remove reports a failed projection", "Collection.Load", "service.Stream.RemoveResponseCollectionItem", "Removing response from collection", remove)
	checkErr("Remove reports a failed Stream save", "Stream.Save", "service.Stream.RemoveResponseCollectionItem", "Refreshing response count", remove)

	t.Run("refreshResponseCount reports a failed count", func(t *testing.T) {
		stream := test.reload(t, target)
		collection := model.NewCollection()
		collection.ParentID = stream.StreamID

		test.session.fail("CollectionItem.Count")
		defer test.session.heal()

		err := test.service.refreshResponseCount(test.session, &stream, &collection, model.CollectionTypeLikes)
		svcaRequireFault(t, err)
		require.Equal(t, "Counting response collection", derp.Message(err))

		err = test.service.refreshReplyCount(test.session, &stream, &collection)
		svcaRequireFault(t, err)
		require.Equal(t, "Counting Replies collection", derp.Message(err))
	})
}

// TestStream_CalcContext_ErrorsNameOnlyTheStreamID confirms that a Context collection that cannot be
// saved or filled names the Stream by its ID
func TestStream_CalcContext_ErrorsNameOnlyTheStreamID(t *testing.T) {

	// newPublicStream returns a public Stream with no context, which is the one that CalcContext writes
	newPublicStream := func() model.Stream {
		stream := newPrivateStream()
		stream.DefaultAllow = model.Permissions{model.MagicGroupIDAnonymous}
		return stream
	}

	t.Run("saving the collection", func(t *testing.T) {
		stream := newPublicStream()
		service := &Stream{collectionService: &Collection{}}

		err := service.CalcContext(brokenSession{}, &stream)
		requireStreamNamedByID(t, err, stream.StreamID)
		require.Equal(t, "Saving context collection", derp.Message(err))
		require.Empty(t, stream.Context, "a collection that was never saved is not the Stream's context")
	})

	t.Run("adding the Stream", func(t *testing.T) {
		stream := newPublicStream()
		service := &Stream{collectionService: &Collection{collectionItemService: &CollectionItem{}}}
		session := brokenSession{writable: map[string]bool{"Collection": true}}

		err := service.CalcContext(session, &stream)
		requireStreamNamedByID(t, err, stream.StreamID)
		require.Equal(t, "Adding Stream to context collection", derp.Message(err))
	})
}
