package service

import (
	"context"
	"iter"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/queries"
	"github.com/EmissarySocial/emissary/realtime"
	"github.com/EmissarySocial/emissary/tools/datetime"
	"github.com/EmissarySocial/emissary/tools/id"
	"github.com/EmissarySocial/emissary/tools/parse"
	"github.com/EmissarySocial/emissary/tools/set"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/delta"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/geo"
	"github.com/benpate/mediaserver"
	"github.com/benpate/rosetta/convert"
	"github.com/benpate/rosetta/html"
	"github.com/benpate/rosetta/list"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/schema"
	"github.com/benpate/rosetta/slice"
	"github.com/benpate/rosetta/sliceof"
	"github.com/benpate/turbine/queue"
	"github.com/benpate/uri"
	"github.com/rs/zerolog/log"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Stream manages all interactions with the Stream collection
type Stream struct {
	activityService       *ActivityStream
	attachmentService     *Attachment
	circleService         *Circle
	collectionService     *Collection
	collectionItemService *CollectionItem
	contentService        *Content
	domainService         *Domain
	draftService          *StreamDraft
	geocodeService        GeocodeAddress
	importService         *Import
	importItemService     *ImportItem
	keyService            *EncryptionKey
	locatorService        *Locator
	notificationService   *Notification
	outboxService         *Outbox
	outbox2Service        *Outbox2
	permissionService     *Permission
	searchResultService   *SearchResult
	searchTagService      *SearchTag
	tagFollowService      *TagFollow
	streamSourceService   *StreamSource
	templateService       *Template
	followerService       *Follower
	ruleService           *Rule
	userService           *User
	host                  string
	mediaserver           mediaserver.MediaServer
	queue                 *queue.Queue
	sseUpdateChannel      chan<- realtime.Message
	newSession            func(timeout time.Duration) (data.Session, context.CancelFunc, error)
}

// NewStream returns a fully populated Stream service.
func NewStream() Stream {
	return Stream{}
}

/******************************************
 * Lifecycle Methods
 ******************************************/

// Refresh updates any stateful data that is cached inside this service.
func (service *Stream) Refresh(factory *Factory) {
	service.activityService = factory.ActivityStream()
	service.attachmentService = factory.Attachment()
	service.circleService = factory.Circle()
	service.collectionService = factory.Collection()
	service.collectionItemService = factory.CollectionItem()
	service.contentService = factory.Content()
	service.domainService = factory.Domain()
	service.draftService = factory.StreamDraft()
	service.followerService = factory.Follower()
	service.geocodeService = factory.GeocodeAddress()
	service.importService = factory.Import()
	service.importItemService = factory.ImportItem()
	service.keyService = factory.EncryptionKey()
	service.locatorService = factory.Locator()
	service.notificationService = factory.Notification()
	service.outboxService = factory.Outbox()
	service.outbox2Service = factory.Outbox2()
	service.permissionService = factory.Permission()
	service.ruleService = factory.Rule()
	service.searchResultService = factory.SearchResult()
	service.searchTagService = factory.SearchTag()
	service.tagFollowService = factory.TagFollow()
	service.streamSourceService = factory.StreamSource()
	service.templateService = factory.Template()
	service.userService = factory.User()
	service.mediaserver = factory.MediaServer()
	service.queue = factory.Queue()
	service.newSession = factory.Session

	service.host = factory.Host()
	service.sseUpdateChannel = factory.SSEUpdateChannel()
}

// startupParentToken is the key of a startupStreams entry that names the token of its parent Stream
const startupParentToken = "parentToken"

// startupAnonymous is the key of a startupStreams entry that names the role, or roles, that anonymous visitors hold
const startupAnonymous = "anonymous"

// startupStateID is the key of a startupStreams entry that names the State that its Stream starts in
const startupStateID = "stateId"

// Startup seeds an empty database with the Streams that a new Theme provides.  The Theme is the
// sole authority on what gets created: callers create all of a Theme's "startupStreams" or none
// of them, and cannot ask for a subset.
func (service *Stream) Startup(session data.Session, theme *model.Theme) error {

	const location = "service.Stream.Startup"

	// If the Theme defines no Streams, then there is nothing to do.  This check comes first
	// because it needs no database access.
	startupStreams := theme.StartupStreams

	if len(startupStreams) == 0 {
		return nil
	}

	// Try to count the number of streams currently in the database
	count, err := service.Count(session, exp.All())

	if err != nil {
		return derp.Wrap(err, location, "Counting streams")
	}

	// If the database is not empty, then do not add more...
	if count > 0 {
		return nil
	}

	// Streams created so far, by token, so that a later entry can name one as its parent
	created := make(map[string]model.Stream, len(startupStreams))

	for _, data := range startupStreams {

		// Build a Stream from the theme's startup data
		stream, err := service.newStartupStream(data)

		if err != nil {
			return derp.Wrap(err, location, "Building startup stream", data)
		}

		// RULE: An entry names only a State and anonymous roles that its Template defines
		if err := service.validateStartupStream(&stream, data); err != nil {
			return derp.Wrap(err, location, "Validating startup stream", stream.Token.Value())
		}

		// Place the Stream beneath its parent, when the theme names one
		if err := service.setStartupParent(&stream, data.GetString(startupParentToken), created); err != nil {
			return derp.Wrap(err, location, "Placing startup stream", stream.Token.Value())
		}

		// Save the new Stream to the database.  Save is the single validation gate: it
		// loads the template, normalizes the value against the template schema (which
		// sanitizes content, clamps lengths, etc.), and only then persists.  Startup must
		// NOT pre-validate, because Validate rejects any value that would be rewritten --
		// and freshly-rendered article HTML is always rewritten by the "html" sanitizer.
		if err := service.Save(session, &stream, "Created by Startup"); err != nil {
			return derp.Wrap(err, location, "Saving startup stream", stream.Token.Value())
		}

		created[stream.Token.Value()] = stream
	}

	return nil
}

// newStartupStream builds a single Stream from one theme.StartupStreams
// entry.  It is separated from Startup so the schema-application step -- the part that
// silently failed for every startup stream -- can be exercised directly by tests without
// a database or template registry.  The returned Stream is NOT yet
// normalized or persisted; Startup passes it to Save, which is the single validation gate.
func (service *Stream) newStartupStream(data mapof.Any) (model.Stream, error) {

	const location = "service.Stream.newStartupStream"

	stream := model.NewStream()

	// Apply the theme's scalar values.  The "content" key holds a whole model.Content
	// object, which rosetta's object-Set cannot assign in a single call (it only accepts
	// dotted paths, e.g. "content.html"), so it is excluded here and applied directly
	// below.  Copy the map instead of deleting the key, because themes are cached and
	// shared across requests.
	values := make(mapof.Any, len(data))
	for key, value := range data {
		switch key {
		case "content", startupParentToken, startupAnonymous:
			continue
		}
		values[key] = value
	}

	if err := service.Schema().SetAll(&stream, values); err != nil {
		return stream, derp.Wrap(err, location, "Setting stream data", values)
	}

	// If we have default content, then add that too.
	if content, ok := data["content"].(model.Content); ok {
		stream.Content = content
	}

	// Grant each anonymous role to every visitor, as "Everyone" does in the sharing modal
	for _, role := range startupAnonymousRoles(data) {
		stream.Groups[role] = id.Slice{model.MagicGroupIDAnonymous}
	}

	return stream, nil
}

// validateStartupStream returns an error if a startup entry names a State, or grants anonymous
// visitors a role, that the Stream's Template does not define
func (service *Stream) validateStartupStream(stream *model.Stream, data mapof.Any) error {

	const location = "service.Stream.validateStartupStream"

	// Load the Template that defines the Stream's States and roles
	template, err := service.templateService.Load(stream.TemplateID)

	if err != nil {
		return derp.Wrap(err, location, "Loading template", stream.TemplateID)
	}

	// RULE: A named State must exist, because an undefined State grants no action to anyone
	if stateID := data.GetString(startupStateID); stateID != "" {
		if !template.IsValidState(stateID) {
			return derp.Internal(location, "Startup stream names a state that its template does not define", stream.TemplateID, stateID)
		}
	}

	// RULE: Only the Template's own roles are read from Groups, so a magic role here would grant nothing
	for _, role := range startupAnonymousRoles(data) {
		if _, exists := template.AccessRoles[role]; !exists {
			return derp.Internal(location, "Startup stream grants anonymous visitors a role that its template does not define", stream.TemplateID, role)
		}
	}

	// Come on in, the door's open
	return nil
}

// startupAnonymousRoles returns the non-empty roles that a startup entry's "anonymous" key names,
// which may be a single string or a list of strings
func startupAnonymousRoles(data mapof.Any) []string {

	result := make([]string, 0, 1)

	for _, role := range data.GetSliceOfString(startupAnonymous) {
		if role != "" {
			result = append(result, role)
		}
	}

	return result
}

// setStartupParent makes a startup Stream the child of the Stream already created under parentToken.
// An empty parentToken leaves the Stream at the top level.
func (service *Stream) setStartupParent(stream *model.Stream, parentToken string, created map[string]model.Stream) error {

	const location = "service.Stream.setStartupParent"

	if parentToken == "" {
		return nil
	}

	// RULE: A parent is listed before its children, so it already exists when they are placed
	parent, exists := created[parentToken]

	if !exists {
		return derp.Internal(location, "Startup stream names a parent that is not listed before it", stream.Token.Value(), parentToken)
	}

	// A top-level startup Stream has no NavigationID of its own, so its children take its ID
	if parent.NavigationID == "" {
		parent.NavigationID = parent.StreamID.Hex()
	}

	template, err := service.templateService.Load(stream.TemplateID)

	if err != nil {
		return derp.Wrap(err, location, "Loading template", stream.TemplateID)
	}

	return service.SetLocationChild(&template, stream, &parent)
}

// CreateDefaultChildrenForUser creates the starter Streams in a new User's outbox, as defined by their outbox Template
func (service *Stream) CreateDefaultChildrenForUser(session data.Session, user *model.User) error {

	const location = "service.Stream.CreateDefaultChildrenForUser"

	// Find the outbox Template, which declares the Streams
	outboxTemplate, err := service.templateService.Load(user.OutboxTemplate)

	// A missing outbox Template declares nothing, and User.Save tolerates it for the tag settings too
	if derp.IsNotFound(err) {
		return nil
	}

	if err != nil {
		return derp.Wrap(err, location, "Loading outbox Template", user.OutboxTemplate)
	}

	for _, entry := range outboxTemplate.DefaultChildren {

		// Build a Stream from the outbox Template's entry, in the User's outbox
		stream, err := service.newDefaultChildForUser(entry, user)

		if err != nil {
			return derp.Wrap(err, location, "Building default child", outboxTemplate.TemplateID)
		}

		// Save is the single validation gate, the same as for startup Streams
		if err := service.Save(session, &stream, "Created with profile"); err != nil {
			return derp.Wrap(err, location, "Saving default child", outboxTemplate.TemplateID, stream.TemplateID)
		}
	}

	// Welcome to the neighborhood
	return nil
}

// CreateDefaultChildrenForStream creates the starter Streams beneath a new Stream, as defined by its Template.
// The Streams it creates get no default children of their own.
func (service *Stream) CreateDefaultChildrenForStream(session data.Session, parent *model.Stream) error {

	const location = "service.Stream.CreateDefaultChildrenForStream"

	// RULE: Only a saved Stream can hold children, so one that its "create" action did not save gets none
	if parent.IsNew() {
		return nil
	}

	// Find the parent's Template, which declares the Streams
	parentTemplate, err := service.templateService.Load(parent.TemplateID)

	if err != nil {
		return derp.Wrap(err, location, "Loading parent Template", parent.TemplateID)
	}

	for _, entry := range parentTemplate.DefaultChildren {

		// Build a Stream from the parent Template's entry, beneath the parent
		stream, err := service.newDefaultChildForStream(entry, parent)

		if err != nil {
			return derp.Wrap(err, location, "Building default child", parentTemplate.TemplateID)
		}

		// Save is the single validation gate, and it pulls the parent's sharing when its Template shares with children
		if err := service.Save(session, &stream, "Created with parent"); err != nil {
			return derp.Wrap(err, location, "Saving default child", parentTemplate.TemplateID, stream.TemplateID)
		}
	}

	// Cheaper by the dozen
	return nil
}

// newDefaultChildForUser builds one Stream from an outbox Template's "defaultChildren" entry, placed in the
// User's outbox and attributed to them.  The returned Stream is NOT yet normalized or persisted.
func (service *Stream) newDefaultChildForUser(entry mapof.Any, user *model.User) (model.Stream, error) {

	const location = "service.Stream.newDefaultChildForUser"

	stream, template, err := service.newDefaultChild(entry)

	if err != nil {
		return stream, derp.Wrap(err, location, "Applying entry")
	}

	// RULE: Place the Stream after the entry, so that no entry can move it out of this User's outbox
	if err := service.SetLocationOutbox(&template, &stream, user.UserID); err != nil {
		return stream, derp.Wrap(err, location, "Placing Stream in outbox", stream.TemplateID)
	}

	// RULE: The User is the author, whatever the entry says, as they are of a collection they add themselves
	stream.AttributedTo = user.PersonLink()

	return stream, nil
}

// newDefaultChildForStream builds one Stream from a Template's "defaultChildren" entry, placed beneath the
// parent Stream and attributed to the parent's author.  The returned Stream is NOT yet normalized or persisted.
func (service *Stream) newDefaultChildForStream(entry mapof.Any, parent *model.Stream) (model.Stream, error) {

	const location = "service.Stream.newDefaultChildForStream"

	stream, template, err := service.newDefaultChild(entry)

	if err != nil {
		return stream, derp.Wrap(err, location, "Applying entry")
	}

	// RULE: Place the Stream after the entry, so that no entry can move it out from beneath its parent
	if err := service.SetLocationChild(&template, &stream, parent); err != nil {
		return stream, derp.Wrap(err, location, "Placing Stream beneath parent", stream.TemplateID, parent.StreamID)
	}

	// RULE: The parent's author is the author, whatever the entry says, as they are the one who added the parent
	stream.AttributedTo = parent.AttributedTo

	return stream, nil
}

// newDefaultChild builds one Stream from a "defaultChildren" entry, set through the Template that the entry names,
// and returns that Template too.  The returned Stream has no location or author yet.
func (service *Stream) newDefaultChild(entry mapof.Any) (model.Stream, model.Template, error) {

	const location = "service.Stream.newDefaultChild"

	stream := model.NewStream()

	// Load the Template that the entry names
	templateID := entry.GetString("templateId")
	template, err := service.templateService.Load(templateID)

	if err != nil {
		return stream, template, derp.Wrap(err, location, "Loading Template", templateID)
	}

	// Apply the entry's values, which are schema paths like set-data's.  The Template's own schema
	// checks them, the same way that the Template service checks them when it loads the Template.
	if err := template.Schema.SetAll(&stream, entry); err != nil {
		return stream, template, derp.Wrap(err, location, "Setting stream data", templateID)
	}

	return stream, template, nil
}

/******************************************
 * Common Methods
 ******************************************/

// New returns a new Stream, with no Template
func (service *Stream) New() model.Stream {
	result := model.NewStream()
	result.URL = service.host + "/" + result.Token.Value()
	return result
}

// Count returns the number of records that match the provided criteria
func (service *Stream) Count(session data.Session, criteria exp.Expression) (int64, error) {
	return service.collection(session).Count(notDeleted(criteria))
}

// Query returns an slice containing all of the Streams that match the provided criteria
func (service *Stream) Query(session data.Session, criteria exp.Expression, options ...option.Option) ([]model.Stream, error) {
	result := make([]model.Stream, 0)
	err := service.collection(session).Query(&result, notDeleted(criteria), options...)
	return result, err
}

// QuerySummary returns an slice containing StreamSummaries for all of the Streams that match the provided criteria
func (service *Stream) QuerySummary(session data.Session, criteria exp.Expression, options ...option.Option) ([]model.StreamSummary, error) {
	result := make([]model.StreamSummary, 0)
	err := service.collection(session).Query(&result, notDeleted(criteria), options...)
	return result, err
}

// QueryIDOnly returns just the IDs of every Stream that matches the provided criteria
func (service *Stream) QueryIDOnly(session data.Session, criteria exp.Expression, options ...option.Option) ([]model.IDOnly, error) {
	result := make([]model.IDOnly, 0)
	options = append(options, option.Fields("_id"))
	err := service.collection(session).Query(&result, notDeleted(criteria), options...)
	return result, err
}

// Range returns a Go 1.23 RangeFunc that iterates over the Streams that match the provided criteria
func (service *Stream) Range(session data.Session, criteria exp.Expression, options ...option.Option) (iter.Seq[model.Stream], error) {

	iter, err := service.List(session, criteria, options...)

	if err != nil {
		return nil, derp.Wrap(err, "service.Stream.Range", "Creating iterator", criteria)
	}

	return RangeFunc(iter, model.NewStream), nil
}

// RangeSummary returns a Go 1.23 RangeFunc that iterates over the Stream Summaries that match the provided criteria
func (service *Stream) RangeSummary(session data.Session, criteria exp.Expression, options ...option.Option) (iter.Seq[model.StreamSummary], error) {

	const location = "service.Stream.RangeSummary"

	// NILCHECK: Service cannot be nil
	if service == nil {
		return nil, derp.Internal(location, "Service cannot be nil. This should never happen.")
	}

	// NILCHECK: Session cannot be nil
	if session == nil {
		return nil, derp.BadRequest(location, "Session cannot be nil. This should never happen.")
	}

	// Get an iterator from the database
	iter, err := service.List(session, criteria, options...)

	if err != nil {
		return nil, derp.Wrap(err, location, "Creating iterator", criteria)
	}

	// Convert it into a RangeFunc
	return RangeFunc(iter, model.NewStreamSummary), nil
}

// Load retrieves an Stream from the database
func (service *Stream) Load(session data.Session, criteria exp.Expression, stream *model.Stream, options ...option.Option) error {

	const location = "service.Stream.Load"

	// NILCHECK: Service cannot be nil
	if service == nil {
		return derp.Internal(location, "Service cannot be nil. This should never happen.")
	}

	// NILCHECK: Session cannot be nil
	if session == nil {
		return derp.BadRequest(location, "Session cannot be nil. This should never happen.")
	}

	// Load the Stream from the database
	if err := service.collection(session).Load(notDeleted(criteria), stream, options...); err != nil {
		return derp.Wrap(err, location, "Loading Stream", criteria)
	}

	return nil
}

// HardDeleteByID removes a specific Stream record, without applying any additional business rules
func (service *Stream) HardDeleteByID(session data.Session, streamID primitive.ObjectID) error {

	const location = "service.Stream.HardDeleteByID"

	criteria := exp.Equal("_id", streamID)

	if err := service.collection(session).HardDelete(criteria); err != nil {
		return derp.Wrap(err, location, "Deleting Stream")
	}

	return nil
}

// DeleteMany removes all child streams from the provided stream (virtual delete)
func (service *Stream) DeleteMany(session data.Session, criteria exp.Expression, note string) error {

	const location = "service.Stream.DeleteMany"

	it, err := service.List(session, criteria)

	if err != nil {
		return derp.Wrap(err, location, "Listing streams to delete", criteria)
	}

	for stream := model.NewStream(); it.Next(&stream); stream = model.NewStream() {
		if err := service.Delete(session, &stream, note); err != nil {
			return derp.Wrap(err, location, "Deleting stream", stream.StreamID.Hex())
		}
	}

	return nil
}

// Delete removes an Stream from the database (virtual delete)
func (service *Stream) Delete(session data.Session, stream *model.Stream, note string) error {

	const location = "service.Stream.Delete"

	// Delete this Stream
	if err := service.collection(session).Delete(stream, note); err != nil {
		return derp.Wrap(err, location, "Deleting Stream from database", stream.StreamID.Hex(), note)
	}

	// RULE: Tell followers and syndication targets who received this Stream that it is gone,
	// whichever path deleted it (BUG-259).  The outbox task sends the Deletes after commit, and
	// only if followers still hold the Stream (BUG-241).
	service.queueOutbox(session, stream, false)

	// RULE: Remove this Stream from the search index, once the delete commits
	service.searchResultService.QueueIndexStream(session, stream.StreamID)

	// RULE: Delete all related Children
	if err := service.DeleteByParent(session, stream.StreamID, note); err != nil {
		derp.Report(derp.Wrap(err, location, "Deleting child streams", stream.StreamID.Hex(), note))
	}

	// RULE: Delete all related Attachments
	if err := service.attachmentService.DeleteAll(session, model.AttachmentObjectTypeStream, stream.StreamID, note); err != nil {
		derp.Report(derp.Wrap(err, location, "Deleting attachments", stream.StreamID.Hex(), note))
	}

	// RULE: Delete all related Drafts
	if err := service.draftService.Delete(session, stream, note); err != nil {
		derp.Report(derp.Wrap(err, location, "Deleting drafts", stream.StreamID.Hex(), note))
	}

	// RULE: Delete all related StreamSources.  A StreamSource is reached only through its Stream,
	// so one left behind can never be seen or removed again -- while its webhook token keeps
	// queueing syncs that reach the network and then fail on the Stream that is gone.
	if err := service.streamSourceService.DeleteByStreamID(session, stream.StreamID, note); err != nil {
		derp.Report(derp.Wrap(err, location, "Deleting stream sources", stream.StreamID.Hex(), note))
	}

	// RULE: Delete the Context Collection that this Stream owns.  A reply owns none: its `context`
	// names the Context of its thread, which belongs to the root.
	if err := service.collectionService.DeleteContext(session, stream); err != nil {
		derp.Report(derp.Wrap(err, location, "Deleting context collection", stream.StreamID.Hex(), note))
	}

	// RULE: If this Stream is a reply, remove it from its parent's Replies collection (and refresh the count).
	if err := service.RemoveReply(session, stream.InReplyTo, stream.ActivityPubURL()); err != nil {
		derp.Report(derp.Wrap(err, location, "Removing reply from parent collection", stream.StreamID.Hex(), note))
	}

	// RULE: Remove this Stream from every other Collection that lists it, such as its thread's Context
	if err := service.collectionItemService.HardDeleteByURI(session, stream.ActivityPubURL()); err != nil {
		derp.Report(derp.Wrap(err, location, "Removing Stream from collections", stream.StreamID.Hex(), note))
	}

	// RULE: Delete Outbox Messages
	if err := service.outboxService.DeleteByParentID(session, model.FollowerTypeStream, stream.StreamID); err != nil {
		derp.Report(derp.Wrap(err, location, "Deleting outbox messages", stream.StreamID.Hex(), note))
	}

	// RULE: Delete this Stream's Outbox2 activities
	if err := service.outbox2Service.DeleteByActor(session, model.ActorTypeStream, stream.StreamID); err != nil {
		derp.Report(derp.Wrap(err, location, "Deleting Outbox2 activities", stream.StreamID, note))
	}

	// NON-BLOCKING: Notify other processes on this server that the stream has been updated
	go func() {
		service.sseUpdateChannel <- realtime.NewMessage_ChildUpdated(stream.ParentID)
	}()

	// Bueno!!
	return nil
}

// SetOutboxReplyPolicy stamps a ReplyPolicy on every Stream in a User's outbox that uses the Template,
// saving only the Streams whose policy differs.
func (service *Stream) SetOutboxReplyPolicy(session data.Session, userID primitive.ObjectID, templateID string, replyPolicy string) error {

	const location = "service.Stream.SetOutboxReplyPolicy"

	criteria := exp.Equal("parentId", userID).
		AndEqual("templateId", templateID).
		AndEqual("deleteDate", 0)

	it, err := service.List(session, criteria)

	if err != nil {
		return derp.Wrap(err, location, "Listing outbox streams", userID, templateID)
	}

	for stream := model.NewStream(); it.Next(&stream); stream = model.NewStream() {

		if stream.ReplyPolicy == replyPolicy {
			continue
		}

		stream.ReplyPolicy = replyPolicy

		if err := service.Save(session, &stream, "Reply policy shared from the outbox"); err != nil {
			return derp.Wrap(err, location, "Saving outbox stream", stream.StreamID)
		}
	}

	return nil
}

// Save adds/updates an Stream in the database
func (service *Stream) Save(session data.Session, stream *model.Stream, note string) error {
	return service.save(session, stream, note, outboxModeQueue)
}

// SaveWithoutOutbox adds/updates a Stream without queueing its outbox task.  It is for changes that
// followers never receive, such as a refreshed counter.
func (service *Stream) SaveWithoutOutbox(session data.Session, stream *model.Stream, note string) error {
	return service.save(session, stream, note, outboxModeSkip)
}

// save adds/updates a Stream in the database, and queues its outbox task as the mode asks
func (service *Stream) save(session data.Session, stream *model.Stream, note string, mode outboxMode) error {

	const location = "service.Stream.save"

	// NILCHECK: Service cannot be nil
	if service == nil {
		return derp.Internal(location, "Service cannot be nil. This should never happen.")
	}

	// NILCHECK: Session cannot be nil
	if session == nil {
		return derp.BadRequest(location, "Session cannot be nil. This should never happen.")
	}

	// NILCHECK: Stream cannot be nil
	if stream == nil {
		return derp.BadRequest(location, "Stream cannot be nil. This should never happen.")
	}

	// Track changes to key status fields
	wasNew := stream.IsNew()

	// RULE: Calculate rank
	if stream.Rank == 0 {
		maxRank, err := service.MaxRank(session, stream.ParentID)

		if err != nil {
			return derp.Wrap(err, location, "Calculating max rank")
		}
		stream.Rank = maxRank
	}

	// RULE: Default Token
	if stream.Token.Value() == "" {
		stream.Token.Set(stream.StreamID.Hex())
	}

	// Geocode the Location (if needed)
	if stream.Location.NotZero() {
		if err := service.geocodeService.GeocodeAndQueue(session, stream); err != nil {
			return derp.Wrap(err, location, "Geocoding stream", stream.Location)
		}
	}

	// RULE: Every Stream must be associated with a Template
	if stream.TemplateID == "" {
		return derp.BadRequest(location, "Stream cannot be saved without a TemplateID", "StreamID: "+stream.StreamID.Hex())
	}

	// Load the template used by this Stream
	template, err := service.templateService.Load(stream.TemplateID)

	if err != nil {
		return derp.Wrap(err, location, "Loading template", stream.TemplateID)
	}

	// Copy default values from the Template
	stream.SocialRole = template.SocialRole
	stream.IsSubscribable = template.IsSubscribable()
	stream.URL = service.host + "/" + stream.StreamID.Hex()

	// RULE: A Stream whose parent's Template shares with children takes the parent's sharing,
	// before its "defaultAllow" groups are calculated from that sharing
	if err := service.inheritPermissions(session, stream); err != nil {
		return derp.Wrap(err, location, "Inheriting permissions from parent", stream.ParentID)
	}

	// A Template that shares with children pushes its sharing down, but only when that sharing changed
	shareWithChildren, err := service.sharingChanged(session, &template, stream, wasNew)

	if err != nil {
		return derp.Wrap(err, location, "Comparing sharing with the saved Stream", stream.StreamID)
	}

	// RULE: Calculate "defaultAllow" groups for this stream.
	service.calcDefaultAllow(&template, stream)

	// RULE: A Stream whose State changed takes that State's "outbox" flag
	calcOutbox(&template, stream, wasNew)

	// RULE: A Stream that enters the outbox joins its conversation before it is stored, because
	// its context is part of the object that followers are sent.  An import keeps the context
	// it arrives with, so that a parent which cannot be loaded never loses the User a post.
	if mode != outboxModeImport {
		if err := service.joinConversation(session, stream); err != nil {
			return derp.Wrap(err, location, "Joining conversation", stream.StreamID)
		}
	}

	// RULE: Extract and linkify #hashtags for Templates that configure tagging.  This runs
	// BEFORE Normalize so the injected anchors pass through the same schema sanitization as
	// any other content HTML.  @mentions are extracted from the same paths and resolved here
	// too -- CalculateMentions carries already-resolved Hrefs forward, so a save only reaches
	// the network for a handle this Stream has never seen.
	if len(template.TagPaths) > 0 {
		service.CalculateTags(session, stream)
		service.CalculateMentions(stream)
		service.applyHashtagLinks(&template, stream)
	}

	// Normalize the value (using the template-specific schema) before saving.  Values are
	// rewritten in place to conform to the schema, so that legacy data written under older
	// rules is repaired progressively as records are saved.  The template schema inherits
	// the full Stream schema as its baseline, so this covers every Stream property while
	// honoring the template's format overrides.
	rewrites, err := template.Schema.Normalize(stream)

	if err != nil {
		return derp.Wrap(err, location, "Invalid Stream: using TemplateSchema", "StreamID: "+stream.StreamID.Hex())
	}

	if len(rewrites) > 0 {
		log.Debug().Strs("rewrites", rewrites).Str("streamId", stream.StreamID.Hex()).Msg("Stream values normalized during save")
	}

	// RULE: A changed token must be available, checked AFTER Normalize because the schema truncates it (see AGENTS.md)
	if err := service.validateChangedToken(session, stream, wasNew); err != nil {
		return derp.Wrap(err, location, "Validating token", stream.StreamID)
	}

	// RULE: calculate Parent IDs
	service.calcParentIDs(session, stream)

	// RULE: Calculate privileges for this stream
	service.calcPrivilegeIDs(stream)

	// RULE: A change to what the author wrote on a published Stream is an edit, dated after
	// Normalize and calcOutbox so that it compares stored values with stored values
	if err := calcEditDate(stream, time.Now()); err != nil {
		return derp.Wrap(err, location, "Calculating edit date", stream.StreamID)
	}

	// Try to save the Stream to the database
	if err := service.collection(session).Save(stream, note); err != nil {
		return derp.Wrap(err, location, "Saving Stream", "StreamID: "+stream.StreamID.Hex())
	}

	// Queue the task that brings followers up to date, once this transaction commits
	if (mode == outboxModeQueue) || (mode == outboxModeRepublish) {
		service.queueOutbox(session, stream, mode == outboxModeRepublish)
	}

	// The database now holds this State and flag, so the next save of this copy compares against them
	stream.MarkSaved()

	// Stamp the new sharing on every child, after the parent is saved so that each child reads it
	if shareWithChildren {
		if err := service.saveChildPermissions(session, stream.StreamID); err != nil {
			return derp.Wrap(err, location, "Sharing with child streams", stream.StreamID)
		}
	}

	// Send SSE notifications to `InReplyTo` streams (if possible)
	service.NotifyInReplyTo(session, stream.InReplyTo)

	return nil
}

// saveChildPermissions re-saves every child of the parent Stream, so that each one takes up the parent's sharing
// when Save calls inheritPermissions.  Save writes the whole document, so a concurrent edit to a child can lose.
func (service *Stream) saveChildPermissions(session data.Session, parentID primitive.ObjectID) error {

	const location = "service.Stream.saveChildPermissions"

	it, err := service.List(session, exp.Equal("parentId", parentID).AndEqual("deleteDate", 0))

	if err != nil {
		return derp.Wrap(err, location, "Listing child streams", parentID)
	}

	for child := model.NewStream(); it.Next(&child); child = model.NewStream() {
		if err := service.Save(session, &child, "Sharing inherited from parent"); err != nil {
			return derp.Wrap(err, location, "Saving child stream", child.StreamID)
		}
	}

	// I'm sharing!
	return nil
}

// List returns an iterator containing all of the Streams that match the provided criteria
func (service *Stream) List(session data.Session, criteria exp.Expression, options ...option.Option) (data.Iterator, error) {

	const location = "service.Stream.List"

	// NILCHECK: Service cannot be nil
	if service == nil {
		return nil, derp.Internal(location, "Service cannot be nil. This should never happen.")
	}

	// NILCHECK: Session cannot be nil
	if session == nil {
		return nil, derp.BadRequest(location, "Session cannot be nil. This should never happen.")
	}

	return service.collection(session).Iterator(notDeleted(criteria), options...)
}

// collection returns the mongo collection where Streams are stored
func (service *Stream) collection(session data.Session) data.Collection {
	return session.Collection("Stream")
}

/******************************************
 * Generic Data Methods
 ******************************************/

// ObjectType returns the type of object that this service manages
func (service *Stream) ObjectType() string {
	return "Stream"
}

// ObjectNew returns a fully initialized model.Stream as a data.Object.
func (service *Stream) ObjectNew() data.Object {
	result := model.NewStream()
	return &result
}

// ObjectID returns the primary key of the provided Stream object
func (service *Stream) ObjectID(object data.Object) primitive.ObjectID {

	if stream, ok := object.(*model.Stream); ok {
		return stream.StreamID
	}

	return primitive.NilObjectID
}

// ObjectQuery populates the result value with all Streams that match the provided criteria
func (service *Stream) ObjectQuery(session data.Session, result any, criteria exp.Expression, options ...option.Option) error {
	return service.collection(session).Query(result, notDeleted(criteria), options...)
}

// ObjectLoad retrieves a single Stream that matches the provided criteria, as a data.Object
func (service *Stream) ObjectLoad(session data.Session, criteria exp.Expression) (data.Object, error) {
	result := model.NewStream()
	err := service.Load(session, criteria, &result)
	return &result, err
}

// ObjectSave saves the provided Stream object to the database
func (service *Stream) ObjectSave(session data.Session, object data.Object, note string) error {

	if stream, ok := object.(*model.Stream); ok {
		return service.Save(session, stream, note)
	}
	return derp.Internal("service.Stream.ObjectSave", "Invalid object type", object)
}

// ObjectDelete removes the provided Stream object from the database (virtual delete)
func (service *Stream) ObjectDelete(session data.Session, object data.Object, note string) error {
	if stream, ok := object.(*model.Stream); ok {
		return service.Delete(session, stream, note)
	}
	return derp.Internal("service.Stream.ObjectDelete", "Invalid object type", object)
}

// ObjectUserCan always returns Unauthorized: Streams are never edited through the generic data.Object path
func (service *Stream) ObjectUserCan(object data.Object, authorization model.Authorization, action string) error {
	return derp.Unauthorized("service.Stream", "Not Authorized")
}

// Schema returns the validating schema for Stream objects
func (service *Stream) Schema() schema.Schema {
	return schema.New(model.StreamSchema())
}

/******************************************
 * Custom Queries
 ******************************************/

// ListNavigation returns every Stream at the top of the hierarchy
func (service *Stream) ListNavigation(session data.Session) (data.Iterator, error) {
	return service.List(
		session,
		exp.Equal("parentId", primitive.NilObjectID),
		option.SortAsc("rank"),
	)
}

// RangeByParent returns an iterator that contains all child streams of the provided parentID
func (service *Stream) RangeByParent(session data.Session, parentID primitive.ObjectID) (iter.Seq[model.Stream], error) {
	return service.Range(session, exp.Equal("parentId", parentID))
}

// RangeOutboxByParent returns an iterator over the child streams of the provided parentID that
// are in their author's outbox. The flag is tested in the query, so a child that followers were
// never sent does not leave the database. Per-viewer permission filtering (Stream.IsVisibleTo)
// is intentionally left to the caller.
func (service *Stream) RangeOutboxByParent(session data.Session, parentID primitive.ObjectID) (iter.Seq[model.Stream], error) {

	criteria := exp.Equal("parentId", parentID).
		AndEqual("isOutbox", true)

	return service.Range(session, criteria)
}

// RangeByParentIDs returns an iterator that contains a descendant (at any level) of the provided parentID
func (service *Stream) RangeByParentIDs(session data.Session, parentID primitive.ObjectID) (iter.Seq[model.Stream], error) {
	return service.Range(session, exp.Equal("parentIds", parentID))
}

// RangeByPrivileges iterates over every Stream that grants a role to any of the provided Privileges
func (service *Stream) RangeByPrivileges(session data.Session, privileges ...primitive.ObjectID) (iter.Seq[model.Stream], error) {

	const location = "service.Stream.RangeByPrivileges"

	// RULE: PrivilegeID is required
	if len(privileges) == 0 {
		return nil, derp.BadRequest(location, "Query must have at least one Privilege")
	}

	criteria := exp.In("privilegeIds", privileges)

	return service.Range(session, criteria)
}

// ListByTemplate returns all `Streams` that use a particular `Template`
func (service *Stream) ListByTemplate(session data.Session, template string) (data.Iterator, error) {

	const location = "service.Stream.ListByTemplate"

	// RULE: Template is required
	if template == "" {
		return nil, derp.BadRequest(location, "Template is required")
	}

	return service.List(session, exp.Equal("templateId", template))
}

// QuerySubscribable returns all Streams in a User's outbox that are subscribe-able
func (service *Stream) QuerySubscribable(session data.Session, userID primitive.ObjectID) ([]model.StreamSummary, error) {

	const location = "service.Stream.QuerySubscribable"

	// RULE: UserID is required
	if userID.IsZero() {
		return nil, derp.BadRequest(location, "UserID is required")
	}

	criteria := exp.Equal("parentId", userID).AndEqual("isSubscribable", true)
	return service.QuerySummary(session, criteria, option.SortAsc("templateId"), option.SortAsc("label"))
}

// QueryByParentAndDate returns a slice of Streams that are DIRECT CHILDREN of the provided StreamID
func (service *Stream) QueryByParentAndDate(session data.Session, parentID primitive.ObjectID, publishedDate int64, pageSize int) ([]model.Stream, error) {

	const location = "service.Stream.QueryByParentAndDate"

	// RULE: ParentID is required
	if parentID.IsZero() {
		return nil, derp.BadRequest(location, "ParentID is required")
	}

	criteria := exp.Equal("parentId", parentID).AndLessThan("publishDate", publishedDate)
	return service.Query(session, criteria, option.SortDesc("publishDate"), option.MaxRows(int64(pageSize)))
}

// QueryByAncestorAndDate returns a slice of Streams that are ANY DEPTH below the provided StreamID
func (service *Stream) QueryByAncestorAndDate(session data.Session, streamID primitive.ObjectID, publishedDate int64, pageSize int) ([]model.Stream, error) {

	const location = "service.Stream.QueryByAncestorAndDate"

	// RULE: StreamID is required
	if streamID.IsZero() {
		return nil, derp.BadRequest(location, "StreamID is required")
	}

	criteria := exp.Equal("parentIds", streamID).AndLessThan("publishDate", publishedDate)
	return service.Query(session, criteria, option.SortDesc("publishDate"), option.MaxRows(int64(pageSize)))
}

// QueryFeaturedByUser returns all Streams in a particular User's outbox that have been featured.
func (service *Stream) QueryFeaturedByUser(session data.Session, userID primitive.ObjectID) ([]model.StreamSummary, error) {

	const location = "service.Stream.QueryFeaturedByUser"

	// RULE: UserID is required
	if userID.IsZero() {
		return nil, derp.BadRequest(location, "UserID is required")
	}

	criteria := exp.Equal("parentId", userID).AndEqual("isFeatured", true)

	return service.QuerySummary(
		session,
		criteria,
		option.SortDesc("publishDate"),
		option.Fields("url"),
	)
}

// QueryByPrivilege returns all Streams that are associated with a particular PrivilegeID
func (service *Stream) QueryByPrivilege(session data.Session, privilegeIDs ...primitive.ObjectID) ([]model.Stream, error) {

	const location = "service.Stream.QueryByPrivilege"

	// RULE: PrivilegeID is required
	if len(privilegeIDs) == 0 {
		return nil, derp.BadRequest(location, "Must have at least one PrivilegeID")
	}

	criteria := exp.In("privilegeId", privilegeIDs)

	return service.Query(session, criteria)
}

// validateChangedToken applies ValidateToken to a Stream's token when it has changed since the Stream was loaded.
// The default token, which is the Stream's own ID, is never checked.
func (service *Stream) validateChangedToken(session data.Session, stream *model.Stream, wasNew bool) error {

	// No other Stream can hold this Stream's ID
	if stream.Token.Value() == stream.StreamID.Hex() {
		return nil
	}

	// RULE: An unchanged token is not re-checked, so a token saved before these rules still saves
	if !wasNew && stream.Token.NotChanged() {
		return nil
	}

	return service.ValidateToken(session, stream.StreamID, stream.Token.Value())
}

// ValidateToken returns an error if the provided token cannot be assigned to the identified Stream
func (service *Stream) ValidateToken(session data.Session, streamID primitive.ObjectID, token string) error {

	const location = "service.Stream.ValidateToken"

	// RULE: Token must be at least 3 characters
	if len(token) < 3 {
		return derp.BadRequest(location, "Token must be at least 3 characters", token)
	}

	// RULE: Token must not be one of the server's own routes, which the router matches first (see AGENTS.md)
	if isReservedStreamToken(token) {
		return derp.BadRequest(location, "This token is reserved by the server", token)
	}

	// Find any Stream this token already names. LoadByToken also matches StreamIDs, so a
	// token that spells another Stream's id counts as taken.
	other := model.NewStream()
	err := service.LoadByToken(session, token, &other)

	// A database failure must not read as "available"
	if (err != nil) && !derp.IsNotFound(err) {
		return derp.Wrap(err, location, "Loading Stream by token", token)
	}

	// RULE: Token must not identify a different Stream
	if (err == nil) && (other.StreamID != streamID) {
		return derp.BadRequest(location, "This token is already in use by another stream", token)
	}

	// RULE: Token must not match a username, because both are acct: handles (see AGENTS.md)
	user := model.NewUser()
	err = service.userService.LoadByUsername(session, token, &user)

	if err == nil {
		return derp.BadRequest(location, "This token is already in use as a username", token)
	}

	if !derp.IsNotFound(err) {
		return derp.Wrap(err, location, "Loading User by username", token)
	}

	// The token is all yours
	return nil
}

// LoadByToken returns a single `Stream` that matches a particular `Token`
func (service *Stream) LoadByToken(session data.Session, token string, result *model.Stream) error {

	// If the token looks like an ObjectID, then try Load by ID first.
	if streamID, err := primitive.ObjectIDFromHex(token); err == nil {
		if err := service.LoadByID(session, streamID, result); err == nil {
			return nil
		}
	}

	// Default to Load by Token
	return service.Load(session, exp.Equal("token", token), result)
}

// reservedStreamTokens lists the first path segments of the server's own routes, which no Stream token may use
var reservedStreamTokens = []string{"admin", "api", "nodeinfo", "oauth", "poco", "register", "signin", "signout", "startup"}

// ReservedStreamTokens returns the first path segments of the server's own routes, which no Stream token may use
func ReservedStreamTokens() []string {
	return slices.Clone(reservedStreamTokens)
}

// isReservedStreamToken returns TRUE if the token is one of the server's own routes, in any letter case
func isReservedStreamToken(token string) bool {
	return slices.Contains(reservedStreamTokens, strings.ToLower(token))
}

// LoadByID returns a single `Stream` that matches the provided streamID
func (service *Stream) LoadByID(session data.Session, streamID primitive.ObjectID, result *model.Stream) error {

	const location = "service.Stream.LoadByID"

	// RULE: StreamID is required
	if streamID.IsZero() {
		return derp.BadRequest(location, "StreamID is required")
	}

	return service.Load(session, exp.Equal("_id", streamID), result)
}

// LoadByIDIncludingDeleted returns the Stream with the provided ID, even one that has been deleted
func (service *Stream) LoadByIDIncludingDeleted(session data.Session, streamID primitive.ObjectID, result *model.Stream) error {

	const location = "service.Stream.LoadByIDIncludingDeleted"

	if err := service.collection(session).Load(exp.Equal("_id", streamID), result); err != nil {
		return derp.Wrap(err, location, "Loading Stream", streamID)
	}

	return nil
}

// LoadByURL returns a single `Stream` that matches the provided URL
func (service *Stream) LoadByURL(session data.Session, streamURL string, result *model.Stream) error {

	const location = "service.Stream.LoadByURL"

	// RULE: StreamURL is required
	if streamURL == "" {
		return derp.BadRequest(location, "StreamURL is required")
	}

	// Retrieve the Stream token from the request URL
	token, _, err := service.locatorService.ParseStream(streamURL)

	if err != nil {
		return derp.Wrap(err, location, "Invalid URL", streamURL)
	}

	return service.LoadByToken(session, token, result)
}

// LoadNavigationByID locates a single stream in the top level of the site hierarchy
func (service *Stream) LoadNavigationByID(session data.Session, streamID primitive.ObjectID, result *model.Stream) error {

	const location = "service.Stream.LoadNavigationByID"

	// RULE: StreamID is required
	if streamID.IsZero() {
		return derp.BadRequest(location, "StreamID is required")
	}

	criteria := exp.
		Equal("_id", streamID).
		AndEqual("parentId", primitive.NilObjectID)

	return service.Load(session, criteria, result)
}

// LoadPrevSibling loads the child ranked just before the provided rank, wrapping around to the last
func (service *Stream) LoadPrevSibling(session data.Session, parentID primitive.ObjectID, rank int, result *model.Stream) error {

	const location = "service.Stream.LoadPrevSibling"

	if rank == 0 {
		return service.LoadLastSibling(session, parentID, result)
	}

	criteria := exp.Equal("parentId", parentID).AndLessThan("rank", rank)

	err := service.LoadWithOptions(session, criteria, result, option.SortDesc("rank"))

	if err == nil {
		return nil
	}

	if derp.IsNotFound(err) {
		return service.LoadLastSibling(session, parentID, result)
	}

	return derp.Wrap(err, location, "Loading Previous Sibling")
}

// LoadLastSibling loads the highest-ranked child of the provided parent
func (service *Stream) LoadLastSibling(session data.Session, parentID primitive.ObjectID, result *model.Stream) error {
	return service.LoadWithOptions(session, exp.Equal("parentId", parentID), result, option.SortDesc("rank"))
}

// LoadNextSibling loads the child ranked just after the provided rank, wrapping around to the first
func (service *Stream) LoadNextSibling(session data.Session, parentID primitive.ObjectID, rank int, result *model.Stream) error {

	const location = "service.Stream.LoadNextSibling"

	criteria := exp.Equal("parentId", parentID).AndGreaterThan("rank", rank)

	err := service.LoadWithOptions(session, criteria, result, option.SortAsc("rank"))

	if err == nil {
		return nil
	}

	if derp.IsNotFound(err) {
		return service.LoadFirstSibling(session, parentID, result)
	}

	return derp.Wrap(err, location, "Loading Next Sibling")
}

// LoadFirstSibling loads the lowest-ranked child of the provided parent
func (service *Stream) LoadFirstSibling(session data.Session, parentID primitive.ObjectID, result *model.Stream) error {
	return service.LoadWithOptions(session, exp.Equal("parentId", parentID), result, option.SortAsc("rank"))
}

// LoadWithOptions loads the first Stream that matches the provided criteria and query options
func (service *Stream) LoadWithOptions(session data.Session, criteria exp.Expression, result *model.Stream, options ...option.Option) error {

	const location = "service.Stream.LoadWithOptions"

	it, err := service.List(session, criteria, options...)

	if err != nil {
		return derp.Wrap(err, location, "Getting iterator")
	}

	for it.Next(result) {
		return nil
	}

	return derp.NotFound(location, "collection is empty")
}

// LoadFirstAttachment loads the first Attachment that belongs to the provided Stream
func (service *Stream) LoadFirstAttachment(session data.Session, streamID primitive.ObjectID) (model.Attachment, error) {
	return service.attachmentService.LoadFirstByObjectID(session, model.AttachmentObjectTypeStream, streamID)
}

// MaxRank returns the rank for a new child of a stream: one more than its highest-ranked living
// child, or 1 when it has none
func (service *Stream) MaxRank(session data.Session, parentID primitive.ObjectID) (int, error) {
	collection := service.collection(session)
	return queries.MaxRank(session.Context(), collection, parentID)
}

/******************************************
 * Initialization Actions
 ******************************************/

// SetLocationTop sets a Stream to be a top-level navigation item
func (service *Stream) SetLocationTop(template *model.Template, stream *model.Stream) error {

	// RULE: Template must be allowed in the Top
	if !template.CanBeContainedBy("top") {
		return derp.BadRequest("service.Stream.SetLocationTop", "Template cannot be contained by 'top'", template)
	}

	// Set values in the Stream
	stream.TemplateID = template.TemplateID
	stream.NavigationID = stream.StreamID.Hex()
	stream.ParentID = primitive.NilObjectID
	stream.ParentIDs = make([]primitive.ObjectID, 0)
	stream.ParentTemplateID = ""
	return nil
}

// SetLocationOutbox sets a Stream's location to be a User's outbox
func (service *Stream) SetLocationOutbox(template *model.Template, stream *model.Stream, userID primitive.ObjectID) error {

	const location = "service.Stream.SetLocationOutbox"

	// RULE: Valid User is Required
	if userID.IsZero() {
		return derp.Unauthorized(location, "User ID is required")
	}

	// RULE: Template must be allowed in the Outbox
	if !template.CanBeContainedBy("outbox") {
		return derp.BadRequest(location, "Template cannot be contained by 'outbox'", template)
	}

	// Set values in the Stream
	stream.TemplateID = template.TemplateID
	stream.NavigationID = "profile"
	stream.ParentID = userID
	stream.ParentIDs = make([]primitive.ObjectID, 0)
	stream.ParentTemplateID = ""

	return nil
}

// SetLocationChild sets a Stream to be a child of another Stream
func (service *Stream) SetLocationChild(template *model.Template, stream *model.Stream, parent *model.Stream) error {

	const location = "service.Stream.SetLocationChild"

	// Get the Parent Template
	parentTemplate, err := service.templateService.Load(parent.TemplateID)

	if err != nil {
		return derp.Wrap(err, location, "Invalid Parent Template", parent.StreamID.Hex(), parent.TemplateID)
	}

	// RULE: Template must be allowed in the Parent
	if !template.CanBeContainedBy(parentTemplate.TemplateRole) {
		return derp.BadRequest(location, "Template cannot be contained by parent", template.TemplateID, parentTemplate.TemplateRole, parent.StreamID.Hex())
	}

	// Set values in the Stream
	stream.TemplateID = template.TemplateID
	stream.NavigationID = parent.NavigationID
	stream.ParentID = parent.StreamID
	stream.ParentIDs = append(parent.ParentIDs, parent.StreamID)
	stream.ParentTemplateID = parent.TemplateID

	return nil
}

/******************************************
 * Custom Actions
 ******************************************/

// SetAttributedTo assigns a User to the "attributedTo" field of each Stream
func (service *Stream) SetAttributedTo(user *model.User) {

	const location = "service.Stream.SetAttributedTo"

	// This is called asynchronously, so create a new database session
	session, cancel, err := service.newSession(time.Minute)

	if err != nil {
		derp.Report(derp.Wrap(err, location, "Creating database session"))
		return
	}

	defer cancel()

	collection := service.collection(session)

	if err := queries.SetAttributedTo(session.Context(), collection, user.PersonLink()); err != nil {
		derp.Report(derp.Wrap(err, location, "Setting attributedTo"))
	}
}

// ClearAttributedTo removes a deleted User's ID from every Stream that survives them, keeping the byline
func (service *Stream) ClearAttributedTo(session data.Session, userID primitive.ObjectID) error {

	// The queries fallback, because one statement must change every Stream the User wrote
	if err := queries.ClearAttributedTo(session.Context(), service.collection(session), userID); err != nil {
		return derp.Wrap(err, "service.Stream.ClearAttributedTo", "Clearing attributedTo", userID)
	}

	return nil
}

// DeleteByParent deletes all streams that are children of the provided parentID
func (service *Stream) DeleteByParent(session data.Session, parentID primitive.ObjectID, note string) error {

	// RULE: ParentID is required
	if parentID.IsZero() {
		return derp.Validation("ParentID cannot be zero")
	}

	return service.DeleteMany(session, exp.Equal("parentId", parentID), note)
}

// DeleteRelatedDuplicate hard deletes any inbox/outbox streams that point to the same original.
func (service *Stream) DeleteRelatedDuplicate(session data.Session, parentID primitive.ObjectID, originalStreamID primitive.ObjectID) error {

	criteria := exp.Equal("parentId", parentID).AndEqual("data.originalStreamId", originalStreamID)

	if err := service.collection(session).HardDelete(criteria); err != nil {
		return derp.Wrap(err, "service.Stream.DeleteRelatedDuplicate", "Deleting related duplicate")
	}

	return nil
}

// MapByPrivileges returns a map of PrivilegeIDs to a slice of StreamIDs that grant additional access
// to Identities that hold of that Privileges.
func (service *Stream) MapByPrivileges(session data.Session, privileges ...model.Privilege) (map[primitive.ObjectID][]primitive.ObjectID, error) {

	const location = "service.Stream.MapByPrivileges"

	// RULE: If no privileges are provided, then return an empty map
	if len(privileges) == 0 {
		return make(mapof.Slices[primitive.ObjectID, primitive.ObjectID]), nil
	}

	// Scan all privileges for CircleIDs and MerchantAccounts/RemoteProductIDs
	privilegeIDs := make([]primitive.ObjectID, 0, len(privileges))

	for _, privilege := range privileges {

		if !privilege.CircleID.IsZero() {
			privilegeIDs = append(privilegeIDs, privilege.CircleID)
		}

		if !privilege.ProductID.IsZero() {
			privilegeIDs = append(privilegeIDs, privilege.ProductID)
		}
	}

	// RULE: If no CircleIDs or ProductIDs are defined, then return an empty map
	if len(privilegeIDs) == 0 {
		return make(mapof.Slices[primitive.ObjectID, primitive.ObjectID]), nil
	}

	// Find all Streams that match the included privilegeIDs
	streams, err := service.RangeByPrivileges(session, privilegeIDs...)

	if err != nil {
		return nil, derp.Wrap(err, location, "Loading streams", privilegeIDs)
	}

	// Translate the range of Streams into a map of privilegeID => streamIDs
	result := make(mapof.Slices[primitive.ObjectID, primitive.ObjectID])

	for stream := range streams {
		for _, privilegeID := range stream.PrivilegeIDs {
			result.Add(privilegeID, stream.StreamID)
		}
	}

	// Ugly, but she rides.
	return result, nil
}

// ParsePath extracts the Stream token and actionID from a URL
func (service *Stream) ParsePath(parsedURL *url.URL) (string, string, error) {

	const location = "service.Stream.ParsePath"

	// Verify the URL matches this service
	if uri.PrependProtocol(parsedURL.Host) != service.host {
		return "", "", derp.BadRequest(location, "Hostname must match this server", parsedURL.String())
	}

	// Load the Stream using the token
	path := list.BySlash(strings.TrimPrefix(parsedURL.Path, "/"))
	token, path := path.Split()

	if token == "" {
		token = "home"
	}

	actionID := path.Head()

	if actionID == "" {
		actionID = "view"
	}

	return token, actionID, nil
}

// ParseURL validates that a URL matches the current server, and then extracts the streamID from it.
func (service *Stream) ParseURL(session data.Session, streamURL string) (primitive.ObjectID, error) {

	const location = "service.Stream.ParseURL"

	parsedURL, err := url.Parse(streamURL)

	if err != nil {
		return primitive.NilObjectID, derp.Wrap(err, location, "Invalid URL", streamURL)
	}

	// Get the first part of the path (which is the stream ID or token)
	path := strings.TrimPrefix(parsedURL.Path, "/")
	path, _, _ = strings.Cut(path, "/")

	// If the value looks like an ObjectID, then return it
	if streamID, err := primitive.ObjectIDFromHex(path); err == nil {
		return streamID, nil
	}

	// Otherwise, try to load the stream by Token
	stream := model.NewStream()
	if err := service.LoadByToken(session, path, &stream); err != nil {
		return primitive.NilObjectID, derp.Wrap(err, location, "Invalid Token", path)
	}

	return stream.StreamID, nil
}

// calcParentIDs scans the parent chain of a stream and generates a "breadcrumbs" slice
// of all of this Stream's parents
func (service *Stream) calcParentIDs(session data.Session, stream *model.Stream) {

	// If this stream has no parent, then it has no parent IDs
	if stream.ParentID == primitive.NilObjectID {
		stream.ParentIDs = id.NewSlice()
		return
	}

	// Otherwise, load the Parent stream and try to use its parentIDs
	maybeParentStream := model.NewStream()
	if err := service.LoadByID(session, stream.ParentID, &maybeParentStream); err == nil {
		stream.ParentIDs = append(maybeParentStream.ParentIDs, stream.ParentID)
		return
	}

	// Fall through: Just use the Parent (probably a User)
	stream.ParentIDs = []primitive.ObjectID{stream.ParentID}
}

// inheritPermissions copies the parent Stream's sharing onto this Stream when the parent's Template shares with
// its children.  A Stream with no parent Stream, such as a User's outbox item, keeps its own sharing.
func (service *Stream) inheritPermissions(session data.Session, stream *model.Stream) error {

	const location = "service.Stream.inheritPermissions"

	// RULE: Only a child of a Stream whose Template shares with children inherits; ParentTemplateID avoids a read
	if stream.ParentID.IsZero() || (stream.ParentTemplateID == "") {
		return nil
	}

	parentTemplate, err := service.templateService.Load(stream.ParentTemplateID)

	if err != nil {
		return derp.Wrap(err, location, "Loading parent template", stream.ParentTemplateID)
	}

	if !parentTemplate.ShareWithChildren {
		return nil
	}

	// Load the parent, whose sharing the child takes
	parent := model.NewStream()

	if err := service.LoadByID(session, stream.ParentID, &parent); err != nil {

		if derp.IsNotFound(err) {
			return nil
		}

		return derp.Wrap(err, location, "Loading parent stream", stream.ParentID)
	}

	applyInheritedPermissions(stream, &parent)
	return nil
}

// sharingChanged returns TRUE if this Stream's Template shares with children and its sharing differs from the
// saved copy.  A new Stream has no children yet, so it never needs to push.
func (service *Stream) sharingChanged(session data.Session, template *model.Template, stream *model.Stream, wasNew bool) (bool, error) {

	const location = "service.Stream.sharingChanged"

	if !template.ShareWithChildren || wasNew {
		return false, nil
	}

	// Compare against the copy in the database, before this Save overwrites it
	saved := model.NewStream()

	if err := service.LoadByID(session, stream.StreamID, &saved); err != nil {

		if derp.IsNotFound(err) {
			return false, nil
		}

		return false, derp.Wrap(err, location, "Loading saved stream", stream.StreamID)
	}

	return !sameSharing(stream, &saved), nil
}

// sameSharing returns TRUE if two Streams grant the same Groups, Circles, and Products, and have the same ReplyPolicy
func sameSharing(a *model.Stream, b *model.Stream) bool {
	return (a.ReplyPolicy == b.ReplyPolicy) &&
		sameRoleMap(a.Groups, b.Groups) &&
		sameRoleMap(a.Circles, b.Circles) &&
		sameRoleMap(a.Products, b.Products)
}

// sameRoleMap returns TRUE if two role maps grant the same IDs to every role, treating a missing role as empty
func sameRoleMap(a mapof.Object[id.Slice], b mapof.Object[id.Slice]) bool {

	for role, ids := range a {
		if !slices.Equal(ids, b[role]) {
			return false
		}
	}

	for role, ids := range b {
		if !slices.Equal(ids, a[role]) {
			return false
		}
	}

	return true
}

// applyInheritedPermissions gives the child its parent's Groups, Circles, and Products, as copies that share
// no slices with the parent.  All three are needed: set-circle-sharing records "Share with Everyone" in
// Groups (the anonymous group), and specific circles in Circles.  The child also takes its parent's
// ReplyPolicy, so a collection decides whether its items accept replies.
func applyInheritedPermissions(child *model.Stream, parent *model.Stream) {
	child.Groups = cloneRoleMap(parent.Groups)
	child.Circles = cloneRoleMap(parent.Circles)
	child.Products = cloneRoleMap(parent.Products)
	child.ReplyPolicy = parent.ReplyPolicy
}

// cloneRoleMap copies a map of roles to IDs, so that a child Stream never shares its parent's slices
func cloneRoleMap(value mapof.Object[id.Slice]) mapof.Object[id.Slice] {

	result := make(mapof.Object[id.Slice], len(value))

	for role, ids := range value {
		result[role] = slices.Clone(ids)
	}

	return result
}

// calcDefaultAllow denormalizes the permissions that grant the Stream's default (VIEW) action
func (service *Stream) calcDefaultAllow(template *model.Template, stream *model.Stream) {

	// NILCHECK: Template cannot be empty
	if template == nil {
		return
	}

	// NILCHECK: Stream cannot be empty
	if stream == nil {
		return
	}

	// Find the default action/roles for this Stream
	defaultAction := template.Default()
	defaultRoles := defaultAction.AllowedRoles(stream.StateID.Value())

	// Calculate the GroupIDs and PrivilegeIDs for these roles
	groupIDs := stream.RolesToGroupIDs(defaultRoles...)
	privilegeIDs := stream.RolesToPrivilegeIDs(defaultRoles...)

	// Update the Stream wtih the calculated values
	result := append(groupIDs, privilegeIDs...)
	result = result.Compact()
	stream.DefaultAllow = result
}

// calcPrivilegeIDs denormalizes all privileges (CircleIDs and ProductIDs)
// for a Stream into a single data structure that can be scanned
// easily by MongoDB.
func (service *Stream) calcPrivilegeIDs(stream *model.Stream) {
	circles := flatten(stream.Circles)
	privileges := flatten(stream.Products)
	stream.PrivilegeIDs = model.Permissions(append(circles, privileges...))
}

// CalculateTags rebuilds a Stream's tag list from the tag paths that its Template declares
func (service *Stream) CalculateTags(session data.Session, stream *model.Stream) {

	const location = "service.Stream.CalculateTags"

	// Load the template (to get the tag paths)
	template, err := service.templateService.Load(stream.TemplateID)

	if err != nil {
		derp.Report(derp.Wrap(err, location, "Loading Template", stream.TemplateID))
		return
	}

	// Get values for each tag path in the Stream
	schema := service.Schema()
	hashtags := sliceof.NewString()

	for _, path := range template.TagPaths {

		if value, err := schema.Get(stream, path); err == nil {

			// Massage the value into a cleanly searchable string
			stringValue := convert.String(value)
			stringValue = html.ToSearchText(stringValue)
			hashtags = append(hashtags, parse.Hashtags(stringValue)...)
		}
	}

	// Normalize Hashtag names by looking them up in the database
	hashtagNames, _, err := service.searchTagService.NormalizeTags(session, hashtags...)

	if err != nil {
		derp.Report(derp.Wrap(err, location, "Normalizing tags"))
	}

	// Apply the #hashtags back to the Stream.
	//
	// Hashtags is DEPRECATED and dual-written for one release while the external template
	// packages migrate (see projects/TAGS-UNIFICATION.md).  Tags is the value readers use.
	// Only Hashtag-typed entries are replaced, so @mentions survive untouched.
	stream.Hashtags = hashtagNames

	hashtagTags := make(model.TagList, 0, len(hashtagNames))

	for _, name := range hashtagNames {
		hashtagTags = append(hashtagTags, model.NewTag(vocab.LinkTypeHashtag, name))
	}

	stream.Tags = model.ReplaceTagsOfType(stream.Tags, vocab.LinkTypeHashtag, hashtagTags)
}

// mentionResolveTimeout bounds an ENTIRE batch of @mention lookups.  `remote` allows a full
// minute per request and each resolution is two requests, so without this a single blackholed
// host could stall a user's save for minutes.
const mentionResolveTimeout = 5 * time.Second

// mentionResolveConcurrency caps simultaneous @mention lookups, so a post naming a large number
// of people cannot open an unbounded number of outbound connections at once.
const mentionResolveConcurrency = 8

// CalculateMentions scans the Template-defined TagPaths on this Stream for @mentions and
// merges them into the Stream's Tags, resolving any handle it has not seen before.
func (service *Stream) CalculateMentions(stream *model.Stream) {

	// Extraction is pure string work.  Resolution is not -- it is a WebFinger lookup followed by
	// an Actor fetch -- but it happens at most once per handle: a handle already present keeps
	// its Href, and `ascache` keys actor documents by the handle string, so a handle first seen
	// on some OTHER Stream is a cache hit here.  Only genuinely new handles reach the network.
	// See projects/TAGS-UNIFICATION.md and bugs/BUG-09-Mentions-Not-Emitted.md.

	const location = "service.Stream.CalculateMentions"

	// Load the template (to get the tag paths)
	template, err := service.templateService.Load(stream.TemplateID)

	if err != nil {
		derp.Report(derp.Wrap(err, location, "Loading Template", stream.TemplateID))
		return
	}

	// Index the Hrefs already known, so that re-scanning preserves them.  This carries the
	// TagHrefUnresolvable sentinel forward too, which is what stops a handle that cannot be
	// resolved from being looked up again on every single save.
	known := make(map[string]string, len(stream.Tags))

	for _, tag := range model.TagsOfType(stream.Tags, vocab.LinkTypeMention) {
		known[tag.Name] = tag.Href
	}

	// Scan each tag path in the Stream for @mentions
	schema := service.Schema()
	mentions := make(model.TagList, 0, len(stream.Tags))
	seen := make(map[string]struct{}, len(stream.Tags))
	hostname := uri.Hostname(service.host)

	for _, path := range template.TagPaths {

		if value, err := schema.Get(stream, path); err == nil {

			// Massage the value into a cleanly scannable string
			stringValue := convert.String(value)
			stringValue = html.ToSearchText(stringValue)

			for _, handle := range parse.Mentions(stringValue) {

				// RULE: A bare "@" yields an empty token, which is not a handle.  Without this,
				// resolution would spend a WebFinger lookup on the empty string.
				if handle == "" {
					continue
				}

				// RULE: A handle with no hostname is anchored to THIS server -- on bandwagon.fm,
				// "@bob" means "@bob@bandwagon.fm".  Qualifying at extraction (rather than at
				// resolution) stores a handle that is unambiguous to the remote servers that read
				// this document, and makes "@bob" and "@bob@bandwagon.fm" in the same document
				// dedupe to a single Tag.
				if !strings.Contains(handle, "@") {

					// With no hostname to anchor to, the handle can never resolve. Drop it here
					// rather than storing an address that is guaranteed to fail on every publish.
					if hostname == "" {
						continue
					}

					handle = handle + "@" + hostname
				}

				// RULE: One handle may be mentioned many times in a single document
				if _, exists := seen[handle]; exists {
					continue
				}

				seen[handle] = struct{}{}

				mentions = append(mentions, model.Tag{
					Type: vocab.LinkTypeMention,
					Name: handle,
					Href: known[handle], // empty for handles that have never been looked up
				})
			}
		}
	}

	// Look up the Actor URL for every handle we have not seen before
	service.resolveMentions(mentions)

	// Apply the @mentions back to the Stream, leaving #hashtags untouched
	stream.Tags = model.ReplaceTagsOfType(stream.Tags, vocab.LinkTypeMention, mentions)
}

// resolveMentions fills in the Actor URL for every Mention Tag that does not already have one,
// rewriting the provided slice in place.
func (service *Stream) resolveMentions(tags model.TagList) {

	const location = "service.Stream.resolveMentions"

	// Collect the entries that still need a lookup.  Usually there are none.
	pending := make([]int, 0, len(tags))

	for index, tag := range tags {
		if tag.NeedsResolution() {
			pending = append(pending, index)
		}
	}

	if len(pending) == 0 {
		return
	}

	// Lookups are independent of each other, so they run concurrently: the cost of a post that
	// mentions twenty people tracks the SLOWEST handle rather than the sum of all twenty.  The
	// deadline bounds the whole batch, because `remote` allows a full minute PER REQUEST and
	// resolution is two requests -- far too long to hold a user's save.
	ctx, cancel := context.WithTimeout(context.Background(), mentionResolveTimeout)
	defer cancel()

	// Buffered to len(pending) so a straggler can always deliver its result and exit, even after
	// this function has stopped listening.  Nothing writes to `tags` except the loop below, so
	// abandoning a slow lookup cannot race with the caller.
	type resolved struct {
		index int
		href  string
	}

	results := make(chan resolved, len(pending))
	semaphore := make(chan struct{}, mentionResolveConcurrency)

	for _, index := range pending {

		go func(index int) {

			semaphore <- struct{}{}
			defer func() { <-semaphore }()

			handle := tags[index].Name
			actor, err := service.activityService.GetActor(handle)

			if err != nil {
				derp.Report(derp.Wrap(err, location, "Unable to resolve @mention; publishing without it", handle))
				results <- resolved{index: index, href: model.TagHrefUnresolvable}
				return
			}

			if actorID := actor.ID(); actorID != "" {
				results <- resolved{index: index, href: actorID}
				return
			}

			results <- resolved{index: index, href: model.TagHrefUnresolvable}
		}(index)
	}

	for range pending {

		select {

		case result := <-results:
			tags[result.index].Href = result.href

		case <-ctx.Done():

			// The batch blew its time budget.  Whatever resolved is kept; the rest keep an empty
			// Href, so the next save retries them rather than marking them permanently bad.
			derp.Report(derp.Wrap(ctx.Err(), location, "Timed out resolving @mentions; unresolved handles will retry on next save"))
			return
		}
	}
}

// applyHashtagLinks wraps each of the Stream's #hashtags in its content with a link to the
// Template's TagURL.  The links are absolute, because this content is read by other servers.
func (service *Stream) applyHashtagLinks(template *model.Template, stream *model.Stream) {

	// RULE: Only linkify when the Template defines a tag URL
	tagURL := model.HashtagURLPrefix(service.host, template.TagURL)

	if tagURL == "" {
		return
	}

	// RULE: Nothing to link if there are no hashtags
	hashtags := model.TagNames(stream.Tags, vocab.LinkTypeHashtag)

	if len(hashtags) == 0 {
		return
	}

	service.contentService.ApplyTags(&stream.Content, tagURL, hashtags)
}

// NotifyInReplyTo sends an SSE notification to any stream that is referenced in the "inReplyTo" field of a Stream
func (service *Stream) NotifyInReplyTo(session data.Session, inReplyTo string) {

	const location = "service.Stream.NotifyInReplyTo"

	// If this is not a reply, then skip
	if inReplyTo == "" {
		return
	}

	// If the "inReplyTo" is not on this server, then skip
	if !strings.HasPrefix(inReplyTo, service.host) {
		return
	}

	inReplyTo, _ = strings.CutPrefix(inReplyTo, service.host)

	// Get the 'token' part of the URL
	_, token, _ := strings.Cut(inReplyTo, "/")

	stream := model.NewStream()
	if err := service.LoadByToken(session, token, &stream); err != nil {

		derp.Report(derp.Wrap(err, location, "Locating 'InReplyTo' stream", inReplyTo))
		// If the "inReplyTo" stream cannot be loaded, then log
		// the error but do not fail the rest of the transaction
		return
	}

	// Notify the `inReplyTo` stream
	service.sseUpdateChannel <- realtime.NewMessage_NewReplies(stream.StreamID)

	// Glory to Rome.
}

/******************************************
 * Migration Methods
 ******************************************/

// MoveByUserID locates all Streams inside the profile of the provided UserID, and moves them
// using the 'movedTo' forwarding address
func (service *Stream) MoveByUserID(session data.Session, userID primitive.ObjectID, movedTo string) error {

	const location = "service.Stream.MoveByUserID"

	// Range over all Streams that match this User
	streams, err := service.RangeByParentIDs(session, userID)

	if err != nil {
		return derp.Wrap(err, location, "Querying streams", userID)
	}

	// Move each stream one-by-one
	for stream := range streams {

		if err := service.Move(session, &stream, movedTo); err != nil {
			return derp.Wrap(err, location, "Moving Stream", stream.StreamID.Hex())
		}
	}

	// Success!
	return nil
}

// Move updates a Stream to indicate that it has been moved to another server,
// and deletes all related Attachments and Notifications.
func (service *Stream) Move(session data.Session, stream *model.Stream, movedTo string) error {

	const location = "service.Stream.Move"

	// Set the `MovedTo` value to forward to the Oracle on the new server
	stream.MovedTo = movedTo

	// Zero out (almost) all other fields in this stream
	stream.TemplateID = ""
	stream.ParentTemplateID = ""
	stream.StateID.Clear()
	stream.SocialRole = ""
	stream.Groups = mapof.NewObject[id.Slice]()
	stream.Circles = mapof.NewObject[id.Slice]()
	stream.Products = mapof.NewObject[id.Slice]()
	stream.PrivilegeIDs = model.NewPermissions()
	stream.DefaultAllow = model.Permissions{model.MagicGroupIDAnonymous}
	stream.Label = ""
	stream.Summary = ""
	stream.Icon = ""
	stream.IconURL = ""
	stream.Context = ""
	stream.InReplyTo = ""
	stream.Content = model.NewContent()
	stream.Widgets = set.NewSlice[model.StreamWidget]()
	stream.Hashtags = sliceof.NewString()
	stream.Tags = model.NewTagList()
	stream.Location = geo.NewAddress()
	stream.Data = mapof.NewAny()
	stream.StartDate = datetime.New()
	stream.EndDate = datetime.New()
	stream.Syndication = delta.NewSlice[string]()
	stream.IsFeatured = false
	stream.IsSubscribable = false

	// Keep these original values
	// stream.URL
	// stream.Token
	// stream.AttributedTo
	// stream.PublishDate

	// RULE: A moved Stream is out of the outbox, and its followers are sent no Delete.
	// The raw save below skips the outbox rules, so the flag and the fingerprint are cleared here.
	stream.IsOutbox.Clear()
	stream.Fingerprint.Clear()

	// Update the Stream with the new "movedTo" value but skip all other business rules.
	if err := service.collection(session).Save(stream, "moved"); err != nil {
		return derp.Wrap(err, location, "Saving Stream")
	}

	// Delete any related Attachments
	if err := service.attachmentService.DeleteByCriteria(session, "Stream", stream.StreamID, exp.All(), "moved"); err != nil {
		return derp.Wrap(err, location, "Deleting Attachments")
	}

	// Delete any related Notifications (mentions/replies/reactions that referenced this Stream)
	if err := service.notificationService.DeleteByStreamID(session, stream.StreamID, "moved"); err != nil {
		return derp.Wrap(err, location, "Deleting Notifications")
	}

	return nil
}

/******************************************
 * SearchResulter Interface
 ******************************************/

// SearchResult returns the search index entry for the provided Stream: a live record for a
// searchable Stream, or a delete marker for everyone else.  ownerSearchable reports whether the
// Stream's author allows their content in search (see User.IsSearchable).
func (service *Stream) SearchResult(stream *model.Stream, ownerSearchable bool) model.SearchResult {

	result := model.NewSearchResult()
	result.URL = stream.URL
	result.Local = true
	result.SourceDomain = service.Hostname()
	result.ObjectID = stream.StreamID
	result.OwnerID = stream.AttributedTo.UserID

	// RULE: A deleted Stream is not searchable.  One that is on the site and not in the
	// outbox, as an article is, still is.
	if stream.IsDeleted() {
		return searchResultRemoved(result)
	}

	// RULE: A Stream whose author has opted out of search is not searchable
	if !ownerSearchable {
		return searchResultRemoved(result)
	}

	// RULE: Only a Stream that everyone may view is searchable
	if !stream.DefaultAllowAnonymous() {
		return searchResultRemoved(result)
	}

	// RULE: Only a Template with SearchOptions makes its Streams searchable
	template, err := service.templateService.Load(stream.TemplateID)

	if err != nil {
		return searchResultRemoved(result)
	}

	if len(template.SearchOptions) == 0 {
		return searchResultRemoved(result)
	}

	// Populate the SearchResult from the Template's SearchOptions
	result.Tags = slice.Map(model.TagNames(stream.Tags, vocab.LinkTypeHashtag), model.ToToken)
	result.Type = firstOf(template.SearchOptions.Execute("type", stream), template.SocialRole)
	result.Name = firstOf(template.SearchOptions.Execute("name", stream), stream.Label)
	result.AttributedTo = firstOf(template.SearchOptions.Execute("attributedTo", stream), stream.AttributedTo.Name)
	result.Summary = firstOf(template.SearchOptions.Execute("summary", stream), stream.Summary)
	result.IconURL = firstOf(template.SearchOptions.Execute("iconUrl", stream), stream.IconURL)
	result.Text = template.SearchOptions.Execute("text", stream)
	result.Date = stream.StartDate.Time

	if stream.Location.NotZero() {
		result.Location = stream.Location.GeoPoint()
	}

	if tagString := template.SearchOptions.Execute("tags", stream); tagString != "" {
		tags := strings.Split(tagString, " ")
		result.Tags = append(result.Tags, tags...)
	}

	return result
}

// searchResultRemoved marks the provided SearchResult as a delete marker, so that Sync removes it
func searchResultRemoved(result model.SearchResult) model.SearchResult {
	result.DeleteDate = time.Now().Unix()
	return result
}

// Hostname returns the hostname (domain only) for this service
func (service *Stream) Hostname() string {
	return uri.Hostname(service.host)
}
