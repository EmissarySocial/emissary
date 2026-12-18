# queries — Notes for AI Agents

See [README.md](README.md). The rule against re-purposing an upgrade slot is in [../AGENTS.md](../AGENTS.md).

## Data rules

- **Keep business writes out of this package.** Its writes skip schema validation, service side effects, and postcommit tasks, so use it for counters, reconciliation, and migrations. The one exception is a conditional update that load-and-save cannot express ([../service/AGENTS.md](../service/AGENTS.md)).
- **`parentId` does not mean "owner".** Follower's `parentId` is a User, Stream, or Search ID depending on `type`, so add a `type` clause. CollectionItem's is the parent object, so collection queries filter on `collectionId` alone.
- **A pipeline `$set` that references the field it replaces broadcasts over an array.** `{$set: {loc: {type: "Point", coordinates: "$loc"}}}` yields one document per element. Use a plain `$set` with a value computed in Go.
- **A Stream's rank starts at 1, and 0 means "not set".** `Stream.Save` replaces 0 with the next rank from `MaxRank`, and Bandwagon publishes rank as a track number.
- **SearchResults are not purged by age.** They are hard-deleted, so `Recycle` does not reach them, and the collection has no TTL index. A search index rebuild's sweep (`service.SearchResult.DeleteStale`) is what removes the records of objects that are gone; its `$or` includes a `$ne`, so it scans the collection once per rebuild.

## Change streams

- **Every change stream runs inside `changeWatcher` ([watch.go](watch.go)).** A bare `for cs.Next(ctx)` loop stops silently on an `invalidate`. `changeWatcher` reopens with `SetStartAfter`, the only resume option that survives one, and runs `onOpen` to catch up.
- **Whoever owns the context owns the watchers.** `service.Factory.Close` cancels them; a factory dropped without `Close` keeps watching a domain that is no longer served.
- **`WatchStreams`, `WatchUsers`, and `WatchImports` do not see a `$set`.** They open without `UpdateLookup`, so only whole-document saves notify browsers. `WatchDomain` uses `UpdateLookup`, because upgrades write the Domain with `$set` and the watcher is what refreshes every server's cache.
- **The Domain record's `_id` is the zero ObjectID.** Do not copy the other watchers' zero-ID guard into `WatchDomain`, or it publishes no change.

## Upgrade slots

- **Retire a migration as a no-op stub in place; do not delete or renumber it.** v001–v030 are stubs, so a database below version 30 skips them without a warning.
- **Every migration is idempotent.** Dev branches have reused slot numbers, so a stored version can be wrong. Plan, then write; delete only true duplicates; backfill only empty values.
- **A new database runs no slot.** `service.Domain.bootstrap` stamps `CurrentDatabaseVersion()`, so a default for new records goes in the model's constructor. Keep the stamp out of `model.NewDomain`, or a record with no `databaseVersion` decodes as current and skips every slot.
- **A slot on disk has already run somewhere.** Any dev server that booted with it recorded it, so correct it in the next slot, not in place.
- **Slot 38 stays empty.** Local databases recorded 38 for several unreleased migrations, so a body there would be skipped. `TestUpgradeMongoDB_CopiesTheLegacyOutbox` fails if the outbox copy moves into it.
- **Slots 43, 44, and 45 also exist on the `dev-Charles` branch.** Whichever merges second renumbers.
- **v047 marks only Inbox rows that have no `isDirect`,** with hannibal's `streams.IsDirectMessage`, and recognizes the row's User by the `/@<userId>` suffix because a slot does not know the hostname. Until it finishes, the direct-message collection omits unmarked rows.
- **v048 types every untyped Collection with no parent as a `Context`.** Those are the direct contexts that the Conversations app created. It changes no other field.
- **v045 fills `objectId`, `ownerId`, and `sourceDomain` only where they are empty, and only on local SearchResults.** A record whose User or Stream is gone keeps a zero `objectId`, and the next search index rebuild sweeps it.
- **Upgrades run in the background after the Domain starts serving.** Readers must accept a record its slot has not converted yet: keep the legacy `syndication` decoder (v040), and expect a key lookup in the seconds before v042 names `RSA` to miss and create a new RSA key.
- **v040's filter `{syndication: {$type: "object"}}` is safe only because the list contains strings.** `$type` also matches an array containing that type. Query the list as `syndication`, not `syndication.values`.
- **v041 sets `isOutbox` from the outbox rows, not the State's name,** and writes `PENDING` only where the fingerprint is empty, which makes a rerun safe. `PlanVersion41` is a write-free dry run.
- **v042 soft-deletes the newer of two keys before naming one `RSA`,** or the unique index refuses the rename, and retries when a key appears between its steps.
- **v043 keeps `status` when a row has both `status` and `stateId`,** because only an old-code server writes `status` after the slot. Deploy every server together: an old-code server reads no state.
- **v039 deduplicates on `url` itself,** because on a v0.7.0 database `idx_OutboxItem_URL` builds after the slot runs.

