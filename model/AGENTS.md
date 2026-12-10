# model — Notes for AI Agents

Emissary's domain data structures — see [README.md](README.md) for the package's shape and [doc.go](doc.go) for the file-role conventions (struct + constructor, `_accessors`, `_activitypub`/`_jsonld`, `_constants`). Models carry data and vocabulary only; loading, validation calls, and side effects live in [service](../service/AGENTS.md). Repo-wide rules are in [../AGENTS.md](../AGENTS.md).

## The ID field maps to `bson:"_id"` and the constructor mints it

Every persisted model tags its ID field `bson:"_id"` (no `,omitempty`) and its `NewXxx()` constructor sets `primitive.NewObjectID()`. Get either half wrong and nothing errors: with a differently-named tag, Mongo mints its own `_id` on insert while the struct's ID loads back zero, so every later update/delete filters `_id == 000…0` and matches nothing; without the minted ID, zero `_id`s collide across inserts. `IsNew()` keys off `journal.CreateDate`, not the ID, so pre-minting the ID does not break creation.

## `Fields()` projections are unchecked strings — pin them in [fields_test.go](fields_test.go)

A projected name that matches no bson tag asks Mongo for a field that cannot exist, and the field it was meant to name silently loads as its zero value. `TestFieldProjections` verifies every `Fields()` list against the struct's bson tags; add each new model or summary type to its table. `RuleSummaryFields()` shows the stakes: dropping `userId` there would make the disposition engine read every rule as ADMIN-tier.

## Renaming a bson field requires a migration in [../queries/upgrades](../queries/upgrades/)

Legacy rows keep their value under the old key while the renamed field reads back zero — no error surfaces until a lookup misses or a unique index refuses to build. Collection's `collectionType` field (formerly `type`) is the precedent: the rename shipped without a migration and stalled boot-time index builds until an upgrade slot reconciled it. See [../queries/AGENTS.md](../queries/AGENTS.md).

## `Stream.IsMyself` always returns false — it is not an author check

`IsMyself` (part of the `AccessLister` interface) means "does this object directly represent this User's own profile", which a Stream never does. The author predicate is `stream.IsAuthor(userID)`, which also rejects a zero ID so an anonymous request can never match a zero-author stream. Using `IsMyself` as an author gate silently rejects the real author too — see [../handler/mastodon/AGENTS.md](../handler/mastodon/AGENTS.md).

## `Rule.MatchKey` is the identity and lookup key; `Trigger` is display-only

`MatchKey` (`"<TYPE>:<normalized trigger>"`) is computed in service `Rule.Save` — for ACTOR rules from the resolved canonical actor URL, while `Trigger` keeps the friendly form the user typed (possibly a webfinger handle). It is deliberately absent from `RuleSchema` and `GetPointer` so no form can set it; keep it that way. Two key shapes exist on disk: rules saved through `Rule.Save` key ACTOR rules by canonical URL, but rules backfilled by [../queries/upgrades/v027.go](../queries/upgrades/v027.go) key by the raw trigger (a migration cannot resolve handles over the network), so a point lookup by actor must probe both shapes — `loadActorRule` in [../service/rule_blocks.go](../service/rule_blocks.go) does this on purpose; do not "simplify" the double probe.

## `RuleMatchKey` and `DocumentMatchKeys` normalizers must stay paired

Whatever normalization runs on the rule side in [ruleMatchKey.go](ruleMatchKey.go) must also run on the document side, or the two key sets stop intersecting and rules fail OPEN — blocked content passes with no error anywhere. `normalizeActorURI` returns non-URL input trimmed but otherwise unchanged, which is why `Rule.Save` must resolve handles to URLs first: a handle-keyed ACTOR rule can never match a document, whose keys always come from actor URLs. `ActorMatchKeys` excludes TAG keys by design (the wire gate filters by WHO, never by content) — see [../service/AGENTS.md](../service/AGENTS.md) for the enforcement-surface consequences.

## Hashtag URLs are absolute and built only by [hashtag.go](hashtag.go)

