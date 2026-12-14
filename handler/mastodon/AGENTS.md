# Mastodon API handlers

Emissary's implementation of the Mastodon-compatible client API, wired into `echo` through `benpate/toot` (the API surface) and `benpate/toot-echo` (route registration and Bearer-scope enforcement). Each handler is a closure over `*server.Factory`.

## Authorization is per-handler, not automatic

**`toot-echo` only enforces the OAuth *scope* (e.g. `read:statuses`); it does NOT check whether the caller may touch the specific object.** Any valid token clears the scope gate, so every handler that loads a user-owned object must authorize the object itself. Skipping this is an IDOR — it was the original bug in `GetStatus_Source` and `PostStatus_Translate`. When adding a handler that loads a stream or message by ID or URL, add the authorization check before returning or mutating anything.

## Reads use `userCanStream`; writes use `userOwnsStream`. Do not mix them.

The two gates answer different questions and are deliberately separate ([utils.go](utils.go)):

- **Reads** (`view`, source) → `userCanStream(..., "view")`, which runs the template's `UserCan` visibility policy. Translate loads its post through `GetStatus`, so it gets the same check. A published post is world-readable; a restricted one follows its template/state access list. Author-only would wrongly hide public posts.
- **Writes** (edit, delete) → `userOwnsStream`, which is author-only (`stream.IsAuthor`) plus a `DomainOwner` escape hatch for moderation. This matches the Mastodon model (a status belongs to one account) and, critically, **ignores the template's access list** — routing writes through `UserCan("edit"/"delete")` could grant a non-author write access if a template shares that role with a group.

## `GetStatus` and `GetStatus_Context` are public, and an anonymous caller gets a narrower path

Mastodon serves a public status and its thread without a token, and CommonsHub reads both that way, so `benpate/toot` gives these two routes the `Public` scope: `toot-echo` never refuses the request, and a caller with no token reaches the handler with a zero `Authorization`.

