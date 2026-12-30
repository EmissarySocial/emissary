# model — Notes for AI Agents

Models contain data and vocabulary only; behavior lives in [service](../service/AGENTS.md). See [README.md](README.md) and [doc.go](doc.go) for file roles, and [../AGENTS.md](../AGENTS.md) for repo-wide rules.

## Persistence

- **Every persisted ID field is tagged `bson:"_id"` and minted by `NewXxx()`.** A different tag makes every update filter on a zero `_id` and match no record; an unminted ID collides on insert. `IsNew()` reads `journal.CreateDate`, not the ID.
- **Add every `Fields()` projection to `TestFieldProjections` in [fields_test.go](fields_test.go).** A misspelled name loads its field as zero; dropping `userId` from `RuleSummaryFields()` makes every Rule read as ADMIN-tier.
- **Renaming a bson field needs an upgrade slot in [../queries/upgrades](../queries/upgrades/).** Old rows keep the old key, and the renamed field reads zero.
- **A BSON decode merges into a map field and leaves absent fields untouched.** A key a constructor seeds into a map survives into every loaded record that lacks it, so seed one only when `Save` writes that key on every record, as `StreamSource.Config["webhookToken"]` does.
- **A custom BSON marshaller whose signature drifts fails silently.** The driver falls back to the struct codec, and a `delta.*` type then stores `{}`. [bsonWireFormat_test.go](bsonWireFormat_test.go) pins the interfaces and a key-sorted golden fixture; after an intended format change, run `go test ./model/ -update-golden` and read the diff.
- **A secret-bearing field needs `json:"-"`.** A bson-only struct exports every field, and the export route marshals models whole. `Following.Secret` travels on purpose because the destination server needs it, `MerchantAccount.Plaintext` travels although the importer ignores it, and `service/export_credentials_test.go` pins both directions. A MerchantAccount's `Vault` stays out of `service.MerchantAccount.ExportDocument`, because its `restrictedKey` is the operator's platform key.

## Schemas

- **A `schema.String` with no `Format` strips HTML and collapses whitespace.** Secrets, tokens, and scopes use `Format: "unsafe-any"` with a `MaxLength`. Federated-ingest fields get a length bound but no `token` or `url` format, which would reject valid remote values. `"webfinger"` strips a leading `@`.
- **An Object's `Wildcard` follows the same default, and `Validate` refuses any value it would rewrite.** A map of HTML, CSS, or multi-line text needs `schema.Any{}` or `unsafe-any`, or the save answers 422 (`TestSchemaWildcards_WholeDomain`).
- **An `Enum` admits `""`, so a state field is also `Required`.** A new state goes into the enum too; test a whole-record `Validate` in every state, as `TestUserConnection_EveryStatusValidates` does.
- **Every `schema.Array` a request can write needs a `MaxLength`.** rosetta bounds a list only through the schema, so `tags.5000000` otherwise builds 5,000,001 items.
- **A schema describes the value's real shape, and each property needs accessor cases.** rosetta silently skips a property its getter cannot read, and `SetString` must return true for every write it makes.
- **Two properties share a field only as a declared alias.** `TestStream_GetPointerFieldsAreDistinct` fails otherwise; add a deliberate alias to its `aliases` map.
- **A new `*Schema()` builder goes into `modelSchemas()` in `schema_formats_test.go`.** That test sweeps the package source for builders and fails on any it does not know.
- **A required field that no form offers is defaulted by the constructor.** No other code writes it: `NewStreamSource` sets `Method` to HTTPS, which `service.StreamSource.adapterFor` keys on.

## State and tracked fields

- **A record's state is a `delta.String` named `StateID`.** The schema marks it `Required` with an `Enum` and has no setter; the service's `Save` judges each move from `StateID.Transition()`. `Relay` and `UserConnection` are the pattern.
- **Every state constant is in its schema's `stateId` enum,** or a save into that state answers 400 (BUG-006023).
- **A stored field keeps its bson name and its Go type.** Changing a type (`Import.OAuthVerifier` from `[]byte` to `string`) fails to decode every stored record.
- **`ActorTypeSearchQuery` equals `FollowerTypeSearch`, and `ActorTypeSearchDomain` equals `FollowerTypeSearchDomain`.** Code that uses the wrong one works only by coincidence, so never change one value alone.
- **An empty `MerchantAccount.StateID` means a finished account.** Records saved before states existed have none, so `NewMerchantAccount` leaves it empty, `IsPending()` tests `PENDING` alone, usable-account queries filter `NotEqual("stateId", PENDING)`, and `Save` stores empty as `READY`. An import is always `PENDING`, because the User must connect to Stripe again ([../service/AGENTS.md](../service/AGENTS.md)).
- **A `Relay` literal reads as switched on.** `IsActive` means "not `OFF`", and only `NewRelay` sets `OFF`. A new catalog field goes into `SetCatalogDetails`, `HasCatalogDetails`, and `RelayFields()` together.
- **Only the service writes `Stream.IsOutbox`, `Stream.Fingerprint`, `Stream.ContentFingerprint`, and `Stream.EditDate`.** None is in `StreamSchema`, and both fingerprints are `json:"-"`. `IsPublished` returns the flag and does not read a date.
- **`Stream.MarkSaved` resets every `delta` field, `Syndication` included.** Assign them through `Set`. `service.Stream.Save` passes `Syndication.Added()` and `Deleted()` to the outbox task before the reset.
- **`publishDateTime` is a lossless view of `PublishDate`.** A posted time in the same minute keeps the stored seconds, a blank leaves the date alone, and years past 9999 are not read or written. `0` is the only special value.