## Indexes ([sync](sync/))

- **A new unique index ships with the reconcile that clears its violations.** `indexer.Sync` runs at boot, so duplicate data fails the build with E11000 on every start. Clean it in an upgrade slot, or dedupe in the sync function before `indexer.Sync` (`deduplicateResponses` and its siblings), reporting a failure rather than returning it.
- **A changed unique index ships under a new name beside the old one.** `indexer.Sync` drops the old index before creating the new one and only reports a failed create, so an in-place change can leave no index. The same applies when a model stops setting a collation key, because `indexer` compares only the keys a model sets.
- **Some unique indexes have no boot-time reconcile.** `idx_Stream_Token` and `idx_User_Username_Folded` are repaired by hand over bad data. `idx_EncryptionKey_OnePerAlgorithm` is reconciled by `DeduplicateEncryptionKeys` in the `EncryptionKey-Upgrade` task, which errors until the index builds so the task retries. `idx_MerchantAccount_OnePending`'s partial filter matches no older record.
- **`idx_Privilege_RemotePurchase_Unique` keys on `deleteDate` as well as `remotePurchaseId`,** so its key pattern differs from `idx_Privilege_RemotePurchase`, which stays to serve lookups that include deleted rows. Its partial filter makes one live Privilege per purchase, and `deduplicatePrivilegePurchases` soft-deletes all but the oldest first.
- **`idx_Document_URLs_Actor` is unique on `urls` and `actorId`,** so a URL has one row for everyone (a zero `actorId`) and one private row per local actor. It replaced `idx_Document_URLs`. While that old index exists, `sync.Document` first sets a zero `actorId` on every row that has none, and returns before the index sync if that fails, so the next boot tries again. A row an old-code server writes after the swap has no `actorId` and is read by no one, so deploy every server together.
- **`idx_User_Username_Folded`'s collation must match data-mongo's `CaseSensitive(false)`,** or username lookups do not use it.
- **`idx_OutboxItem_URL` requires every writer to derive `url` from the row's `_id` through `Locator.ActivityURL`.** `OutboxItem` has no recycle index because `service.Outbox2` only hard-deletes; a soft delete would need `deleteDate: 0` in the partial filter and the collection in `Factory.Collections()`.
- **`sync.OutboxItem` moves rows from the retired `Outbox2` collection on every start,** with `$setOnInsert` and a delete by `_id`, so rows an old server writes during a deploy move on the next boot.
- **A partial index is used only when the query sends its filter terms as equalities.** `idx_Stream_OutboxByAuthor` and `idx_Stream_OutboxByDate` need `deleteDate: 0` and `isOutbox: true` (sent by `visibilityCriteria` and `publicOutboxCriteria`); `idx_Notification_UnreadByDate` needs `deleteDate: 0` and `readDate: math.MaxInt64`. Drop one and the query scans the collection silently. The `explain` tests in [sync](sync/) pin each.
- **Every index key and partial-filter field names a bson field of the model.** MongoDB builds an index over a missing field without error, and a non-partial one still takes an entry per row. `TestSearchResultIndexKeysExist` and `TestSearchQueryIndexKeysExist` enforce this; extend them to the collection you index, and do not allow-list a field (BUG-005901).