- **An anonymous caller (`authorization.NotAuthenticated()`) is served only through `loadPublicStream`.** It takes a published local Stream named by its own hex ID. An encoded remote ID or a permalink would make this server fetch or look up what the caller names, so each answers Not Found. `GetStatus_Context` adds no remote ancestors for the same reason.
- **A refusal for an anonymous caller is Not Found, never Forbidden.** A missing, unpublished, or non-viewable Stream all answer alike, so its existence is not revealed (Mastodon's own wording: "does not exist or is private").
- **A zero `userID` must never reach a query.** `markReacted` and `markBookmarked` return at once for it, because a remote reactor's `Response` has a zero `userId` and would show an anonymous caller `favourited: true`.
- **The `statuses/:id/*` lists and every write keep their scopes.** Only `GetStatus` and `GetStatus_Context` are public.

## Never use `stream.IsMyself` as an author check.

**`model.Stream.IsMyself` ALWAYS returns `false`** — it means "is this object the user's own profile," which a Stream never is. Using it as an "am I the author?" gate rejects the real author too (this silently broke `PutStatus` and `DeleteStatus`). The author predicate is `stream.IsAuthor(userID)`, which also guards against a zero `authorID` matching a zero-author stream. See [status_authorization_test.go](status_authorization_test.go).

## List endpoints must filter visibility inside the query, not per-object.

A list handler can't call `userCanStream` on results it already fetched — by then the leak is the query itself. `Stream.QueryByUser` ([service/stream_mastodon.go](../../service/stream_mastodon.go)) is the choke point for Mastodon list reads: it takes the caller's `Authorization` and ANDs in `visibilityCriteria` (every caller gets `isOutbox = true`, so a draft never reaches a client, even its owner's; everyone but the owner and a domain owner also gets `defaultAllow ∈ caller's permissions`, failing closed). Any new list query must either go through it or apply the same predicate — filtering on `ownerId` alone is the IDOR that hit `GetAccount_Statuses`.

## `getStreamFromURL` resolves the domain from the *stream URL's* host — known gap.

[utils.go](utils.go) parses the caller-supplied URL and calls `ByHostname(parsedURL.Host)`, so the factory and permission service can belong to a different domain than the request. The per-handler authorization now gates content, so this is not an open confidentiality hole, but two things remain to revisit when returning to this API: a caller can still trigger a lookup against an arbitrary domain on the server, and `GetStatus` evaluates `UserCan` with a foreign domain's permission service against the caller's home-domain `Authorization` (the UserID is meaningless in that domain).

Used by `GetStatus`'s own URL-permalink fallback, which still takes the gap above, and so does `PostStatus_Translate`, which loads its post through `GetStatus`. `DeleteStatus`, `GetStatus_Source`, and `PutStatus` instead resolve the request's own domain from `t.Host` and load the Stream via `loadStreamByStatusID` (a hex status ID, falling back to a URL) -- `DeleteStatus` used to call `getStreamFromURL` directly, which parses the *status ID* as a URL to find the domain; a bare hex ID has no host, so every delete failed with 421 regardless of who owned the post. `PostStatus_Translate` once had the same bug, and now takes whichever path `GetStatus` takes for its ID.

## An app token is honored on one route only

A Mastodon app gets an app token from the `client_credentials` grant before anyone signs in. It names the client and no User (`Authorization.IsAppToken`), so `auth.UserID` is zero.

- **`requireApp` in [authorizer.go](authorizer.go) accepts an app token only on `GET /api/v1/apps/verify_credentials`, and answers 401 everywhere else.** Every other handler assumes a User, and `toot-echo` lets a bare `read` scope through every `read:*` route. On a `Public` route `toot-echo` discards the 401, so the caller is anonymous.
- **Adding a route to that check needs a handler that is correct for a zero `UserID`.** A zero `userID` must never reach a query.
- **A User's token carries no `ClientID`, so read the client through `tokenClientID`,** which falls back to the token's grant.
- **`verify_credentials` never returns `client_secret` (`verifiedApplication`).** A stolen token would otherwise yield the secret, which mints app tokens and redeems codes.

## Every implemented handler must use one of three authorization shapes

A full cross-handler pass confirmed the package holds to this; keep it that way when implementing stubs:

1. **Caller-scoped queries/loads** — the service call takes `auth.UserID` (or `auth.ClientID`) as a filter: followings, rules (blocks/mutes), folders/lists, news feed, responses, markers, profile edits.
2. **Stream gates** — `userCanStream` for reads, `userOwnsStream` for writes, per the sections above.
3. **Query-level visibility criteria** — list queries like `Stream.QueryByUser`, per the section above.

Creates must pin ownership from the token (`folder.UserID = auth.UserID`, `rule.UserID = auth.UserID`, `following.UserID = auth.UserID`) — never from a transaction field.

## A Mastodon-created Stream is world-readable, so `PostStatus` accepts only `public` and `direct`

`PostStatus` hard-codes the `outbox-message` template, whose `view` action is `anonymous` in **every** state. So it makes a Stream only for an empty or `public` visibility. A `direct` status goes to `postDirectStatus`, which addresses the people it mentions and makes no public Stream. Any other value (`unlisted`, `private`) is refused with a bad request, so a restricted post is never published to everyone.

Template `view` audit (2026-07-04): the restriction machinery itself is sound. `calcDefaultAllow` and `UserCan` both read the same state-aware `AccessList` (`roles` + `stateRoles[state]`, anonymous short-circuits), recomputed on every save. `stream-article-base` restricts unpublished articles to `author`/`editor` and opens `viewer` only when `published`; `stream-photograph`/`stream-collection` never grant `anonymous` unless shared. The gap is only that Mastodon posts never use any of it.

## Open follow-ups (not yet done)

- **`PostStatus` visibility mapping.** `unlisted` and `private` are refused today, per the section above; mapping them to restricted templates or roles is not built.
- **`UserCan` has no outbox check.** By-ID reads (`GetStatus`, source, translate) answer for any Stream the caller may view, in the outbox or not; only list queries filter on `isOutbox`. So a published article, which is on the site and never sent to followers, is left out of every list and still loads by ID, where `applyArticle` turns it into a link card.
- **`getStreamFromURL` hostname trust**, per the section above.
- **`GetAccount` ignores `user.IsPublic`.** Any token can resolve any local profile URL to public-field data (`User.Toot()` exposes no email). This matches Mastodon semantics, but revisit if Emissary ever promises non-discoverable profiles.
- **`PostStatus` refuses `ScheduledAt`.** A request that carries one is answered 422 before anything is saved, because nothing schedules a post. Feature gap, not a security issue.
