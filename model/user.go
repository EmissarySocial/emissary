package model

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"html"
	"net/url"
	"slices"
	"time"

	"github.com/EmissarySocial/emissary/tools/id"
	"github.com/EmissarySocial/emissary/tools/markdown"
	"github.com/EmissarySocial/emissary/tools/replace"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data/journal"
	"github.com/benpate/delta"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/slice"
	"github.com/benpate/rosetta/sliceof"
	"github.com/benpate/toot/object"
	"github.com/benpate/uri"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// User represents a person or machine account that can own pages and sections.
type User struct {
	UserID                 primitive.ObjectID         `json:"userId"               bson:"_id"`                            // Unique identifier for this user.
	MapIDs                 mapof.String               `json:"mapIds"               bson:"mapIds"`                         // Map of IDs for this user on other web services.
	GroupIDs               id.Slice                   `json:"groupIds"             bson:"groupIds"`                       // Slice of IDs for the groups that this user belongs to.
	IconID                 primitive.ObjectID         `json:"iconId"               bson:"iconId"`                         // AttachmentID of this user's avatar/icon image.
	ImageID                primitive.ObjectID         `json:"imageId"              bson:"imageId"`                        // AttachmentID of this user's banner image.
	DisplayName            string                     `json:"displayName"          bson:"displayName"`                    // Name to be displayed for this user
	StatusMessage          string                     `json:"statusMessage"        bson:"statusMessage"`                  // Status summary for this user
	Location               string                     `json:"location"             bson:"location"`                       // Human-friendly description of this user's physical location.
	ProfileURL             string                     `json:"profileUrl"           bson:"profileUrl"`                     // Fully Qualified profile URL for this user (including domain name)
	EmailAddress           string                     `json:"emailAddress"         bson:"emailAddress"`                   // Email address for this user
	VerifiedEmailAddress   string                     `json:"-"                    bson:"verifiedEmailAddress,omitempty"` // The normalized address this User proved through a mailed link. Written only by MarkEmailVerified, never by a form (BUG-006025)
	VerifyEmailCode        string                     `json:"-"                    bson:"verifyEmailCode,omitempty"`      // One-time code that the newest verify-email link carries. Cleared when that link is used (BUG-006186)
	Username               string                     `json:"username"             bson:"username"`                       // This is the primary public identifier for the user.
	Password               string                     `json:"-"                    bson:"password"`                       // Hashed password. Only ever written via a PasswordHasher (see steranko.SetPassword); never contains plaintext.
	Locale                 string                     `json:"locale"               bson:"locale"`                         // Language code for this user's preferred language.
	SignupNote             string                     `json:"signupNote"           bson:"signupNote,omitempty"`           // Note that was included when this user signed up.
	StateID                string                     `json:"stateId"              bson:"stateId"`                        // State ID for this user
	InboxTemplate          string                     `json:"inboxTemplate"        bson:"inboxTemplate"`                  // Template for the user's inbox
	OutboxTemplate         string                     `json:"outboxTemplate"       bson:"outboxTemplate"`                 // Template for the user's outbox
	NoteTemplate           string                     `json:"noteTemplate"         bson:"noteTemplate"`                   // Deprecated: the outbox Template's OutboxMap picks the Template for new notes
	Hashtags               sliceof.String             `json:"hashtags"             bson:"hashtags"`                       // Slice of tags that can be used to categorize this user.
	TagURL                 string                     `json:"tagUrl"               bson:"tagUrl"`                         // URL prefix for hashtag links, denormalized from the outbox Template ("%23" + tag is appended).
	Links                  sliceof.Object[PersonLink] `json:"links"                bson:"links"`                          // Slice of links to profiles on other web services.
	NotificationChannels   sliceof.String             `json:"notificationChannels" bson:"notificationChannels"`           // Slice of ENABLED notification channel keys (see model.NotificationChannel* constants). Empty = all notifications off.
	NotificationEmailHours int                        `json:"notificationEmailHours" bson:"notificationEmailHours"`       // Hours a notification may stay unread before it is emailed (see NotificationEmailHours). 0 = no email.
	NotificationEmailDate  int64                      `json:"-"                    bson:"notificationEmailDate"`          // Unix epoch MILLISECONDS. No notification created at or before this moment can cause an email.
	PasswordReset          PasswordReset              `json:"-"                    bson:"passwordReset"`                  // Most recent password reset information.
	LockoutNoticeDate      int64                      `json:"-"                    bson:"signinLockoutNoticeDate"`        // Unix epoch MILLISECONDS when the owner was last emailed about a signin lockout. Written only by queries.ClaimSigninLockoutNotice.
	Data                   mapof.String               `json:"data"                 bson:"data"`                           // Custom profile data that can be stored with this User.
	ProfileFingerprint     string                     `json:"profileFingerprint"   bson:"profileFingerprint"`             // Hash of the last-saved actor document (GetJSONLD). User.Save compares it to detect profile changes that must federate as an ActivityPub Update.
	MovedTo                string                     `json:"movedTo"              bson:"movedTo,omitempty"`              // If present, this user has been moved to a new URL, and cannot sign in to this profile anymore.
	FollowerCount          int                        `json:"followerCount"        bson:"followerCount"`                  // Number of followers for this user
	FollowingCount         int                        `json:"followingCount"       bson:"followingCount"`                 // Number of actors that this user is following
	RuleCount              int                        `json:"ruleCount"            bson:"ruleCount"`                      // Number of rules (blocks) that this user has implemented
	IsOwner                bool                       `json:"isOwner"              bson:"isOwner"`                        // If TRUE, then this user is a website owner with FULL privileges.
	IsPrimary              bool                       `json:"isPrimary"            bson:"isPrimary"`                      // If TRUE, then this owner is the one person the domain vouches for (IndieAuth).
	IsPublic               bool                       `json:"isPublic"             bson:"isPublic"`                       // If TRUE, then this user's profile is publicly visible
	IsBridgeBluesky        delta.Bool                 `json:"isBridgeBluesky"      bson:"isBridgeBluesky"`                // If TRUE, then allow this user to be bridged to Bluesky
	IsIndexable            delta.Bool                 `json:"isIndexable"          bson:"isIndexable"`                    // If TRUE, then this user's profile can be indexed by search engines.  Always FALSE while IsPublic is FALSE.

	journal.Journal `json:"-" bson:",inline"`
}

