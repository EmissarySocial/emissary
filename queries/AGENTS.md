# queries — Notes for AI Agents

Custom MongoDB queries that don't fit the [service](../service/AGENTS.md) layer's standard CRUD; see [README.md](README.md). [upgrades](upgrades/) holds the per-version migrations, and [sync](sync/) the index definitions plus the reconcile passes that make them buildable. Repo-wide rules, including the upgrade-slot rule, are in [../AGENTS.md](../AGENTS.md).

## Every change stream runs inside `changeWatcher`, which reopens it until canceled

When the server closes a change stream (an `invalidate`, from a dropped or renamed collection), `Next()` returns false with no error and the driver never reopens it, so a bare `for cs.Next(ctx)` loop dies silently and that server misses every later change until it restarts. [watch.go](watch.go) reopens with backoff, resumes with `SetStartAfter` (the only resume option that survives an `invalidate`), drops a token the server refuses, and runs `onOpen` on every open to catch up on missed events. Every new watcher must use it.

The loop ends only when its context is canceled, or at once on a standalone server, which cannot open a change stream. So whoever owns the context owns the watchers: a domain factory starts them on its refresh context, and `service.Factory.Close` cancels it (`server.removeDomain` calls it). A factory dropped without `Close` keeps its watchers running against a domain nobody serves.

## The realtime watchers see inserts and replacements, never `$set`

`WatchStreams`, `WatchUsers`, and `WatchImports` open without `UpdateLookup`, so a `$set` update carries no document and sends no browser nudge; only whole-document saves do. `WatchDomain` uses `UpdateLookup`, because the upgrade runner and some slots write the Domain record with `$set` and never touch the cache, so the watcher is the only thing that brings every server's cache up to date. A stale cache cannot reset the stored version today: every whole-document save starts from a `Domain.Load` (see [../service/AGENTS.md](../service/AGENTS.md)), and `UpgradeMongoDB` reads its starting version just after `Start` loads the record. [BOOT-MIGRATIONS](../../emissary-specs/projects/BOOT-MIGRATIONS.md) §2 records the reset that happened before both held.

## The Domain record's `_id` is the zero ObjectID

The Domain is a singleton stored with `_id: ObjectId("000000000000000000000000")`: no constructor mints `DomainID`, and `UpgradeMongoDB` filters on `primitive.NilObjectID`. Never copy the realtime watchers' "skip zero IDs" guard into `WatchDomain`, or it publishes nothing.

## Upgrade slots are append-only, and every new migration must be idempotent

In [upgrade.go](upgrade.go) the slice index is the stored `databaseVersion` (slot 0 is nil); [../AGENTS.md](../AGENTS.md) has the never-reuse rule. A retired migration becomes a no-op stub in place, never deleted or renumbered: v001–v019 since 2026-07-22, and v020–v030 since 2026-12-03 (Ben), with their original code and tests left commented out in the files. A database below version 30 therefore skips those migrations without a warning. Slot numbers were reused on dev branches in the past, so version tracking is an optimization, not the safety mechanism: make every migration idempotent (plan then write, delete only true duplicates, backfill only nulls) so a later slot can re-run it on a database whose version lies. `reconcileRules`, written for v027 and re-run by v028, is the pattern; both are retired, and the code is commented out in [upgrades/v027.go](upgrades/v027.go).

## A new database starts at the current version, and runs no slot

`CurrentDatabaseVersion()` in [upgrade.go](upgrade.go) is the index of the last entry in `upgradeFns`, so appending a slot is the only step that moves it. `service.Domain.bootstrap` stamps that number on the Domain record it creates (Ben, 2026-12-03). Until then a new database started at 0 and ran every slot against the records bootstrap had just written, and slot 26 replaced the published half of the owner's sealed key, so no other server accepted a new site's signatures (BUG-006100).

- **A slot never supplies a default for new records.** New databases never run it. A default goes in the model's constructor, as `mlsMode` did when slot 24 was retired.
- **The stamp is never in `model.NewDomain`.** Every `Load` decodes into a constructor value, and a decode leaves alone a field the stored document lacks, so a record with no `databaseVersion` would read as current and skip every slot.

## Uncommitted is not unrun

A slot runs the first time any server boots with it, including a dev server running whatever is on disk in a worktree. Slot 37 was edited in place on 2026-10-11 while uncommitted, but local dev databases had already recorded it, so a slot 38 had to repair both versions. Once a slot exists on disk, treat it as run and correct it in the next slot. Folding a correction back is possible only before release, and only by also resetting `databaseVersion` on every local database that ran the later slot, as when slot 38 was merged into 37.

## Slot 38 is empty for good

