# tools — Notes for AI Agents

Leaf libraries; see [README.md](README.md) and the repo-wide [../AGENTS.md](../AGENTS.md). This file covers every subpackage; do not add AGENTS.md files inside them.

## Every package

- **Dependencies point outward.** Tools packages do not import `service`, `build`, or `handler`, and only `convert` and `dataset` import `model`. A helper that needs a service or database session belongs in `service/`.
- **A `.gox` file is parked code** kept out of the build ([ascache/consumer.gox](ascache/consumer.gox)). Do not rename, delete, or fix it.
- **`asstrict`, `ascontextmaker`, and `jsontemplate` have no importers.** Do not assume they run, and do not wire them in or delete them as a drive-by.
- **An `asstrict` type that holds a `Slice` implements `deep.Cloner`, and its `Clone` goes through `deep.Clone`** (`Actor`, `ActorSummary`, `Object`, `Slice`). `deep` refuses a struct that holds a slice, so a new field of that kind needs a `CloneWith(field, counter.Next())` line in its `DeepClone` (BUG-005898).

## The as* client stack

- **`ActivityStream.Client` in [service/activityStream.go](../service/activityStream.go) builds the stack fresh on every call.** Outermost first: ashash → asrules → carpool → ascache → ascacherules → asattribution → assanitizer → tagspub → bridgyfed → webfinger → tombstone → webpage → activitypub. Per-viewer asrules stays above the cache, and the cache stores only what the layers below it rewrote and sanitized. asnormalizer is out of the stack during the BUG-006029 experiment.
- **Shared state comes from the server factory**, because layers are rebuilt per call: the Carpool is one per process (`ServerFactory.Carpool()`), and it merges Loads within one server only. Test a change to `ascache.Client.save` with concurrent writers on a real replica set (`ascache/client_save_mongo_test.go`).
- **A wrapper that loads another URL must spread the options: `innerClient.Load(otherURL, options...)`.** Without `...` it compiles and silently drops options such as `ascache.WithWriteOnly()`. Variadic filters such as `remote.Options` and `NewLoadConfig` have the same trap.
- **A budget must not span an outbound fetch.** The fetch ignores the caller's context, so ascache gives each phase its own budget (`WithDatabaseTimeout`, `WithFetchTimeout`); otherwise the cache write after a slow fetch fails and the host is refetched forever.
- **A document that names recipients and not the public is stored in `Document` with an `actorId`, once for each local actor that fetched it** (`ascache/client-private.go`). Every query on `Document` includes `ascache.VisibleTo(actorID)`, which matches rows with a zero `actorId` and the actor's own; a query that names no actor passes the zero ID and reads only what is stored for everyone. `service.ActivityStream`'s `QueryByContext`, `QueryReplies`, `QueryLikesBeforeDate`, and `Range` take the User's ID for this. A query without it shows one User's private documents to another. Every row has an `actorId`, and zero means stored for everyone; a row without the field matches no query, so a writer that forgets it loses the row instead of publishing it. A client with no actor stores no private copy, and a non-public row with a zero `actorId` is older than this rule and is not served. Likes, Dislikes, and Announces stay shared, because their counts are queried there.
- **`WithIgnoreHeaders` stays.** The cache stores activities with `max-age=0` so that reactions can be counted, and obeying headers would refuse them.
- **A context passed as a `remote.Option` is built inside `Load`, not stored on a client**, where it would expire after startup and fail every later fetch.
- **`FromCache` means no request was made; `SeenBefore` means a request replaced a cached copy.** A new stamp must join `stripCacheHeaders` so a remote cannot set it.
- **Forced reloads (`WithWriteOnly`) have a one-minute cooldown (`defaultMinAge`)** because a remote peer can provoke them.
- **`actorMaxAge` in ascacherules is a security bound**: it is how long a revoked key is still accepted.
- **ashash resolves a fragment only to an object**, not to a string equal to the URL, which is a reference.

## A host speaks only for its own ids (BUG-223)