Federated documents are read on other servers, where a relative href cannot resolve, so `HashtagURL`/`HashtagURLPrefix` anchor the Template's path-prefix `tagUrl` (`/search?q=`) to the current hostname at generation time — the Template never stores a hostname because one server hosts many domains from one template set. An empty `tagUrl` means "extract but do not linkify". The tag escaping matches `replace.Linkify` exactly so an AP `tag[].href` equals the anchor written into the content it describes. Never concatenate a hashtag URL by hand at a call site.

## `Follower.Data["secret"]` is plaintext on purpose

It is the token in an EMAIL Follower's own confirmation and unsubscribe links, and that is all it authorizes: the worst a leaked one allows is unsubscribing that one address. It is not a credential and does not belong in a `Vault` — `UserConnection` and `MerchantAccount` encrypt theirs because a leaked API key reaches the User's whole third-party account. Do not flag it, and do not move it. The older readers spell the key as the literal `"secret"` rather than `FollowerDataSecret`; that is fine too — the key is the contract, not the spelling — so leave them.

## A schema `Enum` does not reject the empty string — a state field must also be `Required`

rosetta's string validator checks the enum only when the value is non-empty (`(stringValue != "") && !Contains(...)`), so `schema.String{Enum: [...]}` silently admits `""`. That is right for an optional field and wrong for a state field, where an empty value is *no state* — it matches none of the predicates and the record renders as nothing. `UserConnection.stateId` carries `Required: true` for exactly this reason, and `TestUserConnection_EveryStatusValidates` pins both halves: every named state validates, and `""` does not. The mirror-image trap shipped the same day: adding a new state to the constants, the constructor, and every assignment site while forgetting the enum, which refused every new record with "Must be one of the specified values" — so a whole-record `Validate` in every state is the test to write when a state is added.

## Schema strings default to no-html; verbatim fields need `unsafe-any`

A `schema.String` with no `Format` strips tags and collapses whitespace on the write path, which silently corrupts secrets, tokens, and scopes — vault maps, refresh-token hashes, and OAuth scopes all use `Format: "unsafe-any"` with a `MaxLength` for exactly this reason. Federated-ingest fields (AP IDs, media types) get a length bound but NO token/url format, because valid remote values (`application/ld+json`, `tag:` URIs, colon-delimited scopes) contain characters those formats reject, and rejecting on ingest drops the record. `"url"` requires http/https plus a host; `"uri"` is looser (any scheme, no host required); `"webfinger"` strips the leading `@`, so a webfinger-format field cannot round-trip through a schema Set.

**An Object's `Wildcard` follows the same default.** Since rosetta v0.46.0, `Validate` checks every wildcard value and refuses any it would rewrite. So a map that holds HTML, CSS, or multi-line text needs `schema.Any{}` or `Format: "unsafe-any"` on its wildcard, or the whole save answers 422 (BUG-325). `TestSchemaWildcards_WholeDomain` pins it for `DomainSchema`. Follower `data`, UserConnection `data`, and StreamSource `config` still use the default.

## A `Vault` nonce is an OUTPUT of sealing, never an input

`Vault` carries `Nonces mapof.String`, one per value, and `Encrypt` mints a fresh nonce on every seal. The invariant is **per-encryption, not per-key**: a nonce that is stored and reused when a value is *updated* still collides with whatever older ciphertext an attacker already holds. AES-GCM under a repeated (key, nonce) pair leaks `C1 ⊕ C2 = P1 ⊕ P2` and permits GMAC subkey recovery, and the live instance of this was a Stripe Connect vault holding a publishable key, a restricted key, and a webhook secret together — two of them with known `pk_live_`/`rk_live_` prefixes.

Three things to keep. Go's GCM **panics** rather than errors on a wrong-length nonce, so anything read from the database is length-checked in `nonceFor` before it reaches `Open`. `Decrypt` falls back to the legacy single `Nonce` field for records not yet re-saved; the scheme is additive and self-migrating, with no upgrade slot, so do not remove the fallback. And re-saving an unchanged secret now produces different ciphertext every time, where the old format produced identical bytes — a diff between two saves is not evidence that the secret changed.

## A `Vault` keeps a value unencrypted only until `Encrypt` seals it