// NewUser returns a fully initialized User object.
func NewUser() User {
	return User{
		UserID:               primitive.NewObjectID(),
		MapIDs:               mapof.NewString(),
		GroupIDs:             id.NewSlice(),
		Links:                sliceof.NewObject[PersonLink](),
		Data:                 mapof.NewString(),
		NotificationChannels: DefaultNotificationChannels(),

		NotificationEmailHours: NotificationEmailHoursDefault,
	}
}

/******************************************
 * data.Object Interface
 ******************************************/

// ID returns the primary key for this record
func (user *User) ID() string {
	return user.UserID.Hex()
}

// NotificationEnabled returns TRUE if any of the provided channels is enabled in this
// User's notification settings.  Both slices are tiny (≤5 items), so a nested scan is fine.
func (user User) NotificationEnabled(channels []string) bool {

	for _, channel := range channels {
		for _, enabled := range user.NotificationChannels {
			if channel == enabled {
				return true
			}
		}
	}

	return false
}

// NotificationEmailWindow returns the range of createDates (Unix epoch MILLISECONDS) that make this
// User owed an email at the given moment: later than `after`, and no later than `before`.
func (user User) NotificationEmailWindow(nowMillis int64) (after int64, before int64, ok bool) {

	// RULE: Zero hours means "No email".  A value outside the list is treated the same way.
	if !slices.Contains(NotificationEmailHours(), user.NotificationEmailHours) || (user.NotificationEmailHours == 0) {
		return 0, 0, false
	}

	// RULE: An email needs somewhere to go
	if user.EmailAddress == "" {
		return 0, 0, false
	}

	after = user.NotificationEmailDate
	before = nowMillis - int64(user.NotificationEmailHours)*millisecondsPerHour

	// RULE: Nothing can be both newer than the watermark and old enough to send
	if before <= after {
		return 0, 0, false
	}

	return after, before, true
}

/******************************************
 * Conversion Methods
 ******************************************/

// PersonLink returns a PersonLink that points at this User
func (user User) PersonLink() PersonLink {
	return PersonLink{
		UserID:       user.UserID,
		Name:         user.DisplayName,
		Username:     user.Username,
		ProfileURL:   user.ProfileURL,
		InboxURL:     user.ActivityPubInboxURL(),
		EmailAddress: user.EmailAddress,
		IconURL:      user.ActivityPubIconURL(),
	}
}