Dev branches gave slot 38 to several migrations and released none of them: the slot later folded into 37, I18N's languages on `dev-Eugene`, and, in their plans, RELAYS and BUG-304. On 2026-11-22 four local databases had recorded version 38, and only one held I18N's data. A slot a database has recorded never runs there again, so any migration placed at 38 would be skipped on those databases. [upgrades/v038.go](upgrades/v038.go) is therefore an empty stub (Ben, 2026-11-22). I18N's migration was then planned for slot 40 and BUG-304's repair for the slot after it, but slot 40 went to the syndication upgrade below (Ben, 2026-11-25), so each of those takes the next free slot when its branch merges. A local database that ran `dev-Eugene`'s slot 40 has recorded version 40 and skips the syndication upgrade; its Streams still load, and are converted as they are saved. Never give slot 38 a body. `TestUpgradeMongoDB_CopiesTheLegacyOutbox` upgrades a database from 37 and from 38, and fails if the copy moves into slot 38.

## Version40 turns a Stream's syndication document into a plain array

`Stream.Syndication` was rosetta's `delta.Slice`, which the driver stored as `{values: [...]}`. It is now `benpate/delta`'s `Slice`, which stores a plain array and still reads the old document. [upgrades/v040.go](upgrades/v040.go) converts every stored record, in both `Stream` and `StreamDraft`, with one pipeline `UpdateMany` per collection, so no record passes through Go and the upgrade does not depend on the model. The plan is `emissary-specs/projects/DELTA-CONSOLIDATION.md`.

- **The filter is `{syndication: {$type: "object"}}`, and that is what makes a second run safe.** `$type` also matches an array that holds the type, so this is correct only because the list holds strings. Do not reuse the filter for a list of documents.
- **A query on the list names `syndication`, never `syndication.values`.** The bandwagon templates `bandwagon-search-tracks` and `bandwagon-search-albums` filter on it, and changed with this upgrade. A record the upgrade has not reached yet is missing from those searches until it has.
- **The upgrade does not make the legacy decoder removable by itself.** Upgrades run in the background after the Domain starts serving, so a Stream can be read before its record is converted.

## Version41 flags the Streams that followers hold, from the outbox rows

[upgrades/v041.go](upgrades/v041.go) moves existing Streams to the `isOutbox` flag (emissary-specs PUBLICATION §1.17). It plans first, logs one line per Template and State, and then writes. `PlanVersion41` is exported and writes nothing, so it is the dry run; no command calls it yet.

- **The flag comes from the outbox rows, never from the State's name.** A Stream is held when its author's outbox has a live `Create` or `Update` whose `objectId` is the Stream's URL. A `Delete` does not count, because unpublishing stores one under the same object. The upgrade cannot read Templates, so it cannot say which States carry the flag.
- **A held Stream gets `isOutbox: true` and the fingerprint `PENDING` together, and only while its fingerprint is empty.** That is what makes a second run safe: a fingerprint the outbox task or the fill task wrote is never replaced. A deleted Stream gets neither.
- **It reads `OutboxItem`, `Outbox2`, and `Outbox`.** Slot 39 copies the legacy rows first, but the index sync that empties `Outbox2` runs after the upgrades on the same boot.
- **Moves are written by Template ID,** in `version41Moves`. An unsent `bandwagon-song` leaves `published` for `default` only when its album is not in `published`, so a song whose row was lost stays visible beneath an album that visitors can see.
- **Every other Stream stores `isOutbox: false`,** the end-of-time `publishDate` becomes `0` and `unpublishDate` is removed in `Stream` and `StreamDraft`, which stores the same record, and the `Webhook` collection is dropped.
- **The fill task can run before this slot does.** `ScheduleStartup` queues `Stream-FillFingerprints` while the upgrade runs in the background, so on the boot that runs this slot the placeholders may wait for the next start. The outbox task reads a placeholder as an older copy, so a Stream saved meanwhile sends one Update.
- **A Stream that changes State between the boot and this slot can be flagged wrongly.** One unpublished in that window sends no Delete, keeps its rows, and is then flagged as held. The window is the few seconds the earlier slots take.

## Version43 renames a UserConnection's `status` to `stateId`

[upgrades/v043.go](upgrades/v043.go) moves `status` to `stateId` on every `UserConnection` and gives a row with no state `PENDING`, because `UserConnection.StateID` became a `delta.String` (BUG-006079). A second run finds nothing. `TestVersion43` pins both steps and the second run.