**`Encrypt` sets the plaintext map to nil once it has sealed it, and `Clone` copies all three maps.** A struct copy of a `Vault` shares its maps, so a copy handed to a cache sees every value the original is given afterwards. The Connection service published its vaults that way, and a secret typed into a save that the provider refused reached every later request and the next save ([BUG-206](../../emissary-specs/bugs/bugboard/BUG-206-Requests-Write-Into-Shared-Cached-State.md) case A). Assign nil, never `clear()`: a published copy may still hold the map, and `SetString` allocates a private one on the next write. A failed `Encrypt` keeps the plaintext, so the caller can retry. Code that hands out a `Vault` it keeps hands out `Clone()`.

The cost is that sealing one in-memory vault twice seals nothing the second time. A value is sealed again, with a fresh nonce, only when it is set again.

## `Theme.Datasets` and `Template.Datasets` describe one concept and only one of them worked

`Template.Datasets` is a `DatasetMap` (`map[string]form.ReadOnlyLookupGroup`) — an **array** of `form.LookupCode` per dataset, which is what `options:{provider:"x.y"}` resolves against in `service/lookupProvider.go`. `Theme.Datasets` was a plain `mapof.Object[mapof.Any]`, a **map**, so the array spelling a theme author would naturally write parsed into nothing and the dataset was silently inert. It is now the same `DatasetMap` type. Dataset providers remain **Template-only**; a Theme cannot supply one.

## A bson-only struct opts EVERY field into `json.Marshal`

The absence of a `json` tag is not a decision — it is the default, and the default is "export it". `GET /@:userId/export/:collection/:recordId` marshals model objects straight to JSON, and because `model.User` carried only `bson` tags, that route emitted `User.Password` (the hash) and `User.PasswordReset` (a live account-takeover code). The route requires an OAuth grant — `WithOAuthUser` rejects a plain session — so a third-party app authorized for portability was the *only* caller, and it received both. They now carry `json:"-"`. **Any new secret-bearing field on a model needs an explicit `json:"-"`**, and any new route that marshals a model wholesale needs to be checked against this.

The mirror-image rule is that **not every secret-shaped field is one to suppress**. The export's consumer is the server a User is migrating TO, which needs their records whole: `Following.Secret` and `MerchantAccount.Plaintext` travel on purpose. Decide by asking whether the destination server needs the value and whether it is the User's to take, not by the field's name. `service/export_credentials_test.go` pins both directions, so a new `json:"-"` on an allowed field fails there rather than silently breaking a migration.

The `MerchantAccount` vault fails the second question, so it never travels. `service.MerchantAccount.BeginStripeConnect` copies the domain's Stripe Connect platform key into every merchant's vault as `restrictedKey`, and that key belongs to the operator: with it and a `Stripe-Account` header, the holder can act on every other merchant's connected account. `MerchantAccount.ExportDocument` therefore builds an explicit map with no `Vault` entry, and `service/merchantAccount_export_test.go` pins that against a sealed vault (BUG-303, Defect D). The per-merchant copy itself is still stored; nothing reads it from anywhere but the server.

## `model.DetectContentType` may use the filename to disambiguate, never to promote

It extends `http.DetectContentType`, which cannot sniff FLAC, M4A, Ogg audio, bare MP3, ADTS AAC, WMA, or AMR — all of which came back as `application/octet-stream` and failed an `audio/*` upload gate. The contract is that **the filename argument can never promote bytes into a media type**; it only picks audio-versus-video *inside a byte-confirmed container* (EBML `.weba`, ASF `.wma`/`.wmv`, ISO-BMFF `.m4a`/`.m4b`/`.3ga`). Byte-first sniffing stays the security boundary, because the serve-side inline decision is built on it. `TestDetectContentType_FilenameCannotPromote` pins this; do not relax it into a filename fallback. Known edge: `CanServeInline` also needs `mime.TypeByExtension` to recognize the extension, and `.amr`/`.3ga` return empty, so those download rather than playing inline.

## `Stream.Syndication` is a `delta.Slice`, and `MarkSaved` resets it