// Summary generates a lightweight summary of this user record.
func (user User) Summary() UserSummary {
	return UserSummary{
		UserID:       user.UserID,
		DisplayName:  user.DisplayName,
		Username:     user.Username,
		EmailAddress: user.EmailAddress,
		IconID:       user.IconID,
		ProfileURL:   user.ProfileURL,
		IsPrimary:    user.IsPrimary,
	}
}

// IndieAuthMe returns the profile URL that IndieAuth vouches for on this User's behalf, or an
// empty string when the domain vouches for nobody
func (user User) IndieAuthMe() string {

	// RULE: Only the domain's primary user gets a `me`
	if !user.RepresentsDomain() {
		return ""
	}

	// RULE: A client must fetch `me` to confirm it, and a non-public profile answers 404 (IndieAuth §5.4)
	if !user.IsPublic {
		return ""
	}

	return user.ProfileURL
}

// IsSearchable returns TRUE if this User, and the Streams they author, may appear in the search index
func (user User) IsSearchable() bool {

	// RULE: A deleted User is never searchable
	if user.IsDeleted() {
		return false
	}

	// RULE: A hidden profile is never searchable, whatever its IsIndexable says
	if !user.IsPublic {
		return false
	}

	return user.IsIndexable.Value()
}

// RepresentsDomain returns TRUE if this User is the domain's primary user: an owner,
// flagged primary, whose record is not deleted
func (user User) RepresentsDomain() bool {

	// RULE: Only an owner can be the primary user
	if !user.IsOwner {
		return false
	}

	// RULE: A deleted User represents nobody
	if user.IsDeleted() {
		return false
	}

	return user.IsPrimary
}

/******************************************
 * Group Interface
 ******************************************/

// IsGroupMember returns TRUE if this User belongs to ANY of the provided groupIDs
func (user *User) IsGroupMember(groupIDs ...primitive.ObjectID) bool {

	for _, groupID := range groupIDs {
		for _, existingID := range user.GroupIDs {
			if existingID == groupID {
				return true
			}
		}
	}
	return false
}

// AddGroup adds a new group to this user's list of groups, avoiding duplicates
func (user *User) AddGroup(groupID primitive.ObjectID) {

	for _, existingID := range user.GroupIDs {
		if existingID == groupID {
			return
		}
	}

	user.GroupIDs = append(user.GroupIDs, groupID)
}

// RemoveGroup removes a group from this user's list of groups
func (user *User) RemoveGroup(groupID primitive.ObjectID) {

	for index, existingID := range user.GroupIDs {
		if existingID == groupID {
			user.GroupIDs = append(user.GroupIDs[:index], user.GroupIDs[index+1:]...)
			return
		}
	}
}

/******************************************
 * Verified Email Address
 ******************************************/

// HasVerifiedEmail returns TRUE when this User has proved, through a mailed link, that they own their current EmailAddress
func (user User) HasVerifiedEmail() bool {
	return user.HasEmailAddress(user.VerifiedEmailAddress)
}

// HasEmailAddress returns TRUE when the provided address is this User's EmailAddress, ignoring case and whitespace
func (user User) HasEmailAddress(emailAddress string) bool {

	normalized := NormalizeEmailAddress(emailAddress)

	if normalized == "" {
		return false
	}

	return normalized == NormalizeEmailAddress(user.EmailAddress)
}

// MarkEmailVerified records that this User has proved they own their current EmailAddress.
// Call it only after a link mailed to that address has been followed.
func (user *User) MarkEmailVerified() {
	user.VerifiedEmailAddress = NormalizeEmailAddress(user.EmailAddress)
}

/******************************************
 * Steranko Interfaces
 ******************************************/

// GetUsername returns the username for this User.  A part of the "steranko.User" interface.
func (user *User) GetUsername() string {
	return user.Username
}

// GetHashedPassword returns the hashed password for this User.  A part of the "steranko.User" interface.
func (user *User) GetHashedPassword() string {
	return user.Password
}

// SetUsername updates the username for this User.  A part of the "steranko.User" interface.
func (user *User) SetUsername(username string) {
	user.Username = username
}

// SetHashedPassword updates the already-hashed password for this User.
// Part of the "steranko.User" interface.
func (user *User) SetHashedPassword(hashedValue string) {

	// To set a password from plaintext, use steranko's SetPassword, which hashes
	// with the configured PasswordHasher first.
	user.Password = hashedValue
}