- **A row holding both keys keeps `status`.** Only a server still running the old code writes `status` after the slot has run, so that value is the newer one.
- **During a rolling deploy a server on the old code reads no state.** Every connection reads as neither ready nor waiting there until it is upgraded, so the outbound sync stops on that server for those minutes. Deploy every server together.
- **The `dev-Charles` worktree also claims slot 43** (uncommitted on 2026-12-09, a Following reconnect). Whichever branch merges second renumbers its slot to 44.

## Version44 marks every Stripe Connect MerchantAccount with no state `READY`

[upgrades/v044.go](upgrades/v044.go) writes `READY` on each `STRIPE-CONNECT` MerchantAccount whose `stateId` is missing or empty, because every record saved before states existed had finished whatever onboarding it would (BUG-006128, Ben 2026-12-09). It leaves `PENDING` and every other type alone, and a second run finds nothing. `TestVersion44` pins all three.

- **Nothing waits for it.** Readers treat a missing state as finished, and `MerchantAccount.Save` stores an empty one as `READY`, so the domain is correct before the slot runs ([../model/AGENTS.md](../model/AGENTS.md)).
- **Slot 44 may be claimed twice.** The `dev-Charles` slot 43 above moves to 44 if it merges second, and one of the two then takes 45.

## Version42 names `RSA` on every EncryptionKey that has no algorithm

[upgrades/v042.go](upgrades/v042.go) sets `algorithm` to `RSA` on every `EncryptionKey` row where it is missing or empty, deleted rows included, so that the service can require the property and match it exactly (Ben, 2026-12-02). A second run finds nothing.

- **A lookup can run before the slot does.** Upgrades run in the background after the Domain starts serving, and an RSA lookup no longer matches an unnamed row. For the seconds the earlier slots take, a request for an older actor's key finds none and makes a new RSA key, which is served and signed with until the slot runs.
- **The older key wins.** Before it names anything, the slot soft-deletes every live `RSA` row whose actor also has a live unnamed row. Without that step the unique index would refuse the rename with E11000, and the upgrade would fail on every boot. `TestVersion42_OlderKeyWins` pins it.
- **A key made between the slot's two steps is handled by trying again.** The rename is one `UpdateMany`, which stops part way when the index refuses a row. The slot reads that duplicate-key error, removes the new key, and names the rest, up to eight times (`TestVersion42_KeyMadeBetweenSteps`). This was added in place on 2026-12-02 after the slot first shipped: it changes nothing on a database where the slot already succeeded, and one where it failed never recorded version 42.
- **Two unnamed rows for one actor both become `RSA`.** That can happen only where the unique index has never built, and the `EncryptionKey-Upgrade` task then keeps the older one.

## Version39 copies the legacy outbox, and its objects stay URLs

[upgrades/v039.go](upgrades/v039.go) copies the legacy `Outbox` collection into `OutboxItem` (OUTBOX2-OMNIBUS §1.21). It reads three shapes of row: the current one, v0.7.0's (`parentId`, `parentType`, and `url` for the object), and rows with an empty `actorUrl` (BUG-146), whose URL it looks up from the User or Stream. BUG-304's repair will take a later slot, so this one cannot rely on it. A row with no permissions was public, as slot 19 recorded, but a null list was served to no one and stays private. The object stays a URL, as the legacy outbox served it (Ben, 2026-11-19), so Funkwhale cannot import an older song from these rows.

## A new unique index must ship with the reconcile that clears its violations

`indexer.Sync` builds indexes at boot, so a unique index over duplicate legacy data fails with E11000 on every start and never builds until code changes. Either clean the data in an upgrade slot before the index first ships (v027/v028), or dedupe in the sync function just before `indexer.Sync` (`deduplicateAnnotations`, `deduplicateFollowing`, `deduplicateJWTKeys`, `deduplicateResponses` in [sync](sync/)), reporting a failed dedupe rather than returning it, so the other indexes still build.

A failed build also costs the index it replaced: `indexer.Sync` drops a changed or renamed index before creating the new one, and only reports a failed create, so until the dedupe succeeds every lookup on those keys scans the collection, without an error.

`idx_OutboxItem_URL` ([sync/outboxItem.go](sync/outboxItem.go)) needs no reconcile only while every writer derives `url` from the row's own `_id` through `Locator.ActivityURL`, as `Outbox2.Save` does (`TestOutboxItemIndex_BuildsOverExistingRows`). Its partial filter (`url > ""`) leaves out the empty string that `ActivityURL` returns for an unknown actor type. `Version39` stores each legacy row's old `ActivityPubURL()` as `url`, which is the row's `activityUrl` when it has one, not a URL derived from its `_id`. So the slot keeps the oldest row for each URL itself and reports the rest, because on a database upgrading from v0.7.0 this index is built only after the slot runs (`TestVersion39_SharedURLWithoutTheIndex`).