`Stream.Syndication` is a `benpate/delta` `Slice[string]`, stored as a plain array. It replaced rosetta's `delta.Slice` on 2026-11-25, which stored `{values: [...]}`; the new type reads both shapes and writes only the array, so a legacy Stream heals when it is saved. `TestStream_Syndication_LegacyBSON` pins that. The plan for converting the stored records and then removing the legacy reader is `emissary-specs/projects/DELTA-CONSOLIDATION.md`.

**`Stream.MarkSaved` resets `Syndication` with the four scalar values.** `service.Stream.Save` reads `Syndication.Added()` and `Deleted()` when it queues the outbox task, and passes them to the task as arguments, because a task that loads the Stream again cannot see them. `MarkSaved` then makes the saved list the baseline, so a second save of the same copy does not report the same changes twice. `TestStream_MarkSaved_ResetsSyndication` pins it. Until 2026-11-25 `MarkSaved` left `Syndication` alone, because `Publish` read the lists after its save.

## A custom BSON marshaller that stops satisfying its interface fails silently

`datetime.DateTime`, `geo.Point`, `geo.Polygon`, `delta.Bool`, `delta.ObjectID`, `delta.Slice`, and `delta.String` are persisted through custom BSON marshallers. Go satisfies those interfaces *structurally*, so a type whose method signature changes does not fail to compile at its own definition — the driver simply stops recognizing it, falls back to the default struct codec, and writes a different shape. `delta.Bool`, `delta.ObjectID`, `delta.Slice`, and `delta.String` hold only unexported fields, so their fallback shape is `{}`: a stored `true` becomes an empty document, with no error anywhere. This exact failure already happened once in `geo`, and cost the migration in [../queries/upgrades/v030.go](../queries/upgrades/v030.go) (BUG-139).

[bsonWireFormat_test.go](bsonWireFormat_test.go) carries both guards: compile-time assertions naming every BSON interface this package depends on, and a checked-in fixture pinning the Extended JSON each type writes **as a struct field**. Every document in that fixture is sorted by key, because the record carries a `mapof.Any` and the driver writes a Go map in a different order on every run — an unsorted fixture failed about one run in six. `TestBSONWireFormat_RenderIsStable` keeps the sorting in place. Marshalling one of these types at the top level proves nothing, because that path takes the marshaller directly and never consults the codec registry. A round trip proves nothing either — it is symmetric, so it passes against a format that moved on both sides at once. After an intended format change, run `go test ./model/ -update-golden` and read the diff.

## `Domain` is read-only, and only `WritableDomain` can be saved

`model.Domain` carries the record's fields and every method that reads them, all on value receivers. `model.WritableDomain` embeds `Domain` and `journal.Journal`, both `bson:",inline"`, and is the only type that satisfies `data.Object` and `AccessLister`: the journal supplies seven of `data.Object`'s eight methods, so a bare `Domain` cannot reach a collection's `Save`. The two mutators rosetta uses to write a record, `GetPointer` and `SetString`, are pointer receivers on `WritableDomain` alone, so a form, `schema.Set`, or `schema.Validate` pointed at a `*Domain` fails at run time rather than writing into it. Read a `Domain` through its fields and methods, not through the schema. `service.Domain.Cached()` hands out the read-only type; `service.Domain.Load` fills the writable one ([../service/AGENTS.md](../service/AGENTS.md)).

Both embeds are inline, so the stored document keeps the flat shape it had when the journal was a field of `Domain`; `TestWritableDomain_StoresAFlatDocument` pins it, because dropping either tag would silently start writing a `domain` or `journal` subdocument. The two embeds sit at the same depth, so a field or method added to `Domain` with a journal name (`CreateDate`, `UpdateDate`, `DeleteDate`, `Note`, `Revision`, `IsNew`, `IsDeleted`, `Created`, `Updated`, `SetCreated`, `SetUpdated`, `SetDeleted`, `ETag`) makes that name ambiguous and `*WritableDomain` stops being a `data.Object`; the compiler reports it where the value is used as one, not where the name was added. `NewDomain()` allocates every map and slice, `RegistrationData` included, and `TestNewDomain_InitializesEveryMapAndSlice` fails for any field added later that is left nil; a record already stored with `null` still decodes to a nil map, so a direct Go write into one of its maps keeps its nil guard, while a write through the schema does not need one, because rosetta allocates the map first.

