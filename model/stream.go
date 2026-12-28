package model

import (
	"net/url"
	"regexp"
	"time"

	"github.com/EmissarySocial/emissary/tools/datetime"
	"github.com/EmissarySocial/emissary/tools/id"
	"github.com/EmissarySocial/emissary/tools/set"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data/journal"
	"github.com/benpate/delta"
	"github.com/benpate/geo"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/slice"
	"github.com/benpate/rosetta/sliceof"
	"github.com/benpate/toot/object"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Stream corresponds to a top-level path on any Domain.
type Stream struct {
	StreamID         primitive.ObjectID      `json:"streamId,omitzero"         bson:"_id"`                    // Unique identifier of this Stream.
	ParentID         primitive.ObjectID      `json:"parentId,omitzero"         bson:"parentId"`               // Unique identifier of the "parent" stream.
	ParentIDs        id.Slice                `json:"parentIds,omitzero"        bson:"parentIds"`              // List of all parent IDs, including the current parent.  This is used to generate "breadcrumbs" for the Stream.
	Rank             int                     `json:"rank,omitzero"             bson:"rank"`                   // If Template uses a custom sort order, then this is the value used to determine the position of this Stream.
	RankAlt          int                     `json:"rankAlt,omitzero"          bson:"rankAlt"`                // Alternate sort criteria
	NavigationID     string                  `json:"navigationId,omitzero"     bson:"navigationId"`           // Unique identifier of the "top-level" Stream that this record falls within.
	TemplateID       string                  `json:"templateId,omitzero"       bson:"templateId"`             // Unique identifier (name) of the Template to use when building this Stream in HTML.
	ParentTemplateID string                  `json:"parentTemplateId,omitzero" bson:"parentTemplateId"`       // Unique identifier (name) of the parent's Template.
	StateID          delta.String            `json:"stateId,omitzero"          bson:"stateId"`                // Unique identifier of the State this Stream is in.  This is used to populate the State information from the Template service at load time.
	SocialRole       string                  `json:"socialRole,omitzero"       bson:"socialRole,omitempty"`   // Role to use for this Stream in social integrations (Article, Note, Image, etc)
	Groups           mapof.Object[id.Slice]  `json:"groups,omitzero"           bson:"groups,omitempty"`       // Groups maps roles into GroupIDs for this Stream.  This is used to determine access rights for the Stream.
	Circles          mapof.Object[id.Slice]  `json:"circles,omitzero"          bson:"circles,omitempty"`      // Circles maps roles into CircleIDs for this Stream.  This is used to determine access rights for the Stream.
	Products         mapof.Object[id.Slice]  `json:"products,omitzero"         bson:"products,omitempty"`     // Products maps roles into ProductIDs for this Stream.  This is used to determine access rights for the Stream.
	PrivilegeIDs     Permissions             `json:"privilegeIds,omitzero"     bson:"privilegeIds,omitempty"` // List of ALL Privilege IDs that grant ANY permissions to this Stream (denormalized from the Products and Circles maps)
	DefaultAllow     Permissions             `json:"defaultAllow,omitzero"     bson:"defaultAllow,omitempty"` // List of Groups that are allowed to perform the 'default' (view) action.  This is used to query general access to the Stream from the database, before performing server-based authentication.
	URL              string                  `json:"url,omitzero"              bson:"url,omitempty"`          // URL of the original document
	Token            delta.String            `json:"token,omitzero"            bson:"token,omitempty"`        // Unique value that identifies this element in the URL
	Label            string                  `json:"label,omitzero"            bson:"label,omitempty"`        // Label/Title of the document
	Summary          string                  `json:"summary,omitzero"          bson:"summary,omitempty"`      // Brief summary of the document.  On a Sensitive Stream, it is the content warning.
	Sensitive        bool                    `json:"sensitive,omitzero"        bson:"sensitive,omitempty"`    // TRUE if readers should see this document only after choosing to (ActivityPub "sensitive")
	Icon             string                  `json:"icon,omitzero"             bson:"icon,omitempty"`         // Icon CSS/Token for the document
	IconURL          string                  `json:"iconUrl,omitzero"          bson:"iconUrl,omitempty"`      // URL of this document's icon/thumbnail image
	Context          string                  `json:"context,omitzero"          bson:"context,omitempty"`      // Context of this document (usually a URL)
	InReplyTo        string                  `json:"inReplyTo,omitzero"        bson:"inReplyTo"`              // If this stream is a reply to another stream or web page, then this links to the original document.
	SharedURL        string                  `json:"sharedUrl,omitzero"        bson:"sharedUrl,omitempty"`    // The web page this stream shares, published as a Link attachment.
	AttributedTo     PersonLink              `json:"attributedTo,omitzero"     bson:"attributedTo,omitempty"` // List of people who are attributed to this document
	Content          Content                 `json:"content,omitzero"          bson:"content,omitempty"`      // Body content object for this Stream.
	Widgets          set.Slice[StreamWidget] `json:"widgets,omitzero"          bson:"widgets,omitempty"`      // Additional widgets to include when building this Stream.
	Hashtags         sliceof.String          `json:"hashtags,omitzero"         bson:"hashtags,omitempty"`     // DEPRECATED: superseded by Tags. Dual-written for one release; see projects/TAGS-UNIFICATION.md
	Tags             TagList                 `json:"tags"                      bson:"tags,omitempty"`         // All tags on this document -- #hashtags and @mentions -- with their AS2 types
	Location         geo.Address             `json:"location,omitzero"         bson:"location,omitempty"`     // Location assigned to this stream
	Data             mapof.Any               `json:"data,omitzero"             bson:"data,omitempty"`         // Set of data to populate into the Template.  This is validated by the JSON-Schema of the Template.
	StartDate        datetime.DateTime       `json:"startDate,omitzero"        bson:"startDate,omitempty"`    // Date/Time to publish as a "start date" for this Stream (semantics are dependent on the Template)
	EndDate          datetime.DateTime       `json:"endDate,omitzero"          bson:"endDate,omitempty"`      // Date/Time to publish as an "end date" for this Stream (semantics are dependent on the Template)
	Syndication      delta.Slice[string]     `json:"syndication,omitzero"      bson:"syndication,omitempty"`  // List of external services that this Stream has been syndicated to.
	MovedTo          string                  `json:"movedTo"                   bson:"movedTo,omitempty"`      // If present, then this stream has been moved to a new location.
	PublishDate      int64                   `json:"publishDate,omitzero"      bson:"publishDate"`            // Unix epoch SECONDS when this document first entered the outbox, or a date its author set (0 = never entered the outbox).  It hides nothing.
	EditDate         int64                   `json:"editDate,omitzero"         bson:"editDate,omitempty"`     // Unix epoch SECONDS when the author last edited this document after publishing it (0 = never edited).  The Stream service sets it from ContentFingerprint.
	IsFeatured       bool                    `json:"isFeatured,omitzero"       bson:"isFeatured"`             // TRUE if this Stream is featured by its parent container.
	IsSubscribable   bool                    `json:"isSubscribable,omitzero"   bson:"isSubscribable"`         // TRUE if this Stream uses the Products service to determine access rights.
	ReplyPolicy      string                  `json:"replyPolicy,omitzero"      bson:"replyPolicy,omitempty"`  // Who may reply: ReplyPolicyEveryone (or empty) or ReplyPolicyNobody.  Enforced when an inbound reply is recorded.
	ReplyCount       int                     `json:"replyCount"                bson:"replyCount"`             // Denormalized count of replies to this Stream (maintained by the Stream service's reply funnel).
	LikeCount        int                     `json:"likeCount"                 bson:"likeCount"`              // Denormalized count of "Like" responses to this Stream (maintained by the Response service).
	DislikeCount     int                     `json:"dislikeCount"              bson:"dislikeCount"`           // Denormalized count of "Dislike" responses to this Stream (maintained by the Response service).
	ShareCount       int                     `json:"shareCount"                bson:"shareCount"`             // Denormalized count of "Announce" (share) responses to this Stream (maintained by the Response service).

	// Outbox fields are written by the Stream service alone.  No form can set them.
	IsOutbox    delta.Bool   `json:"isOutbox,omitzero" bson:"isOutbox"`              // TRUE if this Stream is sent to its author's followers.  Copied from the "outbox" flag of its Template's State.
	Fingerprint delta.String `json:"-"                 bson:"fingerprint,omitempty"` // Hash of the JSON-LD that followers last received.  Empty when followers hold nothing.

	// ContentFingerprint is written by the Stream service alone, which dates an edit when it changes
	ContentFingerprint string `json:"-" bson:"contentFingerprint,omitempty"` // Hash of what the author wrote, as of the last save in the outbox.  Empty until then.

	// Deprecated: Permissions maps UserIDs/GroupIDs into Roles for this Stream.
	// Permissions mapof.Object[sliceof.String] `json:"" bson:"permissions,omitempty"`

	journal.Journal `json:"journal" bson:",inline"`
}

// NewStream returns a fully initialized Stream object.
func NewStream() Stream {

	streamID := primitive.NewObjectID()

	return Stream{
		StreamID:     streamID,
		Token:        delta.NewString(streamID.Hex()),
		ParentID:     primitive.NilObjectID,
		ParentIDs:    id.NewSlice(),
		StateID:      delta.NewString("default"),
		Groups:       mapof.NewObject[id.Slice](),
		Circles:      mapof.NewObject[id.Slice](),
		Products:     mapof.NewObject[id.Slice](),
		Location:     geo.NewAddress(),
		DefaultAllow: NewPermissions(),
		PrivilegeIDs: NewPermissions(),
		Widgets:      NewStreamWidgets(),
		Data:         mapof.NewAny(),
		Hashtags:     sliceof.NewString(),
		Tags:         NewTagList(),
		Syndication:  delta.NewSlice[string](),
	}
}

// NewStreamWidgets returns a fully initialized StreamWidget slice
func NewStreamWidgets() set.Slice[StreamWidget] {
	return make(set.Slice[StreamWidget], 0)
}

/******************************************
 * data.Object Interface
 ******************************************/

// ID returns the primary key of this object
func (stream Stream) ID() string {
	return stream.StreamID.Hex()
}

/******************************************
 * Other Data Accessors
 ******************************************/

// Name returns the label of this Stream
func (stream Stream) Name() string {
	return stream.Label
}

// ContentWarning returns the text that a Sensitive Stream is hidden behind, or "" when it is not Sensitive
func (stream Stream) ContentWarning() string {

	// RULE: Summary is a warning only on a Sensitive Stream, because Mastodon shows any summary as one
	if !stream.Sensitive {
		return ""
	}

	return stream.Summary
}

// Permalink returns the canonical URL of this Stream
func (stream Stream) Permalink() string {
	return stream.URL
}

// SummaryOrContent returns the stream summary -- if it exists -- otherwise, the content HTML.
func (stream Stream) SummaryOrContent() string {
	if stream.Summary != "" {
		return stream.Summary
	}

	return stream.Content.HTML
}

// WidgetsByLocation returns every Widget that this Stream places in the named location
func (stream Stream) WidgetsByLocation(location string) []StreamWidget {

	return slice.Filter(stream.Widgets, func(widget StreamWidget) bool {
		return widget.Location == location
	})
}

// WidgetByID returns the named Widget, or an empty Widget if this Stream does not have one
func (stream Stream) WidgetByID(streamWidgetID primitive.ObjectID) StreamWidget {

	for _, widget := range stream.Widgets {
		if widget.StreamWidgetID == streamWidgetID {
			return widget
		}
	}

	return StreamWidget{}
}

// GetSort returns the sortable value for this stream, based onthe provided fieldName
func (stream Stream) GetSort(fieldName string) any {
	switch fieldName {
	case "publishDate":
		return stream.PublishDate
	case "label":
		return stream.Label
	case "rank":
		return stream.Rank
	default:
		return 0
	}
}

/******************************************
 * StateSetter Interface
 ******************************************/

// SetState moves this Stream into a different workflow state
// It is part of the StateSetter interface
func (stream *Stream) SetState(stateID string) {
	stream.StateID.Set(stateID)
}

// MarkSaved records the Stream's tracked values as the ones the database holds,
// so that the next save compares against them
func (stream *Stream) MarkSaved() {
	stream.StateID.Reset()
	stream.Token.Reset()
	stream.IsOutbox.Reset()
	stream.Fingerprint.Reset()
	stream.Syndication.Reset()
}

/******************************************
 * AccessLister Interface
 ******************************************/

// State returns the current state of this Stream.
// It is part of the AccessLister interface
func (stream Stream) State() string {
	return stream.StateID.Value()
}

// IsAuthor returns TRUE if the provided UserID the author of this Stream
// It is part of the AccessLister interface
func (stream Stream) IsAuthor(authorID primitive.ObjectID) bool {
	return !authorID.IsZero() && authorID == stream.AttributedTo.UserID
}

// IsMyself returns TRUE if this object directly represents the provided UserID
// It is part of the AccessLister interface
func (stream Stream) IsMyself(_ primitive.ObjectID) bool {
	return false
}

// RolesToGroupIDs returns a slice of Group IDs that grant access to any of the requested roles.
// It is part of the AccessLister interface
func (stream Stream) RolesToGroupIDs(roles ...string) Permissions {

	result := NewPermissions()

	for _, role := range roles {

		switch role {

		case MagicRoleAnonymous:
			return NewAnonymousPermissions()

		case MagicRoleAuthenticated:
			return NewAuthenticatedPermissions()

		// RULE: an unset author grants nothing.  MagicGroupIDAnonymous IS the zero ObjectID, so
		// passing an empty AttributedTo.UserID through would make Permissions.IsAnonymous report
		// true and open every author-gated action to anyone.
		case MagicRoleAuthor:
			if stream.AttributedTo.UserID.IsZero() {
				continue
			}

			result = append(result, stream.AttributedTo.UserID)

		default:
			result = append(result, stream.Groups[role]...)
		}
	}

	return result
}

// RolesToPrivilegeIDs returns a slice of Privileges that grant any of the requested roles
// It is part of the AccessLister interface
func (stream Stream) RolesToPrivilegeIDs(roles ...string) Permissions {

	result := NewPermissions()

	for _, role := range roles {
		if circles, exists := stream.Circles[role]; exists {
			result = append(result, circles...)
		}

		if products, exists := stream.Products[role]; exists {
			result = append(result, products...)
		}
	}

	return result
}

/******************************************
 * Permission Methods
 ******************************************/

// RefusesReplies returns TRUE when this public Stream's author has closed replies.  A private Stream
// refuses nothing, because it records no replies at all.
func (stream Stream) RefusesReplies() bool {

	if !stream.DefaultAllowAnonymous() {
		return false
	}

	return stream.ReplyPolicy == ReplyPolicyNobody
}

// InteractionPolicyJSONLD returns this Stream's reply and quote policy as GoToSocial's "interactionPolicy":
// Public when anyone may interact, and otherwise only its author.  Closed is never an empty list, which
// JSON-LD canonicalization would read as a missing policy, meaning Public.
// RULE: Public is the full IRI, because GoToSocial matches no compact form (REPLY-CONTROLS §1.3)
func (stream Stream) InteractionPolicyJSONLD() mapof.Any {
	return mapof.Any{
		vocab.PropertyCanReply: stream.approvalPolicyJSONLD(stream.AcceptsReplies()),
		vocab.PropertyCanQuote: stream.approvalPolicyJSONLD(stream.AcceptsQuotes()),
	}
}

// approvalPolicyJSONLD returns one sub-policy of this Stream's interactionPolicy: Public when anyone
// may interact, and otherwise only its author.
func (stream Stream) approvalPolicyJSONLD(isPublic bool) mapof.Any {

	if isPublic {
		return mapof.Any{vocab.PropertyAutomaticApproval: []string{vocab.NamespaceActivityStreamsPublic}}
	}

	return mapof.Any{vocab.PropertyAutomaticApproval: []string{stream.AttributedTo.ProfileURL}}
}

// AcceptsQuotes returns TRUE if this Stream approves quotes of itself (FEP-044f), and serves the
// QuoteAuthorizations it has already granted.
func (stream Stream) AcceptsQuotes() bool {

	// RULE: Anyone who may reply may also quote (FEP-044f's canQuote)
	return stream.AcceptsReplies()
}

// AcceptsReplies returns TRUE if this Stream records and shows replies: it is public, and its author
// has not closed replies.  A closed Stream refuses every reply, its author's included (REPLY-CONTROLS §1.1).
func (stream Stream) AcceptsReplies() bool {

	// RULE: The author can close replies
	if stream.ReplyPolicy == ReplyPolicyNobody {
		return false
	}

	// RULE: Only public Streams expose a Replies collection (mirrors CalcContext)
	return stream.DefaultAllowAnonymous()
}

// DefaultAllowAnonymous returns TRUE if a Stream's default action (VIEW)
// is visible to anonymous visitors
func (stream Stream) DefaultAllowAnonymous() bool {
	for _, group := range stream.DefaultAllow {
		if group == MagicGroupIDAnonymous {
			return true
		}
	}
	return false
}

// QuoteAuthorizationJSONLD returns the FEP-044f QuoteAuthorization that approves one quote of this
// Stream, recorded in the provided CollectionItem.
func (stream Stream) QuoteAuthorizationJSONLD(quote CollectionItem) mapof.Any {

	return QuoteAuthorizationJSONLD(
		stream.ActivityPubQuoteAuthorizationURL(quote.CollectionItemID),
		stream.AttributedTo.ProfileURL,
		quote.URI,
		stream.URL,
	)
}

// QuoteAuthorizationJSONLD returns the FEP-044f QuoteAuthorization with the provided ID, in which the
// author (attributedTo) approves the quote post (quoteURI) of the quoted post (targetURL).
func QuoteAuthorizationJSONLD(authorizationURL string, attributedTo string, quoteURI string, targetURL string) mapof.Any {

	// Mastodon verifies every field below against the quote it holds (verify_quote_service.rb)
	return mapof.Any{
		vocab.AtContext:                 sliceof.Any{vocab.ContextTypeActivityStreams, vocab.ContextTypeQuotePosts, vocab.ContextTypeGoToSocial},
		vocab.PropertyID:                authorizationURL,
		vocab.PropertyType:              vocab.ObjectTypeQuoteAuthorization,
		vocab.PropertyAttributedTo:      attributedTo,
		vocab.PropertyInteractingObject: quoteURI,
		vocab.PropertyInteractionTarget: targetURL,
	}
}

// IsVisibleTo returns TRUE if any of the provided permissions grants the default
// (VIEW) action on this Stream. It compares the viewer's permissions against the
// Stream's DefaultAllow list -- the same rule the ActivityPub handlers apply when
// gating a single Stream, exposed here as a named predicate so callers that filter
// a range of Streams can reuse it instead of re-inlining the intersection.
func (stream Stream) IsVisibleTo(permissions Permissions) bool {
	return stream.DefaultAllow.Intersects(permissions)
}

/******************************************
 * Privilege Methods
 ******************************************/

// IsPublic returns TRUE if anonymous visitors may view this Stream
func (stream Stream) IsPublic() bool {
	return stream.DefaultAllowAnonymous()
}

// HasPrivileges returns TRUE if this Stream includes special permissions for any Privilege
func (stream Stream) HasPrivileges() bool {
	return (len(stream.Circles) > 0) || (len(stream.Products) > 0)
}

// ProductIDs returns a slice of ALL Product IDs that are associated with this Stream,
// regardless of the role(s) that they participate in.
func (stream Stream) ProductIDs() id.Slice {
	return flatten(stream.Products)
}

// GroupIDs returns every Group that has a role on this Stream, whatever the role
func (stream Stream) GroupIDs() id.Slice {
	return flatten(stream.Groups)
}

// CircleIDs returns every Circle that has a role on this Stream, whatever the role
func (stream Stream) CircleIDs() id.Slice {
	return flatten(stream.Circles)
}

/******************************************
 * Sharing Methods
 ******************************************/

// SharingStatus names the audience that has been granted the provided role on this Stream.
func (stream Stream) SharingStatus(role string) string {

	groupIDs := stream.Groups[role]

	if groupIDs.Contains(MagicGroupIDAnonymous) {
		return SharingStatusPublic
	}

	if groupIDs.Contains(MagicGroupIDAuthenticated) {
		return SharingStatusAuthenticated
	}

	if stream.Circles[role].NotEmpty() {
		return SharingStatusCircles
	}

	// RULE: owners always have access, so they never narrow the audience.  Any OTHER Group
	// named here is a deliberate choice of who may see this Stream.
	for _, groupID := range groupIDs {
		if groupID != MagicGroupIDOwners {
			return SharingStatusCircles
		}
	}

	return SharingStatusOwners
}

/******************************************
 * ActivityStream Methods
 ******************************************/

// ActivityPubURL returns the URL that identifies this Stream to ActivityPub
func (stream Stream) ActivityPubURL() string {
	return stream.URL
}

// handlePattern is the username grammar that Mastodon enforces on WebFinger subjects (Account::USERNAME_RE)
var handlePattern = regexp.MustCompile(`^[A-Za-z0-9_]+([.-]+[A-Za-z0-9_]+)*$`)

// ActivityPubUsername returns the handle this Stream federates under: its Token when remote
// servers can accept it as a username, otherwise its StreamID.
func (stream Stream) ActivityPubUsername() string {

	// RULE: A token outside Mastodon's username grammar would make every remote server reject the actor
	if handlePattern.MatchString(stream.Token.Value()) {
		return stream.Token.Value()
	}

	return stream.StreamID.Hex()
}

// ActivityPubInboxURL returns the URL of this Stream's ActivityPub inbox
func (stream Stream) ActivityPubInboxURL() string {
	return stream.URL + "/pub/inbox"
}

// ActivityPubOutboxURL returns the URL of this Stream's ActivityPub outbox
func (stream Stream) ActivityPubOutboxURL() string {
	return stream.URL + "/pub/outbox"
}

// ActivityPubFollowersURL returns the URL of this Stream's ActivityPub followers collection
func (stream Stream) ActivityPubFollowersURL() string {
	return stream.URL + "/pub/followers"
}

// ActivityPubAnnouncedURL returns the URL of the collection of Announces that this Stream has made
func (stream Stream) ActivityPubAnnouncedURL() string {
	return stream.URL + "/pub/shared"
}

// ActivityPubType returns the ActivityStreams type that this Stream presents as
func (stream Stream) ActivityPubType() string {
	return stream.SocialRole
}

// ActivityPubRepliesURL returns the URL of the collection of replies to this Stream
func (stream Stream) ActivityPubRepliesURL() string {
	return stream.URL + "/pub/replies"
}

// ActivityPubQuoteAuthorizationURL returns the URL of the QuoteAuthorization that approves one quote of this Stream
func (stream Stream) ActivityPubQuoteAuthorizationURL(collectionItemID primitive.ObjectID) string {
	return stream.URL + "/pub/quoteAuthorization/" + collectionItemID.Hex()
}

// ActivityPubChildrenURL returns the URL of the collection of this Stream's children
func (stream Stream) ActivityPubChildrenURL() string {
	return stream.URL + "/pub/children"
}

// ActivityPubResponses returns the URL of the response collection matching the provided activity type
func (stream Stream) ActivityPubResponses(responseType string) string {

	switch responseType {

	case vocab.ActivityTypeLike:
		return stream.ActivityPubLikesURL()

	case vocab.ActivityTypeDislike:
		return stream.ActivityPubDislikesURL()
	}

	return stream.ActivityPubSharesURL()
}

// ActivityPubLikesURL returns the URL of the collection of Likes on this Stream
func (stream Stream) ActivityPubLikesURL() string {
	return stream.URL + "/pub/likes"
}

// ActivityPubDislikesURL returns the URL of the collection of Dislikes on this Stream
func (stream Stream) ActivityPubDislikesURL() string {
	return stream.URL + "/pub/dislikes"
}

// ActivityPubSharesURL returns the URL of the collection of Announces of this Stream
func (stream Stream) ActivityPubSharesURL() string {
	return stream.URL + "/pub/shares"
}

/******************************************
 * Publishing MetaData
 ******************************************/

// IsPublished returns TRUE if this Stream is in the outbox, which means it is sent to its author's followers
func (stream Stream) IsPublished() bool {

	// RULE: Deleted streams are not published
	if stream.DeleteDate > 0 {
		return false
	}

	return stream.IsOutbox.Value()
}

/******************************************
 * Mastodon API Methods
 ******************************************/

// Toot returns this Stream as a Mastodon API Status object, with default images from host (e.g. "https://example.com")
func (stream Stream) Toot(host string) object.Status {

	// Clients read edited_at to know a cached copy is out of date, so it is sent only once edited
	editedAt := ""

	if stream.EditDate > 0 {
		editedAt = MastodonDate(time.Unix(stream.EditDate, 0))
	}

	// InReplyToID is left to the caller: a reply's ID depends on whether its parent is stored here
	return object.Status{
		ID:          stream.StreamID.Hex(),
		URI:         stream.ActivityPubURL(),
		CreatedAt:   MastodonDate(time.Unix(stream.tootDate(), 0)),
		EditedAt:    editedAt,
		Account:     stream.AttributedTo.Toot(host),
		Content:     stream.Content.HTML,
		Visibility:  stream.tootVisibility(),
		SpoilerText: stream.ContentWarning(),
		Sensitive:   stream.Sensitive,
		URL:         stream.URL,
		Pinned:      stream.IsFeatured,

		// Denormalized counters, kept current by the Response and reply services
		FavouritesCount: stream.LikeCount,
		ReblogsCount:    stream.ShareCount,
		RepliesCount:    stream.ReplyCount,
	}
}

// tootVisibility returns the Mastodon visibility for this Stream: "public" when anonymous visitors may
// view it, and "private" when only some people may
func (stream Stream) tootVisibility() string {

	if stream.IsPublic() {
		return "public"
	}

	return "private"
}

// tootDate returns the date (Unix seconds) that a Mastodon client shows for this Stream
func (stream Stream) tootDate() int64 {
	return stream.DisplayDate()
}

// DisplayDate returns the date (Unix seconds) to show for this Stream: its publish date, or its
// create date when it has never entered the outbox
func (stream Stream) DisplayDate() int64 {

	if stream.PublishDate > 0 {
		return stream.PublishDate
	}

	// CreateDate is a journal field, stored in milliseconds
	return stream.CreateDate / 1000
}

// GetRank returns this Stream's sort order within its parent
func (stream Stream) GetRank() int64 {
	return int64(stream.Rank)
}

/******************************************
 * Other Methods
 ******************************************/

// HasParent returns TRUE if this Stream has a valid parentID
func (stream Stream) HasParent() bool {
	return !stream.ParentID.IsZero()
}

// ParentURL returns the URL for the parent object
func (stream Stream) ParentURL() string {
	return stream.siblingURL(stream.ParentID)
}

// HasGrandparent returns TRUE if this Stream has a GrandparentID
func (stream Stream) HasGrandparent() bool {
	return len(stream.ParentIDs) > 1
}

// GrandparentURL returns the URL of the parent of the parent of this Stream (if it exists)
func (stream Stream) GrandparentURL() string {
	return stream.siblingURL(stream.GrandparentID())
}

// siblingURL returns the URL of another Stream on this Stream's server, or "" if there is none
func (stream Stream) siblingURL(streamID primitive.ObjectID) string {

	// RULE: A missing Stream has no URL, and only a host can serve one
	if streamID.IsZero() {
		return ""
	}

	streamURL, err := url.Parse(stream.URL)

	if err != nil || streamURL.Host == "" {
		return ""
	}

	// Keep only the origin; this Stream's own query and fragment do not belong to the other one
	return streamURL.Scheme + "://" + streamURL.Host + "/" + streamID.Hex()
}

// GrandparentID returns the ID of the parent of the parent of this Stream (if it exists)
func (stream Stream) GrandparentID() primitive.ObjectID {
	if parentIDsLength := len(stream.ParentIDs); parentIDsLength > 1 {
		return stream.ParentIDs[parentIDsLength-2]
	}

	return primitive.NilObjectID
}

// SetAttributedTo sets the Stream's author, unless it already has one
func (stream *Stream) SetAttributedTo(person PersonLink) {
	if stream.AttributedTo.IsEmpty() {
		stream.AttributedTo = person
	}
}

// ActorLink returns a PersonLink object that represents this Stream as an ActivityPub "actor"
func (stream Stream) ActorLink() PersonLink {

	return PersonLink{
		Name:       stream.Label,
		ProfileURL: stream.URL,
		IconURL:    stream.IconURL,
	}
}

/******************************************
 * Syndication
 ******************************************/

// SyndicationData returns the summary of this Stream that is sent to each syndication target
func (stream Stream) SyndicationData() mapof.Any {
	return mapof.Any{
		"streamId":     stream.StreamID.Hex(),
		"url":          stream.URL,
		"template":     stream.TemplateID,
		"iconUrl":      stream.IconURL,
		"label":        stream.Label,
		"attributedTo": stream.AttributedTo,
		"data":         stream.Data,
		"isFeatured":   stream.IsFeatured,
		"isPublished":  stream.IsPublished(),
		"publishDate":  stream.PublishDate,
		"createDate":   stream.CreateDate,
		"updateDate":   stream.UpdateDate,
		"deleteDate":   stream.DeleteDate,
	}
}

// UpdateAttachmentURLs updates values in the Stream that match the remoteURL to the localURL
func (stream *Stream) UpdateAttachmentURLs(remoteURL string, localURL string) {

	// RULE: An empty remoteURL names nothing, and would otherwise overwrite every blank value
	if remoteURL == "" {
		return
	}

	// Replace matching values in the Data
	for key := range stream.Data {
		if value := stream.Data.GetString(key); value == remoteURL {
			stream.Data[key] = localURL
		}
	}

	// Replace matching values in IconURL
	if stream.IconURL == remoteURL {
		stream.IconURL = localURL
	}
}

// Update copies the provided Stream's editable values and edit date into this Stream.  It
// leaves the location, the move and the counters alone.
func (stream *Stream) Update(other Stream) {
	stream.StreamID = other.StreamID
	stream.ParentID = other.ParentID
	stream.ParentIDs = other.ParentIDs
	stream.Rank = other.Rank
	stream.RankAlt = other.RankAlt
	stream.StartDate = other.StartDate
	stream.EndDate = other.EndDate
	stream.NavigationID = other.NavigationID
	stream.TemplateID = other.TemplateID
	stream.ParentTemplateID = other.ParentTemplateID
	stream.StateID = other.StateID
	stream.SocialRole = other.SocialRole
	stream.Groups = other.Groups
	stream.Circles = other.Circles
	stream.Products = other.Products
	stream.PrivilegeIDs = other.PrivilegeIDs
	stream.DefaultAllow = other.DefaultAllow
	stream.URL = other.URL
	stream.Token = other.Token
	stream.Label = other.Label
	stream.Summary = other.Summary
	stream.Sensitive = other.Sensitive
	stream.IconURL = other.IconURL
	stream.Icon = other.Icon
	stream.Context = other.Context
	stream.InReplyTo = other.InReplyTo
	stream.SharedURL = other.SharedURL
	stream.AttributedTo = other.AttributedTo
	stream.Content = other.Content
	stream.Widgets = other.Widgets
	stream.Hashtags = other.Hashtags
	stream.Tags = other.Tags
	stream.Data = other.Data
	stream.Syndication = other.Syndication
	stream.PublishDate = other.PublishDate
	stream.EditDate = other.EditDate
	stream.IsFeatured = other.IsFeatured
	stream.IsOutbox = other.IsOutbox
	stream.IsSubscribable = other.IsSubscribable // Follows the TemplateID copied above
	stream.Fingerprint = other.Fingerprint
	stream.ContentFingerprint = other.ContentFingerprint
	stream.ReplyPolicy = other.ReplyPolicy
	stream.Journal = other.Journal
}