/******************************************
 * StateSetter Methods
 ******************************************/

// SetState updates the workflow state of this User.  It is part of the StateSetter interface.
func (user *User) SetState(stateID string) {
	user.StateID = stateID
}

/******************************************
 * AccessLister Interface
 ******************************************/

// State returns the current state of this User.
// It is part of the AccessLister interface
func (user *User) State() string {
	// HACK: Users do not have real workflow states yet, so every User reports "default"
	// instead of user.StateID.
	return "default"
}

// IsAuthor returns TRUE if the provided UserID the author of this User
// It is part of the AccessLister interface
func (user *User) IsAuthor(authorID primitive.ObjectID) bool {
	return false
}

// IsMyself returns TRUE if this object directly represents the provided UserID
// It is part of the AccessLister interface
func (user *User) IsMyself(userID primitive.ObjectID) bool {
	return !userID.IsZero() && userID == user.UserID
}

// RolesToGroupIDs returns a slice of Group IDs that grant access to any of the requested roles.
// It is part of the AccessLister interface
func (user *User) RolesToGroupIDs(roleIDs ...string) Permissions {
	return defaultRolesToGroupIDs(user.UserID, roleIDs...)
}

// RolesToPrivilegeIDs returns a slice of Privileges that grant access to any of the requested roles.
// It is part of the AccessLister interface
func (user *User) RolesToPrivilegeIDs(roleIDs ...string) Permissions {
	return NewPermissions()
}

// SummaryHTML renders the User's StatusMessage from Markdown to HTML, linkifying
// any #hashtags with the tag URL denormalized from the outbox Template
func (user User) SummaryHTML() string {

	// The shared converter sanitizes with bluemonday, so raw HTML in a bio is filtered
	// down to safe markup (not escaped) and is safe to render on our own origin.
	result := markdown.ToHTML(user.StatusMessage)

	// RULE: Only linkify when the outbox Template defines a tag URL
	if tagURL := HashtagURLPrefix(uri.Host(user.ProfileURL), user.TagURL); tagURL != "" {
		result = replace.Linkify(result, tagURL, user.Hashtags)
	}

	return result
}

/******************************************
 * ActivityPub Interfaces
 ******************************************/

// MigrationJSONLD returns the `migration` property of this User's actor document: the URL of
// every collection that an account export serves
func (user User) MigrationJSONLD() mapof.String {

	exportURL := user.ActivityPubURL() + "/export"

	result := mapof.String{
		"outbox":    exportURL + "/outbox",
		"content":   exportURL + "/content",
		"following": exportURL + "/following",
		"blocked":   exportURL + "/blocked",
	}

	for _, collection := range MigrationCollections() {
		result[collection.Key] = exportURL + "/" + collection.Path
	}

	return result
}

// CalcProfileFingerprint returns a hex-encoded SHA-256 of this User's public actor
// document (GetJSONLD)
func (user User) CalcProfileFingerprint() (string, error) {

	const location = "model.User.CalcProfileFingerprint"

	// Identical profiles always produce identical fingerprints, because json.Marshal
	// serializes map keys in sorted order.

	asJSON, err := json.Marshal(user.GetJSONLD())

	if err != nil {
		return "", derp.Wrap(err, location, "Marshalling actor document", user.UserID)
	}

	digest := sha256.Sum256(asJSON)

	// Sixty-four nibbles of pure identity
	return hex.EncodeToString(digest[:]), nil
}