**Name a variable for its type, never for where it came from.** In production code a `Domain` is `readOnlyDomain` and a `WritableDomain` is `writableDomain`, including parameters and the builders' `_readOnlyDomain`/`_writableDomain` fields. Provenance is a property of the value, not the type: the same record is loaded, published to the cache, and handed to a reader, and two earlier naming schemes (`CachedDomain`/`StoredDomain` among them) were false somewhere for that reason. Three exceptions. Receivers follow the convention every model uses, the lowercased type name, so they are `domain` and `writableDomain`. Tests may use role names (`before`, `stale`, `invalid`), because there the role is what an assertion is about. And the published snapshot in `service.Domain.Cached()` and `publish` (`result`, `blank`, `clone`) must never be written, so it is not called writable. Rationale: [DOMAIN-READ-WRITE-SPLIT](../../emissary-specs/projects/_done/DOMAIN-READ-WRITE-SPLIT.md) D15.

## A BSON decode MERGES into a map field, and skips a field the document does not carry

`x := model.NewX(); service.Load(session, criteria, &x)` is the pattern everywhere in this codebase, and it is safe only because constructors mostly set scalars that the stored document also carries. Two driver behaviours make a map field different, both measured against mongo-go-driver v1.17:

- A key the **document does not have** leaves the struct field exactly as the target already had it. It is not zeroed.
- A map the document **does** have is merged key by key into the existing map, not swapped for a fresh one. Keys the target brought that the document lacks **survive the decode**.

So a constructor that seeds a map hands every load target those entries, and any of them the stored document does not name will still be there afterwards. `model.NewStreamSource` seeds `Config["webhookToken"]`; that one is harmless only because `service.StreamSource.Save` guarantees every stored record names the same key, so the stored value wins. Add a second `Config` key that is not always written, and it leaks silently from the constructor into every record anyone reads.

Keep building load targets with the constructor — it is what gives a field added later its default instead of a zero value. The rule is about what a constructor may seed into a **map**: either guarantee that every stored record names those keys, the way `Save` does, or leave the map empty and set its keys where they are used.

## A required field that no form offers must be defaulted by the constructor

`StreamSourceSchema` marks `method` required with a single permitted value, `HTTPS`, and no form asks for it — there is nothing to choose. `NewStreamSource` therefore assigns it. Without that default, validation rejected every record the settings screen tried to create, and the only clue was `Validating property / method` from `schema.validate_Object`.

A required field whose enum holds one value reads like something the schema handles on its own. It does not: nothing writes a default, so the constructor is the only place the value can come from. `service.StreamSource.adapterFor` then keys its table on that same value, which is why `TestStreamSource_RefreshWiresEveryDependency` asserts the constructor's Method resolves to a registered Adapter — a default with no Adapter would save and then fail on every synchronization.

## A schema must describe the value's real shape, and every property needs an accessor case

`StreamSchema` declared `widgets` as an Object of token lists for long after `Stream.Widgets` became a `set.Slice[StreamWidget]`. rosetta v0.45.0 let it pass. From v0.46.0 an Object over a list is refused, and because `service.Stream.Save` normalizes the whole Stream, every Stream save failed, including Streams with no widgets. `widgets` is now an Array of `StreamWidgetSchema()`.

A property declared in a schema is only as good as its accessors. rosetta skips a declared property that the getter cannot read, with no error, so a new property and its `GetStringOK`/`SetString` (or `GetPointer`) cases go in together. `SetString` must return TRUE for every write it makes; `streamWidgetId` once wrote the ID and returned FALSE, so `schema.Set` reported a failure that had actually succeeded. `TestStreamSchema_WidgetsAreNormalized` proves that a Stream's Normalize reaches every widget, and `TestStreamWidget_SetString` that every write is reported.