- **Several layers enforce it, and each sees something the others cannot; do not relax one because another covers it.** sherlock's `activitypub.Client` checks the final URL after redirects; `ascache.save` skips the write when the lookup key is off the document id's host (`uri.NotSameHost`), so a cross-host handle does not become an alias; asattribution refuses a post whose first author is on another host; the inbox binds activities to their sender ([service/AGENTS.md](../service/AGENTS.md)).
- **Refuse with `Forbidden`, not `NotFound`.** A `NotFound` on a forced reload deletes the cached key being loaded.
- **Compare hosts, not origins**, so older `http:` ids still match.
- **A cross-host lookup is uncached by design.** Do not restore aliasing to speed up vanity-domain or Bridgy Fed handles.

## asnormalizer and assanitizer

- **Every load the normalizer starts uses the client `Normalize` is handed, built with `WithHistory`.** A URL already in the history returns a `{"id": url}` stub, which stops cycles without a depth limit. Keep the stub an object, because a getter on a bare string loads it.
- **The stub is marked `NoStore`, and `ascache.save` refuses it.** `NoStore` is internal policy, not read from a document. Do not refuse a document for its shape, which a remote controls.
- **The normalizer does not move a document to another host.** A wrapper whose object is on another host becomes a reference; `requireVouched` refuses the rest.
- **The inbox handlers call `assanitizer.Strip` directly**, because POSTed activities bypass the client stack.
- **`hannibal.StripBlindRecipients` is the one way to remove `bto` and `bcc`.** On its error, do not fall back to the original activity, which would disclose the recipients.

## Other packages

