# user-settings — Notes for AI Agents

See [README.md](README.md) for what this template does. Template rules that span folders are in [../AGENTS.md](../AGENTS.md).

## Push notifications are wired by a script, not the form

The `notifications-form` action draws [notifications-push.html](notifications-push.html) before its `edit` form, and that script connects the form's `push-device-toggle` to the browser's Web Push subscription.

- **The toggle's id must stay an `id:` field.** The script finds `id="push-device-toggle"`. As a `path:`, the toggle widget makes its own id (`toggle-<path>-<value>`), and the wiring silently stops finding it.
- **The script polls for the toggle.** Its `view-html` runs before the form exists, so it waits for `role="switch"` and the toggle's hidden input, or an early state change is lost.
- **The toggle is browser state, applied on Save.** It is not a schema field. The script sets it from the real subscription and acts on Save, because `Notification.requestPermission()` needs that click. Save is an htmx request, so the script listens for `htmx:beforeRequest` from the toggle's form.
- **Send the toggle's events through hyperscript.** The widget's state changes on `setTrue` and `setFalse`, fired with `_hyperscript.internals.runtime.triggerEvent`, because `on` handlers do not reliably catch a plain `dispatchEvent`.
- **409 retries once, 403 never.** A 409 means the browser's endpoint belongs to another user, so the script unsubscribes and subscribes once more. A 403 means the server refused the endpoint (`WebPush.EndpointIsAllowed`), and subscribing again would destroy a good subscription.

## A hidden profile is told why, in place of a new follow

A User whose profile is hidden cannot follow people (BUG-159). Every Follow button in both inbox Templates and in these settings reaches `following-search` or `following-edit`, so those two actions show [following-hidden.html](following-hidden.html) to that User, and no button needs a check of its own. `following-edit` makes the check outside `with-following`, whose steps render with the Following's builder, which has no `UserIsPublic`. So it reads the request instead, and lets through anything with a `followingId` or a URL the User already follows, which keeps an existing follow movable and stoppable. The service refuses the same follows (`Following.Save`, `Following.Follow`), so a request that skips these pages still fails. The Bluesky toggle in `visibility-form` carries `show-if: isPublic is true`, because Bridgy Fed cannot fetch a hidden profile, and `User.Save` refuses the same switch.

## A connection is proved after the save, and these pages show the answer

`UserConnection.Save` stores what the User typed and queues the connect task, which proves it at Mailchimp after the commit and records the outcome in `stateId` and `stateMessage` (BUG-006079). So a save always succeeds when the values are well formed, and a refused key or a wrong Audience ID arrives a moment later.

- **The edit modal shows one alert for each answer.** Green when `IsConfigured`, a spinner while `IsConnecting`, red with the task's own sentence when `StateMessage` holds one, and the introduction otherwise. `IsConnecting` means switched on, not READY, and no message yet: every answer that leaves a connection unfinished sets a message, so silence means waiting.
- **The connections page redraws itself every two seconds while `IsConnecting`,** so the row turns green without a reload. The row itself stays two-state (D44). A task that never answers, because the queue keeps failing, keeps the page polling while it is open.
- **The row opens the form with an editable Audience ID until one is stored,** not only for a new record (D43). The task clears an Audience ID that Mailchimp does not know, so the User can paste another without deleting the connection.

## Removing a product from a Circle asks first

Saving a Circle without one of its products takes the Circle away from everyone who bought that product, but Stripe keeps billing their subscriptions (BUG-006354). [circle-edit.html](circle-edit.html) asks before that save.

- **The counts come from `CirclePurchaseCounts`, keyed by the same ProductIDs as the `productIds` checkboxes.** A product the form no longer lists counts as removed, because the save writes the list as posted.
- **The question is asked on `htmx:confirm` from `#modal-window`, and only for the form.** The name validator and the Delete link raise the same event. Cancelling the event stops the save; OK sends it with `issueRequest(true)`.

## Server-wide rules are read-only here

- **A server-wide rule opens through `rule-view-server`, never `rule-edit`.** `with-rule` loads only the User's own rules, so a server-wide `ruleId` reaches it as a blank new rule and draws an empty editor.
- **A server-wide rule shows its Reason, never its Notes.** Notes are the admin's own words and may be internal. `rules-list.html` and `rule-view-server.html` both leave them out.
- **An imported rule's list row opens `rule-edit-remote` directly.** Its page calls `RuleByToken` and `FollowingByToken`, which only the `Settings` builder has, so drawing it through `rule-edit` inside `with-rule` fails.