**Two properties share a field only as a declared alias.** `Stream.GetPointer` once returned `&stream.TemplateID` for `parentTemplateId`, so a schema write of the parent's template replaced the Stream's own (BUG-262). The round-trip table in `TestStreamSchema` could not see it, because it writes and reads each property through the same pointer. `TestStream_GetPointerFieldsAreDistinct` fails when two `StreamSchema` properties return the same field. A deliberate alias, such as `name` for `label`, goes in that test's `aliases` map.

## `publishDateTime` must stay a lossless view of `PublishDate`

It is a virtual string over `Stream.PublishDate` (Unix seconds), so a `datetime` widget can edit a publish date. It reads as RFC 3339 in UTC, which is the zone `longDate` and `shortDate` display in. It writes a posted time back as Unix seconds. An edit form posts the field back on every save, so three rules keep that round trip from moving the date:

- **A time in the same minute keeps the stored seconds.** The widget posts whole minutes, so without this rule every save would truncate the date.
- **A blank leaves the date alone.** A Stream that never entered the outbox has a `PublishDate` of `0` and reads blank, and clearing the field must never remove a date.
- **The field reads and writes nothing past year 9999.** RFC 3339 cannot write such a year. `FuzzStream_PublishDateTime` found this edge.

`0` is the only special value of `PublishDate`. Until 2026-11-25 a new Stream held `math.MaxInt64` in it and in `unpublishDate`, a field that no longer exists; `emissary-specs/projects/PUBLICATION.md` §1.17 clears both from stored records.

## `Stream.IsOutbox` and `Stream.Fingerprint` are written by the server, never by a caller

`State.IsOutbox` is the Template's `outbox` flag on a state. `Stream.IsOutbox` is its copy on the Stream, and `Stream.Fingerprint` is a hash of the object that followers last received, empty when they hold nothing. The service decides both ([../service/AGENTS.md](../service/AGENTS.md)); these are the rules the model keeps.

- **Neither is in `StreamSchema`,** so no form and no `set-data` step can write them. `TestStream_OutboxFields_NoFormCanWrite` pins it.
- **The flag is always stored, and the fingerprint only when set.** `isOutbox` is written even when false, so a query can match it. `fingerprint` is `omitempty`.
- **The fingerprint never leaves the server.** Its JSON tag is `-`, so an export carries none and an import cannot forge one. `isOutbox` is in the JSON, but a save takes the flag from the Template's state, not from the caller.
- **Both are `delta` values, and `MarkSaved` resets them** with `StateID`, `Token`, and `Syndication`. The save compares each with the value it was loaded with, so assign through `Set`, never to the struct.
- **`IsPublished` returns the flag** on both `Stream` and `StreamSummary`, and never reads a date. `Stream.IsPublished` is also FALSE for a deleted Stream; a summary holds no delete date.
- **`StreamFingerprintPending` is a placeholder, not a hash.** Upgrade 41 writes it on Streams that followers received before fingerprints were recorded.

## Every `schema.Array` that a request can write into needs a `MaxLength`

Rosetta bounds a list's length only through the schema, never in its accessors (decided 2026-10-05; see rosetta's AGENTS.md). An Array with no `MaxLength` lets one path such as `tags.5000000` build a list of 5,000,001 items. Set `MaxLength` on any Array that a form post, request key, or socialRules mapping can reach. Apart from `ActivityStreamSchema`, whose every Array has one, only three schemas set one today: `UserSchema`'s `links` (6), `DomainSchema`'s `startupTasks` (16), and `OutboxItemSchema`'s `recipients` (1024) and `permissions` (256) (BUG-244).

## Social rules read through `schema` and write through `SocialTargetSchema`

`Stream.JSONLD` runs a Template's `socialRules` from `template.Schema`, which describes the Stream, into `SocialTargetSchema()`, which is `ActivityStreamSchema()` with the Template's `socialSchema` properties laid over it (FUNKWHALE D11). The two must stay separate: a property declared in `schema` can be saved by an edit form, so a social-only term such as `artists` belongs in `socialSchema`. `Schema.Inherit` does not carry an Object's `Wildcard`, which is why `SocialTargetSchema` merges the properties itself and keeps the base wildcard. A `socialSchema` that is not an object is refused at load, because it would otherwise be ignored. Every rule `path` must be declared in `schema`, and beneath a typed Array, rules write items by index rather than with `value: []` and `append` (see rosetta's AGENTS.md).

