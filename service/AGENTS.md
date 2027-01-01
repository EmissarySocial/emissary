# service — Agent Notes

See [README.md](README.md) for what this package is. Repo-wide rules are in [../AGENTS.md](../AGENTS.md).

## Writing records

- **A service changes a record by load, mutate, `Save`.** A service file contains no `bson.M` or MongoDB operator. The fallback is a named function in [queries](../queries/AGENTS.md), used only when the write must depend on the stored value at write time or one statement must change many records, with a comment at the call naming the case. `queries.NotificationsMarkRead` and `queries.UsersRemoveGroup` use it because one statement changes many records.
- **"`Save` does something this write must not do" is not a reason for the fallback.** Fix `Save` instead.
- **`Save` does not call a remote service.** Queue the call with `postcommit.Publish`; the task saves its outcome through a private `save` that does not queue, or it queues itself forever (`UserConnection`, `StreamSource`).
- **A state is a `delta.String` named `StateID`, judged only in `Save` by `calcTransition` over `StateID.Transition()`.** `Relay.Save` is the pattern ([../model/AGENTS.md](../model/AGENTS.md)).
- **Write a `delta` field through its schema setter, not by assignment.** An assigned value looks unmoved, so `Save` sends no Follow, Undo, or teardown.
- **A test that needs a real decode, index, collation, conditional update, or transaction runs on the local replica set (`newReplicaSetSession`).** data-mock shares memory with stored records, ignores collations and `omitzero` tags, and has no index order.

## Several servers

- **Where two servers can create one record, a unique index decides and the loser reloads the winner.** `idx_OAuthClient_ClientURL`, `idx_Identity_UserID`, `idx_EncryptionKey_OnePerAlgorithm`, `idx_JWT_KeyName_Unique`, `idx_Stream_Token`, `idx_User_Username_Folded`, `idx_User_Primary`, `idx_Privilege_RemotePurchase_Unique`, and the relay inbox index. Do not remove one as redundant with the read-before-write check beside it.
- **The reload after a duplicate key works only outside a transaction,** because inside one the error aborts it.
- **A send that must happen once is claimed first with one conditional update:** `RedeemOAuthCode`, `ClaimStreamFingerprint`, `ClaimNotificationEmail`, `ClaimSigninLockoutNotice`. A whole-record `Save` of a copy loaded before the claim writes the old value back.

## Domain, Factory, and Connections