// GetJSONLD returns this User's public ActivityPub actor document as a JSON-LD map.
func (user User) GetJSONLD() mapof.Any {

	contextList := sliceof.Any{
		vocab.ContextTypeActivityStreams,
		vocab.ContextTypeSecurity,
		vocab.ContextTypeToot,
		// TEMPORARY: the MLS context (0.4.0) has an invalid "@type": "id" that fails strict
		// JSON-LD expansion, so Funkwhale cannot follow any Emissary actor. Restore once
		// swicg/activitypub-e2ee fixes it. See model/AGENTS.md.
		// vocab.ContextTypeSocialWebMLS,
	}

	serverURL := uri.Host(user.ProfileURL)

	result := mapof.Any{
		vocab.AtContext:                 contextList,
		vocab.PropertyID:                user.ActivityPubURL(),
		vocab.PropertyType:              vocab.ActorTypePerson,
		vocab.PropertyURL:               user.Host() + "/@" + user.Username,
		vocab.PropertyName:              user.DisplayName,
		vocab.PropertyPreferredUsername: user.Username,
		vocab.PropertyTootDiscoverable:  true,
		vocab.PropertyTootIndexable:     user.IsIndexable.Value(),
		vocab.PropertyInbox:             user.ActivityPubInboxURL(),
		vocab.PropertyOutbox:            user.ActivityPubOutboxURL(),
		vocab.PropertyFollowing:         user.ActivityPubFollowingURL(),
		vocab.PropertyFollowers:         user.ActivityPubFollowersURL(),

		// Removed "Liked" for now.
		// vocab.PropertyLiked:             user.ActivityPubLikedURL(),

		// Always allow general direct messages, but MLS messages require additional approval.
		"emissary:messages": user.ActivityPubInboxURL_DirectMessages(),

		// Removing "Featured" until I can sort out how to use it for Bandwagon "featured" posts
		// WITHOUT making all of the posts "pinned" --> https://mastodon.me.uk/@delanthear/114873976765234644
		// vocab.PropertyFeatured:          user.ActivityPubFeaturedURL(),

		vocab.PropertyEndpoints: mapof.String{
			vocab.EndpointOAuthAuthorization: serverURL + "/oauth/authorize",
			vocab.EndpointOAuthToken:         serverURL + "/oauth/token",
			vocab.EndpointStartMigration:     serverURL + "/@" + user.UserID.Hex() + "/export/start",
			vocab.EndpointFinishMigration:    serverURL + "/@me/settings/export",
			vocab.EndpointProxyURL:           serverURL + "/.proxy",
		},
	}

	if user.StatusMessage != "" {
		result[vocab.PropertySummary] = user.SummaryHTML()
	}

	if iconURL := user.ActivityPubIconURL(); iconURL != "" {
		result[vocab.PropertyIcon] = mapof.Any{
			vocab.PropertyType:      vocab.ObjectTypeImage,
			vocab.PropertyMediaType: "image/webp",
			vocab.PropertyURL:       user.ActivityPubIconURL(),
		}
	}

	if imageURL := user.ActivityPubImageURL(); imageURL != "" {
		result[vocab.PropertyImage] = mapof.Any{
			vocab.PropertyType:      vocab.ObjectTypeImage,
			vocab.PropertyMediaType: "image/webp",
			vocab.PropertyURL:       user.ActivityPubImageURL(),
		}
	}

	if user.Hashtags.NotEmpty() {
		result[vocab.PropertyTag] = slice.Map(user.Hashtags, func(tag string) mapof.Any {

			hashtag := mapof.Any{
				vocab.PropertyType: vocab.LinkTypeHashtag,
				vocab.PropertyName: "#" + tag,
			}

			// Include the link target when the outbox Template defines one.
			// It is made absolute because this document is read by other servers.
			if href := HashtagURL(serverURL, user.TagURL, tag); href != "" {
				hashtag[vocab.PropertyHref] = href
			}

			return hashtag
		})
	}

	if user.Links.NotEmpty() {
		result[vocab.PropertyAttachment] = slice.Map(user.Links, func(link PersonLink) mapof.Any {
			return mapof.Any{
				vocab.PropertyType: "PropertyValue",
				vocab.PropertyName: link.Name,
				"value":            profileLinkHTML(link.ProfileURL),
			}
		})
	}

	return result
}

// ActivityPubURL returns the canonical ActivityPub actor ID for this User (their profile URL)
func (user *User) ActivityPubURL() string {
	return user.ProfileURL
}

// ActivityPubInboxURL returns the URL of this User's ActivityPub inbox
func (user *User) ActivityPubInboxURL() string {
	if user.ProfileURL == "" {
		return ""
	}

	return user.ProfileURL + "/pub/inbox"
}

// ActivityPubOutboxURL returns the URL of this User's ActivityPub outbox
func (user *User) ActivityPubOutboxURL() string {
	if user.ProfileURL == "" {
		return ""
	}

	return user.ProfileURL + "/pub/outbox"
}

// ActivityPubFollowingURL returns the URL of this User's following collection
func (user *User) ActivityPubFollowingURL() string {
	if user.ProfileURL == "" {
		return ""
	}

	return user.ProfileURL + "/pub/following"
}