## Domain

- **`Domain` is read-only; only `WritableDomain` can be saved.** Schema mutators are pointer methods on `WritableDomain`, so a form pointed at a `*Domain` fails at run time.
- **`WritableDomain` embeds `Domain` and `journal.Journal`, both `bson:",inline"`.** A `Domain` field or method that shares a journal name makes it ambiguous, and `*WritableDomain` stops being a `data.Object`.
- **`NewDomain()` allocates every map and slice.** `TestNewDomain_InitializesEveryMapAndSlice` fails for a new field left nil.
- **Name a variable for its type, not its source:** `readOnlyDomain` and `writableDomain`. Receivers are `domain` and `writableDomain`.

## Security

- **A field that a request must not set gets `json:"-"` and no `form`, `query`, or `param` tag.** echo's binder reads `form:"-"` as a field named `-`, so a POST carrying `-=` sets it; it skips only an untagged field. `RegistrationTxn.UserID` became a group ID that way (BUG-006285).
- **`Encrypt` mints a fresh nonce for every value on every seal.** A reused (key, nonce) pair breaks AES-GCM. `nonceFor` length-checks stored nonces because GCM panics on a bad length, and `Decrypt` keeps its fallback to the legacy `Nonce` field.
- **No `Vault` method writes into a map in place; each write replaces the map (`withKey`, `withoutKey`, and `Encrypt`'s fresh maps).** A struct copy of a cached Connection shares every map with the cache, so an in-place write reaches every request and two at once crash the process (`TestVault_StructCopy_Concurrent`).
- **Every successful `Encrypt` sets the plaintext map to nil, and a failed one changes nothing.** Assign nil rather than `clear()`, because a struct copy may still reference the map.
- **A `Clone` or `Copy` shares no memory with its original, and its test walks every field (`requireNoSharedMemory`, `requireEveryFieldSet`).** A field added to `Vault` or `Connection` fails those tests until the copy handles it.
- **`Follower.Data["secret"]` is plaintext on purpose.** It authorizes only that address's confirm and unsubscribe links; do not move it into a `Vault`.
- **`DetectContentType` uses a filename only to choose audio or video inside a byte-confirmed container.** Byte sniffing is the security boundary (`TestDetectContentType_FilenameCannotPromote`).

## Federation and Rules

- **`Rule.MatchKey` is the identity; `Trigger` is display-only.** `service.Rule.Save` computes it, and it stays out of `RuleSchema` and `GetPointer` so no form can set it.
- **The rule-side and document-side normalizers in [ruleMatchKey.go](ruleMatchKey.go) stay paired.** If they diverge, the key sets stop intersecting and rules fail open. `ActorMatchKeys` excludes TAG keys by design.
- **A match-key builder never fetches.** A hannibal getter loads a bare URL through the document's client, so `UnwrapActivity` fetches a linked object; reach content through `ActivityObject` or `ObjectContent`, which check `IsMap` first.
- **`hashtags` on a Stream or User uses the `text` format, not `token`.** `parse.Hashtags` accepts any character that is not on its list of terminators, so it finds `#party🎉` and `#24/7`, and a format that refuses one of them refuses the whole save. Every link and page that shows a hashtag escapes it.
- **Hashtag URLs are absolute and built only in [hashtag.go](hashtag.go).** Its escaping matches `replace.Linkify`, so a `tag[].href` equals the anchor in the content.
- **Social-only terms go in a Template's `socialSchema`, not `schema`.** Any `schema` property can be saved by an edit form; `SocialTargetSchema()` merges the two.
- **The MLS `@context` is commented out of `User.GetJSONLD`.** Its 0.4.0 context is invalid JSON-LD and breaks Funkwhale follows. Restore it once upstream is fixed and a live actor expands with pyld; doing so federates one `Update` per User.
