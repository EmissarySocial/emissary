# handler — Notes for AI Agents

The Mastodon API has its own [AGENTS.md](mastodon/AGENTS.md); shared ActivityPub collection rules are in [activitypub/doc.go](activitypub/doc.go).

## Authentication and transactions

- **Every route authenticates through a `WithXXX` wrapper in [wrappers.go](wrappers.go).** The global `steranko.Middleware` in [../server.go](../server.go) is commented out on purpose.
- **`getAuthorization` returns an anonymous authorization on any parse failure, without an error.** A handler that reads it must refuse explicitly. A handler that reads the caller takes a `*steranko.Context`, because a plain `echo.Context` reads as anonymous (BUG-006083).
- **`WithFactory` removes every OAuth access token from the request before building the session.** An access token parses as a full session (BUG-303). Cookies are removed by value, not by name, because `SignOut` re-mints a session from the `-backup` cookie. A wrapper that accepts access tokens sits on `WithAPIFactory` and makes its own refusals, as `WithOAuthUser` does.
- **An HTTP signature has three outcomes: none is anonymous, valid is that Actor, invalid is 401 for the whole request** (`resolveSignedActor`). Do not treat an invalid signature as anonymous.
- **`WithMerchantAccountJWT` and `PostIdentitySigninWithJWT` are the only paths where a link authenticates.**
- **`WithAuthorizedActorAndUser` is not wired to any route;** it is kept for a future secure-mode setting. A blocked actor gets the same 404 as a missing User, and MUTE or LABEL rules do not gate.
- **GET, HEAD, and QUERY run in a read-only session; every other method runs in `factory.WithTransaction`**, which attaches the post-commit task spool. A returned error rolls back the whole request, so a refusal that must keep a write answers the client itself (see `oauthTokenError`). `runInTransaction` answers a `build.InlineError` with a 200 after the rollback.

## Rendering and headers

- **Read a visitor's IP with `factory.ClientIP(request)`, never `ctx.RealIP()`.** Emissary sets no Echo `IPExtractor`, so `RealIP` returns the load balancer's address.
- **A handler that renders a Theme template passes a `build.Theme` (or a type embedding it) to `executeThemeTemplate`, not a map.** A map fails only at render time. Add a row to [themeTemplate_test.go](themeTemplate_test.go).
- **Pages that serve HTML and ActivityStreams from one URL set headers through `headers.SetAll` or `headers.SetVariant`** ([../tools/headers](../tools/headers/headers.go)), so HEAD matches GET ([headers_parity_test.go](headers_parity_test.go)).
- **A confirmation form posts every value its POST reads,** because intent pages and the OAuth consent page post to a fixed path without a query string. A new parameter needs a hidden input and a case in `checkConfirmationPage` ([intent_confirmation_test.go](intent_confirmation_test.go)) or `TestReportedBug_ConsentFormPostsPKCE`.

## URLs, redirects, and outbound fetches

- **`uri.IsSafeRedirectURL` gates every href built from a caller or remote value.** Remote actor URLs are untrusted.
- **Call `uri.IsValidRedirectURL` in its positive form (`if !uri.IsValidRedirectURL(…)`).** CodeQL recognizes the sanitizer by name, and the `Not…` spelling leaves the alert open.
- **`PostSignOut` sends `next` through `calcNextURL` with its query string,** so "Switch Account" returns to the same OAuth request.
- **Remote summaries and content pass through `convert.SanitizeHTML` before `InnerHTML`.**
- **Fetch through `factory.Camper()` or `factory.ActivityStream()`, not `digit.Lookup` or a bare remote client.** Those clients apply the Domain's private-IP policy and the HTTP cache. `uri.IsLocalURL` in [proxy.go](proxy.go) is a fast reject, not the SSRF guard.
- **Reading any property except `id` of a bare-URL hannibal Document fetches it.** A validator that only inspects what the client sent checks `IsString()` first, as `requireUndoActorMatches` does.
- **Read a visitor's address from `factory.ClientIP`, not `ctx.RealIP()`,** which returns the load balancer.
- **An anonymous `/.proxy` request is signed by the application actor, may load only an actor, and answers 403 for every failure.** Digital Dome counts only 403s, so each new failure path in `proxyForVisitor` sets `derp.WithForbidden()` itself. Without the actor-only check it is an open proxy.