// ActivityPubFollowersURL returns the URL of this User's followers collection
func (user *User) ActivityPubFollowersURL() string {
	if user.ProfileURL == "" {
		return ""
	}

	return user.ProfileURL + "/pub/followers"
}

// ActivityPubInboxURL_DirectMessages returns the URL of this User's direct-message inbox
func (user *User) ActivityPubInboxURL_DirectMessages() string {
	if user.ProfileURL == "" {
		return ""
	}

	return user.ProfileURL + "/pub/inbox/direct-messages"
}

// ActivityPubIconURL returns the URL of this User's avatar image, or "" if none is set
func (user *User) ActivityPubIconURL() string {

	if user.IconID.IsZero() {
		return ""
	}
	return user.ProfileURL + "/attachments/" + user.IconID.Hex()
}

// ActivityPubImageURL returns the URL of this User's banner image, or "" if none is set
func (user *User) ActivityPubImageURL() string {

	if user.ImageID.IsZero() {
		return ""
	}
	return user.ProfileURL + "/attachments/" + user.ImageID.Hex()
}

// ActivityPubFeaturedURL returns the URL of this User's "featured" collection
func (user *User) ActivityPubFeaturedURL() string {
	if user.ProfileURL == "" {
		return ""
	}

	return user.ProfileURL + "/pub/featured"
}

// ActivityPubInboxURL_DirectMessages_MLS returns the URL of this User's MLS-encrypted direct-message inbox
func (user *User) ActivityPubInboxURL_DirectMessages_MLS() string {
	if user.ProfileURL == "" {
		return ""
	}

	return user.ProfileURL + "/pub/inbox/direct-messages/mls"
}

// ActivityPubKeyPackagesURL returns the URL of this User's MLS keyPackages collection
func (user *User) ActivityPubKeyPackagesURL() string {
	if user.ProfileURL == "" {
		return ""
	}

	return user.ProfileURL + "/pub/keyPackages"
}

// ActivityPubLikedURL returns the URL of this User's liked collection
func (user *User) ActivityPubLikedURL() string {
	if user.ProfileURL == "" {
		return ""
	}

	return user.ProfileURL + "/pub/liked"
}

// ActivityPubPublicKeyURL returns the key ID ("#main-key" fragment URL) for this User's public key
func (user *User) ActivityPubPublicKeyURL() string {
	if user.ProfileURL == "" {
		return ""
	}

	return user.ProfileURL + "#main-key"
}

// ActivityPubRepliesURL returns the URL of this User's replies collection
func (user *User) ActivityPubRepliesURL() string {
	if user.ProfileURL == "" {
		return ""
	}

	return user.ProfileURL + "/pub/replies"
}

// ActivityPubSSEEndpoint_Inbox returns the Server-Sent Event endpoint that streams this User's inbox activity
func (user *User) ActivityPubSSEEndpoint_Inbox() string {
	if user.ProfileURL == "" {
		return ""
	}

	// The "@me" alias resolves to the signed-in User, who is the only party permitted to read this inbox.
	return user.Host() + "/@me/sse/inbox"
}

// ActivityPubSSEEndpoint_Inbox_DirectMessages returns the Server-Sent Event endpoint that streams this User's direct messages
func (user *User) ActivityPubSSEEndpoint_Inbox_DirectMessages() string {
	if user.ProfileURL == "" {
		return ""
	}

	// The "@me" alias resolves to the signed-in User, who is the only party permitted to read this inbox.
	return user.Host() + "/@me/sse/inbox/direct-messages"
}

// ActivityPubSSEEndpoint_Inbox_DirectMessages_MLS returns the Server-Sent Event endpoint that streams this User's MLS-encrypted direct messages
func (user *User) ActivityPubSSEEndpoint_Inbox_DirectMessages_MLS() string {
	if user.ProfileURL == "" {
		return ""
	}

	// The "@me" alias resolves to the signed-in User, who is the only party permitted to read this inbox.
	return user.Host() + "/@me/sse/inbox/direct-messages/mls"
}

// JSONFeedURL returns the URL of this User's JSON Feed
func (user *User) JSONFeedURL() string {
	if user.ProfileURL == "" {
		return ""
	}

	return user.ProfileURL + "/feed?type=json"
}

/******************************************
 * Mastodon API
 ******************************************/