The `OutboxItem` collection has no recycle index and is not in `factory.Collections()`, because `service.Outbox2` only hard-deletes. If anything ever soft-deletes an `OutboxItem`, add `deleteDate: 0` to the unique index's partial filter and the collection to `Collections()`.

`service.Outbox2` wrote to a collection named `Outbox2` until 2026-11-17, and `origin/main` still does. `sync.OutboxItem` moves any rows left there on every start, before it syncs the indexes. It copies each row with `$setOnInsert`, so a row already in `OutboxItem` wins, and it deletes each old copy by `_id`, never by dropping the collection, so a row that an older server writes during a rolling deploy moves on the next start. It is a sync step, not an upgrade slot, because slot 38 was already claimed twice (I18N and BUG-304) and a slot runs once, which misses those late rows. The empty `Outbox2` collection stays until OUTBOX2-OMNIBUS §1.30 drops the legacy collections.

`idx_EncryptionKey_OnePerAlgorithm` is the one unique index whose reconcile is a queue task (Ben, 2026-12-01; widened from the actor alone to the actor and `algorithm` on 2026-12-02). `sync.EncryptionKey` lists the index and removes nothing, so over duplicate rows its build fails and `indexer.Sync` reports it, once per boot. `sync.DeduplicateEncryptionKeys`, run by the `EncryptionKey-Upgrade` task that every boot queues, keeps the oldest row for each actor and algorithm, builds the index, and returns an error when the index still did not build, so the task is retried. A row that names no algorithm is grouped as `RSA`, because it was written before keys named theirs. `TestDeduplicateEncryptionKeys` pins both halves. The older `idx_EncryptionKey_Parent` stays, because the new index does not serve a lookup by `parentId` alone.

`idx_MerchantAccount_OnePending` ([sync/merchantAccount.go](sync/merchantAccount.go)) needs no reconcile, because its partial filter (`stateId` is `PENDING` and `deleteDate` is 0) matches no record written before BUG-006128 added states. It allows each User one unfinished account of each type, which is what lets two servers handling a double click create one Stripe account between them. `TestMerchantAccountIndex_OnePending` pins it.

`idx_Stream_Token` deliberately became unique with no reconcile (Ben, 2026-11-03). A Domain where two live Streams share a token, or more than one has none, has no token index until those Streams are fixed by hand.

**A unique index that changes ships under a new name, beside the old one.** Because `indexer.Sync` drops before it creates, changing a unique index in place leaves a Domain with data that the new definition refuses holding no unique index at all. Under a new name, the failed build is reported once per boot and the old index keeps guarding. Retire the old one in a later release. For the same reason, a declaration that stops setting a collation key it once set reads as unchanged, because `indexer` compares only the collation keys a model sets, so rename that index too.

`idx_User_Username_Folded` ([sync/user.go](sync/user.go)) follows that rule, and ships with no reconcile (BUG-006020). It is unique on `username` with the collation `{locale: "en", strength: 2}`, which must match data-mongo's `CaseSensitive(false)` exactly, or no lookup by username can use it. A Domain where two live Users hold one name in different letter cases is repaired by hand, because no rule can choose who keeps the name, and until then `idx_User_Username` still refuses exact duplicates. `TestUserUsernameIndex_*` in [sync](sync/user_mongo_test.go) pin the refusal, the two-writer race, the build over a collision, and the index's use by a lookup.

## `parentId` never means "owner", and on Follower it is shared across types

Follower's `parentId` holds a User, Stream, or Search ID depending on `type`, so a filter on `parentId` alone is correct only because ObjectIDs don't collide; always add a `type` clause ([followers.go](followers.go)). CollectionItem's `parentId` holds the parent object (the Stream, for Likes and Replies), not the owning User, so a filter fed a UserID silently matches nothing: counters refresh to 0 and deletes orphan rows. So `CountByCollection`, `RangeByCollection`, `DeleteByCollection`, `CollectionCount`, and `CollectionIterator` take the Collection the caller loaded and filter on `collectionId` alone. Until BUG-006101 they took a parent ID beside the collection ID, and the User route passed the UserID, so every thread's `context` collection was served empty. Before hand-building a filter on `userId` or `parentId`, check which identity that model stores there.

## Everything here bypasses the service layer, so keep business writes out

