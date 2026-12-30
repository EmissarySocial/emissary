package service

import (
	"encoding/json"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/model/step"
	"github.com/EmissarySocial/emissary/tools/id"
	"github.com/EmissarySocial/emissary/tools/set"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/sliceof"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// These tests run every step of Stream.Import except the fetch of its attachments, which needs a public server.

// streamImportTest is a Stream service that imports into one User's profile, and the remote ID of that User
type streamImportTest struct {
	outboxSyncTest
	importID     primitive.ObjectID
	remoteUserID primitive.ObjectID
}

// newImportTemplates returns the test Templates, with sharing steps and the default Template for short posts
func newImportTemplates() set.Map[model.Template] {

	result := newDefaultChildTemplates()

	// Its author shares the collection from inside a modal
	collection := result["test-collection"]
	collection.States = outboxTestStates()

	view := collection.Actions["view"]
	view.AccessList = mapof.Object[sliceof.String]{
		"default":   {"author"},
		"hidden":    {"author"},
		"published": {"author", "viewer"},
		"featured":  {"author", "viewer"},
	}

	collection.DefaultAction = "view"
	collection.Actions["view"] = view
	collection.Actions["sharing"] = model.Action{
		Steps: []step.Step{step.AsModal{SubSteps: []step.Step{step.SetCircleSharing{Role: "viewer"}}}},
	}
	result["test-collection"] = collection

	// Everyone sees a short post, in every State
	message := model.NewTemplate(DefaultOutboxTemplateID, nil)
	message.TemplateRole = DefaultOutboxTemplateID
	message.Model = "Stream"
	message.SocialRole = "Note"
	message.ContainedBy = sliceof.String{"outbox"}
	message.DefaultAction = "view"
	message.States = mapof.Object[model.State]{
		"default":   {StateID: "default", IsOutbox: true},
		"published": {StateID: "published", IsOutbox: true},
	}
	message.Actions = mapof.Object[model.Action]{"view": {
		AccessList: mapof.Object[sliceof.String]{"default": {"anonymous"}, "published": {"anonymous"}},
	}}
	message.Schema.Element = message.BaseSchema()
	result[message.TemplateID] = message

	return result
}

// newStreamImportTest returns a Stream service with one Import in progress, whose User is already mapped
func newStreamImportTest(t *testing.T) streamImportTest {

	t.Helper()

	result := streamImportTest{
		outboxSyncTest: newOutboxSyncTest(t),
		importID:       primitive.NewObjectID(),
		remoteUserID:   primitive.NewObjectID(),
	}

	result.service.importItemService = &ImportItem{}
	result.service.templateService.templates = newImportTemplates()
	result.finish(t, importItemTypeUser, result.remoteUserID, result.author.UserID)

	return result
}

// item returns the unfinished ImportItem that this Import is working on
func (test streamImportTest) item() model.ImportItem {
	result := model.NewImportItem()
	result.ImportID = test.importID
	result.UserID = test.author.UserID
	result.StateID = model.ImportItemStateNew
	return result
}

// finish records that this Import has brought a remote record to its local ID
func (test streamImportTest) finish(t *testing.T, itemType string, remoteID primitive.ObjectID, localID primitive.ObjectID) {

	t.Helper()

	item := test.item()
	item.Type = itemType
	item.RemoteID = remoteID
	item.LocalID = localID
	item.StateID = model.ImportItemStateDone
	require.NoError(t, test.session.Collection("ImportItem").Save(&item, "test"))
}

// remote returns a public, published Stream as its owner made it on the source server
func (test streamImportTest) remote() model.Stream {
	result := model.NewStream()
	result.TemplateID = "test-collection"
	result.StateID.Set("published")
	result.ParentID = test.remoteUserID
	result.ParentIDs = id.Slice{test.remoteUserID}
	result.NavigationID = "profile"
	result.Label = "Judgment Day"
	result.Content = model.Content{Format: model.ContentFormatHTML, Raw: "<p>No fate</p>", HTML: "<p>No fate</p>"}
	result.PublishDate = 1_700_000_000
	result.Groups["viewer"] = id.Slice{model.MagicGroupIDAnonymous}
	result.DefaultAllow = model.NewAnonymousPermissions()
	return result
}

// importStream runs a document through the import, and returns the Stream it made
func (test streamImportTest) importStream(t *testing.T, remote model.Stream) (model.Stream, error) {

	t.Helper()

	document, err := json.Marshal(remote)
	require.NoError(t, err)

	stream := model.NewStream()
	require.NoError(t, json.Unmarshal(document, &stream))

	stream.StreamID = primitive.NewObjectID()
	stream.AttributedTo = test.author.PersonLink()
	stream.URL = ""
	stream.CreateDate = 0

	item := test.item()

	if err := test.service.localizeImported(test.session, &item, &test.author, &stream); err != nil {
		return stream, err
	}

	require.NoError(t, test.service.saveImported(test.session, &stream))
	return storedStream(t, test.service, test.session, stream.StreamID), nil
}

// TestStream_Import_OrdinaryMove confirms that published Streams, notes, replies, and children all arrive intact
func TestStream_Import_OrdinaryMove(t *testing.T) {

	test := newStreamImportTest(t)

	// A published Stream keeps its content, date, State, sharing, and data
	remoteParent := test.remote()
	remoteParent.Data = mapof.Any{"layout": "notes", "zoom": 11}

	parent, err := test.importStream(t, remoteParent)
	require.NoError(t, err)
	require.Equal(t, "test-collection", parent.TemplateID)
	require.Equal(t, "published", parent.StateID.Value())
	require.Equal(t, "Judgment Day", parent.Label)
	require.Equal(t, "<p>No fate</p>", parent.Content.HTML)
	require.Equal(t, int64(1_700_000_000), parent.PublishDate)
	require.True(t, parent.IsPublished())
	require.True(t, parent.DefaultAllowAnonymous())
	require.Equal(t, "notes", parent.Data.GetString("layout"))
	require.Equal(t, 11, parent.Data.GetInt("zoom"))
	require.Equal(t, test.author.UserID, parent.ParentID)
	require.Equal(t, id.Slice{test.author.UserID}, parent.ParentIDs)
	require.Equal(t, "profile", parent.NavigationID)
	require.Equal(t, parent.StreamID.Hex(), parent.Token.Value())

	// A child stays beneath the local copy of its parent
	test.finish(t, importItemTypeStream, remoteParent.StreamID, parent.StreamID)

	remoteChild := test.remote()
	remoteChild.TemplateID = "test-item"
	remoteChild.StateID.Set("default")
	remoteChild.ParentID = remoteParent.StreamID
	remoteChild.ParentIDs = id.Slice{test.remoteUserID, remoteParent.StreamID}
	remoteChild.Data = mapof.Any{"size": "large"}

	child, err := test.importStream(t, remoteChild)
	require.NoError(t, err)
	require.Equal(t, "test-item", child.TemplateID)
	require.Equal(t, parent.StreamID, child.ParentID)
	require.Equal(t, "test-collection", child.ParentTemplateID)
	require.Equal(t, id.Slice{test.author.UserID, parent.StreamID}, child.ParentIDs)
	require.Equal(t, "large", child.Data.GetString("size"))

	// A reply keeps the post it answers
	remoteReply := test.remote()
	remoteReply.TemplateID = DefaultOutboxTemplateID
	remoteReply.InReplyTo = "https://elsewhere.example/notes/1"

	reply, err := test.importStream(t, remoteReply)
	require.NoError(t, err)
	require.Equal(t, "https://elsewhere.example/notes/1", reply.InReplyTo)
	require.Equal(t, "published", reply.StateID.Value())
	require.True(t, reply.DefaultAllowAnonymous())

	// A draft arrives as a draft
	remoteDraft := test.remote()
	remoteDraft.StateID.Set("default")
	remoteDraft.DefaultAllow = model.Permissions{test.remoteUserID}

	draft, err := test.importStream(t, remoteDraft)
	require.NoError(t, err)
	require.Equal(t, "default", draft.StateID.Value())
	require.False(t, draft.IsPublished())
	require.False(t, draft.DefaultAllowAnonymous())
}

// TestStream_Import_DropsUntrustedValues confirms that nothing the owner could not have made here survives an import
func TestStream_Import_DropsUntrustedValues(t *testing.T) {

	test := newStreamImportTest(t)
	foreignID := primitive.NewObjectID()

	widget := model.NewStreamWidget("html", "Terminator", "TOP")
	widget.Data["html"] = "<script>alert(1)</script>"

	remote := test.remote()
	remote.MovedTo = "https://attacker.example/phish"
	remote.Token.Set("about")
	remote.NavigationID = foreignID.Hex()
	remote.ParentTemplateID = "test-page"
	remote.Widgets = append(remote.Widgets, widget)
	remote.Syndication.Set([]string{"webhook"})
	remote.Groups = mapof.Object[id.Slice]{
		"viewer": {foreignID, model.MagicGroupIDAnonymous},
		"editor": {model.MagicGroupIDAnonymous, foreignID},
	}
	remote.Circles["viewer"] = id.Slice{foreignID}
	remote.Products["viewer"] = id.Slice{foreignID}
	remote.PrivilegeIDs = model.Permissions{foreignID}
	remote.DefaultAllow = append(remote.DefaultAllow, foreignID)
	remote.Data = mapof.Any{"layout": "bogus", "zoom": 4, "emailAddress": "victim@example.com"}

	stream, err := test.importStream(t, remote)
	require.NoError(t, err)

	require.Empty(t, stream.MovedTo)
	require.Equal(t, stream.StreamID.Hex(), stream.Token.Value())
	require.Equal(t, "profile", stream.NavigationID)
	require.Empty(t, stream.ParentTemplateID)
	require.Empty(t, stream.Widgets)
	require.Empty(t, stream.Syndication.Value())
	require.Equal(t, mapof.Object[id.Slice]{"viewer": {model.MagicGroupIDAnonymous}}, stream.Groups)
	require.Empty(t, stream.Circles)
	require.Empty(t, stream.Products)
	require.Empty(t, stream.PrivilegeIDs)
	require.NotContains(t, stream.DefaultAllow, foreignID)
	require.NotContains(t, stream.Data, "layout", "a value the schema refuses is dropped")
	require.NotContains(t, stream.Data, "emailAddress", "a value the schema does not declare is dropped")
	require.Equal(t, 4, stream.Data.GetInt("zoom"), "one bad value does not cost the Stream the others")
}

// TestStream_Import_SubstitutesTemplate confirms what replaces a Template that this server cannot use, or a parent cannot contain
func TestStream_Import_SubstitutesTemplate(t *testing.T) {

	check := func(name string, templateID string) {
		t.Run(name, func(t *testing.T) {
			test := newStreamImportTest(t)

			remote := test.remote()
			remote.TemplateID = templateID

			stream, err := test.importStream(t, remote)
			require.NoError(t, err)
			require.Equal(t, DefaultOutboxTemplateID, stream.TemplateID)
			require.Equal(t, "Judgment Day", stream.Label)
			require.Equal(t, "<p>No fate</p>", stream.Content.HTML)
			require.Equal(t, "published", stream.StateID.Value())
			require.Equal(t, test.author.UserID, stream.ParentID)

			// The same Stream, private on the source server, is refused instead of published
			remote.DefaultAllow = model.Permissions{test.remoteUserID}
			_, err = test.importStream(t, remote)
			require.ErrorContains(t, err, "private")
		})
	}

	check("a Template that is not installed", "not-installed")
	check("a Template for top-level pages", "test-page")
	check("a Template for children of a collection", "test-item")
	check("a Template for profiles", "test-outbox")

	t.Run("a document that names no Template takes the default", func(t *testing.T) {
		test := newStreamImportTest(t)

		remote := test.remote()
		remote.TemplateID = ""
		remote.DefaultAllow = model.NewPermissions()

		stream, err := test.importStream(t, remote)
		require.NoError(t, err)
		require.Equal(t, DefaultOutboxTemplateID, stream.TemplateID)
	})

	t.Run("a child that its parent cannot contain moves to the outbox", func(t *testing.T) {
		test := newStreamImportTest(t)

		remoteParent := test.remote()
		parent, err := test.importStream(t, remoteParent)
		require.NoError(t, err)
		test.finish(t, importItemTypeStream, remoteParent.StreamID, parent.StreamID)

		remote := test.remote()
		remote.TemplateID = "test-page"
		remote.ParentID = remoteParent.StreamID
		remote.ParentIDs = id.Slice{test.remoteUserID, remoteParent.StreamID}

		stream, err := test.importStream(t, remote)
		require.NoError(t, err)
		require.Equal(t, DefaultOutboxTemplateID, stream.TemplateID)
		require.Equal(t, test.author.UserID, stream.ParentID)
		require.Empty(t, stream.ParentTemplateID)
	})
}

// TestStream_Import_SubstitutesState confirms that a State the Template does not define becomes the default
func TestStream_Import_SubstitutesState(t *testing.T) {

	test := newStreamImportTest(t)

	remote := test.remote()
	remote.StateID.Set("terminated")

	stream, err := test.importStream(t, remote)
	require.NoError(t, err)
	require.Equal(t, "default", stream.StateID.Value())
	require.False(t, stream.IsPublished())
	require.False(t, stream.DefaultAllowAnonymous())

	// The default State of a short post is public, so a private one is refused
	remote.TemplateID = DefaultOutboxTemplateID
	remote.DefaultAllow = model.Permissions{test.remoteUserID}
	_, err = test.importStream(t, remote)
	require.ErrorContains(t, err, "private")
}

// TestStream_Import_RefusesForeignParent confirms that a Stream goes beneath no record but one from the same Import
func TestStream_Import_RefusesForeignParent(t *testing.T) {

	test := newStreamImportTest(t)
	captureReports(t)

	refused := func(name string, edit func(*model.Stream)) {
		t.Run(name, func(t *testing.T) {
			remote := test.remote()
			edit(&remote)
			_, err := test.importStream(t, remote)
			require.Error(t, err)
		})
	}

	// Another User's Stream, stored here
	victim := test.newStream("published")
	require.NoError(t, test.service.Save(test.session, &victim, "test"))

	refused("another User's Stream", func(stream *model.Stream) { stream.ParentID = victim.StreamID })
	refused("another User", func(stream *model.Stream) { stream.ParentID = primitive.NewObjectID() })
	refused("an ancestor", func(stream *model.Stream) { stream.ParentIDs = append(stream.ParentIDs, victim.StreamID) })

	// A zero parent would put the Stream in the site's own navigation, even while other items wait
	waiting := test.item()
	require.NoError(t, test.session.Collection("ImportItem").Save(&waiting, "test"))
	refused("no parent", func(stream *model.Stream) { stream.ParentID = primitive.NilObjectID })

	// A record of another kind cannot hold a Stream
	folderID := primitive.NewObjectID()
	test.finish(t, "emissary:folder", folderID, primitive.NewObjectID())
	refused("a folder", func(stream *model.Stream) { stream.ParentID = folderID })

	// The same User's other Import does not count
	other := test
	other.importID = primitive.NewObjectID()
	otherID := primitive.NewObjectID()
	other.finish(t, importItemTypeStream, otherID, victim.StreamID)
	refused("a Stream from another Import", func(stream *model.Stream) { stream.ParentID = otherID })
}

// TestImportedGroups confirms which grants each kind of sharing step lets an import keep
func TestImportedGroups(t *testing.T) {

	groups := mapof.Object[id.Slice]{
		"viewer": {model.MagicGroupIDOwners, model.MagicGroupIDAuthenticated, model.MagicGroupIDAnonymous, primitive.NewObjectID()},
	}

	check := func(name string, expected mapof.Object[id.Slice], steps ...step.Step) {
		t.Run(name, func(t *testing.T) {
			template := model.NewTemplate("test", nil)
			template.Actions = mapof.Object[model.Action]{"sharing": {Steps: steps}}
			require.Equal(t, expected, importedGroups(&template, groups))
		})
	}

	nothing := mapof.Object[id.Slice]{}
	everyone := mapof.Object[id.Slice]{"viewer": {model.MagicGroupIDAnonymous}}
	signedIn := mapof.Object[id.Slice]{"viewer": {model.MagicGroupIDAuthenticated}}

	check("no sharing step", nothing, step.Save{})
	check("another role", nothing, step.SetCircleSharing{Role: "editor"})
	check("circles", everyone, step.SetCircleSharing{Role: "viewer"})
	check("circles, offered twice", everyone, step.SetCircleSharing{Role: "viewer"}, step.SetCircleSharing{Role: "viewer"})
	check("simple", mapof.Object[id.Slice]{"viewer": {model.MagicGroupIDAnonymous, model.MagicGroupIDAuthenticated}}, step.SetSimpleSharing{Role: "viewer"})
	check("fixed to everyone", everyone, step.SetSharing{Role: "viewer", Group: "anonymous"})
	check("fixed to signed-in users", signedIn, step.SetSharing{Role: "viewer", Group: "authenticated"})
	check("fixed to owners", nothing, step.SetSharing{Role: "viewer", Group: "owner"})
}

// FuzzImportedData checks that any imported data is filtered without a panic, and that only declared values are kept
func FuzzImportedData(f *testing.F) {

	f.Add([]byte(`{"layout":"notes","zoom":11}`))
	f.Add([]byte(`{"layout":["notes"],"zoom":{"a":1}}`))
	f.Add([]byte(`{"layout":null,"zoom":1e400,"":"","a.b":[1,[2]]}`))
	f.Add([]byte(`{}`))
	f.Add([]byte(`null`))

	template := newImportTemplates()["test-collection"]

	f.Fuzz(func(t *testing.T, document []byte) {

		values := mapof.NewAny()

		if err := json.Unmarshal(document, &values); err != nil {
			return
		}

		for key := range importedData(&template, values) {
			require.Contains(t, []string{"layout", "zoom"}, key)
		}
	})
}
