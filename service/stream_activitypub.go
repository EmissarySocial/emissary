package service

import (
	"crypto"
	"iter"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/datetime"
	"github.com/EmissarySocial/hannibal/outbox"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/first"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/sliceof"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// propertySensitive is Mastodon's ActivityPub extension that marks a post as hidden behind its summary
const propertySensitive = "sensitive"

/******************************************
 * ActivityPub API
 ******************************************/

// JSONLDGetter returns a new JSONLDGetter for the provided stream
func (service *Stream) JSONLDGetter(session data.Session, stream *model.Stream) StreamJSONLDGetter {
	return NewStreamJSONLDGetter(session, service, stream)
}

// Activity returns a Stream as a hannibal ActivityStreams Document
func (service *Stream) Activity(session data.Session, stream *model.Stream) streams.Document {
	// Create a new ActivityPub Document for this Stream
	return streams.NewDocument(service.JSONLD(session, stream))
}

// JSONLD returns a map document that conforms to the ActivityStreams 2.0 spec.
// This map will still need to be marshalled into JSON
func (service *Stream) JSONLD(session data.Session, stream *model.Stream) mapof.Any {

	const location = "service.Stream.JSONLD"

	// Load the Template for this Stream.  It provides the hashtag URLs and the "social mapping" below.
	template, templateErr := service.templateService.Load(stream.TemplateID)

	if templateErr != nil {
		derp.Report(derp.Wrap(templateErr, location, "Loading Template", stream.TemplateID))
	}

	result := mapof.Any{
		vocab.AtContext:       sliceof.Any{vocab.ContextTypeActivityStreams, vocab.ContextTypeSecurity, vocab.ContextTypeToot, vocab.ContextTypeGoToSocial},
		vocab.PropertyID:      stream.ActivityPubURL(),
		vocab.PropertyType:    stream.SocialRole,
		vocab.PropertyURL:     stream.URL,
		vocab.PropertyReplies: stream.ActivityPubRepliesURL(),
	}

	// A PublishDate of 0 means the Stream never entered the outbox. FromUnixSeconds
	// renders it as "", so omit `published` rather than federating a 1970 timestamp.
	if published := datetime.FromUnixSeconds(stream.PublishDate); published != "" {
		result[vocab.PropertyPublished] = published
	}

	// Receiving servers apply an Update as an edit when the post says when it was edited
	if stream.EditDate > 0 {
		result[vocab.PropertyUpdated] = datetime.FromUnixSeconds(stream.EditDate)
	}

	if stream.Label != "" {
		result[vocab.PropertyName] = stream.Label
	}

	// RULE: Summary is sent only on a Sensitive Stream, because Mastodon shows a Note's summary
	// as a content warning whether or not "sensitive" is set
	if stream.Sensitive {
		result[propertySensitive] = true

		if warning := stream.ContentWarning(); warning != "" {
			result[vocab.PropertySummary] = warning
		}
	}

	if stream.Content.HTML != "" {
		result[vocab.PropertyContent] = stream.Content.HTML
	}

	if stream.Context != "" {
		result[vocab.PropertyContext] = stream.Context
	}

	if stream.InReplyTo != "" {
		result[vocab.PropertyInReplyTo] = stream.InReplyTo
	}

	if stream.AttributedTo.NotEmpty() {
		result[vocab.PropertyAttributedTo] = stream.AttributedTo.ProfileURL
	}

	// The `tag` array carries every kind of tag and is assigned exactly ONCE, so all of them
	// must be collected before it is written.
	tags := make([]mapof.String, 0, len(stream.Tags))

	for _, tag := range stream.Tags {

		switch tag.Type {

		// Tag.Link derives a #hashtag's target from the host and Template, so a change to either
		// takes effect on every existing document immediately.
		case vocab.LinkTypeHashtag:
			tags = append(tags, tag.JSONLD(service.host, template.TagURL))

		// Only RESOLVED @mentions are federated: a `Mention` with no `href` gives a receiving
		// server nothing to route to. Unresolved handles stay on the Stream so the author can
		// correct them.
		case vocab.LinkTypeMention:

			if tag.IsResolved() {
				tags = append(tags, tag.JSONLD(service.host, template.TagURL))
			}
		}
	}

	if len(tags) > 0 {
		result[vocab.PropertyTag] = tags
	}

	if stream.Location.NotZero() {
		result[vocab.PropertyLocation] = stream.Location.JSONLD()
	}

	// Who may reply and quote, as GoToSocial's interactionPolicy (REPLY-CONTROLS §1.3)
	result[vocab.PropertyInteractionPolicy] = stream.InteractionPolicyJSONLD()

	// Address the object to everyone its author sends it to. Mastodon reads Public in `to` as a
	// listed post (https://docs.joinmastodon.org/spec/activitypub/).
	to, cc := service.audience(stream)

	if len(to) > 0 {
		result[vocab.PropertyTo] = to
	}

	if len(cc) > 0 {
		result[vocab.PropertyCC] = cc
	}

	// Custom behaviors for different stream types
	switch stream.SocialRole {

	case vocab.ObjectTypeAudio:

		// Size (in bytes)
		// Bitrate
		// Duration
		// Library (custom Funkwhale type)

		if attachments, err := service.attachmentService.QueryByCategory(session, model.AttachmentObjectTypeStream, stream.StreamID, vocab.ObjectTypeAudio); err == nil {
			link := make([]mapof.Any, 0, len(attachments))

			for _, attachment := range attachments {
				link = append(link, mapof.Any{
					vocab.PropertyType:      vocab.CoreTypeLink,
					vocab.PropertyHref:      stream.ActivityPubURL() + "/attachments/" + attachment.AttachmentID.Hex() + ".mpg",
					vocab.PropertyMediaType: "audio/mpeg",
					vocab.PropertyName:      first.String(attachment.Description, attachment.Label, attachment.Category),
				})
			}

			switch len(link) {
			case 0: // Do nothing
			case 1:
				result[vocab.PropertyURL] = link[0]
			default:
				result[vocab.PropertyURL] = link
			}
		}
	}

	// Include attachments for all types (including Audio)
	if attachments, err := service.attachmentService.QueryByObjectID(session, model.AttachmentObjectTypeStream, stream.StreamID); err == nil {

		attachmentJSON := make([]mapof.Any, 0, len(attachments)+1)
		for _, attachment := range attachments {

			// RULE: This document is public, so it does not list a file that only buyers may read (BUG-006229)
			if template.IsPrivilegedCategory(attachment.Category) {
				continue
			}

			attachmentJSON = append(attachmentJSON, attachment.JSONLD())
		}

		result[vocab.PropertyAttachment] = attachmentJSON
	}

	// A shared web page travels as a Link attachment (FEP-8967), which also drives a preview card
	if link := stream.SharedLinkJSONLD(); link != nil {
		attachmentJSON, _ := result[vocab.PropertyAttachment].([]mapof.Any)
		result[vocab.PropertyAttachment] = append(attachmentJSON, link)
	}

	// Try to apply the "social mapping" to the stream
	if templateErr == nil {
		result[vocab.PropertyType] = template.SocialRole
		if template.SocialRules.NotEmpty() {

			// Rules read the Stream through the Template's schema, and write through its social schema
			if err := template.SocialRules.Execute(template.Schema, stream, template.SocialTargetSchema(), &result); err != nil {
				derp.Report(derp.Wrap(err, location, "Applying social rules to stream", stream.StreamID, template.SocialRules))
			}
		}
	}

	return result
}

// PublicKeyID returns the key ID ("#main-key" fragment URL) that this Stream Actor advertises
func (service *Stream) PublicKeyID(streamID primitive.ObjectID) string {
	return service.ActivityPubURL(streamID) + "#main-key"
}

// PrivateKey returns the private key that the provided Stream Actor signs with
func (service *Stream) PrivateKey(session data.Session, streamID primitive.ObjectID) (crypto.PrivateKey, error) {

	const location = "service.Stream.PrivateKey"

	// Try to load the Stream actor's keys from the database
	encryptionKey := model.NewEncryptionKey()
	if err := service.keyService.LoadByParentID(session, model.EncryptionKeyTypeStream, streamID, model.EncryptionKeyAlgorithmRSA, &encryptionKey); err != nil {
		return nil, derp.Wrap(err, location, "Loading encryption key", streamID)
	}

	// Extract the Private Key from the Encryption Key
	privateKey, err := service.keyService.GetPrivateKey(&encryptionKey)

	if err != nil {
		return nil, derp.Wrap(err, location, "Extracting private key", encryptionKey.EncryptionKeyID)
	}

	// Success
	return privateKey, nil

}

// ActivityPubActor returns an ActivityPub Actor object ** WHICH INCLUDES ENCRYPTION KEYS **
// for the provided Stream.
func (service *Stream) ActivityPubActor(session data.Session, streamID primitive.ObjectID) (outbox.Actor, error) {

	const location = "service.Stream.ActivityPubActor"

	// Try to load the Stream actor's keys from the database
	encryptionKey := model.NewEncryptionKey()
	if err := service.keyService.LoadByParentID(session, model.EncryptionKeyTypeStream, streamID, model.EncryptionKeyAlgorithmRSA, &encryptionKey); err != nil {
		return outbox.Actor{}, derp.Wrap(err, location, "Loading encryption key", streamID)
	}

	// Extract the Private Key from the Encryption Key
	privateKey, err := service.keyService.GetPrivateKey(&encryptionKey)

	if err != nil {
		return outbox.Actor{}, derp.Wrap(err, location, "Extracting private key", encryptionKey.EncryptionKeyID)
	}

	// Return the ActivityPub Actor
	actor := outbox.NewActor(
		service.ActivityPubURL(streamID),
		privateKey,
		outbox.WithFollowers(service.RangeActivityPubFollowers(session, streamID)),
		outbox.WithClient(service.activityService.StreamClient(streamID)),
		outbox.WithAllowPrivateIPs(service.activityService.AllowPrivateIPs()),
	)

	return actor, nil
}

// ActivityPubURL returns the URL that identifies the provided Stream to ActivityPub
func (service *Stream) ActivityPubURL(streamID primitive.ObjectID) string {
	return service.host + "/" + streamID.Hex()
}

// RangeActivityPubFollowers iterates over the profile URLs of a Stream Actor's ActivityPub Followers
func (service *Stream) RangeActivityPubFollowers(session data.Session, streamID primitive.ObjectID) iter.Seq[string] {

	return func(yield func(string) bool) {

		// Retrieve all Followers for this Stream
		followers := service.followerService.RangeActivityPubByType(session, model.FollowerTypeStream, streamID)

		for follower := range followers {
			if !yield(follower.Actor.ProfileURL) {
				return // Stop iterating if the yield function returns false
			}
		}
	}
}

// CalcContext attaches a new Context Collection to the Stream, if it does not already have one
func (service *Stream) CalcContext(session data.Session, stream *model.Stream) error {

	const location = "service.Stream.CalcContext"

	// RULE: If the stream is not public, then don't create a context collection.
	// For the time being, these are only for public-facing posts.
	if !stream.DefaultAllow.IsAnonymous() {
		return nil
	}

	// RULE: If a context is already defined for this Stream, then keep it. Don't recalculate.
	if stream.Context != "" {
		return nil
	}

	// If this is a reply, then try to inherit a context from our ancestors
	if inReplyTo := stream.InReplyTo; inReplyTo != "" {

		// Create an ActivityStreams client based on the Stream author's permissions
		client := service.activityService.UserClient(stream.AttributedTo.UserID)

		// Scan no more than 5 documents UP the reply chain to inherit
		for range 5 {

			// Get an ActivityStreams client for this content, and load the document that is being replied to
			document, err := client.Load(inReplyTo)

			if err != nil {
				return derp.Wrap(err, location, "Loading InReplyTo document", inReplyTo)
			}

			// If this document has a context then use it and exit
			if context := document.Context(); context != "" {
				stream.Context = context
				return nil
			}

			// If this document is a reply, then keep looking UP the reply chain
			inReplyTo = document.InReplyTo().String()

			// If we have reached the top of the reply chain, then stop scanning.
			if inReplyTo == "" {
				break
			}
		}
	}

	// Fall through means: a) This is an original post (not a reply), or b) No ancestor supplied a context.
	// Let's create a new Context Collection for this Stream (and descendants)

	// Create a new Context Collection. ParentID + CollectionType are set so it participates
	// in the unique (parentId, collectionType) index and is addressable by later lookups.
	collection := model.NewCollection()
	collection.UserID = stream.AttributedTo.UserID
	collection.ParentID = stream.StreamID
	collection.ParentType = model.CollectionParentTypeStream
	collection.CollectionType = model.CollectionTypeContext
	collection.Read = sliceof.String{vocab.NamespacePublic}  // <- this will need to be updated when we add support for non-public streams.
	collection.Write = sliceof.String{vocab.NamespacePublic} // <- this will need to be updated when we add support for non-public streams.

	// Save the Context Collection
	if err := service.collectionService.Save(session, &collection, "Created for new Stream context"); err != nil {
		return derp.Wrap(err, location, "Saving context collection", stream.StreamID.Hex())
	}

	// RULE: Point the Stream at the collection only once it exists. A Stream with a Context is never
	// given a new one, so a failed save must leave it empty for the next try.
	stream.Context = service.collectionService.ActivityPubURL(collection.UserID, collection.CollectionID)

	// Add this Stream to the Context Collection
	if err := service.collectionService.AddItem(session, &collection, stream.ActivityPubURL(), stream.InReplyTo); err != nil {
		return derp.Wrap(err, location, "Adding Stream to context collection", stream.StreamID.Hex())
	}

	// Success!
	return nil
}

// RefusesReply returns TRUE when inReplyToURL is a local, public Stream with closed replies
// (REPLY-CONTROLS §1.2).  The inbox checks this before a reply is notified or recorded.
func (service *Stream) RefusesReply(session data.Session, inReplyToURL string) (bool, error) {

	const location = "service.Stream.RefusesReply"

	// RULE: A non-reply (empty inReplyTo) has no parent to refuse it.
	if inReplyToURL == "" {
		return false, nil
	}

	parent := model.NewStream()

	if err := service.LoadByURL(session, inReplyToURL, &parent); err != nil {

		// A parent that is not a local Stream has no policy for us to apply
		if derp.IsNotFound(err) {
			return false, nil
		}

		return false, derp.Wrap(err, location, "Loading parent Stream", "inReplyTo: "+inReplyToURL)
	}

	return parent.RefusesReplies(), nil
}

// ReindexReplies re-projects every reply Stream into its parent's Replies collection
// and refreshes counts. It is safe to re-run (idempotent).
func (service *Stream) ReindexReplies(session data.Session) error {

	const location = "service.Stream.ReindexReplies"

	// AddReply is idempotent: AddItem de-dupes by URI and counts are recomputed, so a
	// repeated run converges to the same state.
	replies, err := service.Range(session, exp.NotEqual("inReplyTo", ""))

	if err != nil {
		return derp.Wrap(err, location, "Ranging reply Streams")
	}

	for reply := range replies {
		if err := service.AddReply(session, reply.InReplyTo, reply.ActivityPubURL()); err != nil {
			// Report and continue: one bad row must not abort the whole backfill.
			derp.Report(derp.Wrap(err, location, "Projecting reply", reply.StreamID.Hex()))
		}
	}

	return nil
}

// AddReply records replyURL in the JIT Replies collection of the local Stream that inReplyToURL
// points to. No-op when inReplyToURL is empty, not a local Stream, or does not accept replies.
func (service *Stream) AddReply(session data.Session, inReplyToURL string, replyURL string) error {

	const location = "service.Stream.AddReply"

	// Independent of context ownership (COLLECTIONS-REDESIGN.md Phase 4): a local Stream
	// gets its own Replies collection when replied to, even if the thread's context is remote.

	// RULE: A non-reply (empty inReplyTo) has no parent to attach to.
	if inReplyToURL == "" {
		return nil
	}

	// Resolve the parent. A parent that isn't a local Stream (remote host, or not
	// found) resolves to NotFound, and is not ours to track replies for, so we
	// quietly skip it.
	parent := model.NewStream()

	if err := service.LoadByURL(session, inReplyToURL, &parent); err != nil {

		// If the parent doesn't exist, then there's nothing to link
		if derp.IsNotFound(err) {
			return nil
		}

		// Otherwise it's a legitimate error to return to the caller.
		return derp.Wrap(err, location, "Loading parent Stream", "inReplyTo: "+inReplyToURL)
	}

	// RULE: Only public streams expose reply collections (mirrors CalcContext).
	if !parent.DefaultAllowAnonymous() {
		return nil
	}

	// RULE: A Stream with closed replies records none (REPLY-CONTROLS §1.2).  The inbox already
	// refused such a reply (RefusesReply); this keeps a policy closed since then from recording it.
	if !parent.AcceptsReplies() {
		return nil
	}

	// JIT the parent's Replies collection (concurrency-safe via the unique index).
	collection, err := service.collectionService.LoadOrCreateByStream(session, &parent, model.CollectionTypeReplies)

	if err != nil {
		return derp.Wrap(err, location, "Loading/Creating replies collection", "parentID: "+parent.StreamID.Hex())
	}

	// Add the reply to the collection.
	if err := service.collectionService.AddItem(session, &collection, replyURL, inReplyToURL); err != nil {
		return derp.Wrap(err, location, "Adding reply to collection", "replyURL: "+replyURL)
	}

	// Refresh the parent's denormalized ReplyCount from the collection.
	if err := service.refreshReplyCount(session, &parent, &collection); err != nil {
		return derp.Wrap(err, location, "Refreshing reply count", parent.StreamID.Hex())
	}

	// Station.
	return nil
}

// RemoveReply removes replyURL from the Replies collection of the local Stream that
// inReplyToURL points to, and refreshes the count. No-op when the parent is not a local Stream.
func (service *Stream) RemoveReply(session data.Session, inReplyToURL string, replyURL string) error {

	const location = "service.Stream.RemoveReply"

	if inReplyToURL == "" {
		return nil
	}

	// Resolve the parent. A parent that isn't a local Stream (remote host, or not
	// found) resolves to NotFound, and is not ours to track replies for, so we
	// quietly skip it.
	parent := model.NewStream()

	if err := service.LoadByURL(session, inReplyToURL, &parent); err != nil {
		if derp.IsNotFound(err) {
			return nil
		}
		return derp.Wrap(err, location, "Loading parent Stream", "inReplyTo: "+inReplyToURL)
	}

	// Locate the parent's Replies collection. If none exists, there is nothing to remove.
	collection := model.NewCollection()

	if err := service.collectionService.LoadByType(session, parent.StreamID, model.CollectionTypeReplies, &collection); err != nil {
		if derp.IsNotFound(err) {
			return nil
		}
		return derp.Wrap(err, location, "Loading Replies collection", "parentID: "+parent.StreamID.Hex())
	}

	if err := service.collectionService.RemoveItem(session, &collection, replyURL); err != nil {
		return derp.Wrap(err, location, "Removing reply from collection", "replyURL: "+replyURL)
	}

	if err := service.refreshReplyCount(session, &parent, &collection); err != nil {
		return derp.Wrap(err, location, "Refreshing reply count", parent.StreamID.Hex())
	}

	return nil
}

// RefreshReplyCount recomputes the ReplyCount of the Stream with the provided ID from its Replies
// collection.  A Stream that is gone, or that has no Replies collection, is a no-op.
func (service *Stream) RefreshReplyCount(session data.Session, streamID primitive.ObjectID) error {

	const location = "service.Stream.RefreshReplyCount"

	// Load the Stream that counts the replies
	parent := model.NewStream()

	if err := service.LoadByID(session, streamID, &parent); err != nil {

		// A deleted Stream counts nothing
		if derp.IsNotFound(err) {
			return nil
		}

		return derp.Wrap(err, location, "Loading Stream", streamID.Hex())
	}

	// Locate its Replies collection
	collection := model.NewCollection()

	if err := service.collectionService.LoadByType(session, parent.StreamID, model.CollectionTypeReplies, &collection); err != nil {

		// No collection means there was never a reply to count
		if derp.IsNotFound(err) {
			return nil
		}

		return derp.Wrap(err, location, "Loading Replies collection", streamID.Hex())
	}

	// Count and save
	if err := service.refreshReplyCount(session, &parent, &collection); err != nil {
		return derp.Wrap(err, location, "Refreshing reply count", streamID.Hex())
	}

	// One, two, three... ah ah ah.
	return nil
}

// refreshReplyCount recomputes the parent Stream's denormalized ReplyCount from the live
// Replies collection size and Saves it.
func (service *Stream) refreshReplyCount(session data.Session, parent *model.Stream, collection *model.Collection) error {

	const location = "service.Stream.refreshReplyCount"

	// Recompute-and-Save (not increment) because data.Collection exposes no atomic $inc;
	// a stale overwrite re-derives correctly next time (cf. COLLECTIONS-REDESIGN D4).
	count, err := service.collectionService.CountItems(session, collection)

	if err != nil {
		return derp.Wrap(err, location, "Counting Replies collection", collection.CollectionID.Hex())
	}

	parent.ReplyCount = int(count)

	if err := service.SaveWithoutOutbox(session, parent, "Refreshed reply count"); err != nil {
		return derp.Wrap(err, location, "Saving Stream with refreshed reply count", parent.StreamID.Hex())
	}

	return nil
}

// AddResponseCollectionItem records an inbound remote Like/Dislike/Announce (activityURL) in the
// JIT Likes/Dislikes/Shares collection of the local Stream that targetURL points to, and refreshes
// the matching count. This is the inbound-federation counterpart to the Response service's funnel,
// which only handles LOCAL responses (in-app, Mastodon, intent). No-op when activityType is not a
// projected response type, or targetURL is empty / not a local public Stream.
func (service *Stream) AddResponseCollectionItem(session data.Session, targetURL string, activityType string, activityURL string) error {

	const location = "service.Stream.AddResponseCollectionItem"

	// RULE: Without a target or an activity URL there is nothing to project.
	if targetURL == "" || activityURL == "" {
		return nil
	}

	// Resolve the target. A target that isn't a local Stream (remote host, or not found)
	// resolves to NotFound, and is not ours to track responses for, so we quietly skip it.
	target := model.NewStream()

	if err := service.LoadByURL(session, targetURL, &target); err != nil {

		if derp.IsNotFound(err) {
			return nil
		}

		return derp.Wrap(err, location, "Loading target Stream", "target: "+targetURL)
	}

	// RULE: Only public streams expose response collections (mirrors AddReply). This object-side
	// policy is the reason inbound projection resolves the Stream here rather than in the primitive.
	if !target.DefaultAllow.IsAnonymous() {
		return nil
	}

	// Project via the shared primitive, keyed by the activity's own (resolvable) URL.
	collection, collectionType, err := service.collectionService.ProjectResponse(session, &target, activityType, activityURL, true)

	if err != nil {
		return derp.Wrap(err, location, "Projecting response into collection", "activityURL: "+activityURL)
	}

	if collectionType == "" {
		return nil
	}

	// Refresh the target's denormalized count for this response type.
	if err := service.refreshResponseCount(session, &target, &collection, collectionType); err != nil {
		return derp.Wrap(err, location, "Refreshing response count", target.StreamID.Hex())
	}

	return nil
}

// RemoveResponseCollectionItem removes an inbound remote Like/Dislike/Announce (activityURL) from the
// Likes/Dislikes/Shares collection of the local Stream that targetURL points to, and refreshes the
// matching count. It is the symmetric counterpart to AddResponseCollectionItem, called when an Undo
// (or Delete) of the original activity arrives. No-op when the target is not a local Stream, or no
// such collection/item exists.
func (service *Stream) RemoveResponseCollectionItem(session data.Session, targetURL string, activityType string, activityURL string) error {

	const location = "service.Stream.RemoveResponseCollectionItem"

	// RULE: Without a target or an activity URL there is nothing to remove.
	if targetURL == "" || activityURL == "" {
		return nil
	}

	// Resolve the target. A target that isn't a local Stream (remote host, or not found)
	// resolves to NotFound, and is not ours to track responses for, so we quietly skip it.
	target := model.NewStream()

	if err := service.LoadByURL(session, targetURL, &target); err != nil {
		if derp.IsNotFound(err) {
			return nil
		}
		return derp.Wrap(err, location, "Loading target Stream", "target: "+targetURL)
	}

	// Project (removal) via the shared primitive. A zero collectionType means there was nothing
	// to remove (non-projected type, or the Stream has no such collection yet).
	collection, collectionType, err := service.collectionService.ProjectResponse(session, &target, activityType, activityURL, false)

	if err != nil {
		return derp.Wrap(err, location, "Removing response from collection", "activityURL: "+activityURL)
	}

	if collectionType == "" {
		return nil
	}

	if err := service.refreshResponseCount(session, &target, &collection, collectionType); err != nil {
		return derp.Wrap(err, location, "Refreshing response count", target.StreamID.Hex())
	}

	return nil
}

// refreshResponseCount recomputes the target Stream's denormalized Like/Dislike/Share count from the
// live collection size and Saves it. Mirrors refreshReplyCount, but selects the count field by type.
func (service *Stream) refreshResponseCount(session data.Session, target *model.Stream, collection *model.Collection, collectionType string) error {

	const location = "service.Stream.refreshResponseCount"

	// Recompute-and-Save (not increment) because data.Collection exposes no atomic $inc;
	// a stale overwrite re-derives correctly next time (cf. COLLECTIONS-REDESIGN D4).
	count, err := service.collectionService.CountItems(session, collection)

	if err != nil {
		return derp.Wrap(err, location, "Counting response collection", collection.CollectionID.Hex())
	}

	switch collectionType {

	case model.CollectionTypeLikes:
		target.LikeCount = int(count)

	case model.CollectionTypeDislikes:
		target.DislikeCount = int(count)

	case model.CollectionTypeShares:
		target.ShareCount = int(count)

	default:
		return derp.Internal(location, "Unexpected collection type", collectionType)
	}

	if err := service.SaveWithoutOutbox(session, target, "Refreshed response count"); err != nil {
		return derp.Wrap(err, location, "Saving Stream with refreshed response count", target.StreamID.Hex())
	}

	return nil
}
