package mastodon

import (
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/server"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/toot"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// https://docs.joinmastodon.org/methods/notifications/
func GetNotifications(serverFactory *server.Factory) func(model.Authorization, txn.GetNotifications) ([]object.Notification, toot.PageInfo, error) {

	const location = "handler.mastodon.GetNotifications"

	return func(auth model.Authorization, t txn.GetNotifications) ([]object.Notification, toot.PageInfo, error) {

		// Get the Domain factory for this request
		factory, err := serverFactory.ByHostname(t.Host)

		if err != nil {
			return []object.Notification{}, toot.PageInfo{}, derp.Wrap(err, location, "Unrecognized Domain")
		}

		// Get a database session for this request
		session, cancel, err := factory.Session(time.Minute)

		if err != nil {
			return []object.Notification{}, toot.PageInfo{}, derp.Wrap(err, location, "Creating session")
		}

		defer cancel()

		// Query this user's notifications with Mastodon paging.  DISLIKE has no Mastodon equivalent,
		// so it is excluded from this API.
		criteria := queryExpressionWithCursors(t, "createDate", notificationCursor(factory, session, auth.UserID)).AndNotEqual("type", model.NotificationTypeDislike)
		criteria = withNotificationTypeFilters(criteria, t.Types, t.ExcludeTypes)

		notifications, err := factory.Notification().QueryByUserID(session, auth.UserID, criteria, option.MaxRows(pageLimit(t.Limit)))

		if err != nil {
			return []object.Notification{}, toot.PageInfo{}, derp.Wrap(err, location, "Querying notifications")
		}

		return notificationsToToots(factory, session, auth, notifications), getPageInfo(notifications), nil
	}
}

// GetNotification implements the Mastodon "get notification" endpoint
func GetNotification(serverFactory *server.Factory) func(model.Authorization, txn.GetNotification) (object.Notification, error) {

	const location = "handler.mastodon.GetNotification"

	return func(auth model.Authorization, t txn.GetNotification) (object.Notification, error) {

		factory, err := serverFactory.ByHostname(t.Host)

		if err != nil {
			return object.Notification{}, derp.Wrap(err, location, "Unrecognized Domain")
		}

		session, cancel, err := factory.Session(time.Minute)

		if err != nil {
			return object.Notification{}, derp.Wrap(err, location, "Creating session")
		}

		defer cancel()

		// Both loads are scoped to auth.UserID, so neither can return another user's notification.
		notification := model.NewNotification()

		if err := loadNotification(factory, session, auth.UserID, t.ID, &notification); err != nil {
			return object.Notification{}, derp.Wrap(err, location, "Loading notification", t.ID)
		}

		// RULE: A DISLIKE has no Mastodon type, so it is hidden here exactly as the list hides it
		if !notification.HasMastodonType() {
			return object.Notification{}, derp.NotFound(location, "Notification not found", t.ID)
		}

		return notificationToToot(factory, session, auth, notification), nil
	}
}

// loadNotification loads the User's Notification by its ID, or by the number that a mobile push carried
func loadNotification(factory *service.Factory, session data.Session, userID primitive.ObjectID, id string, notification *model.Notification) error {

	const location = "handler.mastodon.loadNotification"

	// Every ID but a mobile push's is the Notification's own
	if notificationID, err := primitive.ObjectIDFromHex(id); err == nil {
		return factory.Notification().LoadByID(session, userID, notificationID, notification)
	}

	// RULE: Anything else must be the number that a mobile push carried
	mobileID, err := strconv.ParseInt(id, 10, 64)

	if err != nil {
		return derp.Wrap(err, location, "Invalid notification ID", id, derp.WithBadRequest())
	}

	// A push's number names a second, so look among the User's Notifications from that second
	first, last := model.MobileNotificationRange(mobileID)
	criteria := exp.GreaterOrEqual("_id", first).AndLessOrEqual("_id", last)
	candidates, err := factory.Notification().QueryByUserID(session, userID, criteria)

	if err != nil {
		return derp.Wrap(err, location, "Querying notifications", id)
	}

	// Pick the one whose own number matches
	for _, candidate := range candidates {
		if model.MobileNotificationID(candidate.NotificationID) == mobileID {
			*notification = candidate
			return nil
		}
	}

	// Lost in the mail
	return derp.NotFound(location, "Notification not found", id)
}

// PostNotifications_Clear implements the Mastodon "clear all notifications" endpoint
func PostNotifications_Clear(serverFactory *server.Factory) func(model.Authorization, txn.PostNotifications_Clear) (object.Notification, error) {

	const location = "handler.mastodon.PostNotifications_Clear"

	return func(auth model.Authorization, t txn.PostNotifications_Clear) (object.Notification, error) {

		factory, err := serverFactory.ByHostname(t.Host)

		if err != nil {
			return object.Notification{}, derp.Wrap(err, location, "Unrecognized Domain")
		}

		session, cancel, err := factory.Session(time.Minute)

		if err != nil {
			return object.Notification{}, derp.Wrap(err, location, "Creating session")
		}

		defer cancel()

		if err := factory.Notification().DeleteByUserID(session, auth.UserID, "Cleared via Mastodon API"); err != nil {
			return object.Notification{}, derp.Wrap(err, location, "Clearing notifications")
		}

		return object.Notification{}, nil
	}
}

// PostNotification_Dismiss implements the Mastodon "dismiss notification" endpoint
func PostNotification_Dismiss(serverFactory *server.Factory) func(model.Authorization, txn.PostNotification_Dismiss) (object.Notification, error) {

	const location = "handler.mastodon.PostNotification_Dismiss"

	return func(auth model.Authorization, t txn.PostNotification_Dismiss) (object.Notification, error) {

		factory, err := serverFactory.ByHostname(t.Host)

		if err != nil {
			return object.Notification{}, derp.Wrap(err, location, "Unrecognized Domain")
		}

		session, cancel, err := factory.Session(time.Minute)

		if err != nil {
			return object.Notification{}, derp.Wrap(err, location, "Creating session")
		}

		defer cancel()

		notificationID, err := primitive.ObjectIDFromHex(t.ID)

		if err != nil {
			return object.Notification{}, derp.Wrap(err, location, "Invalid notification ID", t.ID, derp.WithBadRequest())
		}

		// Load (scoped to auth.UserID) then delete, so a user can only dismiss their own notification.
		notification := model.NewNotification()

		if err := factory.Notification().LoadByID(session, auth.UserID, notificationID, &notification); err != nil {

			if derp.IsNotFound(err) {
				return object.Notification{}, nil // Idempotent: already gone.
			}

			return object.Notification{}, derp.Wrap(err, location, "Loading notification", t.ID)
		}

		if err := factory.Notification().Delete(session, &notification, "Dismissed via Mastodon API"); err != nil {
			return object.Notification{}, derp.Wrap(err, location, "Dismissing notification", t.ID)
		}

		return object.Notification{}, nil
	}
}

// https://docs.joinmastodon.org/methods/notifications/#unread-count
func GetNotifications_UnreadCount(serverFactory *server.Factory) func(model.Authorization, txn.GetNotifications_UnreadCount) (object.NotificationsUnreadCount, error) {

	const location = "handler.mastodon.GetNotifications_UnreadCount"

	return func(auth model.Authorization, t txn.GetNotifications_UnreadCount) (object.NotificationsUnreadCount, error) {

		factory, err := serverFactory.ByHostname(t.Host)

		if err != nil {
			return object.NotificationsUnreadCount{}, derp.Wrap(err, location, "Unrecognized Domain")
		}

		session, cancel, err := factory.Session(time.Minute)

		if err != nil {
			return object.NotificationsUnreadCount{}, derp.Wrap(err, location, "Creating session")
		}

		defer cancel()

		// t.Types/t.ExcludeTypes narrow the count the same way they narrow GetNotifications.
		// DISLIKE has no Mastodon equivalent and is never included.
		types := unreadCountTypes(t.Types, t.ExcludeTypes)

		// RULE: No matching type means nothing to count.  CountUnread reads an empty list as "every type".
		if len(types) == 0 {
			return object.NotificationsUnreadCount{Count: 0}, nil
		}

		count, err := factory.Notification().CountUnread(session, auth.UserID, types...)

		if err != nil {
			return object.NotificationsUnreadCount{}, derp.Wrap(err, location, "Counting unread notifications")
		}

		return object.NotificationsUnreadCount{Count: int(count)}, nil
	}
}

// https://docs.joinmastodon.org/methods/notifications/#get-policy
//
// Always answers "accept" -- Emissary delivers anything that clears block/mute rules, with
// no further classification to filter by.
func GetNotificationPolicy(serverFactory *server.Factory) func(model.Authorization, txn.GetNotificationPolicy) (object.NotificationPolicy, error) {

	return func(auth model.Authorization, t txn.GetNotificationPolicy) (object.NotificationPolicy, error) {

		const accept = "accept"

		return object.NotificationPolicy{
			ForNotFollowing:    accept,
			ForNotFollowers:    accept,
			ForNewAccounts:     accept,
			ForPrivateMentions: accept,
			ForLimitedAccounts: accept,
			ForBots:            accept,
			Summary:            object.NotificationPolicySummary{},
		}, nil
	}
}

// notificationsToToots converts Notifications to their Mastodon form, attaching each one's
// Status concurrently -- a MENTION/DIRECT needs a live remote fetch, and a page can hold several.
func notificationsToToots(factory *service.Factory, session data.Session, auth model.Authorization, notifications []model.Notification) []object.Notification {

	const maxConcurrent = 16

	result := make([]object.Notification, len(notifications))

	var waitGroup sync.WaitGroup
	slots := make(chan struct{}, maxConcurrent)

	for index := range notifications {

		waitGroup.Add(1)
		slots <- struct{}{}

		go func(index int) {
			defer recoverGoroutine("handler.mastodon.notificationsToToots")
			defer waitGroup.Done()
			defer func() { <-slots }()
			result[index] = notificationToToot(factory, session, auth, notifications[index])
		}(index)
	}

	waitGroup.Wait()

	// RULE: drop a status-bearing notification whose post couldn't be fetched, matching Mastodon
	return slices.DeleteFunc(result, func(notification object.Notification) bool {
		return notificationNeedsStatus(notification.Type) && notification.Status == nil
	})
}

// notificationNeedsStatus returns TRUE for notification types whose client rendering
// depends on an attached status.
func notificationNeedsStatus(notificationType string) bool {
	switch notificationType {
	case "mention", "favourite", "reblog", "status", "update", "poll":
		return true
	}
	return false
}

// notificationToToot converts a single Notification, attaching the Status it's about when
// there is one.
func notificationToToot(factory *service.Factory, session data.Session, auth model.Authorization, notification model.Notification) object.Notification {

	result := notification.Toot(factory.Host())

	// RULE: A follow names a person, not a post, so it never carries a status. Its ObjectURL is the
	// followed account, which would otherwise be loaded as an empty post that clients fail to decode
	if !notificationCarriesStatus(notification) {
		return result
	}

	switch {

	// A reaction is about one of the recipient's own Streams
	case notificationShowsOwnPost(notification):

		stream := model.NewStream()

		if err := factory.Stream().LoadByID(session, notification.StreamID, &stream); err == nil {
			status := tootStream(factory, session, &stream)
			result.Status = &status
		}

	// Everything else is about the other person's post; fetch it the same way a profile's posts are
	case notification.ObjectURL != "":

		if status, err := statusForPostURL(factory, session, auth, notification.ObjectURL, "handler.mastodon_notificationToToot"); err == nil {
			result.Status = &status
		}
	}

	return result
}

// notificationCarriesStatus reports whether a Notification's Mastodon form includes the status it is about.
func notificationCarriesStatus(notification model.Notification) bool {
	return notification.Type != model.NotificationTypeFollow
}

// notificationShowsOwnPost reports whether a Notification's status is the recipient's own Stream, and not
// the post that the other person wrote. A REPLY or QUOTE has a StreamID too, for the post it answers.
func notificationShowsOwnPost(notification model.Notification) bool {

	if notification.StreamID.IsZero() {
		return false
	}

	switch notification.Type {
	case model.NotificationTypeLike, model.NotificationTypeDislike, model.NotificationTypeAnnounce:
		return true
	}

	return false
}

// mastodonNotificationTypesToInternal maps Mastodon type names from types[]/exclude_types[]
// to Emissary's internal Notification types. An unrecognized Mastodon type maps to nothing.
func mastodonNotificationTypesToInternal(mastodonTypes []string) []string {

	result := make([]string, 0, len(mastodonTypes)*2)

	for _, mastodonType := range mastodonTypes {

		switch mastodonType {

		case "mention":
			result = append(result, model.NotificationTypeDirect, model.NotificationTypeMention, model.NotificationTypeReply)

		case "favourite":
			result = append(result, model.NotificationTypeLike)

		case "reblog":
			result = append(result, model.NotificationTypeAnnounce)

		case "quote":
			result = append(result, model.NotificationTypeQuote)

		case "follow":
			result = append(result, model.NotificationTypeFollow)
		}
	}

	return result
}

// withNotificationTypeFilters applies GetNotifications' optional types/exclude_types filters
// to a query expression already built by queryExpression.
func withNotificationTypeFilters(criteria exp.Expression, types []string, excludeTypes []string) exp.Expression {

	if len(types) > 0 {
		criteria = criteria.AndIn("type", mastodonNotificationTypesToInternal(types))
	}

	if len(excludeTypes) > 0 {
		criteria = criteria.AndNotIn("type", mastodonNotificationTypesToInternal(excludeTypes))
	}

	return criteria
}

// unreadCountTypes builds CountUnread's type filter: an explicit types[] narrows to those
// types, otherwise exclude_types[] is resolved against every producible type.
func unreadCountTypes(types []string, excludeTypes []string) []string {

	// RULE: The filter is always explicit, so a hidden DISLIKE is never counted.
	// An empty result means no type matched, which counts nothing.
	if len(types) > 0 {
		return mastodonNotificationTypesToInternal(types)
	}

	all := []string{
		model.NotificationTypeDirect,
		model.NotificationTypeMention,
		model.NotificationTypeReply,
		model.NotificationTypeLike,
		model.NotificationTypeAnnounce,
		model.NotificationTypeQuote,
		model.NotificationTypeFollow,
	}

	excluded := mastodonNotificationTypesToInternal(excludeTypes)
	result := make([]string, 0, len(all))

	for _, t := range all {
		if !slices.Contains(excluded, t) {
			result = append(result, t)
		}
	}

	return result
}

// notificationCursor resolves a notification ID used as a paging cursor into its createDate
func notificationCursor(factory *service.Factory, session data.Session, userID primitive.ObjectID) cursorResolver {
	return func(id primitive.ObjectID) (int64, bool) {

		notification := model.NewNotification()

		if err := factory.Notification().LoadByID(session, userID, id, &notification); err != nil {
			return 0, false
		}

		return notification.CreateDate, true
	}
}