## Attachments

- **`setAttachmentHeaders` serves inline only when `CanServeInline()` is true,** and otherwise forces a download. Do not let `http.ServeContent` choose the type, because it reads the request URL's extension. Pass it the same `filespec` given to `MediaServer.Serve`.
- **An attachment's filename comes from its record ID; the request chooses only format and size** (BUG-308). `attachmentToken` answers 404 for a parameter containing `/` or `%`, because `URL.Path` decodes `%2F` while Echo routes on the raw path.
- **An attachment whose category shares its name with a `privileged` role is for sale** (`Template.IsPrivilegedCategory`). `GetStreamAttachment` sends it only to a buyer, the author, an editor, or a domain owner, and marks it `Cache-Control: private`, because permission to view the page is not permission to download what it sells (BUG-006229). The Stream's ActivityPub document leaves it out.

## Sign-in, guests, and checkout

- **A guest link's GET only draws `guest-signin-confirm`; the POST decides again** (BUG-314). `decideGuestLink` is the whole decision. An add link fills only in that guest's own session, and a masquerade is refused.
- **A verify-email link's GET only draws `verify-email-link`; the POST decides again, for the link's own User signed in** (BUG-006186). `calcNextURL` lets sign-in return to that link and to no other `/signin` path.
- **Checkout does not sign anyone in from the email Stripe reports,** because Stripe does not verify it. `PostIdentitySigninWithJWT` is the only handler that sets a guest cookie, and `GetCheckout` locks `customerEmail` to a signed-in guest's address.
- **Checkout grants a Privilege only after Stripe reports the session paid, through one function that the return URL and the webhook share** (`stripe_fulfillCheckoutSession`). Only the call that returns `CheckoutStatusGranted` sends the signin link, so a replayed return URL or a retried event sends no mail (BUG-003345).
- **Every wrong registration secret counts against the client IP** (BUG-006150). `PostRegister` calls `Dome.Block` through `registrationRefused`, because it answers 200; `validateSignupCode` calls it too, because the Dome counts only returned errors and the field needs JSON; and `PostUpdateRegistration` returns a 403, which the Dome counts. The live check answers only on an invite-code site, so no other secret can be tested, and the form installs it with `checkOn:'change'`, since a check on every key would block people while they type.
- **`PostResetPassword` reveals an SMTP failure for an existing account on purpose,** so members are not stranded by a broken mail server.
- **The first owner account gets a default password only when the Domain `IsLocalhost()`** (`createOwner` in [../service/domain.go](../service/domain.go)).
- **The setup console's only protection is `mw.Localhost()` and `mw.CrossOriginProtection()`.** No setup route may serve more than its forms show (BUG-306). Fragment endpoints redirect non-htmx requests before touching the factory ([setup_fragments_test.go](setup_fragments_test.go)).
- **`GetHome` reads an unserved hostname's first label as a username on its parent Domain,** and answers 421 unless both the parent and the User exist, so a dropped Domain does not look like a missing account (BUG-142).

## ActivityPub