This package holds what the `data` package cannot express: aggregation pipelines, raw multi-document updates, index sync, and migrations. Its writes skip schema validation, service side effects, and postcommit tasks, so use it for denormalized counters, reconciliation, and migrations, never CRUD. The one business write that belongs here is a service's conditional update that load-and-save cannot express: the MongoDB document is a named function in this package, and the service that calls it keeps every rule (see [../service/AGENTS.md](../service/AGENTS.md)). `mongoCollection` ([utils.go](utils.go)) unwraps only data-mongo collections and returns nil for anything else, and [queries.go](queries.go) names this package as the seam to rewrite if the database ever changes.

## v027 keys ACTOR rules by the RAW trigger, so both MatchKey shapes live on disk

`Rule.Save` keys ACTOR rules by the resolved actor URL, but [upgrades/v027.go](upgrades/v027.go) computes `model.RuleMatchKey` from the raw stored trigger, because a migration cannot resolve handles over the network. Both shapes persist, and point lookups probe both (`loadActorRule` in [../service/rule_blocks.go](../service/rule_blocks.go)). Never write a migration that "fixes" raw-keyed rules by resolving them, since that puts network calls in a migration. [../model/AGENTS.md](../model/AGENTS.md) covers the matching side.

## Nothing purges SearchResults by age

No task queued by [consumer/scheduleDaily.go](../consumer/scheduleDaily.go), [scheduleHourly.go](../consumer/scheduleHourly.go), or [scheduleStartup.go](../consumer/scheduleStartup.go) purges SearchResults. `queries.Recycle` removes only rows whose `deleteDate` is more than 30 days old, SearchResults are hard deleted and never carry one, and the collection has no TTL index. A SearchResult lives until something deletes it explicitly, so assume no retention window when reasoning about growth or stale rows.

## An aggregation-pipeline `$set` BROADCASTS across an existing array

An update pipeline whose new value references the field it replaces (`{$set: {loc: {type: "Point", coordinates: "$loc"}}}`) does **not** replace an array-valued field: it produces an array of N identical documents, one per original element. Only a real MongoDB shows this. Use a plain, non-pipeline `$set` with a literal document computed in Go.

## Three search indexes key on fields nothing writes

`model.SearchQuery` has neither `notifiedDate` nor `timeoutDate`, so `idx_SearchQuery_Notified`'s partial filter (`notifiedDate: 0`) matches no document and the index is empty. `idx_SearchResult_Notified` and `idx_SearchResult_Locked` index every SearchResult for `notifiedDate`, `timeoutDate`, and `lockId`, which nothing has read or written since 2025-11-06; `queries.LockSearchResults`, which wrote the last two, has no caller. The allow-list in `sync/searchResult_test.go` hides all three keys. [BUG-332](../../emissary-specs/bugs/BUG-332-Three-Search-Indexes-Key-On-Fields-Nothing-Writes.md) removes them.

## A Stream's rank starts at 1, and 0 means "not set"

`build.StepSort` never assigns 0, and `Stream.Save` gives any Stream ranked 0 the rank `MaxRank` returns: one after its highest-ranked sibling, or 1 for a parent with no children. Bandwagon publishes `rank` as a song's `position` and ID3 track number, so a first child ranked 0 federated as track 0 and moved after its siblings on its next save. Keep ranks counting from 1 (`TestMaxRank`).

## The Mastodon API's lists read two partial indexes, and must name the flag

`idx_Stream_OutboxByAuthor` (`attributedTo.userId`, then `createDate` descending) serves `Stream.QueryByUser`, and `idx_Stream_OutboxByDate` (`createDate` descending) serves `Stream.QueryPublic`. Both hold only Streams where `deleteDate` is 0 and `isOutbox` is TRUE, so MongoDB uses them only for a query that sends both terms as equalities. `visibilityCriteria` and `notDeleted` send them today. Both lists sort on `createDate`, not `publishDate`; before these indexes the local timeline sorted every matching Stream in memory. `TestStreamIndex_Outbox*` in [sync](sync/stream_outbox_mongo_test.go) run `explain` on the same terms, and one confirms that a query without the flag cannot use either index. `idx_Stream_PublishDate` stays, because the lists of a Stream's children still sort on `publishDate`. The feed step no longer does: it picks by `createDate` and orders by `DisplayDate`.

## The hourly unread scan depends on a partial index, and on sending both of its terms

`NotificationUsersWithUnread` asks for every User holding an old unread notification, so it cannot use the indexes that lead with `userId`. `idx_Notification_UnreadByDate` serves it: `createDate` then `userId`, holding only rows where `deleteDate` is 0 and `readDate` is `math.MaxInt64`. MongoDB uses a partial index only when the query names the index's own filter terms, so the query must send both as equalities. Drop either one and the scan reads the whole collection, with no error. `TestNotificationIndex_UnreadByDate` in [sync](sync/notification_mongo_test.go) runs `explain` on the same filter.