- **postcommit's `spool.Reset()` at the top of the `WithTransaction` callback is required.** The driver may retry the callback, and only the winning attempt's tasks may publish.
- **postcommit keeps the first task with each signature and drops the rest,** as the queue does with a waiting task. So a service may publish the same signed task for every record it changes. Two tasks whose arguments must both run need different signatures.
- **markdown is the single converter and sanitization policy for served HTML** ([markdown/README.md](markdown/README.md)). The `markdown` entry in [templates/functions.go](templates/functions.go) replaces rosetta's unsanitized helper. [convert/sanitize.go](convert/sanitize.go) is a separate, plainer policy for inbound feeds.
- **A new inline `style` property in markdown's policy must not accept a URL or move or size content.** The policy also cleans federated articles, where `url()` tracks readers and `position` can overlay a fake page.
- **customcss's rules are in [customcss/README.md](customcss/README.md); the escaped `url(`, trailing-backslash, and NUL-byte refusals look removable and are not.** A refusal shows only through `set-data`, because `edit` keeps the old value ([build/AGENTS.md](../build/AGENTS.md)).
- **editorjs-blocks writes list items and quotes unescaped**, safe only because `service.Content.Format` sanitizes afterward. `InnerHTML` and `InnerText` write the closing tag, so content followed by children goes between `EndBracket()` and `Close()`.
- **templatemap executes `text/template` with no escaping**; use it only for designer-authored templates.
- **emojikey displays EmojiKeys and does not compute them** ([emojikey/README.md](emojikey/README.md)).
- **camper's outbound fetches are SSRF surface.** A new call must use `Camper.requestOptions` so `WithAllowPrivateIPs`, the size limit, and the shared deadline all apply. Its known-software templates change together with `Intents.knownSoftware` in `EmissarySocial/camperjs`.
- **cimd treats a 5xx or no answer as a refusal, not a fallback**, because a client record is written once. Compare `client_id` values in `ParseClientID` form.
- **stripeapi calls Stripe through `benpate/remote`, using `stripe-go` only for its structs.** `AccountCreate`'s and `AccountCreateV2`'s idempotency keys must name the local record.
- **A new stripeapi call passes an `errorBody` to `.Error()` and fails through `wrapError`, as the account calls do.** Without it the log keeps only "400 Bad Request", not Stripe's reason, and `IsAccountsV2Blocked` cannot see the code (BUG-006258). The checkout, customer, price, and subscription calls do not yet.
- **An Accounts v2 call sends `APIVersionV2()`, not `APIVersion()`, and decodes into its own struct, not stripe-go's.** stripe-go v78's version predates Accounts v2, and v2 objects differ from v1's (for example, `created` is a string).
- **Every hand-built Stripe v1 call sends `stripeapi.APIVersion()`, inside or outside the package.** Without it Stripe answers in the account's default version, whose requests and responses differ from stripe-go's structs (BUG-006266).
- **A Stripe webhook event is verified with `stripeapi.ConstructEvent` and read with `stripeapi.ParseEventObject`.** An endpoint's API version is fixed when it is created, so events arrive in any version; read anything beyond the shared fields from the Stripe API, not the event (BUG-006268).
- **honeypot's `Validate` restores the request body** so later form binding still reads it.
- **A test of `HTTPCache.Set` or `Get` runs the embedded `Adapter`, not httpcache's code.**
- **datetime persists through `bson.ValueMarshaler`, which Go satisfies structurally.** If `MarshalBSONValue`'s signature drifts, stored dates silently become subdocuments; `datetime_test.go` pins the bytes.
- **indexer compares a collation only on the keys the model sets** (`narrowCollation`), so a changed index needs a new name ([queries/AGENTS.md](../queries/AGENTS.md)).
- **ashash reads a stored fragment only when the caller's predicate accepts it.** `WithStoredFragments(accept, options...)` makes `Load` try the full fragment id first, with the given options, and return that document only if `accept` says yes. Emissary passes `service.IsFeedItem` and `ascache.WithCacheOnly()`, so a feed item stored under `<feed>#<hash>` is read from the cache with no request. The predicate is the security boundary: an inbox handler saves what a remote actor sent under an id of the sender's choosing, so an unguarded lookup would let `victim#main-key` be planted and read back as the victim's key. Do not make the lookup general. `TestClient_StoredFragment_*` and `TestFeedReader_FullStack_UnmarkedFragmentIsNotServed` pin it.
- **`ascache.WithCacheOnly()` answers from the cache alone:** the stored copy, expired or not, or a NotFound. It makes no request, starts no revalidation, and skips the failure memo. An expired copy comes back unmarked, so a caller that needs freshness must check it another way, as `FeedReader` does with its own due date.
- **An ascache load has one `CacheMode`, and the last mode option wins.** `WithReadWrite`, `WithReadOnly`, `WithWriteOnly`, and `WithCacheOnly` are shortcuts for `WithCacheMode`. A mode in a later option overrides an earlier one, so ashash adds its stored-fragment options after the caller's, and a caller's WRITE-ONLY cannot turn the CACHE-ONLY lookup into a fetch (`TestClient_StoredFragment_LookupOptionsAreSpread`). An unknown mode changes nothing. Each predicate in `loadOption.go` lists the modes it allows, so a new mode is allowed nothing until it is added to each one.

## dataset

- **An icon `Value` is stored in Domain records, so removing one is a migration** (`legacyIconValues`).
- **`Icon` is the resolved glyph and may differ from `Value`** (`email` draws `envelope`), so a widget that writes `bi-<value>` draws a blank.
- **Outline icons only: no brand marks, badged twins, document types, or two Values that draw one glyph.** `icons_test.go` enforces each.
- **Groups stay contiguous and in `groupOrder`**, because `groupie` draws a header per run.
- **`Icons()`, `NavigationIcons()`, and `Relays()` return `slices.Clone` of a `sync.OnceValue`**, because callers sort lookup codes in place.
- **`NavigationIcons()` lists only icons whose `-fill` name draws the same glyph filled**, except `globe` (`sameWhenSelected`).
- **Every domain syncs its relays to `Relays()` at startup.** Each row is set `OFF`, because an unset state reads as on.
- **`OAuthScopes()` order is the consent page's order**, and each `Icon` must draw under both benpate/icon and `service/icons.go`.

## derp-mongo

See [derp-mongo/README.md](derp-mongo/README.md).

- **`normalizeMessage` is single-pass on purpose.** A second pass matches text the first exposed, and word-safe placeholders do not fix it.
- **The status values are duplicated in benpate/derp-triage and agree only by spelling.** Renaming one, or a BSON field of `Record`, breaks that program.
