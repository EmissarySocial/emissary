# consumer — Notes for AI Agents

See [README.md](README.md) for what this package is: the worker side of the [Turbine](https://github.com/benpate/turbine) queue. Each task name in [consumer.go](consumer.go) dispatches through a `With*` wrapper into a handler function; the wrappers are the package's real architecture.

## Every handler must assume it will run again

Turbine retries any task that returns `queue.Error` or `queue.Requeue`, so handlers must be idempotent. Two mechanisms do most of the work: `WithSession` runs the handler inside `factory.WithTransaction`, and returning a `queue.Result` with a non-nil `Error` aborts that transaction — a failed attempt rolls back its own writes, so the retry starts clean. When a handler deliberately commits partial progress and retries anyway (see the `closeTask` helper in [importItems.go](importItems.go), which records the item's outcome then returns `queue.Requeue(0)`), it must make that progress durable state the next run keys off, not in-memory bookkeeping.

## Result semantics: Failure is permanent, Error is retryable

`queue.Failure` means "retrying can never help" (malformed args, invalid ObjectID); `queue.Error` means "try again later"; `queue.Ignored` means "not my task". `WithSession` returns the handler's own result, status included, through `withTransactionResult`. The transaction still rolls back on any result that carries an error, but the verdict travels in a variable outside the transaction callback, never through the transaction's return value. Until 2026-10-02 the wrapper rebuilt the result from the error alone, so every `Failure` came back as an `Error` and was retried eight times over about four hours before anything was reported. The variable also means a callback the Mongo driver re-runs reports its last attempt, and a handler that succeeded but whose commit failed is retried as an `Error`. The [utilities.go](utilities.go) `requeue(err)` helper maps derp error classes for HTTP-backed tasks: 429 → `queue.Requeue(delay)`, other 4xx → `Failure`, everything else → `Error`. Misclassifying a permanent error as retryable leaves a task looping in the queue forever.

## A permanent failure ends the task SUCCESSFULLY, because `Failure` still reports

Turbine reports a task's error exactly once, when the task fails: a `queue.Failure`, or a `queue.Error` whose eight retries have run out. The retries themselves are silent. So `requeue(err)` on a transient fault costs one record only if all nine attempts fail, but classifying a permanent error as `Failure` stops the *retry* but not the *reporting* — the same defect is re-filed on every cycle, which is how one signature became the largest single error class on the server (BUG-148). A failure that is understood and permanent must return `queue.Success()` after a `log.Debug`, exactly as the document loop in [pollFollowing-record.go](pollFollowing-record.go) does with `continue`. Use `requeue(err)` only where reporting is still wanted.

`actorLoadResult` is the worked example: 429 → `requeue` (the host is throttling, not this record), any other 4xx → mark the Following and return Success, everything else → `queue.Error`. The 429 check must come **first**, because `derp.IsClientError` is `400 <= code < 500` and therefore covers 429 too.

**`derp.Wrap(nil, …)` is NOT nil, and `derp.IsNil` does not catch it.** It builds an `Error` whose `Code` is `ErrorCode(nil)`, which is `0`, carrying no details and no wrapped value — so a `derp.Report` reached on a success path files a record with nothing in it to identify. `CrawlContext` did that 301 times in seven days (BUG-150) because it tested `context.IsCollection()` before it tested `err`. Settle `err != nil` first, and use `derp.WrapIf` anywhere the error may legitimately be nil. Status code `0` in the error log means this and nothing else.

**A remote answering HTML to an ActivityPub request is a 502, not a 4xx.** `remote.Transaction.decodeResponseBody` hands a 2xx it has no decoder for (HTML, plain text, or an unrecognized type) to `undecodableResponse`, which wraps it with `derp.WithBadGateway()`. `derp.Wrap` applies its options *after* computing the inner code, so the 502 wins over the 200 underneath, and `remote.IsUndecodableResponse` recognizes the result. A JSON or XML body that fails to parse is still a 500. Before remote v0.27.0 the HTML case was a 500 too, so older error-log records carry that code. This is the largest single error class `CrawlContext` produced, and `derp.IsClientError` matches none of it — the same trap as the dead-domain rule below, arriving from the opposite direction.

## An outbox item that is already an object is not fetched again

`loadOutboxItem` in [pollFollowing-record.go](pollFollowing-record.go) fetches a reference but uses an inline object as it came, when it has an `id` and a `type` and shares the Actor's origin. `Document.Load` always fetches by ID, even for a map, and Bridgy Fed's `/internal/` item IDs answer `301` to a web page whatever the `Accept` header says, so fetching them logged an HTML error on every poll (BUG-245). A cross-origin or incomplete inline object is fetched, so a server vouches only for its own documents.

## Polling has two clocks, and they own different questions

`Following.NextPoll` answers **"how often do we check this source?"** — a cadence, in hours. Turbine's task retry answers **"did that one HTTP call blip?"** — recovery, in minutes. Keeping them separate is deliberate; the two used to be conflated in an exponential backoff written onto `NextPoll`, at a 1m–256m timescale that matched neither the sweep nor the 24-hour poll interval (BUG-148).

So `PollFollowing_Record` ends **every** completed attempt by writing the cadence: `SetStatusPollSuccess` on success, `SetStatusPollFailure` on any failure, `SetStatusGone` on a `410`. Success and failure both set `NextPoll` one poll interval ahead — a failure uses the *same* cadence as a success, on purpose. Only a `429` hands anything back to turbine, via `requeue`, because a rate limit is the host's throttle and not this record's fault. `FAILURE` exists to tell the owner the feed is broken; it never changes how often we check.

**The poll interval is decided by the Following's `Method`, and is not stored.** `service.pollHours` returns 720 hours (30 days) for an ActivityPub Following, whose posts arrive through the inbox, and 24 for everything else. The record once carried a `pollDuration` field with two writers that disagreed: the `Accept` handler wrote 30, meaning hours, and `Following.Save` wrote `24 * 7 * 30` under a comment that said 30 days. Every accepted follow was polled every 32 hours for as long as that lasted (BUG-183 §16). Stored documents still carry the old key, and the decoder ignores it. Do not add the field back; change the constants in [../model/following_constants.go](../model/following_constants.go). The sweep runs every hour and a poll stamps `LastPolled` when it ends, so a 24-hour interval is read every 25 hours in practice.

**A dead domain never answers 4xx.** It answers DNS failure, connection refused, TLS handshake failure, or timeout, and `derp` reports all of those as 500. So `derp.IsClientError` is the wrong gate for "did this attempt complete?" — an earlier cut classified only client errors and left exactly the dead-domain case touching the record at all, churning an error-log entry every sweep forever. `actorError` now records **every** completed attempt and reserves `derp.Report` for the non-4xx ones, which are the unexpected ones.

**Three problem states, and they are not interchangeable** (see `FOLLOWING-STATUS-LIFECYCLE.md` in emissary-specs). `FAILURE` is any failed poll, at the normal cadence. `PAUSED` is 30 days without a successful retrieval **plus** 5 consecutive failures, via `SetStatusPollFailure` → `isUnresponsive`; it backs off to a 90-day `NextPoll` and is deliberately *not* excluded from `pollableCriteria`, because that quarterly retry is the only automatic way back — BUG-148's Defect B was a run of 401s caused by *this server's* own bug, and an abandonment that could not undo itself would have made those follows unrecoverable. `GONE` is an explicit `410` only, via `SetStatusGone`; it *is* excluded from polling, by status and never by a far-future date, and nothing but a `410` earns it — a `401`/`403` is a refusal, not evidence. `LastPolled` is what measures "how long has this been broken", so **it must never be stamped on a failure**: its meaning is "last RETRIEVED", and stamping it on failure silently makes every record look freshly healthy. `BLOCKED` is the user's own block rule (R8), is also excluded from polling, and is the *only* status `Following.Save` refuses outright.

Two more rules fall out of this, and both are easy to break:

**A handler cannot advance `NextPoll` and return `queue.Error` in the same run.** `WithSession`'s transaction is aborted by any result carrying a non-nil `Error`, so the write is rolled back. That is *why* the permanent-failure branch returns `queue.Success()` — the mark, not the return value, is what stops the loop, and a `Failure` would discard the mark and report the error anyway.

**The sweep enqueue must keep its `queue.WithSignature`.** Turbine's retry chain runs up to ~4h15m (`RetryMax` 8, `2^n` minutes) which **outlasts several hourly sweeps**, so without the signature a sweep queues a second task for a Following whose first one is still retrying. The signature is keyed on the FollowingID and nothing coarser — see `pollFollowingSignature`. A feed's task is signed by its address (`pollFeedSignature`), for the same reason. Storage frees it on completion (`onTaskSucceeded` and `onTaskFailure` both `DeleteTask`), so it can never permanently block a record.

The escalating backoff still exists, and still belongs to `SetStatusFailure` — but only on the **connect** path, where someone just clicked "follow" and is watching the badge. Do not reuse it for polling.

## A poll of a feed goes to `FeedReader`, and a `DO-RESUME` record connects again first

`PollFollowing_Record` has two branches ahead of the ActivityPub poll (emissary-specs RSS-REINCARNATED §1.7 and §1.10).

- **A Following whose status is `DO-RESUME` is saved, and the poll ends.** `Following.Save` connects it again, which is what finds the feed that a web page links to, and the connection queues its own first poll. Upgrade slot 51 writes that status on every failed or paused Following that is not ActivityPub. A save that is refused, such as one for a blocked actor, is recorded as a failed poll, so the record does not come back on every sweep.
- **A Following that is not ActivityPub is offered to `FeedReader.Poll`.** It answers FALSE for an address that is not a feed, and the ActivityPub poll runs as before. Its errors go through `actorError` like any failed load: a 410 marks the Following `GONE`, and a 429 requeues.
- **A feed sets its own wait.** `pollSuccess` schedules the next poll with `SetStatusPollSuccessAfter`, using the wait that `FeedReader` returns. The method still decides the interval of every other Following.

## The followers of one feed are polled by one task, which fetches the feed once

**A stalled load is restarted by its own `CheckFollowingLoad` task, not by the sweep.** The service queues one for ten minutes after each load begins, signed by the FollowingID, and it calls `Following.CheckLoad`, which restarts or fails that one load and recounts its Folder (see [../service/AGENTS.md](../service/AGENTS.md)). It polls nothing.

**`RecountFolderLoading` runs outside a transaction, and must stay there.** A status write inside a transaction queues it to recount one Folder's loading Followings after the commit. It opens a plain session, as `Shuffle` does, because the Folder may never be written inside a transaction (see [../service/AGENTS.md](../service/AGENTS.md)). Its priority is 16, so a Folder's spinner stops soon after its first posts arrive.

**`RecountUser` runs inside a transaction, unlike `RecountFolderLoading`.** It recounts one User's Followers, Followings, and Rules after a commit, and the transaction is what makes two recounts conflict instead of storing the older number (see [../service/AGENTS.md](../service/AGENTS.md)).

The sweep runs every hour (Ben, 2026-12-20). `PollFollowing_Index` queues a `PollFollowing-Record` for each due Following, except a feed's followers: those it groups by `ProfileURL`, the feed's actor id, and queues one `PollFollowing-Feed` per feed (`pollFeedURL`). An ActivityPub Following, a `DO-RESUME` one, and one that has not connected are never grouped.

- **The feed task fetches, and each follower's task files.** `PollFollowing_Feed` calls `FeedReader.Refresh`, which fetches the feed when it is due and stores its items, and then queues a `PollFollowing-Record` for each due follower (`Following.RangePollableFeed`). Those polls find the feed not yet due, so they make no request. An address that turns out not to be a feed is queued the same way, and each follower's own poll then tries ActivityPub.
- **A failed fetch is recorded here, on every follower, and reported once.** Queuing the followers instead would make each of them fetch the feed again. A 429 requeues the feed task and touches no Following, as `actorError` does for one.
- **The signature is what stops two servers fetching one feed together.** It is stored with the task, so only the database decides. Without the grouping, the followers' tasks ran at the same moment, each found the feed due, and each fetched it.

## A hidden profile's follows of people are paused, and nothing is fetched for them

A hidden profile is not part of the social web, so its actor document answers 404 and no peer can fetch the key that signs its requests (BUG-159). A peer that verifies signatures refuses every fetch it signs, so `PollFollowing_Record` and `ConnectPushService` call `Following.PauseWhileHidden` before fetching anything. For a hidden User, that moves `NextPoll` one interval ahead and leaves `Status`, `LastPolled`, and `ErrorCount` alone, so the record carries on as it was once the User goes public. Nothing is sent to the peer either: an `Undo` signed with that key could not be verified.

**A feed keeps polling, and a record of unknown kind does not.** Only `Method == POLL` is known to be a feed. A record whose method is empty never connected, and the only way to learn what it is would be the signed fetch that fails, so the poll treats it as a person. `ConnectPushService` is the exception, because classifying is its job: it pauses a record already known to be ActivityPub before fetching, and otherwise fetches and pauses only when the document has an inbox. The service refuses the same follows when they start: `Following.Follow`, `connect`, and the DO-RESUME save all return the hidden-profile validation, and a hidden User's edit of a FAILURE, PAUSED, or GONE record is saved without reconnecting.

## The reply-tree crawlers must stay bounded — every safeguard is important

The reply graph is remote-controlled data: a hostile server can invent replies without end, and cycles (self-replies, mutual replies, an ancestor listed in a `replies` collection) happen by accident. The crawl tasks are [crawlContext.go](crawlContext.go), [crawlUpReplyTree.go](crawlUpReplyTree.go), and [crawlDownReplyTree.go](crawlDownReplyTree.go), whose state and limits are in [crawlThread.go](crawlThread.go). Without these limits, the production queue once accumulated millions of `CrawlDownReplyTree` rows.

- **One task holds a whole down-crawl, so no server has to share a count with another.** The task loads replies for `crawlRunTime`, writes what is left into its own arguments (`pending`, `forced`, `failed`, `taken`, `pauses`), and requeues itself. The queue hands a stored task to one server at a time, and a run that crashes starts again from the count it was given. Do not go back to a task for each reply: a limit on each level multiplies, and an equal share of a budget starves the one large branch that an ordinary thread has.
- **The requeue is a change to the `args` map in place.** `queue.Requeue` stores the same map that the handler received, so `writeArgs` must change that map and not a copy. `TestCrawlDownReplyTree_RequeueKeepsArguments` pins this.
- **A crawl takes at most `maxCrawlReplies` (1,000) replies, and `maxCrawlRepliesPerDocument` (500) from one document.** Both are well above an ordinary thread of a few hundred, which loads whole whatever its shape or depth. Repeated URLs count too, so a page of repeats cannot continue for free. `CrawlContext` reads at most `maxCrawlReplies` documents from a context collection.
- **A run must end well inside the queue's 8-minute lock,** or a second server starts the same task. That is why `crawlRunTime` and `crawlCollectionTime` are short: one more reply can add up to a minute for each request that times out.
- **A failure never ends the crawl.** A rate limit waits as long as the host asks, up to `maxCrawlPause`. A server error goes in `failed`, which is tried again after `crawlRetryDelay`. The two share `maxCrawlPauses`. Any other client error skips the reply.
- **`ascache.FromCache` stops the crawl at a document it has already seen, and `forced` exempts the ones it must follow anyway.** The up-crawl's own `Load` has just cached the first document (`"force"`), and a reply that failed on its collection was cached before the failure. Without the exemption, every crawl ends at its first document.
- **A stored task with neither `"force"` nor `"pending"` loads its one reply and follows nothing.** Older versions stored one such task for each reply. Starting a crawl from each would multiply the total again.
- **`CrawlUpReplyTree` climbs one document at a time, and `maxCrawlDepth` ends the climb.** `queue.WithSignature` on each crawl task collapses crawls that start at the same document.
- **The reply URLs may name any host.** The limits are the only protection: a crawl loads at most 1,000 replies, one at a time, and tries one that fails at most five times, with an hour between. Each post from a followed account can start another crawl.

**A crawl that has nothing to follow is never started, but each reply is still loaded** (Ben, 2026-12-20). `SaveNewsItem` starts `CrawlContext` only for a post with a `context` or an `inReplyTo` (`hasThreadLinks`), so a feed item starts nothing. `repliesAreEmpty` ([crawl_replies.go](crawl_replies.go)) stops the up-crawl's seed, and each down-crawl after its `Load`, when the document's replies are absent or embedded and empty; a link, a count above zero, or a page with a `next` may hold replies and is crawled. It reads only what the document holds, because any getter on a bare URL loads it. Do not move the check up to skip loading a child reply: that load is what caches the reply, and thread views read replies from the cache.

## The domain factory comes from the "hostname" task argument

`getHostnameFromArgs` in [utilities.go](utilities.go) resolves the factory for `WithFactory` and everything stacked on it. It reads `"hostname"` first, then the legacy `"host"` name, then falls back to the hostname of an `"actor"` URL; values may be bare hostnames or full URLs and are normalized with `uri.Hostname()`. New producers always pass `"hostname": factory.Hostname()`. The `"host"` fallback exists so tasks persisted under the old argument name still drain — removing it strands any such rows still in the queue, so confirm the stored queue is empty first.

## A missing hostname is `Failure`, an unknown hostname is `Error`

`WithFactory` hard-fails when no hostname argument exists (no retry can supply one) but returns a retryable `Error` when `ByHostname` misses — the domain may simply not be loaded yet (config reload, another node). Keep that asymmetry.

## Tasks enqueued from inside a handler go through `postcommit.Publish`

`WithSession`'s transaction carries the post-commit spool (see the repo-wide rule in [../AGENTS.md](../AGENTS.md)): chained tasks like `PollFollowing-Record` from [pollFollowing-index.go](pollFollowing-index.go) or `ImportItems` from [importStartup.go](importStartup.go) are released to the queue only after the enclosing transaction commits. A direct `queue.NewTask` from inside a handler can run against data the commit has not made visible yet. The `Schedule*` tasks use the queue directly because they run outside any transaction.

## `PublishRealtimeMessage` only works in-process — producers must use `queue.WithInline()`

The task ([publishRealtimeMessage.go](publishRealtimeMessage.go)) delivers to `factory.RealtimeBroker()`, which holds this process's live SSE sockets. A stored, retried, or cross-node run would nudge nobody. Topics travel as the integer constants from [../realtime/constants.go](../realtime/constants.go), so never renumber them.

## Every StreamSource sync is one task at priority 16

`SyncStreamSource` covers both triggers, the **Sync Now** button and the webhook, at priority 16. The two differ only in the signature, which is a publish option, not a task name (see [../service/AGENTS.md](../service/AGENTS.md)). So the priority alone does not make a webhook sync immediate: turbine will not run a signed task from memory, so it still waits for the storage poller. Until 2026-09-24 the webhook ran under this name at 256 and Sync Now under `SyncStreamSourceNow` at 16. A leftover `SyncStreamSourceNow` row now reaches no handler and is ignored.

`SyncStreamSourceAttachment` downloads one file that a synchronized page links to. It runs through `WithFactory` and a plain session, deliberately **not** `WithSession`: a download can outlast MongoDB's 60-second transaction limit, and a retried transaction would download the file again. It is also at priority 16 and signed per attachment. The StreamSource status hooks ignore it, because it writes only its own Attachment (see [../service/AGENTS.md](../service/AGENTS.md)).

A missing case in `PreProcessor` is silent: the name falls through, `Priority` keeps its `-1` sentinel, and `prepareTask` swaps in the queue default. So a test asking "is the priority low enough?" passes against `-1` and proves nothing. Assert the exact value.

## Search index tasks are stored, and the rebuild runs outside a transaction

`SearchIndex-User`, `SearchIndex-Stream`, and `SearchIndex-Remove` ([searchIndex.go](searchIndex.go)) each write one object's records, through `WithSession`. `SearchIndex-UserStreams` and `SearchIndex-Rebuild` run through `WithFactory` and a plain session, because a prolific author's Streams, or a rebuild batch, can outlast MongoDB's 60-second transaction limit. All five are priority 64, so a restart cannot lose them. A rebuild batch that fails returns `queue.Failure`: it has already written the error to the Domain for the admin, who starts the rebuild again, and a retry would report it twice. How the rebuild works is in [../service/AGENTS.md](../service/AGENTS.md).

## `DeleteAttachmentFiles` removes files after the record's delete commits

It is published by `Attachment.Delete`, so it exists only once the delete has committed (see [../service/AGENTS.md](../service/AGENTS.md)). It runs through `WithFactory` and a plain session, as `SyncStreamSourceAttachment` does: it writes no record, and a storage call can outlast MongoDB's 60-second transaction limit. A storage failure is `Error`, because the handler is safe to repeat. Its priority is 512, which also keeps it in the database, where a restart cannot lose it.

## `ReceiveActivityPub-Reaction` loads past the failure memo, and ends quietly

The inbox publishes this task when a boost or like names a post that would not load (BUG-350, and [handler/AGENTS.md](../handler/AGENTS.md)). It runs seconds after that failed attempt, while `ascache`'s failure memo still answers a normal read with a 502 that carries no response. So the task loads with `ascache.WithWriteOnly()`, which skips the memo, and can tell a web page from an outage.

`reactionLoadResult` follows the Success-not-Failure rule above: a 429 is rescheduled, a 4xx or a 2xx that is not ActivityPub ends the task as a success, and anything else is a `queue.Error` on turbine's default retries, about four hours. A boost whose post's server stays down longer than that is lost, by decision (Ben, 2026-11-28). The task loads its own Following instead of using `WithFollowing`, because a Following deleted since the delivery must end the task and not retry it.

## New tasks need a case in `PreProcessor` too

[preprocessor.go](preprocessor.go) assigns a priority only when `task.Priority == -1`. `Consumer.OnPublish` runs it on every task that enters the queue, which is the only thing that applies the table: from 2026-09-19 (`7faddd0cf`) until 2026-11-26 the hook returned nil, so every task ran at the queue's default of 16 and none waited in storage. `TestConsumer_PrioritiesReachTheQueue` publishes through a real queue to pin the wiring. Priorities ≤ 32 may run immediately when the queue is idle; anything at 64 or above is always written to storage first. A delivery-style task without a case here gets no tuned priority, and a task whose name is not in the [consumer.go](consumer.go) switch returns `queue.Ignored()` silently — renaming a task name (or its argument names) strands already-queued rows unless a fallback drains them, which is exactly why the `"host"` fallback exists.

## Scheduling is idempotent via task signatures

`scheduler_MakeDailyTasks` / `scheduler_MakeHourlyTasks` in [schedule.go](schedule.go) publish with `queue.WithSignature("DAILY:<date>" / "HOURLY:<hour>")`, so repeated boots and the daily re-priming cannot double-schedule. Any new recurring task should either ride these batches (as the per-domain tasks in [scheduleDaily.go](scheduleDaily.go) do) or carry its own signature. `ScheduleStartup` is published on every boot, by every node, and is where one-time migrations go; today it queues the Stripe Connect repair ([BUG-179](../../emissary-specs/bugs/_done/BUG-179-Stripe-Connect-Webhook-Secret-Never-Stored.md)). It carries no signature itself, so anything it publishes must carry its own signature per domain, or two nodes booting together run the same migration twice. `RepairStripeConnect:<hostname>` is the example: two concurrent repairs would each register a Stripe webhook endpoint, and one of them would be left failing forever.

## `RecycleDomain` is a mass purge — treat it with respect

[recycle.go](recycle.go) hard-deletes every record soft-deleted more than 30 days ago across all of `factory.Collections()`, nightly. Most partial indexes filter on `deleteDate: 0`, which excludes exactly the rows this queries, so each collection is a COLLSCAN — that is why `queries.Recycle` runs under a generous timeout and why the loop reports-and-continues instead of failing fast (one chronically slow collection must not starve the rest; keep that structure). On a database with old accumulated soft-deletes, the first run is large and irreversible. Federation side effect: once a soft-deleted Stream is purged, peers get a 404 instead of a Tombstone.

## Notification retention is uniform and the per-user cap lives in the daily task

[purgeNotifications.go](purgeNotifications.go) ages out read and unread notifications alike at 90 days (deliberate — do not "fix" unread being purged) and then trims each User to `notificationCapPerUser` (2000) as a flood backstop, deleting read rows before unread. The cap is enforced here, in the daily task, and NOT in the notification hot path — that placement is a decision (see `emissary-specs/NOTIFICATION-FLOOD-CONTROL.md`), not an oversight. `PurgeOverCap` treats a non-positive cap as disabled so a misconfiguration cannot wipe the collection.

## `PurgeNewsFeed` removes every newsfeed row older than 180 days, outside a transaction

[purgeNewsFeed.go](purgeNewsFeed.go) runs daily for each Domain and hard-deletes each User's NewsItems whose `createDate` is older than `newsFeedRetention`, read, unread, and muted alike (Ben, 2026-12-28). Bookmarks and likes are kept by URL, not on NewsItems, so the purge does not touch them. A list of either must load a post by its URL when it has no NewsItem, as `GetFavourites` does.

- **No transaction.** It is registered with `WithFactory` and opens a plain session, because the first run on an old database can outlast MongoDB's 60-second limit. A partial or repeated run is harmless.
- **The retention must outlast `service.NewsItemPollHorizon` (90 days).** Every poll re-reads each item still in its source, and a purged row is not found by `LoadByURL`, so it would come back unread. The horizon keeps items published more than 90 days ago out of the newsfeed; `TestNewsFeedRetention_OutlastsThePollHorizon` pins the pair.
- **An undated feed item ages like any other.** `FeedReader.saveItem` dates it by its first caching and keeps that date on every later fetch (`feedItemPublished`). An outbox activity with no `published` does not age: `asnormalizer` dates it by each cache write, so one still among an actor's last 24 activities after 180 days comes back unread after each purge. Mastodon and GoToSocial date their activities.
- **One User's failure is reported, and the rest still run.** The task returns an `Error` at the end when any User failed.

## `SendNotificationEmails` runs outside a transaction, and never returns one User's failure

[sendNotificationEmails.go](sendNotificationEmails.go) runs once an hour for each Domain and emails every User who is owed a list of unread notifications (emissary-specs NOTIFICATION-IMPROVEMENTS §1.7). Three rules hold it together:

- **No transaction.** It is registered with `WithFactory` and opens a plain session. Inside `WithSession`, one failed User would roll back every claim made in the run while the emails already sent stay sent, and every one of those Users would be mailed again an hour later. A transaction would also turn a lost claim into a write conflict, which reruns the whole handler.
- **The claim comes before the send.** `Notification.EmailUnread` moves the User's watermark with one conditional update, and sends only if that update matched. Two servers running the task at the same moment therefore send one email between them. A failed send moves the watermark back.
- **One User's failure is reported, and the task still succeeds.** Returning the error would retry the Domain. The error names the User by ID, never by email address.

A Domain with no SMTP connection is skipped before anything is claimed, so its Users get their email once it is configured.

## A task that writes a whole collection runs outside a transaction

`Shuffle` ([shuffle.go](shuffle.go)) gives every SearchResult on a Domain a new random `shuffle` value once an hour, with one pipeline `UpdateMany` (`queries.Shuffle`). It is registered with `WithFactory` and opens a plain session. Inside `WithSession`, every write would stay uncommitted until the last one, pinned in the database's cache, and a run longer than MongoDB's 60-second transaction limit would be aborted and start again. Until [BUG-003415](../../emissary-specs/bugs/BUG-003415-Shuffle-Rewrites-Every-Record-One-Round-Trip-At-A-Time.md) it did exactly that, with two round trips per record. Three more rules hold:

- **Only SearchResults are shuffled.** Nothing reads a shuffled order of Streams, so `model.Stream` no longer has the field. Bandwagon's search pages are the readers, through `SearchBuilder.ByShuffle` and `AfterShuffle`.
- **A partial or doubled run is harmless.** Every value is random, so a run that stops halfway, or two servers running at once, still leaves a shuffled collection. The task needs no signature beyond the hourly batch's.
- **Each Domain starts at its own minute.** `hourlyOffsetSeconds` hashes the hostname into the first fifty minutes of the hour, because every Domain shares one database server. Use it for any new hourly task that writes a whole collection.

A new SearchResult sorts after every shuffled one until the next run: the service starts it near `math.MaxInt64`, and shuffled values stay below 2^53 (`TestShuffleRange_NewRecordsSortLast`).

## Import fetches are origin-gated — the rule lives in service/AGENTS.md

[importStartup.go](importStartup.go) skips cross-origin documents at item creation and [importItems.go](importItems.go) re-checks `uri.NotSameOrigin` at the fetch sink so the user's source-scoped OAuth Bearer token can never travel off-origin. The full reasoning (and the service-side gates) is in [../service/AGENTS.md](../service/AGENTS.md) — keep both check sites; the duplication is belt-and-suspenders, not redundancy.

## Outbound delivery filters through the sending actor's rules

`WithSender` in [wrappers.go](wrappers.go) binds the send locator with `BoundToSender(args["actor"])` so recipient resolution respects the sender's block rules, and constructs the hannibal sender with `AllowPrivateIPs` from the server factory — FALSE in production, true only for local/dev federation on a private network. Both `Outbox:SendTo*` task names come from `hannibal/sender` constants; use the constants, not string literals.

## Delivery tasks run outside a transaction, and are routed by the sending actor

`Delivery:FanOut` and `Delivery:Send` are hannibal's delivery pipeline, and `Outbox2-Email` is its email recipient. [delivery.go](delivery.go) runs all three through `WithFactory` and a plain session, deliberately **not** `WithSession`: a send makes an HTTP request, a fan-out over a large follower list can outlast MongoDB's 60-second limit on a transaction, and none of them writes to the domain database. The pipeline is built once per task by `Outbox2.Pipeline`, bound to the actor in the task's `actor` argument, because its lookups run on that task's session.

A send task carries no `hostname`, so `getHostnameFromArgs` finds its domain from the `actor` URL. Keep that argument's name. An `Outbox2-Email` task names its recipient by `followerId`. Its `address` argument is read only from tasks queued before BUG-372, the same kind of drain fallback as `host`, and a task with neither is a `Failure`. A fan-out is priority 16, so that it runs promptly after its commit; sends and emails are 256, so that a large fan-out cannot delay user-facing work. Hannibal sets the retry count and the one-day backoff cap on each send task when it queues it.

The legacy `Outbox:SendToAllRecipients`, `Outbox:SendToSingleRecipient` and `Outbox-Publish` tasks are still registered. Search results, an account's `Move`, the identity verification message, and the legacy outbox still queue them. Accepts, Rejects, Follows, Undos of a Follow, and a Stream's rebroadcasts go through `Outbox2.Send` and the pipeline.

## The lifecycle hooks run for EVERY task, so each one checks the task name first

`OnSuccess`, `OnError`, and `OnFailure` in [consumer.go](consumer.go) are called by turbine for every task in the system, not only the ones that care. A hook that skipped its `task.Name` check would send every success in Emissary looking for a `StreamSource` record. `SyncStreamSource` is the only task that acts on them today.

Those hooks are also the **only** place a `StreamSource` status can be written, and the reason is invisible from either side: `WithSession` aborts its transaction when a handler returns an error, so a status written inside the failing attempt is rolled back with it. The hooks run after the transaction has settled and open their own session — see [../service/AGENTS.md](../service/AGENTS.md).

## `consumeSafely`'s panic path reaches no hook

turbine recovers a panicking task in `consumeSafely`, which has no `Consumer` value — it was lost when the stack unwound — so it passes `nil` and no lifecycle hook fires. A task that panics therefore records no status anywhere. Any handler whose status the user reads must not panic; return a `queue.Result` instead.

## `SendDeleteQuoteAuthorization` sends even when it cannot find the quoting actor

Rejecting a quote deletes its CollectionItem at once and queues this task ([sendDeleteQuoteAuthorization.go](sendDeleteQuoteAuthorization.go)) to tell the quoting server. Nothing stores who quoted, so the task loads the quote post and reads its `attributedTo`. `retryQuoteLookup` sorts the failures: a 429 requeues, any other 4xx sends the `Delete` to Public and the author's followers alone, and everything else returns `queue.Error` before anything is sent. The 4xx branch must not become a `Failure`: a deleted quote post is the ordinary case, and the followers still need the `Delete`. The task carries the whole QuoteAuthorization as strings, because the item is gone when it runs and the Stream may be gone too.

## `ReceiveActivityPub-SharedInbox` holds one relayed activity, and trusts only who delivered it

The Application actor's inbox publishes one task for every activity that a followed relay delivers ([../handler/AGENTS.md](../handler/AGENTS.md)). Its arguments are `hostname`, `sender`, and `activity`. The inbox has already verified the delivery's signature and confirmed that `sender` is a relay that accepted this domain's Follow, so the consumer does not repeat either check. The consumer proves who wrote the activity with `proof.Verify` (`relayedAuthor`), and so far keeps nothing. Three steps are marked to build: apply the server-wide rules, record the content's tags, and find the local users who should get an inbox item or a newsfeed post.

- **`sender` says who delivered the activity, and only the proof says who wrote it.** `relayedAuthor` returns the author that the activity's FEP-8b32 proof names, and an activity with no proof, a bad one, or a key on another origin is dropped with `Success`, never retried and never reported, because a relay can forward anything. A 429 is requeued and a server error is retried. Whoever builds the rest must apply the admin Block, Mute, and Label rules to that author and to the relay, since an accepted relay on a domain that was blocked later is still queued.
- **`sender` is the key's id cut at the `#`.** A server that publishes its key at a path, as GoToSocial does, gives a `sender` that is the key's URL and not its actor's. Match it to a Relay with that in mind.
- **N subscribed relays deliver each post N times,** and several domains on one installation each receive their own copy. Nothing dedupes them yet (RELAYS §3.1).
- **The priority is 512,** behind deliveries and emails at 256, so a busy relay cannot delay a User's own posts. It also keeps every task in the database, where a restart cannot lose it and where a full relay's traffic accumulates if the consumers fall behind.


## The two Delete tasks remove what the inbox only queued

The inbox answers a Delete before removing anything ([../handler/AGENTS.md](../handler/AGENTS.md)). `ReceiveActivityPub-DeleteAccount` ([receiveActivityPub-deleteAccount.go](receiveActivityPub-deleteAccount.go)) removes an actor's Followers, marks its Followings GONE with their newsfeed rows, and drops its cache copy. `ReceiveActivityPub-DeleteObject` ([receiveActivityPub-deleteObject.go](receiveActivityPub-deleteObject.go)) removes newsfeed rows, CollectionItems, Notifications, and cache copies that name the object. Both carry only `hostname`, `actorId`, `objectId`, and `verified`.

- **An unverified task acts only when the origin says the thing is gone** (`isGoneAtOrigin`). It fetches past the cache (`ascache.WithWriteOnly`, `WithMinAge(0)`) and reads the status the origin returned: 404, 410, or a Tombstone is gone, and 403 is gone only for an account. A local refusal carries no response and is never gone, since the SSRF guard answers 403 itself. The account task signs as the application, because a hidden User's signature draws a refusal that could be a 403.
- **A verified object task acts only when the signer owns the object:** the same origin, and every cached copy's `attributedTo` and `actor` empty or naming the signer (`isOwnedBy`).
- **A 429 requeues, and a 5xx or transport failure is an `Error` until the final attempt, which ends in `Success`** (`originRetryResult`, `isFinalAttempt`). A Delete is not worth a report when its origin stays down.
- **The account task waits an hour at priority 512; the object task runs at once at 64.** An account's Delete reaches every inbox on the Domain that knew it, so the delay and the signature (`<task>:<hostname>:<actorId>`) fold those copies into one task. Verified and unverified tasks share a signature, so the first one queued decides.
- **The object task does not remove a Stream's announces.** `DeleteAny` at the stream inbox does, and needs them to find what to re-announce.