// Toot returns this User as a Mastodon-API Account object
//
// ID uses the local hex UserID, not the actor URL (user.ActivityPubURL(), which
// still populates the separate URL field below). The official Mastodon iOS app's
// local account cache breaks on a URL-shaped account ID -- confirmed directly
// against a live server, not just a documentation reading -- so every local account
// needs a short, stable, non-URL ID here. handler/mastodon/accounts.go's
// loadUserByAccountID/resolveAccountURL/resolveAccountID accept and resolve both
// forms (this short hex ID for local accounts, and the URL-encoded opaque ID
// model.EncodeRemoteAccountID produces -- returned by GetAccount_Lookup -- for
// remote ones), so the rest of the API stays consistent no matter which form a
// client holds for a given account. host (e.g. "https://example.com") supplies the default images.
func (user User) Toot(host string) object.Account {
	return WithMastodonDefaultImages(object.Account{
		ID:             user.UserID.Hex(),
		Username:       user.Username,
		Acct:           user.Username, // Per the Mastodon API: "Equal to username for local users."
		URL:            user.ActivityPubURL(),
		DisplayName:    user.DisplayName,
		Note:           user.StatusMessage,
		Avatar:         user.ActivityPubIconURL(),
		AvatarStatic:   user.ActivityPubIconURL(),
		Header:         user.ActivityPubImageURL(),
		HeaderStatic:   user.ActivityPubImageURL(),
		Discoverable:   user.IsPublic,
		CreatedAt:      MastodonDate(time.UnixMilli(user.CreateDate)), // CreateDate is milliseconds (journal UnixMilli)
		FollowersCount: user.FollowerCount,
		FollowingCount: user.FollowingCount,
		Fields:         user.tootFields(),
	}, host)
}

// tootFields returns this User's profile links as Mastodon account fields, each with the same
// rel="me" link the ActivityPub profile publishes. Links missing a label or an address are skipped.
func (user User) tootFields() []object.AccountField {

	result := make([]object.AccountField, 0, len(user.Links))

	for _, link := range user.Links {

		if link.Name == "" || link.ProfileURL == "" {
			continue
		}

		result = append(result, object.AccountField{
			Name:  link.Name,
			Value: profileLinkHTML(link.ProfileURL),
		})
	}

	return result
}

// profileLinkHTML returns the rel="me" link that the actor document and the Mastodon API both show
// for one profile address, escaped so the address can only ever be text
func profileLinkHTML(profileURL string) string {
	address := html.EscapeString(profileURL)
	return `<a href="` + address + `" rel="me nofollow noopener" translate="no">` + address + `</a>`
}

// TootSourceFields returns this User's profile links as the plain-text fields a Mastodon client
// edits and sends back: the label and the address, without the link markup. Skips the same links tootFields does.
func (user User) TootSourceFields() []object.AccountField {

	result := make([]object.AccountField, 0, len(user.Links))

	for _, link := range user.Links {

		if link.Name == "" || link.ProfileURL == "" {
			continue
		}

		result = append(result, object.AccountField{Name: link.Name, Value: link.ProfileURL})
	}

	return result
}

// GetRank returns this User's sort rank for the Mastodon API (their create date)
func (user User) GetRank() int64 {
	return user.CreateDate
}

/******************************************
 * Activity Intent Data
 ******************************************/

// ActivityIntentProfile returns the compact profile map used by Activity Intent handshakes
func (user User) ActivityIntentProfile() mapof.Any {

	return mapof.Any{
		vocab.PropertyID:                user.ActivityPubURL(),
		vocab.PropertyName:              user.DisplayName,
		vocab.PropertyIcon:              user.ActivityPubIconURL(),
		vocab.PropertyURL:               user.ActivityPubURL(),
		vocab.PropertyPreferredUsername: "@" + user.Username + "@" + user.Hostname(),
	}
}

// Host returns the protocol + hostname of the server where this User's profile lives
func (user User) Host() string {

	// RULE: The profile's own scheme and host keep a custom port and IPv6 brackets, which Hostname drops
	if profile, err := url.Parse(user.ProfileURL); err == nil && profile.Scheme != "" && profile.Host != "" {
		return profile.Scheme + "://" + profile.Host
	}

	hostname := user.Hostname()

	return uri.GuessProtocolForHostname(hostname) + hostname
}

// Hostname returns the domain-only hostname of the server where this User's profile lives
func (user User) Hostname() string {

	return uri.Hostname(user.ProfileURL)
}