## The MLS `@context` is temporarily out of the User actor

`User.GetJSONLD` normally lists `vocab.ContextTypeSocialWebMLS` (`https://purl.archive.org/socialweb/mls`). That address now redirects to `swicg.github.io/activitypub-e2ee/context/0.4.0.jsonld`, which declares `"Topology": {"@type": "id"}` where JSON-LD requires `"@id"`. A strict processor rejects the whole context, so the whole actor fails to expand. Funkwhale expands every actor with pyld, which throws `invalid type mapping`, so no Funkwhale user can follow any Emissary actor. Mastodon reads the actor as plain JSON and does not notice. The bad line arrived upstream on 2026-08-25; 0.3.0 is clean.

The actor uses no `mls:` terms, so dropping the context costs nothing. Restore it once upstream fixes 0.4.0, and verify first by expanding a live actor with pyld 2.0.4. `service/keyPackage.go` still carries the context, so KeyPackage documents are equally unexpandable until then. `CalcProfileFingerprint` hashes the whole actor including `@context`, so either change federates one `Update` per User on their next profile save.

## A field that says what state a record is in is a `delta.String` named `StateID`

**A record's state is tracked, so that its service's `Save` can see the change it is asked to make** (Ben, 2026-12-02). The model holds the field and the constants, and names no rule about which moves are legal: the service's `Save` decides that, with a switch over `StateID.Transition()`. `Relay.StateID` and `UserConnection.StateID` are the pattern. The schema marks the field `Required` with an `Enum`, because an enum alone admits the empty string, and reads it through `GetStringOK` with no setter, so no form can write it. `UserConnection.Status` became `StateID` in BUG-006079, and upgrade slot 43 renamed the stored `status` field.

## A MerchantAccount with an empty state is a finished account

`MerchantAccount.StateID` is `PENDING` while onboarding at the payment provider is unfinished, and `READY` once it is done (BUG-006128). An empty state is neither: it belongs to a record saved before states existed, and every such record had finished whatever setup it ever would. So `IsPending()` tests for `PENDING` alone, and every list of usable accounts filters with `NotEqual("stateId", PENDING)`, which MongoDB also matches on a record with no `stateId`. Upgrade slot 44 writes `READY` on every Stripe Connect record without a state, but slot upgrades run after the domain is already serving, so the readers must not depend on it.

- **`NewMerchantAccount` leaves the state empty.** Every load decodes into it, and a document with no `stateId` leaves the field as the constructor set it, so a `PENDING` default would make every older record read as unfinished. The service sets `PENDING` itself when it creates a Stripe Connect record.
- **`Save` stores an empty state as `READY`.** Slot 44 covers only Stripe Connect, and a direct-Stripe record has no onboarding, so nothing else would give it a state, and the schema's `Required` would refuse every save of it.
- **The schema marks `stateId` `Required` with an `Enum`, and has no setter,** so no form can write it. Only `service.MerchantAccount` writes it, and `Save` refuses any move but empty to either state and `PENDING` to `READY`.
- **An import keeps `PENDING` only when the export says so,** and marks everything else `READY`, because an older server exports no state.

## A `Relay` built without `NewRelay` reads as switched on

`Relay.IsActive` means "the state is not `OFF`", and a `delta.String` that was never set reads as `""`, so a `Relay{}` literal counts as switched on. `NewRelay` sets `OFF`. The relay catalog in [../tools/dataset/relays.go](../tools/dataset/relays.go) is a list of `Relay` literals, so it sets `OFF` on every row in one loop, and `TestRelays_EveryEntryIsUsable` pins it. The sync does not rely on that: `newCatalogRelay` in [../service/relay_catalog.go](../service/relay_catalog.go) builds each domain's copy with `NewRelay` and copies only the inbox and the five catalog details (`SetCatalogDetails`). `HasCatalogDetails` compares those five and nothing else, so a new catalog field goes into both methods and into `RelayFields()` together.
