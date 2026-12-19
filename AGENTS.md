# Emissary — Notes for AI Agents

[README.md](README.md) describes Emissary, and [build/README.md](build/README.md) its templates and pipelines. Package rules are in the nearest `AGENTS.md` (build, config, consumer, handler, handler/mastodon, middleware, model, queries, realtime, server, service, service/content, tests, tools, _embed/templates); this file contains only rules that span packages. Runtime errors go to MongoDB through [tools/derp-mongo](tools/derp-mongo/README.md) and are triaged by [benpate/derp-triage](https://github.com/benpate/derp-triage), which does not depend on this module.

## Several servers run at once

- **Production runs several servers behind a load balancer, sharing the common and Domain databases.** Any request can land on any server.
- **In-memory state coordinates one process only.** A mutex, `singleflight`, cache, rate counter, or timer cannot stop two servers from doing the same work or writing the same record.
- **Only the database arbitrates between servers.** Use a unique index, an atomic update or upsert, or a lease document, and test with two writers that share only the database; read-then-write and delete-then-insert race.
- **A restart or config reload reaches one server.** The others keep their stale templates, caches, and settings.

## Values held in memory

- **A cache copies on the way in and never changes a value it has published.** `Domain.publish` stores a copy (`stamped`), so the caller's later edits stay its own, and a Vault is published only as `Sealed()`.
- **A value read from a cache (`Domain.Cached()`, `Query`, `List`, `Get`) is shared and read-only.** Go cannot enforce this. A write into a map reached through it changes every request, and two at once crash the process (BUG-005928).
- **A method that hands out a value for editing returns a copy the caller owns,** deep enough for whatever the caller writes (`Connection.Load` returns `Connection.Copy`). A `WritableDomain` is always loaded from the database, never from the cache.
- **Do not copy on every read.** A deep Domain copy costs about 58 allocations and 10 KB, and templates read the cache many times per page.

## Where code goes

- **New behavior is a service method; a new pipeline step is the last resort.** Add a step only when the Template author must control where it runs, its arguments, or a GET form. A step's `do:` name is public to external templates, and removing one breaks them with "Unrecognized step type".
- **Append upgrade slots; do not change one.** The index in [queries/upgrade.go](queries/upgrade.go) is the `databaseVersion` stored on each Domain, so a changed slot is skipped everywhere it already ran. Correct a bad migration in the next slot.
- **Enqueue with `postcommit.Publish`, not `queue.Publish`, inside `postcommit.WithTransaction`.** A task published inside a transaction can run before the commit; [tools/postcommit](tools/postcommit/postcommit.go) publishes after commit, drops on rollback, and publishes immediately outside a transaction.
- **`Response.SetResponse` ([service/response_.go](service/response_.go)) is the only writer of `model.Response`.** Another writer desyncs the counters and bypasses the unique index.
- **`content.HTML` is the only body a remote reader sees.** ActivityPub ([service/stream_activitypub.go](service/stream_activitypub.go)), `Stream.Toot`, and `SummaryOrContent` read it, not the Template's HTML, so text kept in `data.*` publishes blank. A `set-data` on `content.raw` skips `service.Content.New`, so it is not converted, sanitized, or published.

## Mailchimp webhook ([handler/mailchimp.go](handler/mailchimp.go))

- **The webhook registers the `user` and `admin` sources, not `api`.** `api` echoes every member Emissary writes back at its own handler.
- **An inbound unsubscribe and `Follower.DeleteByUserID` delete through `Follower.DeleteWithoutSync`; `Follower.Delete` syncs.** Otherwise Mailchimp's unsubscribe is pushed back, and deleting a User unsubscribes all their followers irreversibly. Suppression is per path: an inbound subscribe goes through `Follower.Save`, whose echo is harmless.
- **The route is public and authorized only by a per-connection secret.** Bound the body with `io.LimitReader`, answer every authorization outcome identically (ObjectIDs are guessable), and scope `Follower.LoadByEmailAddress` to the connection's owner.

## Errors and queue tasks name records by ID

- **An error attaches the identifier that finds a record (hostname, DomainID, ClientID, ProviderID, `_id`).** It does not attach the record, a credentialed request, a folder map, a URL that can embed a token, or a bare token. derp-mongo stores errors verbatim as BSON, which ignores `json:"-"`; models with secrets include `config.Domain`, `EncryptionKey`, `OAuthClient`, `Connection`, `Vault`, `Following`, `Identity`, `Import`, `JWTKey`, `Privilege`, `PushSubscription`, and `User` (BUG-191).
- **Secrets also leak below the call site.** data-mongo attaches a failed read's criteria, so a lookup by secret, token, or email stores it; `*url.Error` quotes its URL, so pass it through `redact.URLError`; an SMTP reply and go-simple-mail's parse errors quote the address, so pass them through `redact.Email` (BUG-006096); rosetta `schema` field-level errors echo the failing field. Test with [tools/secretcheck](tools/secretcheck/doc.go).
- **A queue task contains IDs, not email addresses, names, or tokens.** turbine stores arguments while a task waits and copies permanent failures into `QueueErrors`, which is not purged (BUG-372). `MailingListRemoveMember` is the one exception, because its Follower is soft-deleted first.
- **`errorHandler` reports a request's path and query parameter names, not their values** ([server.go](server.go), `reportedURL`). Name a credential path parameter `jwt` or `token` or add it to `isCredentialParam`; better, put the credential in a query value, as `/@guest/signin/jwt?token=` does.

## Tests and dependencies

- **Local MongoDB connect strings need `?directConnection=true`.** Without it the client dials the replica set's advertised name and hangs until timeout.
- **A test calls `mongotest.Require` or `mongotest.RequireReplicaSet` before `mongo.Connect`** ([tools/mongotest](tools/mongotest/README.md)). CI has no MongoDB, and each private probe waits five seconds; do not write your own.
- **A test of code that a POST or a queue task runs calls it inside `factory.WithTransaction`, with the common database on its own client.** Production runs it that way, and a plain session hides every query the common database's client would refuse.
- **A test URL that must pass `uri.IsValidURL` or `ValidateHostname` uses a real TLD.** `.example` is not on the IANA list, so it tests the refusal path.
- **Every `AGENTS.md` has a sibling `CLAUDE.md` containing only `@AGENTS.md`.** Claude Code loads only `CLAUDE.md`. Use a real file, not a symlink, and write rules, not history.
- **Fix a defect in the `benpate/*` or `EmissarySocial/*` library that owns it, through a local `replace`.** Put the `replace` at the top of `go.mod`, under the `go` line; `go mod edit -replace` appends it at the bottom.
- **Do not run `go mod tidy` while a local `replace` is in `go.mod`.** It rewrites `go.sum` and the requires against local trees; drop the replaces first, and do not keep its rewrite silently.
- **Run module queries (`go list -m all`, `go mod graph`) without `-mod=mod`**, which lets them rewrite `go.sum`.
- **Code that needs a local `replace` is not finished until the library is tagged, the pin bumped, and the replace dropped.** It builds only where the replace exists, and the replace is not in the diff (BUG-168).
- **A library tag that changes behavior lands on the same branch as the Emissary commit that adapts to it.** Read what changed since the pinned tag before bumping (BUG-325).
- **Run `go build ./... && go vet ./...` on a merge result.** A clean merge can duplicate a declaration or call a method the other side renamed (BUG-168, BUG-187).

## Federated data

- **A repair to anything served over ActivityPub also needs a cache purge.** Emissary reads its own output through `tools/ascache`, whose `Document` rows in the common database live seven days without revalidation; purge by the defect's shape, not a list of IDs.
- **Walk a hannibal `Document` list with `Range()`, not `Next()`.** `Next()` reads the ActivityStreams `next` property and fetches bare URLs; use it only for collection pages, with a page cap such as `collections.RangePages` (BUG-006028).
- **Read a hannibal `Document` through `ID()`, `PublicKeyPEM()`, and `Get(name)`, not `Map()[name]` or `Value()`.** A map lookup misses `@id`, string references, and lists. Check `IsMap()` where a load must not happen; hannibal's `AGENTS.md` has the full rule.

## Redirects to other websites

`tools/customcss` lets a stylesheet load any file on this site, `calcNextURL` allows any `next` on this origin, and an OAuth client without metadata may redirect anywhere on its origin. A GET that redirects where the caller chooses turns each of these into "anywhere". Four routes redirect off-site, deliberately: `GET /.intents/:intent` (to a URL the visitor's home server publishes), a moved User or Stream (`MovedTo`), `GetHome` (a personalized hostname to its parent), and `GET /register` under WebHook signup (to the owner's saved `signup_url`, BUG-006164). `/register` predates the dot-prefix rule below. The list is closed:

- **Add a fifth only with Ben's say-so, and list it here.**
- **Put it under a dot-prefixed path**, which customcss refuses unless it is in `fileRoutes`.
- **Do not take the destination from the request** (a query, form value, or header), whatever validates it (BUG-169).
- **A new dot-prefixed route that serves files needs a `fileRoutes` entry**, or stylesheets cannot load it.

## Templates

- **Confirm which Template copy is served before debugging Go code.** Git and disk copies are cached and may need a restart.
- **Template locations load in order and are keyed by `templateId`, so a later one replaces an earlier one with the same ID.** When local differs from production, check the `templates` list in `config.json`.
- **Disk templates are watched only with the `hotReloadTemplates` server setting, off by default.** A directory created after startup is not watched (`Filesystem.watchOS` enumerates once), though it reloads when a watched one changes; restart after adding one.
- **The funcMap's `and` and `or` take only bools** (`rosetta/funcmap.All()`). `{{if or .Name .Label}}` fails at render, not parse; use `if`, `with`, `not`, nesting, or `{{if or (ne "" .Name) (ne "" .Label)}}`.
- **A funcmap helper returning `template.HTML`, `CSS`, or `HTMLAttr` is a trust boundary** ([tools/templates/functions.go](tools/templates/functions.go)). `markdown` sanitizes and `highlight` escapes both arguments; a new helper sanitizes inside itself. Place a User's stylesheet with `customCSS`, not rosetta's `css`, which passes `</style><script>` through.
- **An inline `<script type="text/hyperscript">` query literal cannot start with a class.** The minifier turns `<.x/>` into `&lt;.x/>`, which silently undefines every `def` and handler in the block; start with an element name or attribute (`<input[name='x']/>`). `._hs` files and `script=` attributes are unaffected.
- **Off-site navigation is decided in [build/navigation.go](build/navigation.go).** `redirect-to` means the content lives elsewhere and `forward-to` that the visitor goes elsewhere; a Template does not branch on `.IsPartialRequest`, and an unhandled case is fixed in the helper.
- **A `send-email` recipient resolves from the Stream (``{{.Data `emailAddress`}}``), not the request.** Anything else in `To:` makes an open relay, and only this rule prevents it; `ReplyEmail` is a hint, not a destination. [StepSendEmail](build/step_SendEmail.go) halts on failure and `DomainEmail.Send` fails on unconfigured SMTP, since a web-form message exists only in flight.
- **`.card` sets `container-type: inline-size`, so it collapses inside a shrink-to-fit box** (float, inline-block, content-sized flex or grid item). `max-content` does not help; set `container-type: normal` on that card, and keep it on `.card` for the `@container` queries in `05-*.css`.
- **Styling through an element selector (`nav a`) is lost when markup moves out of that element.** No stylesheet selects `.nav-item`.
- **An htmx listener on a form hears every request inside it, so check `event.target`.** `detail.successful` is undefined on a transport failure, so test `successful is not true`; a validation failure answers 200 (`WrapInlineError`) and shows only as `detail.target` resolving to `#htmx-response-message`.

## Allocation baselines

**Compare [tools/allocbench](tools/allocbench/) runs by `allocs/op` and `B/op`, not `ns/op`**, which varies up to 2.4x between runs. Run `go test -run='^$' -bench=. -benchmem -count=5 ./tools/allocbench/`. Baseline on go1.27.1, darwin/arm64:

| Benchmark | allocs/op | B/op |
|---|---|---|
| ReturnPointer | 1 | 24 |
| ReturnValue | 0 | 0 |
| AppendNoPrealloc | 12 | 25208 |
| AppendPrealloc | 0 | 0 |
| BoxSmallInt | 0 | 0 |
| BoxLargeInt | 1 | 8 |
| FixedConcat | 2 | 29 |
| FixedBuilder | 4 | 64 |
| FixedSprintf | 3 | 48 |
| LoopConcat | 8 | 248 |
| LoopBuilder | 4 | 120 |
| LoopBuilderGrow | 1 | 64 |