- **The inbox judges a delivery twice: the wire gate by sender identity, then `Rule.ReceivedDisposition` by sender and content once the object is loaded.** Someone else's Create, Update, or Announce that a MUTE or BLOCK matches is accepted and never stored or notified, and is still routed, so replies keep their thread and boosts their counts (`inbox_DropContent`). Only the identity check answers 401 (RULES.md D3). Likes, Undos, Deletes, and MLS are never dropped for their content.
- **Every inbox collection and SSE topic serves `emissary:labels`** (`CollectionIteratorWithLabels`, `LabeledJSON`). MLS from a blocked sender is stored on purpose, and the label is the only thing that tells a client to hide it.
- **The direct-message collection and its SSE topic serve rows with `isDirect`, not every row that is not public.** `inbox_CreateOrUpdate` returns early only for a direct message; a followers-only or limited post goes on to the newsfeed and threads, and its inline object is kept in the recipient's own cache copy (`ActivityStream.SaveForUser`) when `activitypub.CanCacheObject` allows it.
- **Every inbox receives through `activitypub.ReceiveRequest`, which runs the checks they share.** After the validator chain it binds the activity's id to its actor's origin, strips `emissary:` properties, revives the sender's host, requires an actor and a type, and runs the Stage-2 rule gate on the verified actor for the inbox owner (fail closed; a block answers the same 401 as a bad signature, except for `IsWireGateException` types and MLS). An inbox answers `Received.StatusCode` when it is set, and reads `Received.Disposition` instead of querying the rules again.
- **A Create or Update whose inline object names authors, none of them its actor, is accepted with 202 and dropped, in every inbox** (`activitypub.IsForgedAuthor`). An Announce legitimately delivers another author's post. Without it, a Stream would boost a post forged in another author's name, since `requireOwnObject` checks only the origin.
- **An inline object is cached only through `activitypub.CanCacheObject`: a post on its actor's origin whose first author is that actor.** Sharing an origin proves nothing between two accounts on one server, and an object with no author vouches for no one. The Stream inbox loads anything else from its own server (`cacheObject`).
- **An actor or a key is never cached from a delivery (`activitypub.IsIdentity`).** An actor's Update deletes the cached copy and fetches it again. The test reads every top-level property, not only the type, because `tools/ashash` answers a `#main-key` lookup from any of them. `IsForgedIdentity` applies it to a reaction, which is cached whole, and `requireOwnIdentity` to what a client app sends.
- **Collection pages drop any item with an empty `id`, and single-activity routes answer 404.** Paging reads the query results, not the rendered items, so an omitted item does not end the collection.
- **Outboxes read `service.Outbox2` only.** `PagingSummary` applies the reader's permissions to `totalItems`, `PagedCollection` returns a map so a zero `totalItems` survives, and a hidden activity answers 404.
- **`outbox_Wildcard` refuses an activity with no `to`, `cc`, `bto`, or `bcc`.** The check stays there, not in `Outbox2.PutUserActivity`, where a refusal would roll back the caller's own write.
- **`outbox_Update` routes an untyped `Update` by its object's id** to `Object.UpdateAddressed` when it names a local Object (BUG-59). A new typed `Update` route for a stored Object calls the same method.
- **An inbox handler does not return a third party's load error.** The rollback makes the sender retry for days, so `inbox_LikeOrAnnounce` queues `TaskReceiveReaction`; a local post still errors (`inbox_CanDeferObject`). `inbox_CreateOrUpdate` does the opposite for a bare-URL Create; change both together.
- **A `Delete` is judged before its signature: the chain in `ReceiveRequest` runs `RuleValidator`, `DeleteRelevance`, HTTP signatures, then `DeleteFallback`.** A Delete that names nothing stored here answers 202 without a key fetch, a signed one reaches the inbox, and an unsigned one that names something is queued unverified (DELETE-FLOOD §1.5). A new place that stores remote records needs a lookup in `DeleteRelevance` and a row in `TestDeleteCoverage`, or Deletes for it are dropped.
- **Every inbox queues a verified `Delete` itself, with `activitypub.ReceiveDelete`, not through a route.** It publishes `ReceiveActivityPub-DeleteAccount` (an actor deleting itself) or `ReceiveActivityPub-DeleteObject` ([../consumer/AGENTS.md](../consumer/AGENTS.md)) and answers 202. The domain and search inboxes call it before the router, which would fetch the deleted object. The user inbox calls it through `inbox_ReceiveDelete`, before the object loads: it stores the Delete with its object as written, so a direct message's Delete reaches its conversation, and leaves a Delete of an inline Like, Dislike, or Announce to `inboxUndoLike`. It does not call `NotifyFromActivity`; the queued task removes notifications once it has checked the signer (BUG-006279). Only `Undo/Follow` removes a single follower, and `undoFollow` compares the loaded Follow's actor with the signer (BUG-006021).
- **The stream inbox calls `ReceiveDelete` after its router, whose `DeleteAny` removes and re-announces the Stream's own boost.** The object task leaves Stream announces alone, so a later Delete at the stream inbox still finds the announce and re-announces.
- **A hannibal Document with no type reports `vocab.Unknown`, not `""`.** Test for the type you need.
- **The `@application` inbox uses `activitypub.ReceiveSigned`, because a relay signs posts by other actors.** The signature proves who delivered an activity, not who wrote it. When the signer is not the activity's actor, `queueRelayed` queues it only if `Relay.IsAccepted`. When it is, `Rule.IsActorBlocked` runs before the router. Every outcome answers 202, so blocks and followed relays are not revealed.
- **A typed `@application` route takes its type away from the `*/*` route, so what it does not handle goes to `queueRelayed`.** hannibal matches `Announce/*` before `*/*`, and a classic relay signs its own Announces; returning nil drops them (`TestReceiveAnnounce_FromRelay`).
- **An `Accept` or `Reject` changes a Relay only when `Relay.LoadByFollowActivityID` finds it and the verified sender matches.** The handlers pass `senderID`, not the body's `actor`.
- **Every MLS route and the inbound MLS path check `Domain.UserCanMLS`.** The admin's encrypted-messaging mode is enforced nowhere else, so a route without the check ignores it (BUG-004357). Inbound MLS for a barred User is accepted and not stored (`inbox_SuppressStorage`), so the sender cannot tell.
- **The `/@:userId/sse` alias stays unguarded.** It ignores `:userId`, and an ownership 404 would flood the error log from stale tabs.