- **`Domain.Cached()` is read-only and good for one call.** Do not write through it, even into a map, or keep it. To change the Domain, `Load` into a fresh `model.NewWritableDomain()`, re-check, edit, and `Save`.
- **A fact every page needs is a field on `model.Domain`, kept current by the service that changes it.** Read it from `Cached()`; never query it per request or cache a query per server. Store the record's ID, not a yes/no or a copied name. Keep the field out of `DomainSchema` so no form writes it.
- **`Domain.Refresh` does not reset the snapshot.** A blank published there makes the next `Save` insert a second Domain.
- **`bootstrap` writes the Domain and its owner in one transaction through `persist`, and publishes after commit.** Do not merge `persist` into `Save`. The `demo` password is set only under `IsLocalhost()`.
- **The Domain record's fixed zero `_id` is what lets one server's `bootstrap` win.** The callback rebuilds its record on every attempt, because the driver retries it, and adopts a record another server committed instead of creating a second owner (BUG-004352). The demo's `setup` container bootstraps too, so a first start always has two writers.
- **The stored hostname has no port, so `Load` and `publish` stamp `SetHost(factory.Host())` on every copy.** A blank configured hostname does not overwrite a stored one (`needsHostnameStamp`).
- **`Factory` reads the common database, queue, and server email through `serverFactory` on every call.** A captured copy goes stale on a config reload and fails with `client is disconnected` or drops tasks silently.
- **A Domain transaction never reaches the common database, whose own client refuses its session ("session was not created by this client").** Every POST and every `WithSession` task carries one in `session.Context()`, so `ActivityStream.collection` passes the caller's context through `withoutTransaction`, and a new reader of the common database does the same.
- **`Factory.Close` does not close a service the server passed in, or `sseUpdateChannel`.** Those are shared by every domain, and a send on a closed channel panics.
- **`Connection.Load` returns a `Connection.Copy`, which shares no map or Token with the cache.** Callers write into `Data`; `Query`, `QueryAll`, `ActiveByType`, and `AllAsMap` return shared values, so treat those as read-only.
- **`stamped` publishes each Connection's Vault through `Sealed()`, so the cache holds only what the database stores.** A secret that was set but never sealed stays with the request that set it.
- **`Connection.Save` seals the vault after `provider.Connect`,** because Connect can add a secret (Stripe's webhook secret). `MerchantAccount.Save` still seals first.
- **A value a `show-if` hides is set in the provider's `BeforeSave`,** which runs after the form and before validation (`GeocodeTiles`).
- **Replacing a lost Stripe webhook secret deletes the old endpoint and cancels its retries,** so it is followed by `ReconcileStripeSubscriptions`, outside a transaction.
- **A change to `stripeConnectWebhookEvents` reaches existing endpoints only through `RepairStripeConnect` at the next boot,** which updates the endpoint in place and keeps its secret.
- **Stripe Connect onboarding creates the account through Accounts v2, and through Accounts v1 only when `stripeapi.IsAccountsV2Blocked`.** Another refusal must not fall back, or a retry could leave two Stripe accounts. The record's `accountsApi` chooses the link API; empty means v1, which every record from before Accounts v2 is.
- **An Accounts v1 create key ends in the count of refused attempts (`accountCreateAttempt`), saved after each refusal.** Stripe replays a v1 refusal for a day under the same key, so a fixed cause still failed (BUG-006259). A v2 key stays fixed, because v2 runs a refused request again.

## Stripe checkout

- **The webhook reads a Checkout Session from Stripe by ID, never from the event body,** because a test-mode event is unsigned (BUG-003347). The session's `metadata` names its MerchantAccount and Product, and `stripe_loadCheckoutMetadata` checks both against the sending account.
- **A purchase ID that was granted is never granted again, even after it is revoked** (`LoadByRemotePurchaseIDWithDeleted`). Revoking a Privilege is how an owner ends a purchase, so a replayed return URL must not undo it (BUG-003345).

## Templates and themes

- **A reload overwrites each library, and no code may empty one.** `Template.reloadLock` serializes loads; every read outside a load takes the library's own lock, because a concurrent map read and write is fatal.
- **Templates and themes build in `templatePrep`/`themePrep` and publish whole.** Call `Theme.Publish` after `Theme.Add`. `Inherit` adds `Tree.Copy()`, because `html/template` escapes a tree in place when its set first executes.
- **A `themeData` boolean that starts on needs `default:true`.** Both `form/widget.Toggle` and `ThemeData` read the schema default; `ThemeData` returns a string, so compare with `"true"`.
- **Name a folder in an error with `folderLabel`, not its map.** gitfs still quotes a failed clone URL with its token (BUG-216).

## Accounts and sign-in

- **`Factory.Steranko` sets the only password policy: `BCrypt(12)`, then `Plaintext{}`.** Plaintext first would accept a stored hash typed as the password. Remove it, with `TestSteranko_PlaintextFallback`, when the plaintext migration ships.
- **`IsSigninLocked` stores the attempt, then counts, through a plain `Factory.Server()` session.** Counting first lets a burst through, and the request's transaction would hide the row from other servers. A refused attempt deletes its own row.
- **The lockout email is sent by `SigninFailure` on the failure that reaches `signinLockoutThreshold`, not by a refusal.** The Dome blocks one IP after 6 strikes, so a later refusal may never arrive; keep the threshold below that (BUG-004373).
- **A username, an email, and an unknown login count separately (`user:`, `email:`, `login:`).** One counter would link a private address to a username.
- **The TTL index `idx_SigninAttempt_Expires` deletes attempts by `expiresAt`.** It reads only a BSON date; `model.SigninAttemptRetention` must outlast `signinLockoutWindow`.
- **A welcome token is readable by anyone, so it contains no secret or password.** `Validate` checks the invite secret on the form, and the token path calls `ValidateSigned` alone, so a caller without a signed token calls `Validate` first. The User takes the token's `UserID`, so `_id` refuses a replay.
- **Every token names its domain (`iss` hostname, `aud` DomainID), and `FindKey` refuses any other.** A new token goes through `NewToken` or calls `Stamp`.
- **A failed token parse goes through `TokenParseError`, and a link page branches on `derp.IsClientError`.** golang-jwt's own errors carry no code and read as 500, while a key the database cannot return must stay a 500 and be reported, not shown as an expired link.
- **A domain's signing keys live in its own database, sealed in each key's Vault with its `masterKey`.** `open` reads a key only through `Decrypt`, so a key that will not open, or a domain with no usable `masterKey`, is an error and never a reason to make another key.
- **Daily keys expire after `jwtKeyRetention` (31 days: steranko's 30-day cookie, plus the day a key signs).** `load` refuses an expired key before the daily `PurgeJWTKeys` deletes it, and `TestJWT_RetentionCoversTheSessionCookie` pins the pair. A token that never expires signs with the permanent `APIKEY`, which the purge keeps.
- **The common database's `JWT` collection holds only legacy plaintext keys (BUG-002966).** Two readers use it: `create`, which seals today's legacy key instead of making one beside it, and the `JWT-Upgrade` startup task, which copies the unexpired rest. Both go when the legacy collection is dropped.
- **Username uniqueness ignores case, because every lookup passes `option.CaseSensitive(false)`.** `SetOwner` compares with `strings.EqualFold`.
- **Deleting a Group removes its ID from every User, and leaves it on Streams.** Access checks compare IDs and never load the Group, so a member left behind keeps its access (BUG-006519). A Stream shared only with a deleted Group stays private; do not clear its `Groups`, because each such save could change who the Stream is sent to.
- **A non-owner is not `IsPrimary`, and a new primary clears the others before its own write.** `recordPrimaryUser` keeps `Domain.PrimaryUserID` in step.
- **`User.Save` normalizes with `UserSchemaForTemplate`.** A stored value that a new or stricter `data.*` format refuses blocks every save of that User, so repair stored values before tightening a format.
- **`User.GetJSONLD()` stays deterministic.** `ProfileFingerprint` hashes it on every save, and a change sends an Update to every follower (`TestUser_CalcProfileFingerprint`).
- **Every model with a `userId` field has a step in [user_delete.go](user_delete.go) or an entry in `userDeleteExceptions`.** `TestUser_DeleteReachesEveryUserIDModel` fails otherwise. `User.Delete` and the `MoveUser` task share `DeleteOwnedRecords`; only `deletedUserRecords` is theirs alone, because a moved profile still answers with a redirect.
- **Deleting a User keeps what the person or the site still needs.** Their Identity loses its `userId` and stays a guest with its Privileges in other Circles, Streams outside the profile lose `attributedTo.userId` and keep the byline, and Mailchimp is never told (MAILING-LISTS.md D14).
- **The unread-notification email is gated by `NotificationEmailDate`, moved only by `ClaimNotificationEmail`.** No schema declares it.

## Identity

- **A guest-code message is built only from the resolved actor, HTML-escaped, and every Fediverse identifier passes `isValidHandle` or `isValidActorURL` inside `SendGuestCode`,** because the add-identifier form supplies its own type (BUG-006215). hannibal's `String()` decodes entities, so a remote value can read back as markup.
- **`ActivityPubActor` is written only from an actor the server resolved, and the guest code contains that actor's id.** `WebfingerUsername` is derived from the actor; every lookup goes through `actorLoader`, not `digit.Lookup`.
- **`RangeByIdentifiers` drops blank identifiers,** because an empty actor matches every record.
- **A User's Identity gets the email only while `HasVerifiedEmail()` is TRUE.** Only `MarkEmailVerified` writes `VerifiedEmailAddress`, from the welcome, reset, and verify-email links.
- **The verify-email JWT uses claims `VE`, `VA`, and `VN`, not `sub`, `U`, or `I`,** which steranko reads as a session.
- **A verify-email link proves an address only when its own User, signed in, uses it with a POST (`ConsumeVerifyEmailToken`).** A GET only checks (`LoadVerifyEmailToken`), and the `VN` code is cleared on use and replaced on each send. Without the session check, a mail scanner or the mailbox's owner could give that address, and its guest purchases, to the account that asked (BUG-006186).
- **Every User owns one Identity (`LoadOrCreateForUser`).** `claimForUser` stores it before `Save` settles Privileges, so the index picks the winner before any Privilege moves.
- **A guest link fills only an empty slot of an unowned Identity (`FillIdentifier`),** and refuses a value that `BelongsToMember`.
- **`Identity.Save` settles Privileges before its write, and `uniquify` does not strip an owned Identity.** An owned Identity grants Privileges only to its own User's session.

## OAuth, imports, and Rules

- **Pass `oauthHTTPContext` to every `golang.org/x/oauth2` call.** Its default `http.DefaultClient` POSTs to a remote-declared `TokenURL` unguarded.
- **`activityService.AllowPrivateIPs()` is the one private-address predicate.**
- **Every import fetch is gated with `uri.NotSameOrigin` against the source actor,** so the user's bearer token stays on the source server. Keep every check site.
- **An imported document is untrusted, because its User may run the source server.** A Stream, Collection, or CollectionItem finds its parent through `ImportItem.loadImported`, which accepts only a finished item of the same Import. The parent's type comes from that item, and a CollectionItem takes its parent and type from its local Collection.
- **Every importer assigns the importing User as the owner, and never maps the owner that the document names.** A missing owner maps to a zero ID, and a Rule with no owner applies to the whole server. The same goes for `Follower.ParentType`, `Response.Actor`, and `OutboxMessage.ActorType`.
- **An importer records `RemoteURL` only on the source actor's origin,** because `/.imported` redirects each one for the whole domain.
- **`Stream.localizeImported` keeps only what the owner could create here.** It drops `movedTo`, the token, all widgets (even a Markdown widget stores raw HTML), Circles, Products, syndication, undeclared or invalid `data`, and every Group except the public ones that the Template's own sharing steps offer. A Template that is missing or does not fit is replaced through `OutboxTemplateID`, and an unknown State by `default`, but never if that would publish a private Stream.
- **An imported Follower is `IMPORT-PENDING`, and is not a follower yet.** They receive nothing (`deliverableFollowers`), are not counted, and become active only by following again or confirming their email address. The import drops `data`, because its `secret` would let the importing User confirm anyone's address. A Follower that the User already has is not imported again.
- **An imported MerchantAccount is `PENDING`, with no Stripe ID, key, or mode.** A connected account belongs to the platform that created it, and `beginStripeConnect` opens onboarding for whatever `accountId` the record holds, so a trusted ID could open another merchant's account. `createStripeConnectAccount` stores this platform's key. A User who has an unfinished account must finish or remove it first, because the index allows one.
- **A URL client with no metadata document gets only `profile` and `email`.** `clientUrl` is always canonical from `cimd.ParseClientID`.
- **An error names a grant by `OAuthUserTokenID`, not the grant,** because a `plain` PKCE challenge is the verifier.
- **`RedeemCode` is the only place a code is spent.** Failures after it are 500s, so the transaction rolls the redemption back.
- **A reused code deletes its grant (RFC 6749 §4.1.2), so `CodeHash` is never cleared on redemption.** Cleared, a replayed code fails `MatchCode` as unknown and is never recognized as a replay. The revocation holds only inside a transaction, where the losing redemption retries after the winner commits; outside one, the winner's `Save` writes the grant back (BUG-005889).
- **A Rule lookup filters on `userId == me`; only evaluation uses `byUserID` (me or zero).** The admin edits a Domain Rule only through `LoadServerWideByID`. A User reads one through `Settings.ServerWideRule` and `Settings.RulesWithServerWide`, which are read-only, and sees its Reason but never its Notes.
- **TAG keys are built only by `model.HashtagMatchKeys`, reached through `DocumentMatchKeys`, `ActivityMatchKeys`, and `Rule.ReceivedDisposition`.** A surface built on `ActorMatchKeys` alone ignores hashtag rules. `ReceivedDisposition` judges content only for someone else's Create, Update, or Announce, so a muted hashtag on a User's own post does not silence reactions to it.

## Inbound federation

- **An invalid signature is a fixed-message `Unauthorized` that is not reported.** `errorHandler` returns before `derp.Report` only for that status; `handler.resolveSignedActor` twins `resolveSignature`.
- **A key ID without a fragment is owned by its `owner` or `controller` only when that actor lists the key, and the owner is loaded only on the key's origin** (`publicKeyWithOwner`).
- **A cached actor that lacks the signing key is fetched again, at most once a minute** (`findPublicKey`). A reaction is cached under an id that is checked only against its sender's origin, so a neighbor can still replace a cached actor. That lends no one its key, and this repairs it.
- **`ActivityStream.Save` trusts its caller,** so a handler that saves an embedded object first checks `activitypub.CanCacheObject`. The sender's origin alone is not enough, because it is shared by every account on a server.
- **`SaveForUser` always writes that User's own copy, whatever the addressing (`ascache.Client.Save`).** Only a fetch, or a save by a client with no actor, writes the copy that everyone reads.
- **A new write path into the cache calls `asnormalizer.Stamp`,** as `ActivityStream.Save` does.
- **A cache query by date uses the top-level integer `published`, not `object.published`.**
- **"New" is `isFreshDocument`, not `!ascache.FromCache`,** because a polled copy has always expired.
- **Every `Has…` and `…ByURL` lookup the Delete gate uses refuses an empty URL,** because an empty value matches every row that stores the field empty.
- **`ActivityStream.CacheHolders` names the shared copy (a zero ID) and only the private copies of Users on this Domain** (`User.ExistingIDs`). The cache is in the common database, so another Domain's copy is not a reason to keep a Delete.

## Direct messages and contexts

- **`Inbox.Save` decides once, for a new row, whether an activity is direct (`isDirect`).** hannibal's `streams.IsDirectMessage` is the rule: MLS, or a post that names the User and mentions everyone else it names. A followers-only or limited post is not public and not direct, and goes to the newsfeed. `Inbox.IsDirect` gives the handler and `Notification` the same answer.
- **The server marks a message direct and does not group it.** It keeps no roster, places no message, and adds no property to a served row. The Conversations app groups messages by context key and decides who belongs to a group (`codecPlaintext.ts` in `conversations-mls`). Do not add a roster or a placement rule here.
- **A direct message is read by its own addressing.** The outbox serves an item to the actor that published it and to each actor it names (`OutboxItem.IsVisibleTo`), and a stored Object's permissions are its recipients and its author.
- **A context key is a message's `context`, or its `conversation` when it has no `context`** (hannibal's `Document.ContextOrConversation`). Mastodon reads only `conversation`, and its older threads send only that. A key need not be a URL.
- **A direct context is a `model.Collection` of type `Context` with no parent (`IsDirectContext`).** Its URL is the context key of the messages its User starts, and that is its only job: it lists no messages, and the `AddToCollection` task skips it. The Conversations app creates one for a new group, and `Collection.CreateContext` creates one for a message that names no context. `IsContext` is true for any Collection of type `Context`, a Stream's included.
- **Every stored Collection has a type.** `Collection.Save` gives one with none the type `Custom`, and `IsDirectContext` requires `Context`. v048 types the direct contexts stored before this rule; one that an old-code server creates during a deploy stays untyped and is not a direct context, so deploy every server together.
- **No Collection is created for a context that someone else started.** The message's own key is all the server needs.
- **`Object.CreateAddressed` rewrites every outgoing plaintext Note (`normalizeDirectMessage`):** `to` names each recipient but the sender, each has a Mention tag, there is no `cc`, `directMessage` is true, and `context` and `conversation` are both the context key.
- **The outgoing context key is the first of three (`contextKeyFor`):** the one the message names, the one of the stored message it replies to (`Inbox.ContextOfMessage`), or the URL of a new Collection. The second is how a reply from a Mastodon app, which sends no context, stays in its group.
- **An Update is direct when the message it edits is stored as direct, whatever its new addressing** (`Inbox.isDirect`). Mastodon still sends the Update to a person whose mention the edit removed.

## Outbound federation

- **`Outbox2.Save` only stores; `Publish` queues hannibal's fan-out.** Addressing decides delivery, and only Emissary writes it.
- **A Stream's audience comes from `Stream.Addressing`, which reads `DefaultAllow`,** not from `Groups`, `Circles`, or `Products`.
- **Write Public as `vocab.NamespaceActivityStreamsPublic`, and test for it with hannibal's `streams.IsPublicIRI`,** which accepts all three spellings.
- **Read addressing and actors by id (`Recipients()`, `addressIDs`, `ActorID()`), not as strings.** An embedded object reads as an empty string.
- **`visibleCriteria` is the query form of `OutboxItem.IsVisibleTo`;** change both together.
- **Build recipients from full addressing, then send `hannibal.StripBlindRecipients`' copy.**
- **Email goes only to confirmed Followers (`IsActive()`), and only for a post (`followerPost`).**
- **The pipeline expands only the sender's own collections (`deliveryCollections`),** and `crossesNetworkBoundary` keeps a local server from delivering to real followers.
- **Floodgate learns a delivery's outcome only from `remotegate.Option`.** A second report counts it twice.
- **A fan-out fails on a read error,** so use `Follower.ListFollowers`, not `RangeFollowers`.
- **`PutUserActivity` strips `@id` as well as `id`, and is the only path that loops back to the inbox.**
- **Relays receive only a User's or Stream's Create, Update, or Delete with Public in `to`,** sent to the relay's `ActorURL`.
- **Every pushed activity is signed with the actor's Ed25519 key (`Outbox2.prove`).** A key that will not open is an error, not a reason to mint another.
- **An actor has one `EncryptionKey` row per algorithm, inserted once; every lookup names its algorithm.** `SealPrivateKeys` skips a row with no algorithm.
- **`Outbox.Deliver` binds its Document to a client (`deliveryClient`),** or reply authors are not found.
- **A C2S `Update` merges top-level keys (`Object.UpdateAddressed`),** keeps the Object's id, and sends the merged result.

## Streams

- **`Stream.Save` and `Delete` do not send; the `Stream-Outbox` task (`SyncOutbox`) sends after commit.** `outboxAction` compares `isOutbox` with `fingerprint`, and `claimFingerprint` claims every send.
- **`Stream.JSONLD` stays deterministic,** because the fingerprint hashes it.
- **`Label` always goes out as `name`, and `Summary` goes out as `summary` only on a `Sensitive` Stream.** Mastodon shows a Note's `summary` as a content warning even when `sensitive` is false, and Qwertylicious Notes keep an ordinary summary there (BUG-006205).
- **A field added to `contentFingerprint` after Streams were fingerprinted is hashed only when set,** as `Sensitive` is. Hashing its zero value changes every stored fingerprint and dates a false edit on each Stream's next save.
- **`Move` and an import do not send.** `Move` clears `isOutbox` and the fingerprint; an import records the fingerprint (`markFollowersCurrent`).
- **A profile's feed is `QueryPublicOutbox`, not the profile's children.** Qwertylicious keeps posts inside collections, so only `attributedTo.userId` reaches them; it lists only Streams `anonymous` may view, whoever asks (BUG-005903).
- **`IsPublished` means `isOutbox`.** Do not gate what a site-only page needs on it; only `applyOutboxState` writes `publishDate`.
- **An edit is dated by `editDate`, never `updateDate`,** because every save moves `updateDate`, including each reply and like count (BUG-004375).
- **Only `Stream.save` dates an edit, from `contentFingerprint`.** It hashes what the author wrote on the Stream itself: title, summary, `content.raw`, `iconUrl`, the place's name and address, and start and end dates to the second. Attachments and `data.*` (banners, audio) are not read, so adding a photo is not an edit, and a save makes no extra query. A new authored field goes into `contentFingerprint`, and no step or handler sets `editDate`. The frozen Mastodon edit handler still sets it, which is redundant but harmless.
- **The content fingerprint is not the outbox `fingerprint`.** That one hashes the JSON-LD and also moves with sharing, reply policy, Template mapping, and hashtag URLs, none of which is an edit. A published Stream with no stored content fingerprint records one and dates nothing.
- **A Stream's `context` can name a Collection it does not own.** `DeleteContext` checks the Collection's `parentId`, `collectionType`, and `UserID`, not the URL.
- **A token is checked only when it changes, after `Normalize`.** Add every new top-level route to `reservedStreamTokens` (`TestRoutes_ReservedStreamTokens`).
- **A User shadows a Stream with the same handle,** so tokens and usernames are checked against each other without case. The WebFinger handle comes only from `ActivityPubUsername`.
- **`shareWithChildren` copies a parent's `Groups`, `Circles`, `Products`, and `ReplyPolicy` to its children.** Copy all four; copying `Circles` alone makes public items private.
- **Who may reply is `AcceptsReplies`, enforced at the inbox.** Closed replies are hidden, not deleted. Do not publish `followers`, `following`, or `manualApproval` in `interactionPolicy` until `ReplyRequest` is answered.
- **Quotes are approved at the inbox, one Quotes `CollectionItem` each.** Deleting the item revokes the quote; call `Stream.RejectQuote` or delete the item, not `RevokeQuote`.
- **`defaultChildren` are created by `User.Save` for an outbox and by `add-stream` for a Stream, one level deep.** `Stream.Save` does not create them.
- **A startup Stream is public only with both `stateId` and `anonymous`.** `validateStartupStream` checks the role against `AccessRoles`, not `IsValidRole`.
- **A `content.HTML` transform rewrites only text tokens and ends with `markdown.Sanitize`** (`replace.LinkURLs`). A regex over HTML reaches attribute values (BUG-006022).
- **Every EditorJS tool offered needs a renderer** in `server/factory_core.go` and `NewContent`; `editorJSToHTML` skips a block it cannot render.

## Search index

- **Every search index write is a queued task, published with `postcommit.Publish` by `QueueIndexUser`, `QueueIndexStream`, `QueueIndexUserStreams`, or `QueueRemove`.** `User.Save`, `Stream.Delete`, the `search-index` and `unpublish` steps, and the Mastodon status handler only queue. The Mastodon delete handler also removes by URL inline, which is redundant but harmless; that package is frozen. Indexing inside the request's transaction slowed every save and was rolled back with it (BUG-004356).
- **A record names its object (`objectId`), the object's owner (`ownerId`), and its hostname (`sourceDomain`).** Removal goes by `objectId`; `Sync` finds a record by `objectId`, then by URL, so a record stored before these fields is adopted rather than duplicated. v045 fills them in for existing records.
- **A search of cached posts filters with `IsPublicPost`, not `document.IsPublic`.** The second is also TRUE for an unlisted post, which its author keeps out of searches.
- **`TagFollow.QueueDelivery` queues nothing for a tag that nobody here follows.** The task loads the post, which the inbox does not cache, so each one is a request to the post's own server.
- **A User is searchable only while public, not deleted, and opted in (`User.IsSearchable`), and a Stream only while its author is.** `User.Save` sets `IsIndexable` to FALSE whenever `IsPublic` is FALSE, and queues `QueueIndexUserStreams` when `IsIndexable` changes. Write `IsIndexable` through `SetBool`, or the change goes unseen.
- **`Sync` always saves, so `indexDate` proves the object still exists, but announces (`SendSearchResult`) only a new or changed record.** `SearchResult.Update` therefore ignores `Index`, `ReIndexDate`, `IndexDate`, and `Shuffle`, and `Sync` normalizes tags before comparing. A comparison that sees every record as changed re-sends the whole index to every global-search follower on each rebuild.
- **A rebuild never empties the index first.** Front pages such as Bandwagon's read it while it runs. It walks Users, then Streams, in batches of 100 by `_id`, and then sweeps (`DeleteStale`): records under this hostname with an `indexDate` older than the run's start, less `searchIndexClockSkewSeconds`, and local records under another hostname. A failed batch stops the run before the sweep, because a sweep after a partial walk would delete live records.
- **Each batch is its own task, at priority 64, and carries the run's progress in its arguments.** One task over the whole site outlasts turbine's eight-minute lock and MongoDB's 60-second transaction limit.
- **The Domain's `searchIndex` field is the only lock and the only progress report.** `Domain.ClaimSearchIndex` and `SetSearchIndex` write it with one conditional `$set` (`queries.ClaimSearchIndex`, `queries.SetSearchIndex`), never a whole-record save, and publish the result to this server's cache. Another server's cache follows through `WatchDomain`. A run that loses the claim (by `startDate`) stops, and a claim is free once its heartbeat is older than `SearchIndexStaleSeconds`.

## Attachments

- **`Attachment.Reorder` is the one place ranks move, and every list passes through `sortByRank`,** because `benpate/data` sorts on one key only.
- **A file staged before its object exists sits under the User in `AttachmentCategoryStaging`; only `Adopt` re-parents it.**
- **`Attachment.Delete` queues `TaskDeleteAttachmentFiles`.** Do not call `mediaServer.Delete` on a path that also deletes a record.

## StreamSource

- **Status is written by the consumer's lifecycle hooks,** because `Sync`'s own writes roll back with a failed task ([../consumer/AGENTS.md](../consumer/AGENTS.md)).
- **`StreamSource.Save` queues a sync every time, so `Sync` and every `SetStatus*` write through private `service.save`.**
- **An empty ETag does not end a sync: `(version != "") && (version == source.Version)`.**
- **`RangeByWebhookToken` refuses a token shorter than `StreamSourceWebhookTokenMinLength`,** and the handler answers 202 for every outcome.
- **`PublishSyncTaskNow` omits the signature,** because turbine does not run a signed task from memory. The dispatch switch and all three hooks name `TaskSyncStreamSource`.
- **`with-stream-source` needs `model.AccessLister` on `StreamSource` and a case in `Factory.ModelService`,** or the settings screen answers 500.
- **Do not put a modifier on an `sse:` trigger.** htmx ignores it and drops every later trigger spec.

## Other services

- **Relays:** an Accept or Reject counts only from the relay's origin for the current `FollowActivityID`. `LoadByFollowActivityID` refuses an empty ID, and `keepStoredAnswer` stops a stale save writing `PENDING` over an answer. `SyncCatalog` runs after the domain's indexes and is the only writer of catalog relays.
- **UserConnection:** `recordConnectError` maps 401/403 to `RECONNECT` and other 4xx to `PENDING`, and returns 429 and 5xx for retry. It has no `Fields()` projection, which would drop the vault, and is hard-deleted. `mailchimp_reportMemberError` returns nil, or the transaction rolls back the `RECONNECT` flag. The webhook secret is minted in `Save`, never in the connect task, whose rollback would lose it and orphan the webhook; setup and disconnect remove every webhook under the connection's callback prefix (BUG-006213).
- **Follower:** `Follower.Save` lowercases email addresses; `LoadByActor` does not normalize, so an email caller normalizes first.
- **Folder:** `Folder.Delete` moves Followings and NewsItems (`MoveByFolder`), and does not call `Following.Delete`, which would unfollow. The last folder cannot be deleted.
- **Folder:** `Folder.Delete` runs in a transaction, opening its own when the caller has none, and claims the receiving Folder (`queries.FolderClaim`) before moving anything. Without the claim, two deletes that pick each other write disjoint records, both commit, and strand each other's follows (BUG-006212).
- **LinkPreview:** the Play button and the Mastodon API's preview cards share one cached read of a page. `setLinkPlayer` keeps a frame only from an https address on a video or audio page, a media file only from an http or https address, and never provider markup.
- **LinkPreview:** an empty `playerType` means the record predates players, so `LoadOrFetch` and the `FetchLinkPreview` task read the page again. `NONE` is what means "nothing to play".
- **LinkPreview:** `Card()` does not publish the player, so a Mastodon client still sees a link card. That change belongs to the Mastodon API.
- **Email:** go-simple-mail escapes header values but not names. Guard an optional header line with `{{if}}`, or it renders `<no value>`.
- **Email:** `ServerEmail.Send` wraps a mail error only through `redactMailError`, never as it arrives. A mail server's refusal and go-simple-mail's header errors quote the address, and derp stores the wrapped error whole, not just its text (BUG-006096).
- **Email:** `Identity.SendGuestCode` parses an email address before minting a code, because `PostIdentityIdentifier` takes `identifierType` from the form. An address with no `@` would pass through `redact.Email` unchanged.
- **StreamArchive:** `Create` closes a failed archive before removing it, because an S3 export cache uploads at `Close` and would put the removed file back as a complete archive. A cleanup ignores a file that is already gone (BUG-005905).
- **Geocoder:** tests pin two known bugs in `mapGoogleSearchResult` and `mapMaptilerAddress`, so a fix fails them.

## Links between cached posts

- **A relation is stamped on a reaction, on an object that replies, and on an object that links to a web page through a `Link` attachment (`asnormalizer.RelationTypeLink`).** A `Create` that wraps a reply or a linking post has none, because the object inside is cached on its own and would be counted twice.
- **`QueryLinks` lists only public posts and the viewer's own (`mayReadLink`).** The relation index does not say who may read a post. A post the viewer can read only as a follower is left out, because the cache cannot tell which viewers follow whom (Ben, 2026-12-20).

## Feeds

- **An RSS, Atom, or JSON feed is a cached actor with an embedded `outbox` and no `inbox` (`isFeedActor`).** `feed.Fallback` makes one from any 2xx answer that is not ActivityPub, so no caller passes an option to get one. The design is emissary-specs RSS-REINCARNATED.
- **Only `FeedReader` fetches a feed on a schedule, once per interval for all of its followers.** `Poll` reads the cached actor with `ascache.WithCacheOnly()` and fetches only when `X-Emissary-Feed-Due` is missing or past. The actor is saved with `max-age` set to the interval, so the cache and the poll agree.
- **The sweep calls `Refresh` once per feed, in `PollFollowing-Feed`, before its followers are polled.** The task's signature keeps two servers from fetching one feed at once ([../consumer/AGENTS.md](../consumer/AGENTS.md)). A `Poll` that finds the feed due fetches it itself; two at once cost a conditional request and one identical write.
- **A copy that the client stack fetched has no due date, so it is due.** The next poll sends one conditional request and writes the header again.
- **Each item is a document of its own, marked `emissary:feed` with its feed's id, and only `FeedReader.saveItem` may write the marker.** Its id is `<feed id>#<hash>`, which no server answers. `IsFeedItem` requires the marker to equal the id's own base URL, and fetched or delivered documents have the `emissary:` namespace stripped.
- **An item is kept 400 days after the last fetch that listed it (`feedItemLifetime`), and keeps its first `published` date.** A feed cannot be asked for an old item again, and some feeds date every item anew on every fetch.
- **The interval is the longer of the feed's `ttl` and the response's `max-age`, or else the median time between items, kept between 30 minutes and 24 hours.** A feed that says nothing waits 24 hours. The sweep runs hourly, so a shorter interval waits for it.
- **A polled item or outbox activity published more than `NewsItemPollHorizon` (90 days) ago is cached but not added to the newsfeed (`IsPastPollHorizon`).** The daily `PurgeNewsFeed` removes rows older than 180 days, and without the horizon a purged row would come back unread on the next poll. An undated feed item is dated by its first caching (`feedItemPublished`), so it ages past the horizon too.
- **`Following.URL` stays as typed, and `ProfileURL` is the actor id.** Load a polled Following's actor through `ActorURL()`. A web page loads as its feed only when the feed names that page as its home.
- **Tests use an in-memory cache (`fakeFeedCache`), and three run the real layers (`feedReader_mongo_test.go`).** Nothing tests the consumer's branch.

## Follower, following, and rule counts

- **A change to a Follower, Following, or Rule calls `User.QueueRecount`, and only the `RecountUser` task writes the counts.** The task runs after the commit. A write outside the transaction conflicts with a User that the same transaction has written, so `User.Delete` never commits. A write inside it makes every follow of one User conflict, and `Following.Save` fetches the remote actor after it counts, so the User would stay locked for the whole fetch.
- **`User.Recount` claims the User before it counts (`queries.ClaimUserCounts`).** Two servers can recount one User at once, and the claim makes the older one count again. It must change the record, because MongoDB skips a write that changes nothing, and then nothing conflicts.
- **`RecountUser` releases its own signature before it reads.** Waiting recounts of one User merge by signature, but a running task keeps its row, so a follow committed meanwhile could not queue the next one.
- **Code that removes many of a User's records runs in a transaction,** where the spool merges their recounts into one task ([../tools/AGENTS.md](../tools/AGENTS.md)). Outside one, each record publishes its own. The setup console never starts its queue, which has no storage, so publishing the 33rd waiting task there blocks forever.

## Loading Followings

- **A new Following stays `LOADING` until its first poll ends.** `SetStatusPolling` sets the method and keeps the status. An earlier `SUCCESS` would bring back a blank folder with no spinner.
- **`Folder.loadingCount` is a recount, never an increment, stored with a one-field `$set` (`queries.FolderSetLoadingCount`).** A whole-record save would undo a rename made on another server.
- **Every status write goes through `saveStatus`,** which saves, notifies, and recounts when a load started or stopped. A writer that calls `collection(session).Save` leaves the count wrong. `Following.Save` recounts both Folders of a move, and `Delete` the one it leaves.
- **A failed recount is reported, not returned,** because returning it would roll back the status write. The next recount repairs it.
- **Inside a transaction, the recount waits for the commit, as a `RecountFolderLoading` task.** A write inside can conflict with another write to the same Folder and repeat the whole poll. A write outside waits on a Folder that the transaction has already written, until one times out. `TestFollowing_SaveStatus_InTransaction` covers both.
- **`FolderSetUnreadCount` writes inside the caller's transaction for the same reason.** Written outside, it waits on the Folder that `Folder.Delete` has just claimed.
- **`queueLoad` queues every load with one `CheckFollowingLoad` task, ten minutes later (Ben, 2026-12-27).** The load is named by its `lastPolled` (`loadStarted`), so `queries.ClaimStalledFollowing` lets one server restart it, and an old check restarts nothing. Every check also recounts its Folder.
- **The third stall in a row is a `FAILURE`.** `errorCount` counts the stalls. `SetStatusLoading` resets it, so a restart must never call that method.
- **Nothing else finds a stalled load, by decision (Ben, 2026-12-27).** A Following whose check was never stored stays `LOADING` until it is saved again.
- **`cancelLoad` deletes the queued connect, poll, and check tasks by signature, outside the transaction.** `queueLoad` cancels before it queues, because a second task with the same signature is refused. A check that restarts its load deletes its own row, so the next check can be stored.
