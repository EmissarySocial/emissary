# Federation

Emissary supports many standard ways of following and sharing content.  The goal is to accept the highest-fidelity connections from as many sites as possible, whatever specific protocols they are using at the time.  In many cases, Emissary will support several competing standards, defaulting to its preferred methods, but accepting connections in whatever form they are offered.

## ActivityPub

The [ActivityPub](https://activitypub.rocks) standard is currently the most common and popular protocol for sharing information between users on various websites.  Emissary currently supports the following Activities defined in [the ActivityPub spec](https://www.w3.org/TR/activitypub).  Other unrecognized activities are ignored.

### Supported Activities

#### [Accept](https://www.w3.org/TR/activitypub/#accept-activity-inbox)/Follow

**Sending:** When Emissary receives a follow request, it adds a new "Follower" record and sends a corresponding `Accept` activity to the original server.

**Receiving:** When Emissary receives an `Accept` activity tied to a `Follow` activity, it mark the corresponding `Following` record as active. Other forms of `Accept` are ignored.

#### [Add](https://www.w3.org/TR/activitystreams-vocabulary/#dfn-add)

**Sending:** Emissary does not send `Add` activities.

**Receiving:** When an account the user follows sends a public `Add`, Emissary loads the added object and backfills the conversation context named in its `target` ([FEP-7888](https://w3id.org/fep/7888)). That context must be a collection attributed to the sender. Inbound `Remove` activities are ignored.

#### [Announce](https://www.w3.org/TR/activitystreams-vocabulary/#dfn-announce)

**Sending:** Emissary sends an `Announce` whenever a person shares a post, addressed to Public and copied to their followers and the post's author. Search actors announce new results to their followers. A Stream actor announces its public child Streams as they are published when its Template sets `boost-children`, and rebroadcasts the activities it receives when its Template sets `boost-inbox`.

**Receiving:** Emissary handles an inbound `Announce` the same way as a `Like`, recording it in the Stream's `shares` collection. Most `Announce` activities are public, so a share from an account the recipient does not follow is usually not recorded, although the post's author is still notified.

#### [Block](https://www.w3.org/TR/activitystreams-vocabulary/#dfn-block)

**Sending:** Emissary does not currently send `Block` activities.

**Receiving:** Emissary does not currently process inbound `Block` activities on user inboxes.

#### [Create](https://www.w3.org/TR/activitypub/#create-activity-inbox)/*

**Sending:** Emissary's publisher service sends a `Create` the first time a Stream is published, addressed to everyone it is shared with: Public and every follower for a public Stream, or every member of each circle for a circle-only Stream. Each actor it mentions and the author of the post it replies to are added. The object type is determined by the Stream's Template.

**Receiving:** When Emissary receives a `Create` that is not public, it stores it as a direct message. A public post is added to the user's newsfeed only if the user follows the sender. A reply to a post on this server joins that post's replies and conversation context, unless the post has closed replies, in which case the reply is dropped and the post's author is not notified. If the activity mentions (tags) the recipient, or replies to one of the recipient's own posts, Emissary also creates a Notification for the recipient, regardless of whether they follow the sender.

#### [Delete](https://www.w3.org/TR/activitypub/#delete-activity-outbox)/*

**Sending:** Emissary's publisher service sends a `Delete` activity, with a `Tombstone` as its object, whenever a Stream is unpublished or a published Stream is deleted. It is addressed as the Stream's `Create` was.

**Receiving:** When Emissary receives a public `Delete`, it re-fetches the object and removes its cached copy if the object is gone. The object must be on the sender's own origin. When an actor deletes itself, Emissary removes that actor from its cache.

#### [Dislike](https://www.w3.org/TR/activitystreams-vocabulary/#dfn-dislike)

**Sending:** Emissary sends a `Dislike` activity to a remote Inbox whenever a person responds NEGATIVELY to an external post. It is addressed `to` the post's author alone.

**Receiving:** User inboxes do not record inbound `Dislike` activities, but the post's author is still notified. Configured Stream actors can receive and rebroadcast them.

#### [EmojiReact](https://w3id.org/fep/c0e0)

**Sending:** Emissary does not send `EmojiReact` activities.

**Receiving:** Emissary treats an inbound `EmojiReact` or `EmojiReaction` as a `Like`, and discards the emoji.

#### [Follow](https://www.w3.org/TR/activitypub/#follow-activity-outbox)

**Sending:** Emissary sends a `Follow` activity to a remote Inbox whenever a person requests to follow another ActivityPub Actor.

**Receiving:** When Emissary receives a `Follow` activity, it validates the request, creates a new `Follower` record in the user's inbox, sends a corresponding `Accept` message to the originating server, and creates a Notification for the followed user.  Emissary does not currently allow user's to manually approve/disapprove follow requests.

#### [Like](https://www.w3.org/TR/activitystreams-vocabulary/#dfn-like)

**Sending:** Emissary sends a `Like` activity to a remote Inbox whenever a person responds POSITIVELY to an external post. It is addressed `to` the post's author alone.

**Receiving:** Emissary records an inbound `Like` in the liked Stream's `likes` collection when the `Like` is not addressed to Public, or comes from an account the recipient follows. A public `Like` from anyone else is accepted but not recorded. If the recipient follows the sender, the liked post is also added to their newsfeed. If the liked object is one of the recipient's own posts, Emissary also creates a Notification for the recipient.

#### [Move](https://www.w3.org/TR/activitystreams-vocabulary/#dfn-move)

**Sending:** When a user finishes moving their account to another server, Emissary sends a `Move` to the new account and to each of the user's followers.

**Receiving:** When Emissary receives a `Move`, it re-points every local `Following` of the old account to the new one, but only if the new account lists the old one in `alsoKnownAs`. A `Move` into an account on this server completes an import that account has in progress.

#### [Reject](https://www.w3.org/TR/activitystreams-vocabulary/#dfn-reject)/Follow

**Sending:** Emissary sends a `Reject` activity when a user removes a follower through the Mastodon API (`POST /api/v1/accounts/:id/remove_from_followers`).

**Receiving:** Emissary does not currently process inbound follow rejections; a declined follow remains pending.

#### [Undo](https://www.w3.org/TR/activitypub/#undo-activity-outbox)/Announce

**Sending:** Emissary sends an `Undo` activity, to the same recipients as the original, whenever a user stops sharing a post.

**Receiving:** When Emissary receives an `Undo` activity linked to an `Announce`, it removes the share from the Stream's `shares` collection. Only the original sender can undo it, and the `Announce` must be on the sender's origin. A `Delete` of the `Announce` works the same way.

#### [Undo](https://www.w3.org/TR/activitypub/#undo-activity-outbox)/Block

**Sending:** Emissary does not currently send `Undo` activities linked to `Block`.

**Receiving:** Emissary does not currently process inbound `Undo` activities linked to `Block` on user inboxes.

#### [Undo](https://www.w3.org/TR/activitypub/#undo-activity-outbox)/Dislike

**Sending:** Emissary sends an `Undo` activity whenever a user deletes a NEGATIVE `Response` record in their profile.

**Receiving:** When Emissary receives an `Undo` activity linked to a `Dislike`, it removes the dislike from the Stream's `dislikes` collection. Only the original sender can undo it, and the `Dislike` must be on the sender's origin. A `Delete` of the `Dislike` works the same way.

#### [Undo](https://www.w3.org/TR/activitypub/#undo-activity-outbox)/Follow

**Sending:** Emissary sends an `Undo` activity whenever a user deletes a `Following` record in their profile.

**Receiving:** When Emissary receives an `Undo` activity linked to a follow request, it deletes the corresponding `Follower` record from that user's profile.

#### [Undo](https://www.w3.org/TR/activitypub/#undo-activity-outbox)/Like

**Sending:** Emissary sends an `Undo` activity whenever a user deletes a POSITIVE `Response` record in their profile.

**Receiving:** When Emissary receives an `Undo` activity linked to a `Like`, it removes the like from the Stream's `likes` collection. Only the original sender can undo it, and the `Like` must be on the sender's origin. A `Delete` of the `Like` works the same way.

#### [Update](https://www.w3.org/TR/activitypub/#update-activity-outbox)/*

**Sending:** Emissary's publisher service sends an `Update` activity whenever a Stream that was already sent is published again, addressed as a `Create` is.

**Receiving:** When Emissary receives an `Update` activity, it updates the corresponding message in that user's Inbox.

#### [Update](https://www.w3.org/TR/activitypub/#update-activity-outbox)/Actor

**Sending:** Emissary sends an `Update` of the actor to a user's followers whenever their profile changes. It is addressed to Public only when the profile is public.

**Receiving:** When Emissary receives an `Update` of a `Person`, `Application`, `Group`, `Organization`, or `Service`, it re-fetches that actor from its origin rather than trusting the embedded copy. An actor can only update itself. An `Update` of any other actor type is handled like an `Update` of a post.

### Delivering to Emissary

Inboxes apply these rules before any of the activities above:

#### Sign every POST

**Applies to:** Every inbox

**Details:** Use an [HTTP Signature](#http-signatures) made by a key that belongs to the activity's `actor`. Emissary does not accept activities forwarded by another server.

#### Same-origin `id`

**Applies to:** Every inbox

**Details:** The activity's `id` must share its actor's origin.

#### Refusals return `401`

**Applies to:** Every inbox

**Details:** Any refusal at this stage gets `401 Unauthorized`: a missing or bad signature, an `id` on another origin, or a sender the recipient does not accept. The response does not say which.

#### Unsigned `Delete`

**Applies to:** Every inbox

**Details:** Accepted when fetching its object returns `404` or `410`.

#### `emissary:` properties

**Applies to:** Every inbox

**Details:** Removed from every inbound activity.

#### Repeated `id`

**Applies to:** User inboxes

**Details:** Answered with success and not processed again.

#### Farewell `Delete`

**Applies to:** User inboxes

**Details:** A deleted account's `Delete`, whose key can no longer be fetched, is answered `202 Accepted` and otherwise ignored.

### Delivering from Emissary

Posts and their updates and deletions, follows, unfollows, answers to follow requests, profile updates, likes, dislikes, shares, a Stream's announcements, and activities posted through the client-to-server outbox are delivered by these rules. Search results, an account's `Move`, and the identity verification message still use an older path that also sends one request per recipient, but prefers a server's shared inbox when it offers one.

#### Personal inboxes only

Each recipient's own `inbox` receives its own signed POST. Emissary does not deliver to shared inboxes.

#### Inbox on the actor's origin

An `inbox` on a different host from its actor receives nothing.

#### Blind recipients

Recipients named in `bto` and `bcc` receive the activity, but both properties are removed from every copy, at every level.

#### Public addressing

Emissary names the public audience as `https://www.w3.org/ns/activitystreams#Public`, the only spelling that every server reads as public. Activities stored before 2026-11-19 may name it as `Public`, and a `Delete` or `Undo` of one names it in full. Emissary reads all three spellings in what it receives.

#### Activities posted by a client

An activity posted to a User's outbox that names no one in `to`, `cc`, `bto`, or `bcc` is refused with `400 Bad Request`. Emissary handles some types itself and does not refuse them: a `Create` or `Update` of a `Note` or `Article`, a `Create` of an `OrderedCollection`, and a `Create`, `Update`, `Delete`, `Add`, or `Remove` of a `KeyPackage`.

#### Rate limits

A `429` reschedules the delivery after its `Retry-After`, or after one minute when it has none, and waits at most an hour. It does not count as a failure, but a delivery that is still rate limited after seven days is dropped.

#### Errors

A `5xx` or a timeout is retried. A `404` or `410` ends the delivery, and so does any other refusal.

#### Hosts that are down

A host that Emissary has marked as down is skipped, and nothing is queued for it.

#### Email followers

An email follower receives a message only for a `Create`, `Update`, or `Announce` of a post, never for a profile change, a `Delete`, or an `Undo`.

### HTTP Signatures

Emissary signs and verifies requests with [draft-cavage-http-signatures-12](https://datatracker.ietf.org/doc/html/draft-cavage-http-signatures-12), following the SWICG report [ActivityPub and HTTP Signatures](https://swicg.github.io/activitypub-http-signature/). It does not support [RFC 9421](https://www.rfc-editor.org/rfc/rfc9421.html).

#### Inbound POST

**Headers signed:** `(request-target)`, `host`, `date`, `digest`

**Details:** Required. The `Digest` may use SHA-256 or SHA-512, and the `Date` must be less than 12 hours old.

#### Inbound GET

**Headers signed:** None

**Details:** Not required. Emissary has no authorized-fetch mode. A signed GET for a public activity in an outbox is answered without checking the signature. Where a signature decides the answer, as for a private activity or a page of an outbox, one that fails to verify is refused with `401`.

#### Outbound POST

**Headers signed:** `(request-target)`, `host`, `date`, `digest`

**Details:** Signed with `rsa-sha256` by the sending actor's 2048-bit RSA key, with a SHA-256 `Digest`.

#### Outbound GET

**Headers signed:** `(request-target)`, `host`, `date`

**Details:** Signed with `rsa-sha256` by the actor the fetch is made for. Background fetches, such as key lookups, thread backfill, and the anonymous `/.proxy`, are signed by the Application actor.


## Notifications

Modeled on Mastodon, Emissary maintains a recipient-centric **Notification** for each inbound event that involves a local user: being **mentioned** (tagged) in a post, being **replied to**, having one's own content **liked / disliked / announced (boosted)**, and being **followed**.  Notifications are created regardless of whether the recipient follows the sender, and are filtered by the recipient's block/mute Rules.  An inbound `Undo` or `Delete` retracts the corresponding notification.

Notifications are delivered in real time to open browser tabs via **Server-Sent Events**, and to closed tabs via **Web Push** ([RFC 8291](https://datatracker.ietf.org/doc/html/rfc8291)), using a per-domain VAPID keypair.  They are also exposed through the Mastodon `/api/v1/notifications` endpoints (Dislike has no Mastodon equivalent and is omitted from that API).


## WebFinger

Emissary supports but does not require [WebFinger protocol](https://webfinger.net).  Every Emissary instance includes a **WebFinger server** that provides the publicly-available metadata about the people on that server, and is a **WebFinger client** that can use WebFinger to look up metadata from remote servers.

WebFinger also discovers Stream, Domain, Search, and Application actors, and advertises [FEP-3b86 Activity Intents](https://w3id.org/fep/3b86) where available.

## Additional Federation Features

### [ActivityPub](https://www.w3.org/TR/activitypub) actors

Users, Streams, Domains, saved Searches, and the Application actor publish profiles, inboxes, outboxes, and followable collections. A User's or Stream's outbox counts in `totalItems` only the activities its reader may see, and links its oldest page as `last`; pages run newest first, and an activity hidden from the reader answers `404`.

### [MLS over ActivityPub](https://swicg.github.io/activitypub-e2ee/mls)

Users publish KeyPackages and receive MLS direct messages through dedicated collections and SSE topics.

## ActivityPub Extensions

Emissary publishes and reads these properties from outside the core ActivityStreams vocabulary:

### Mastodon's `toot:` terms

Actors publish `discoverable`, which is always true, and `indexable`, which follows each user's search-indexing setting. Profile links are published as Mastodon-style `PropertyValue` attachments.

### GoToSocial's `interactionPolicy`

Each Stream publishes `canReply.automaticApproval` and `canQuote.automaticApproval`: Public, or only its author when replies are closed. Whoever may reply may also quote. Emissary never publishes `manualApproval`, because it does not answer a `ReplyRequest`. It also reads other servers' policies, and hides its reply button where a policy refuses the user.

### Quote posts

**Being quoted:** Emissary answers a [FEP-044f](https://w3id.org/fep/044f) `QuoteRequest` for any public Stream that accepts replies. The quote post must be written by the signed actor, live on that actor's origin, and quote the Stream. Emissary then sends an `Accept` whose `result` is a `QuoteAuthorization` served at `/:stream/pub/quoteAuthorization/:id`, and notifies the author. Every refusal is silent: no `Reject` is sent.

**Revoking:** The author can reject a quote from their notifications. Emissary then sends a `Delete` of the `QuoteAuthorization` to the quoting actor and the author's followers, and the authorization URL answers 404. Closing replies on a Stream makes every one of its authorizations answer 404 until replies reopen.

**Not yet:** Emissary does not publish quote posts of its own, and does not verify the authorization of a quote that it receives.

**Reading:** Emissary reads `quoteUrl`, `quoteUri`, `_misskey_quote`, and [FEP-e232](https://w3id.org/fep/e232) `Link` tags whose `rel` names a quote, but only to hide posts that quote an account the user has blocked or muted.

### The `emissary:` namespace

Some Emissary documents, including actors, carry properties prefixed `emissary:`. They are for Emissary's own use, and the prefix is not yet declared in `@context`. Other servers should ignore them.

## Other Ways to Follow and Embed

### Bluesky

A Bluesky handle such as `@alice.bsky.social` is followed through [Bridgy Fed](https://fed.brid.gy), at `bsky.brid.gy`.

### Hashtags

A `#hashtag` is followed through [FediBuzz](https://relay.fedi.buzz), [tags.pub](https://tags.pub), or both, as the admin chooses on the Relays page. The server's `@application` actor follows each relay's actor for the tag (`https://relay.fedi.buzz/tag/{tag}`, or `{tag}@tags.pub`) and receives tagged posts as `Announce` activities.

### Email

Visitors can follow by email, confirming through a link that Emissary sends them, and then receive new posts by email. The form posts to `/.follower/new`.

### oEmbed

Emissary serves [oEmbed](https://oembed.com) in JSON and XML at `/.oembed?url=<permalink>`.

## RSS and Extensions

Emissary publishes feeds in [RSS 2.0](https://en.wikipedia.org/wiki/RSS), [Atom](https://en.wikipedia.org/wiki/Atom_(web_standard)), and [JSONFeed](https://www.jsonfeed.org) formats. It does not currently follow RSS, Atom, or JSON Feed sources.

**Creating Feeds:** The `view-feed` step adds a feed to any Stream, listing its children. The format is negotiated from the `Accept` header, preferring JSONFeed, then Atom, then RSS. A `format` query parameter of `json`, `atom`, or `rss` overrides it.

## MicroFormats

Emissary's default templates all include standard [MicroFormats](https://indieweb.org/microformats) for all available data points.

## Mastodon API

Emissary implements a subset of the [Mastodon API](https://docs.joinmastodon.org/api/), allowing third-party Mastodon clients to interact with Emissary for all features commonly supported by both Emissary and Mastodon.

## FEPs

[Fediverse Enhancement Proposals](https://w3id.org/fep) extend ActivityPub and ActivityStreams.

### Implemented

#### [FEP-3b86: Activity Intents](https://w3id.org/fep/3b86)

WebFinger for a public profile advertises `Announce`, `Create`, `Dislike`, `Follow`, and `Like` intents. Emissary also uses other servers' intents, so a visitor can respond from their own account.

#### [FEP-d556: Server-Level Actor Discovery Using WebFinger](https://w3id.org/fep/d556)

WebFinger exposes the server-level actor.

#### [FEP-2677: Identifying the Application Actor](https://w3id.org/fep/2677)

The Application actor is published and discoverable.

#### [FEP-f1d5: NodeInfo in Fediverse Software](https://w3id.org/fep/f1d5)

NodeInfo 2.0 is published at `/.well-known/nodeinfo/2.0`.

#### [FEP-0151: NodeInfo in Fediverse Software (2025 edition)](https://w3id.org/fep/0151)

NodeInfo 2.1 is published at `/.well-known/nodeinfo/2.1`, and both versions are linked from `/.well-known/nodeinfo`.

#### [FEP-7888: Demystifying the `context` Property](https://w3id.org/fep/7888)

Public posts carry a `context`, and inbound `Add` activities backfill it.

#### [FEP-2931: Representing Context with a Collection](https://w3id.org/fep/2931)

Each context is a collection, served at `/@<user>/pub/collections/<id>`.

#### [FEP-f228: Backfilling Conversations](https://w3id.org/fep/f228)

Emissary crawls a thread's context and reply tree to fill in the conversation.

#### [FEP-5feb: Search Indexing Consent for Actors](https://w3id.org/fep/5feb)

Actors publish `indexable` from each user's setting.

#### [FEP-67ff: FEDERATION.md](https://w3id.org/fep/67ff)

This document 🥸

### Partial

#### [FEP-1b12: Group Federation](https://w3id.org/fep/1b12)

Stream rebroadcasting is available to templates as Content Actors.

#### [FEP-044f: Consent-respecting quote posts](https://w3id.org/fep/044f)

Emissary approves and revokes quotes of its own posts. It does not publish quotes or verify the ones it receives.

#### [FEP-e232: Object Links](https://w3id.org/fep/e232)

Quote links are read only to hide posts that quote a blocked or muted account.

#### [FEP-7628: Move Actor](https://w3id.org/fep/7628)

`Move` is sent and received, but actors publish no `movedTo` or `alsoKnownAs`.

#### [FEP-11dd: Context Ownership and Inheritance](https://w3id.org/fep/11dd)

Contexts carry `attributedTo`. A reply takes the first `context` found within five ancestors rather than the root's, and starts a new context when it finds none.

#### [FEP-b2b8: Long-form Text](https://w3id.org/fep/b2b8)

Templates publish long-form posts as `Article`. `summary` is omitted, because Mastodon shows it as a content warning, and no `preview` is sent.

#### [FEP-eb48: Hashtags](https://w3id.org/fep/eb48)

Hashtags are published as `Hashtag` tags. The parser also accepts non-ASCII letters, which the FEP excludes.

#### [FEP-9f9f: Collections](https://w3id.org/fep/9f9f)

Collections are paged with `first` and `next`, but carry no `last` or `prev`.

#### [FEP-a974: All Actor Types Should Be Followable](https://w3id.org/fep/a974)

Actors of any type can follow and be followed, but `Update` refreshes the profiles of only five actor types.

#### [FEP-fe34: Origin-Based Security Model](https://w3id.org/fep/fe34)

An activity's `id` must share its actor's origin, and a `Delete` must name an object on that origin.