## OAuth and IndieAuth

- **`loadAuthorizationCode` is the one check for PKCE, client secret, `redirect_uri`, and User,** and both redemption endpoints call it.
- **`PostOAuthRevoke` accepts a public client without a secret, but deletes a grant only when `IssuedRefreshSecret` accepts the token's secret,** because a refresh token's first segment is the grant ID, which every token of the grant carries.
- **An authorization code is `<grant ID>.<secret>`, and `loadAuthorizationCode` matches the secret (`MatchCode`) before any other check.** A second use of a matched code deletes the grant and answers 4xx, so the deletion commits (BUG-005889).
- **`model.OAuthUserTokenRequest.Validate` is not called by these handlers.**
- **Every authorization redirect adds `iss` from `factory.Host()`.** Build the fragment with `url.Values` after `String()`, so values are encoded once.
- **A refresh loads the grant's User, and a missing User revokes the grant (`requireGrantUser`).** The check runs before `RefreshGrant`, so a test of reuse detection stores a User for its grant.
- **`oauthTokenError` answers a 4xx as RFC 6749 JSON and lets the transaction commit,** so a revocation on refresh-token reuse survives. Its description is `derp.Message`, so wrap messages are client-visible and must not include a credential.
- **`RouteOAuthAuthorization` sends a body containing `code` or `grant_type` to redemption, and anything else to consent.**
- **`grant_type` is required, implicit requests must name a scope, and minting an implicit token spends its code.**
- **`client_credentials` issues an app token only to a client that registered through the Mastodon API (`OAuthClient.MastodonAPIClient`) and presents its secret.** The server sets that flag in `PostApplication`; a client cannot claim it. The token names the client and no User, has no grant record, carries `read` whatever the request names, and never expires; deleting the OAuthClient retires it. `grant_types_supported` leaves the grant out, because no other client can use it.
- **`model.ParseOAuthScopes` is the only scope parser.** Do not split a scope string by hand. A default goes in its fallback arguments, and only for a request: a token's own empty scope means no scopes, so `Authorization.Scopes` passes none.
- **"No. Cancel" posts `decision=deny`, and the server redirects with `error=access_denied`,** because html/template refuses links to custom app schemes.
- **The read-only wrapper branch calls `advertiseIndieAuth` on every GET, HEAD, and QUERY while the Domain has a primary user.** Its endpoints must match `oauthMetadata` (`TestIndieAuthLinks`).
- **The metadata document advertises only what the endpoints read** (`client_secret_post`, `none`, and scopes the consent page describes).

## Stripe

- **Every Stripe webhook event is signature-verified, whatever the connection's mode, and an empty signing secret refuses every event,** because anyone can sign with an empty secret (BUG-003347).
- **A webhook accepts a verified event in any Stripe API version and reads only `stripeapi.ParseEventObject` from it** (BUG-006268). The signup webhook reloads its subscription through stripe-go's client; its tests point `stripeBackends` at a fake Stripe.
- **`PostSignupWebhook` returns an error for any event it cannot apply,** so Stripe retries; reapplying is safe. Empty Group tokens are refused, because seeded Groups have one (BUG-006095).
