package service

import (
	"iter"
	"math"
	"sync"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/queries"
	"github.com/EmissarySocial/emissary/realtime"
	"github.com/EmissarySocial/emissary/tools/id"
	"github.com/EmissarySocial/emissary/tools/postcommit"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/schema"
	"github.com/benpate/rosetta/sliceof"
	"github.com/benpate/turbine/queue"
	"github.com/benpate/uri"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// NewsFeed manages the NewsItem records for a User.
type NewsFeed struct {
	activityStreamService *ActivityStream
	importItemService     *ImportItem
	folderService         *Folder
	ruleService           *Rule
	queue                 *queue.Queue
	host                  string
	counter               int
	mutex                 *sync.Mutex
}

// NewNewsFeed returns a fully populated NewsFeed service
func NewNewsFeed() NewsFeed {
	return NewsFeed{
		mutex: &sync.Mutex{},
	}
}

/******************************************
 * Lifecycle Methods
 ******************************************/

// Refresh updates any stateful data that is cached inside this service.
func (service *NewsFeed) Refresh(factory *Factory) {
	service.activityStreamService = factory.ActivityStream()
	service.importItemService = factory.ImportItem()
	service.folderService = factory.Folder()
	service.ruleService = factory.Rule()
	service.queue = factory.Queue()
	service.host = factory.Host()
}

// Close stops any background processes controlled by this service
func (service *NewsFeed) Close() {
	// Nothing to close
}

/******************************************
 * Common Data Methods
 ******************************************/

// collection returns the NewsFeed collection for the provided database session
func (service *NewsFeed) collection(session data.Session) data.Collection {
	return session.Collection("NewsFeed")
}

// New creates a newly initialized NewsFeed that is ready to use
func (service *NewsFeed) New() model.NewsItem {
	return model.NewNewsItem()
}

// Count returns the number of records that match the provided criteria
func (service *NewsFeed) Count(session data.Session, criteria exp.Expression) (int64, error) {
	return service.collection(session).Count(notDeleted(criteria))
}

// Query returns a slice containing all of the Activities that match the provided criteria
func (service *NewsFeed) Query(session data.Session, criteria exp.Expression, options ...option.Option) ([]model.NewsItem, error) {
	result := make([]model.NewsItem, 0)
	err := service.collection(session).Query(&result, notDeleted(criteria), options...)

	return result, err
}

// List returns an iterator containing all of the Activities that match the provided criteria
func (service *NewsFeed) List(session data.Session, criteria exp.Expression, options ...option.Option) (data.Iterator, error) {
	return service.collection(session).Iterator(notDeleted(criteria), options...)
}

// Range returns a Go 1.23 RangeFunc that iterates over the NewsItems that match the provided criteria
func (service *NewsFeed) Range(session data.Session, criteria exp.Expression, options ...option.Option) (iter.Seq[model.NewsItem], error) {

	iter, err := service.List(session, criteria, options...)

	if err != nil {
		return nil, derp.Wrap(err, "service.NewsFeed.Range", "Creating iterator", criteria)
	}

	return RangeFunc(iter, model.NewNewsItem), nil
}

// Load retrieves an NewsFeed from the database
func (service *NewsFeed) Load(session data.Session, criteria exp.Expression, result *model.NewsItem) error {

	const location = "service.NewsFeed.Load"

	if err := service.collection(session).Load(notDeleted(criteria), result); err != nil {
		return derp.Wrap(err, location, "Loading NewsFeed message", criteria)
	}

	return nil
}

// Save adds/updates an NewsFeed in the database
func (service *NewsFeed) Save(session data.Session, message *model.NewsItem, note string) error {

	const location = "service.NewsFeed.Save"

	// Validate the value before saving
	if err := service.Schema().Validate(message); err != nil {
		return derp.Wrap(err, location, "Validating NewsFeed", message)
	}

	// Calculate a (hopefully unique) rank for this message
	service.CalculateRank(message)

	// Saving sets the CreateDate, so check for a new item first
	isNew := message.IsNew()

	// Save the value to the database
	if err := service.collection(session).Save(message, note); err != nil {
		return derp.Wrap(err, location, "Saving NewsFeed", message, note)
	}

	// Recalculate the unread count for the folder that owns this message.
	if err := service.folderService.CalculateUnreadCount(session, message.UserID, message.FolderID); err != nil {
		return derp.Wrap(err, location, "Recalculating unread count", message)
	}

	// Publish a realtime nudge for new items only (best-effort, published post-commit)
	if isNew {
		service.publishRealtime(session, message)
	}

	// Wait 1 millisecond between each document to guarantee sorting by CreateDate
	time.Sleep(1 * time.Millisecond)

	return nil
}

// publishRealtime sends a realtime nudge for a new NewsItem, published post-commit and inline
func (service *NewsFeed) publishRealtime(session data.Session, newsItem *model.NewsItem) {

	// Post-commit, so the nudge cannot arrive before the NewsItem is visible; inline, because the
	// broker holds live sockets in this process
	postcommit.Publish(session, service.queue, "PublishRealtimeMessage", mapof.Any{
		"hostname": uri.Hostname(service.host),
		"objectId": newsItem.UserID.Hex(),
		"recordId": newsItem.NewsItemID.Hex(),
		"topic":    realtime.TopicNewsItem,
	}, queue.WithInline())
}

// Delete removes an NewsFeed from the database (virtual delete)
func (service *NewsFeed) Delete(session data.Session, message *model.NewsItem, note string) error {

	const location = "service.NewsFeed.Delete"

	// Delete NewsFeed record last.
	if err := service.collection(session).Delete(message, note); err != nil {
		return derp.Wrap(err, location, "Deleting NewsFeed", message, note)
	}

	// RULE: An unread item leaves its Folder's unread count, so the count is taken again
	if message.ReadDate == math.MaxInt64 {
		if err := service.folderService.CalculateUnreadCount(session, message.UserID, message.FolderID); err != nil {
			return derp.Wrap(err, location, "Recalculating unread count", message.FolderID)
		}
	}

	return nil
}

// DeleteMany removes all child streams from the provided stream (virtual delete)
func (service *NewsFeed) DeleteMany(session data.Session, criteria exp.Expression, note string) error {

	rangeFunc, err := service.Range(session, criteria)

	if err != nil {
		return derp.Wrap(err, "service.NewsFeed.DeleteMany", "Listing streams to delete", criteria)
	}

	// Each Folder that loses an unread item is recounted once, after every delete
	recount := make(map[folderKey]bool)

	for message := range rangeFunc {
		if err := service.collection(session).Delete(&message, note); err != nil {
			return derp.Wrap(err, "service.NewsFeed.DeleteMany", "Deleting message", message)
		}

		if message.ReadDate == math.MaxInt64 {
			recount[folderKey{UserID: message.UserID, FolderID: message.FolderID}] = true
		}
	}

	return service.recountFolders(session, recount)
}

// folderKey names one User's Folder
type folderKey struct {
	UserID   primitive.ObjectID
	FolderID primitive.ObjectID
}

// recountFolders takes the unread count again for each of the provided Folders
func (service *NewsFeed) recountFolders(session data.Session, folders map[folderKey]bool) error {

	for folder := range folders {
		if err := service.folderService.CalculateUnreadCount(session, folder.UserID, folder.FolderID); err != nil {
			return derp.Wrap(err, "service.NewsFeed.recountFolders", "Recalculating unread count", folder.FolderID)
		}
	}

	return nil
}

/******************************************
 * Special Case Methods
 ******************************************/

// QueryIDOnly returns a slice of IDOnly records that match the provided criteria
func (service *NewsFeed) QueryIDOnly(session data.Session, criteria exp.Expression, options ...option.Option) (sliceof.Object[model.IDOnly], error) {
	result := make([]model.IDOnly, 0)
	options = append(options, option.Fields("_id"))
	err := service.collection(session).Query(&result, notDeleted(criteria), options...)
	return result, err
}

// HardDeleteByID removes a specific NewsFeed record, without applying any additional business rules
func (service *NewsFeed) HardDeleteByID(session data.Session, userID primitive.ObjectID, messageID primitive.ObjectID) error {

	const location = "service.NewsFeed.HardDeleteByID"

	criteria := exp.Equal("userId", userID).AndEqual("_id", messageID)

	if err := service.collection(session).HardDelete(criteria); err != nil {
		return derp.Wrap(err, location, "Deleting NewsFeed", "userID: "+userID.Hex(), "messageID: "+messageID.Hex())
	}

	return nil
}

/******************************************
 * Generic Data Methods
 ******************************************/

// ObjectType returns the type of object that this service manages
func (service *NewsFeed) ObjectType() string {
	return "NewsFeed"
}

// ObjectNew returns a fully initialized model.NewsFeed record as a data.Object.
func (service *NewsFeed) ObjectNew() data.Object {
	result := model.NewNewsItem()
	return &result
}

// ObjectID returns the unique ID of the provided NewsFeed. Implements the ModelService interface.
func (service *NewsFeed) ObjectID(object data.Object) primitive.ObjectID {

	if message, ok := object.(*model.NewsItem); ok {
		return message.NewsItemID
	}

	return primitive.NilObjectID
}

// ObjectQuery returns every NewsFeed that matches the provided criteria. Implements the ModelService interface.
func (service *NewsFeed) ObjectQuery(session data.Session, result any, criteria exp.Expression, options ...option.Option) error {
	return service.collection(session).Query(result, notDeleted(criteria), options...)
}

// ObjectLoad retrieves a single NewsFeed as a data.Object. Implements the ModelService interface.
func (service *NewsFeed) ObjectLoad(session data.Session, criteria exp.Expression) (data.Object, error) {
	result := model.NewNewsItem()
	err := service.Load(session, criteria, &result)
	return &result, err
}

// ObjectSave adds or updates a NewsFeed in the database. Implements the ModelService interface.
func (service *NewsFeed) ObjectSave(session data.Session, object data.Object, note string) error {
	if message, ok := object.(*model.NewsItem); ok {
		return service.Save(session, message, note)
	}
	return derp.Internal("service.NewsFeed.ObjectSave", "Invalid Object Type", object)
}

// ObjectDelete marks a NewsFeed as deleted. Implements the ModelService interface.
func (service *NewsFeed) ObjectDelete(session data.Session, object data.Object, note string) error {
	if message, ok := object.(*model.NewsItem); ok {
		return service.Delete(session, message, note)
	}
	return derp.Internal("service.NewsFeed.ObjectDelete", "Invalid Object Type", object)
}

// ObjectUserCan reports whether the provided Authorization may run an action on a NewsFeed. Implements the ModelService interface.
func (service *NewsFeed) ObjectUserCan(object data.Object, authorization model.Authorization, action string) error {
	return derp.Unauthorized("service.NewsFeed.ObjectUserCan", "Not Authorized")
}

// Schema returns the rosetta schema that describes a NewsFeed
func (service *NewsFeed) Schema() schema.Schema {
	return schema.New(model.NewsItemSchema())
}

/******************************************
 * Custom Query Methods
 ******************************************/

// QueryByUserID returns every NewsItem belonging to the provided User that also matches the criteria
func (service *NewsFeed) QueryByUserID(session data.Session, userID primitive.ObjectID, criteria exp.Expression, options ...option.Option) ([]model.NewsItem, error) {
	criteria = criteria.AndEqual("userId", userID)
	return service.Query(session, criteria, options...)
}

// RangeByFolder returns an iterator over every NewsItem in the provided User's Folder
func (service *NewsFeed) RangeByFolder(session data.Session, userID primitive.ObjectID, folderID primitive.ObjectID) (iter.Seq[model.NewsItem], error) {
	criteria := exp.Equal("userId", userID).
		AndEqual("folderId", folderID)

	return service.Range(session, criteria)
}

// RangeByFollowingID returns a RangeFunc that iterates over all NewsItems that match the provided UserID and FollowingID.
func (service *NewsFeed) RangeByFollowingID(session data.Session, userID primitive.ObjectID, followingID primitive.ObjectID) (iter.Seq[model.NewsItem], error) {
	criteria := exp.Equal("userId", userID).
		AndEqual("origin.followingId", followingID)

	return service.Range(session, criteria)
}

// RangeByUserID returns a RangeFunc that iterates over all NewsItems that match the provided UserID.
func (service *NewsFeed) RangeByUserID(session data.Session, userID primitive.ObjectID) (iter.Seq[model.NewsItem], error) {
	return service.Range(session, exp.Equal("userId", userID))
}

// RangeByContext returns a RangeFunc that iterates over all NewsItems that match the provided context.
// This is used to backfill the context of an activity when we receive an Add or Remove activity with an unknown context.
func (service *NewsFeed) RangeByContext(session data.Session, context string) (iter.Seq[model.NewsItem], error) {
	criteria := exp.Equal("context", context)
	return service.Range(session, criteria)
}

// LoadByID returns the NewsItem that matches the provided UserID and NewsItemID
func (service *NewsFeed) LoadByID(session data.Session, userID primitive.ObjectID, newsItemID primitive.ObjectID, result *model.NewsItem) error {
	criteria := exp.Equal("userId", userID).
		AndEqual("_id", newsItemID)

	return service.Load(session, criteria, result)
}

// LoadByIDIncludingDeleted returns the User's NewsItem with the provided ID, even one that has been deleted
func (service *NewsFeed) LoadByIDIncludingDeleted(session data.Session, userID primitive.ObjectID, newsItemID primitive.ObjectID, result *model.NewsItem) error {

	const location = "service.NewsFeed.LoadByIDIncludingDeleted"

	if err := service.collection(session).Load(exp.Equal("userId", userID).AndEqual("_id", newsItemID), result); err != nil {
		return derp.Wrap(err, location, "Loading NewsItem", newsItemID)
	}

	return nil
}

// LoadByURL returns the first NewsItem that matches the provided UserID and URL
func (service *NewsFeed) LoadByURL(session data.Session, userID primitive.ObjectID, url string, result *model.NewsItem) error {
	criteria := exp.Equal("userId", userID).
		AndEqual("url", url)

	return service.Load(session, criteria, result)
}

// LoadUnreadByURL returns the first UNREAD NewsItem that matches the provided UserID and URL
func (service *NewsFeed) LoadUnreadByURL(session data.Session, userID primitive.ObjectID, url string, result *model.NewsItem) error {
	criteria := exp.Equal("userId", userID).
		AndEqual("url", url).
		AndEqual("readDate", math.MaxInt64)

	return service.Load(session, criteria, result)
}

// LoadSibling searches for the previous/next sibling to the provided NewsItem criteria.
func (service *NewsFeed) LoadSibling(session data.Session, folderID primitive.ObjectID, rank int64, following string, direction string) (model.NewsItem, error) {

	const location = "service.NewsFeed.LoadSibling"

	// Initialize query parameters
	var criteria exp.Expression = exp.Equal("folderId", folderID)
	var sort option.Option

	// Specific criteria for previous/next
	if direction == "prev" {
		criteria = criteria.AndLessThan("rank", rank)
		sort = option.SortDesc("rank")
	} else {
		criteria = criteria.AndGreaterThan("rank", rank)
		sort = option.SortAsc("rank")
	}

	// Limit further if a "followingId" is present
	if followingID, err := primitive.ObjectIDFromHex(following); err == nil {
		criteria = criteria.AndEqual("origin.followingId", followingID)
	}

	// Query the database.
	it, err := service.List(session, criteria, option.FirstRow(), sort)

	if err != nil {
		return model.NewsItem{}, derp.Wrap(err, location, "Retrieving siblings")
	}

	// This *should* read the prev/next message into the pointer and be done.
	if result := model.NewNewsItem(); it.Next(&result) {
		return result, nil
	}

	// No results.  Shame! Shame!
	return model.NewsItem{}, derp.NotFound(location, "Sibling record not found")
}

// LoadOldestUnread retrieves the oldest unread NewsItem belonging to the provided User
func (service *NewsFeed) LoadOldestUnread(session data.Session, userID primitive.ObjectID, message *model.NewsItem) error {

	const location = "service.NewsFeed.LoadOldestUnread"

	criteria := exp.Equal("userId", userID).
		AndEqual("readDate", math.MaxInt64)

	sort := option.SortAsc("createDate")

	it, err := service.List(session, criteria, option.FirstRow(), sort)

	if err != nil {
		return derp.Wrap(err, location, "Listing messages")
	}

	for it.Next(message) {
		return nil
	}

	return derp.NotFound(location, "No unread messages")
}

// LoadReadPosition retrieves the newest NewsItem that the User has read up to, in rank order
func (service *NewsFeed) LoadReadPosition(session data.Session, userID primitive.ObjectID, message *model.NewsItem) error {

	const location = "service.NewsFeed.LoadReadPosition"

	// Find where the unread messages begin, if anywhere
	unreadCriteria := exp.Equal("userId", userID).AndEqual("readDate", math.MaxInt64)
	unread, err := service.List(session, unreadCriteria, option.FirstRow(), option.SortAsc("rank"))

	if err != nil {
		return derp.Wrap(err, location, "Listing unread messages")
	}

	// RULE: A read message past the first unread one was read out of order, so it is not the position
	criteria := exp.Equal("userId", userID).AndNotEqual("readDate", math.MaxInt64)
	oldestUnread := model.NewNewsItem()

	if unread.Next(&oldestUnread) {
		criteria = criteria.AndLessThan("rank", oldestUnread.Rank)
	}

	// The newest read message before that is the position
	read, err := service.List(session, criteria, option.FirstRow(), option.SortDesc("rank"))

	if err != nil {
		return derp.Wrap(err, location, "Listing read messages")
	}

	if read.Next(message) {
		return nil
	}

	// Nothing read yet. A blank slate
	return derp.NotFound(location, "No read messages")
}

// MarkAllReadByFolder marks every unread NewsItem in a folder as read.  Used when the
// folder is opened (Mastodon-style), so the folder's unread indicator clears on view.
// MarkRead recalculates the folder's unread count as each item is saved.
func (service *NewsFeed) MarkAllReadByFolder(session data.Session, userID primitive.ObjectID, folderID primitive.ObjectID) error {

	const location = "service.NewsFeed.MarkAllReadByFolder"

	criteria := exp.Equal("userId", userID).
		AndEqual("folderId", folderID).
		AndEqual("readDate", math.MaxInt64).
		AndEqual("deleteDate", 0)

	it, err := service.List(session, criteria)

	if err != nil {
		return derp.Wrap(err, location, "Listing unread messages", userID, folderID)
	}

	// Loop through every unread message and mark it as read
	for message := model.NewNewsItem(); it.Next(&message); message = model.NewNewsItem() {
		if err := service.MarkRead(session, &message); err != nil {
			return derp.Wrap(err, location, "Marking message as read", message)
		}
	}

	return nil
}

// MarkReadByDate marks every NewsItem older than the provided rank as read
func (service *NewsFeed) MarkReadByDate(session data.Session, userID primitive.ObjectID, rank int64) error {

	const location = "service.NewsFeed.MarkReadByDate"

	criteria := exp.Equal("userId", userID).AndLessThan("rank", rank)
	sort := option.SortAsc("rank")

	it, err := service.List(session, criteria, sort)

	if err != nil {
		return derp.Wrap(err, location, "Listing messages")
	}

	// Loop through every message and mark it as read
	for message := model.NewNewsItem(); it.Next(&message); message = model.NewNewsItem() {
		if err := service.MarkRead(session, &message); err != nil {
			return derp.Wrap(err, location, "Marking message as read")
		}
	}

	return nil
}

/******************************************
 * Custom Behaviors
 ******************************************/

// MarkRead updates a message to "READ" status and recalculates statistics
func (service *NewsFeed) MarkRead(session data.Session, message *model.NewsItem) error {

	const location = "service.NewsFeed.MarkRead"

	// Set status to READ.  If the message was not changed, then exit
	if isUpdated := message.MarkRead(); !isUpdated {
		return nil
	}

	// Save the message
	if err := service.Save(session, message, "Update StateID to "+message.StateID); err != nil {
		return derp.Wrap(err, location, "Saving message")
	}

	// Recalculate statistics
	if err := service.folderService.CalculateUnreadCount(session, message.UserID, message.FolderID); err != nil {
		return derp.Wrap(err, location, "Setting unread count")
	}

	// Lo hicimos!
	return nil
}

// MarkUnread updates a message to "UNREAD" status and recalculates statistics
func (service *NewsFeed) MarkUnread(session data.Session, message *model.NewsItem) error {

	const location = "service.NewsFeed.MarkUnread"

	// Set status to UNREAD.  If the message was not changed, then exit
	if isUpdated := message.MarkUnread(); !isUpdated {
		return nil
	}

	// Save the message
	if err := service.Save(session, message, "Update StateID to "+message.StateID); err != nil {
		return derp.Wrap(err, location, "Saving message")
	}

	// Recalculate statistics
	if err := service.folderService.CalculateUnreadCount(session, message.UserID, message.FolderID); err != nil {
		return derp.Wrap(err, location, "Setting unread count")
	}

	// Success
	return nil
}

// MarkMuted mutes a NewsItem, so that it no longer appears in the User's newsfeed
func (service *NewsFeed) MarkMuted(session data.Session, message *model.NewsItem) error {

	const location = "service.NewsFeed.MarkMuted"

	// Set status to MUTED.  If the message is unchanged, then exit
	if isUpdated := message.MarkMuted(); !isUpdated {
		return nil
	}

	// Save the message
	if err := service.Save(session, message, "Set Status to MUTED"); err != nil {
		return derp.Wrap(err, location, "Saving message")
	}

	return nil
}

// MarkUnmuted un-mutes a NewsItem, returning it to the User's newsfeed
func (service *NewsFeed) MarkUnmuted(session data.Session, message *model.NewsItem) error {

	const location = "service.NewsFeed.MarkUnmuted"

	// Set status to READ (unmuted).  If the message is unchanged, then exit
	if isUpdated := message.MarkUnmuted(); !isUpdated {
		return nil
	}

	// Save the message
	if err := service.Save(session, message, "Set Status to READ (unmuted)"); err != nil {
		return derp.Wrap(err, location, "Saving message")
	}

	// Success
	return nil
}

// SetResponse sets/clears a Response type from a NewsItem
func (service *NewsFeed) setResponse(session data.Session, userID primitive.ObjectID, url string, responseType string, responseID primitive.ObjectID) error {

	const location = "service.NewsFeed.setResponse"

	// RULE: a User's feed can hold more than one NewsItem for the same URL (the same post
	// arriving through several Followings), and a client may be showing any of them. Update
	// every copy, or a reaction only lights up on whichever one happened to load first.
	criteria := exp.Equal("userId", userID).AndEqual("url", url)
	messages, err := service.Query(session, criteria)

	if err != nil {
		return derp.Wrap(err, location, "Loading messages by URL", url)
	}

	// Exceptional case: If there is no message to respond to, then do nothing.
	for _, message := range messages {

		// RULE: Response is "omitempty", so a NewsItem with no reactions yet decodes here
		// with a nil map (service.Query hands back zero-valued structs, unlike a load into
		// an already-initialized NewNewsItem()) -- SetDelta assigning into that nil map panics.
		if message.Response == nil {
			message.Response = id.NewMap()
		}

		// Set the response on the message
		if changed := message.Response.SetDelta(responseType, responseID); !changed {
			continue
		}

		// Save the message
		if err := service.Save(session, &message, "Set Response"); err != nil {
			return derp.Wrap(err, location, "Saving message with response")
		}
	}

	// Silence is GoLdEN.
	return nil
}

// CalculateRank generates a unique rank for the message based on the PublishDate and the number of messages
// that already exist in the database with this PublishDate.
func (service *NewsFeed) CalculateRank(message *model.NewsItem) {

	// RULE: Do not reset the rank for items that already have one. This prevents
	// older messages from being re-queued to the top of the list
	if message.Rank > 0 {
		return
	}

	// Super-Quick™️ lock to use the service.counter variable
	service.mutex.Lock()
	defer service.mutex.Unlock()

	// Increment the counter (MOD 1000) so that we have precise ordering of messages
	service.counter = (service.counter + 1) % 1000

	// message.Rank = (time.Now().Unix() * 1000) + int64(service.counter)
	message.Rank = (message.PublishDate * 1000) + int64(service.counter)
}

// CountUnreadNewsItems counts the number of messages for a user/folder that are marked "unread".
func (service *NewsFeed) CountUnreadNewsItems(session data.Session, userID primitive.ObjectID, folderID primitive.ObjectID) (int, error) {

	// Items muted before muting set a read date still read as unread, so they are left out here
	criteria := exp.Equal("userId", userID).
		AndEqual("folderId", folderID).
		AndEqual("readDate", math.MaxInt64).
		AndNotEqual("stateId", model.NewsItemStateMuted).
		AndEqual("deleteDate", 0)

	count, err := service.collection(session).Count(criteria)
	return int(count), err
}

// UpdateNewsFeedFolders moves every NewsItem from a Following into a different Folder, then recalculates its unread count
func (service *NewsFeed) UpdateNewsFeedFolders(session data.Session, userID primitive.ObjectID, followingID primitive.ObjectID, folderID primitive.ObjectID) error {

	rangeFunc, err := service.RangeByFollowingID(session, userID, followingID)

	if err != nil {
		return derp.Wrap(err, "service.NewsFeed", "Listing Activities by following", userID, followingID)
	}

	// Saving recounts the new Folder; the Folders the items leave are recounted after the loop
	previous := make(map[folderKey]bool)

	for message := range rangeFunc {
		if message.FolderID != folderID {
			previous[folderKey{UserID: userID, FolderID: message.FolderID}] = true
		}

		message.FolderID = folderID
		if err := service.Save(session, &message, "UpdateNewsFeedFolders"); err != nil {
			return derp.Wrap(err, "service.NewsFeed", "Saving NewsFeed NewsItem", message)
		}
	}

	// Recalculate the "unread" count on the new folder
	if err := service.folderService.CalculateUnreadCount(session, userID, folderID); err != nil {
		return derp.Wrap(err, "service.NewsFeed", "Calculating unread count for new folder", userID, folderID)
	}

	// ...and on every Folder the items left
	return service.recountFolders(session, previous)
}

// DeleteByUserID marks every NewsFeed belonging to the provided User as deleted
func (service *NewsFeed) DeleteByUserID(session data.Session, userID primitive.ObjectID, note string) error {
	return service.DeleteMany(session, exp.Equal("userId", userID), note)
}

// DeleteByOrigin marks every NewsItem that came from the provided Following as deleted
func (service *NewsFeed) DeleteByOrigin(session data.Session, internalID primitive.ObjectID, note string) error {
	return service.DeleteMany(session, exp.Equal("origin.followingId", internalID), note)
}

// MoveByFolder refiles every NewsItem in one Folder into another
func (service *NewsFeed) MoveByFolder(session data.Session, userID primitive.ObjectID, fromFolderID primitive.ObjectID, toFolderID primitive.ObjectID) error {

	const location = "service.NewsFeed.MoveByFolder"

	// One statement refiles every post, where load-and-save would cost two round trips each
	if err := queries.NewsItemsMoveFolder(session.Context(), service.collection(session), userID, fromFolderID, toFolderID, time.Now().UnixMilli()); err != nil {
		return derp.Wrap(err, location, "Moving NewsFeed records", userID, fromFolderID, toFolderID)
	}

	// Same posts, new drawer.
	return nil
}

// PurgeByUserID permanently removes a User's NewsItems that arrived before the cutoff (Unix
// milliseconds), and recounts the User's Folders when any of them was unread
func (service *NewsFeed) PurgeByUserID(session data.Session, userID primitive.ObjectID, cutoffMillis int64) error {

	const location = "service.NewsFeed.PurgeByUserID"

	// RULE: A zero UserID names no User
	if userID.IsZero() {
		return derp.BadRequest(location, "UserID is required")
	}

	// deleteDate lets the partial idx_NewsFeed_User_CreateDate index serve both queries.
	// A soft-deleted row is left for RecycleDomain.
	criteria := exp.Equal("userId", userID).
		AndLessThan("createDate", cutoffMillis).
		AndEqual("deleteDate", 0)

	// Count the unread rows first, because a purge that removes none leaves every count right
	unreadCount, err := service.collection(session).Count(criteria.AndEqual("readDate", math.MaxInt64))

	if err != nil {
		return derp.Wrap(err, location, "Counting unread NewsItems to purge", userID)
	}

	// Remove every expired row at once
	if err := service.collection(session).HardDelete(criteria); err != nil {
		return derp.Wrap(err, location, "Purging NewsItems", userID)
	}

	if unreadCount == 0 {
		return nil
	}

	// Recount each of the User's Folders
	folders, err := service.folderService.RangeByUserID(session, userID)

	if err != nil {
		return derp.Wrap(err, location, "Listing Folders to recount", userID)
	}

	for folder := range folders {
		if err := service.folderService.CalculateUnreadCount(session, userID, folder.FolderID); err != nil {
			return derp.Wrap(err, location, "Recalculating unread count", folder.FolderID)
		}
	}

	// Out with the old
	return nil
}

/******************************************
 * Inbound Deletes
 ******************************************/

// HasURL returns TRUE if any User on this Domain has a NewsItem with the provided URL
func (service *NewsFeed) HasURL(session data.Session, url string) (bool, error) {

	const location = "service.NewsFeed.HasURL"

	// RULE: An empty URL would match every NewsItem that has none
	if url == "" {
		return false, nil
	}

	result, err := hasRecord(service.collection(session), exp.Equal("url", url))

	if err != nil {
		return false, derp.Wrap(err, location, "Looking up NewsItems by URL", url)
	}

	return result, nil
}

// DeleteByURL marks every User's NewsItem with the provided URL as deleted
func (service *NewsFeed) DeleteByURL(session data.Session, url string, note string) error {

	// RULE: An empty URL would match every NewsItem that has none
	if url == "" {
		return nil
	}

	return service.DeleteMany(session, exp.Equal("url", url), note)
}
