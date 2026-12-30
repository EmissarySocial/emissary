package service

import (
	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// ownedRecord names one kind of record that belongs to a User, and removes all of a User's records of that kind
type ownedRecord struct {
	name   string                                                                   // Model type (and field) that this step clears
	remove func(session data.Session, userID primitive.ObjectID, note string) error // Removes every record of this kind for one User
}

// Delete removes a User from the database (virtual delete), along with all of their related records
func (service *User) Delete(session data.Session, user *model.User, note string) error {

	const location = "service.User.Delete"

	// Remove everything a User leaves behind, whether they are deleted or move away
	if err := service.DeleteOwnedRecords(session, user.UserID, "Deleted with owner"); err != nil {
		return derp.Wrap(err, location, "Deleting User's records", user.UserID, note)
	}

	// Remove what only a deleted User gives up
	for _, record := range service.deletedUserRecords(user) {
		if err := record.remove(session, user.UserID, "Deleted with owner"); err != nil {
			return derp.Wrap(err, location, "Deleting User's records", record.name, user.UserID, note)
		}
	}

	// Delete the User from the database
	if err := service.collection(session).Delete(user, note); err != nil {
		return derp.Wrap(err, location, "Deleting User", user.UserID, note)
	}

	// RULE: Deleting the primary user leaves the domain without one
	if err := service.recordPrimaryUser(session, user); err != nil {
		return derp.Wrap(err, location, "Recording the primary user", user.UserID)
	}

	// Farewell, sweet prince
	return nil
}

// DeleteOwnedRecords removes the records that a User leaves behind when they are deleted or move to another server.
// It leaves the User, their Streams, their keys, and their Identity in place.
func (service *User) DeleteOwnedRecords(session data.Session, userID primitive.ObjectID, note string) error {

	const location = "service.User.DeleteOwnedRecords"

	// RULE: The zero UserID names no User, and matches records that belong to the domain
	if userID.IsZero() {
		return derp.Internal(location, "UserID must not be zero")
	}

	// Remove everything first, because each Follower and Rule would otherwise recount the User
	paused := pauseRecounts(session)

	for _, record := range service.ownedRecords() {
		if err := record.remove(paused, userID, note); err != nil {
			return derp.Wrap(err, location, "Deleting owned records", record.name, userID)
		}
	}

	// Count once, for a User who moves away and keeps their profile
	if err := service.recountOnce(session, userID); err != nil {
		return derp.Wrap(err, location, "Recounting the User's records", userID)
	}

	// I'm melting! Melting!
	return nil
}

// ownedRecords lists, in the order they are removed, every kind of record that a deleted or moved User leaves behind
func (service *User) ownedRecords() []ownedRecord {

	return []ownedRecord{

		// Access for connected apps and devices ends first
		{name: "OAuthUserToken", remove: service.oauthUserTokenService.DeleteByUserID},
		{name: "PushSubscription", remove: service.pushSubscriptionService.DeleteByUserID},

		{name: "Annotation", remove: service.annotationService.DeleteByUserID},
		{name: "OutboxMessage", remove: func(session data.Session, userID primitive.ObjectID, _ string) error {
			return service.outboxService.DeleteByParentID(session, model.FollowerTypeUser, userID)
		}},
		{name: "OutboxItem", remove: func(session data.Session, userID primitive.ObjectID, _ string) error {
			return service.outbox2Service.DeleteByActor(session, model.ActorTypeUser, userID)
		}},
		{name: "NewsItem", remove: service.newsFeedService.DeleteByUserID},
		{name: "Collection", remove: service.collectionService.DeleteByUserID},
		{name: "Folder", remove: service.folderService.DeleteByUserID},

		// Deleting an imported Rule writes a RuleSuppression, so suppressions go after Rules
		{name: "Rule", remove: service.ruleService.DeleteByUserID},
		{name: "RuleSuppression", remove: func(session data.Session, userID primitive.ObjectID, _ string) error {
			return service.ruleSuppressionService.DeleteByUserID(session, userID)
		}},
		{name: "Following", remove: service.followingService.DeleteByUserID},

		// Followers are removed without telling Mailchimp (MAILING-LISTS.md D14)
		{name: "Follower", remove: service.followerService.DeleteByUserID},

		{name: "Privilege", remove: service.privilegeService.DeleteByUserID},
		{name: "Product", remove: service.productService.DeleteByUserID},
		{name: "MerchantAccount", remove: service.merchantAccountService.DeleteByUserID},
		{name: "Circle", remove: service.circleService.DeleteByUserID},
		{name: "Notification", remove: service.notificationService.DeleteByUserID},
		{name: "Response", remove: service.responseService.DeleteByUserID},
		{name: "Bookmark", remove: service.bookmarkService.DeleteByUserID},
		{name: "TagFollow", remove: service.tagFollowService.DeleteByUserID},
		{name: "KeyPackage", remove: service.keyPackageService.DeleteByUserID},
		{name: "InboxActivity", remove: service.inboxService.DeleteByUserID},
		{name: "Object", remove: service.objectService.DeleteByUserID},
		{name: "Import", remove: func(session data.Session, userID primitive.ObjectID, _ string) error {
			return service.importService.DeleteByUserID(session, userID)
		}},
	}
}

// deletedUserRecords lists, in the order they are removed, the records that only a deleted User gives up.
// A User who moves away keeps these, because their profile still answers with a redirect.
func (service *User) deletedUserRecords(user *model.User) []ownedRecord {

	return []ownedRecord{
		{name: "EncryptionKey", remove: service.keyService.DeleteByParentID},

		// RULE: The index tasks run after the commit, and find the User gone.  The second re-indexes
		// the Streams this User wrote, which are deleted with the profile or keep only a byline.
		{name: "SearchResult", remove: func(session data.Session, userID primitive.ObjectID, _ string) error {
			service.searchResultService.QueueIndexUser(session, userID)
			service.searchResultService.QueueIndexUserStreams(session, userID)
			return nil
		}},

		// Streams inside the profile go; Streams the User wrote elsewhere stay, with their byline
		{name: "Stream", remove: service.streamService.DeleteByParent},
		{name: "Stream.attributedTo", remove: func(session data.Session, userID primitive.ObjectID, _ string) error {
			return service.streamService.ClearAttributedTo(session, userID)
		}},

		{name: "Attachment", remove: func(session data.Session, userID primitive.ObjectID, note string) error {
			return service.attachmentService.DeleteAll(session, model.AttachmentObjectTypeUser, userID, note)
		}},

		// The person behind the account may still hold Privileges in other Users' Circles
		{name: "Identity", remove: service.identityService.ReleaseFromUser},

		// This removes what Emissary installed at each service and erases the credential, but never touches
		// the account itself -- see MAILING-LISTS.md D14 for why a deleted User keeps their followers there.
		{name: "UserConnection", remove: service.userConnectionService.DeleteByUserID},
	}
}
