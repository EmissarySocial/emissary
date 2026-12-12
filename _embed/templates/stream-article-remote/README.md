# Remote Article

A Remote Article (`templateId: article-remote`) is a Stream whose body is a Markdown file hosted somewhere else — a README in a Git repository, a gist, a file on a CDN. Emissary fetches that file over plain HTTPS and writes it into the Stream's content, so the page renders with the site's own theme, navigation, search, and URL while the text lives in version control.

It extends [article-base](../stream-article-base/), so it has the same layout, widgets, stylesheet, children, properties, sharing, and publish workflow as any other article. What it does not have is a body editor: `edit` is the screen that says where the body comes from, and `edit-source` and `sync-source` each run `with-stream-source` to reach the `StreamSource` record, which lives in its own collection and cannot be reached by `set-data` or `save` on the Stream.

The subsystem behind this Template — the `StreamSource` record, the HTTPS adapter, the synchronization, and the webhook endpoint — is described in `emissary-specs/projects/GIT-MARKDOWN-TO-STREAM-CONTENT.md`.

## Attachments

Files the source links to in a folder named `attachments` are copied into the article as Stream attachments, and their links are rewritten to the copies.

- **Which links:** `img[src]` and `a[href]` in the rendered HTML that resolve, against the source file's URL, to the same host and a path with an `attachments` folder in it. So `attachments/` beside the file and `../attachments/` above it both work.
- **Which files:** `.png .jpg .jpeg .gif .webp .pdf` up to 10 MiB, and `.mp4 .m4v .webm .mov .mp3 .m4a .aac .ogg .oga .opus .wav .flac` up to 100 MiB, at most 50 per article. The bytes must match the extension. Anything else stays a remote link.
- **Video and audio** are written as images, `![Demo](attachments/demo.mp4)`, and become a `<video>` or `<audio>` player.
- **Two stages.** The sync saves the page with `WORKING` attachments, then a `SyncStreamSourceAttachment` task downloads each file. Until then its URL answers `503` (`404` if it failed); **Sync** retries failures.
- **A stored file is never re-checked.** Rename a file to change it. Removing a link deletes its attachment.
- Imported attachments carry category `stream-source` and `sourceUrl`, and federate like uploaded ones.

Design and decisions: `emissary-specs/projects/GIT-MARKDOWN-STREAM-ATTACHMENTS.md`.

## Additional Information

### Inheritance is additive, so opting out means overriding

`Template.Inherit` copies a parent action only when the child has not defined one. A child can therefore override an action but can **never remove** it, which is why `editor` and `upload-image` are present here. Each names no roles, which empties its access list so the menu bar hides it, and each forwards to `edit` — because a Domain Owner passes every permission check regardless of the access list, so the empty roles alone would not stop one.

The draft workflow is **not** among the overrides. A remote article takes the same route to the live web as any other: edit, then **Publish Draft** (the `promote-draft` action), which is the one control that publishes. `save-and-publish` is the only step that moves an article into `published`, the one state its viewers may see. `promote-draft` is the only action the menu bar offers that runs it; the inherited `publish` action runs it too. `Common.Navigation` and `makeStreamQueryBuilder` both filter on what the viewer may view, for everyone but a domain owner, so an article that never promotes stays in `default`: its authors and editors see it, and it is missing from every auto-generated navigation list for everyone else. An earlier revision neutralized `promote-draft` here and reached exactly that dead end. `TestEmbeddedTemplates_MenubarActions` in [service/template_menubar_actions_test.go](../../../service/template_menubar_actions_test.go) pins the pipeline against being overridden away again.

This Template also renders article-base's [edit-menubar.html](../stream-article-base/edit-menubar.html) unchanged, so every tab and button added there appears here too. It once shipped a slim shadowing copy to hide its Promote and Discard Draft buttons; both that copy and the reason for it are gone.

### `promote-draft` is restated here, to add one attribute

`promote-draft` and `delete` are the two actions this Template restates from its parent rather than inheriting. `promote-draft` adds `omit: ["content"]` and changes its confirmation message, and `delete` changes its message. Everything a draft carries is promoted except the body, which belongs to the `StreamSource`.

Without it, promoting reverts the article. A draft is a snapshot taken when it was created — and `edit` runs inside `with-draft`, so merely *opening* the settings screen makes one — so a promote copies that snapshot over whatever the last sync fetched, or over nothing at all if the draft predates the first sync. The failure is **permanent**, which is the part worth knowing: the record's `ContentHash` still describes the content that was overwritten, so [Sync](../../../service/streamSource_sync.go) returns before fetching and **Sync Now** does nothing. It stays wrong until somebody edits the file at the origin. The sync cannot paper over this and must not try — D4 of [GIT-MARKDOWN-TO-STREAM-CONTENT.md](../../../../emissary-specs/projects/GIT-MARKDOWN-TO-STREAM-CONTENT.md) reserves every state transition to a human.

Because `Template.Inherit` replaces an action wholesale, adding that one attribute meant copying the parent's six steps by hand, and a hand copy goes stale silently. `TestArticleRemoteTemplate_PromoteKeepsTheBody` compares the two pipelines step for step and checks the `omit`. Records damaged before this shipped are not repaired by it: they need `version` and `contentHash` cleared on the `StreamSource`, or an edit at the origin.

### Three properties are load-bearing, and each fails silently

**`content.html` is not declared here, and must not be.** Every template inherits it from `model.ContentSchema()`, whose `html-emissary` format re-sanitizes on every save with Emissary's own policy (`AllowStyling()` and embeds), the same policy the Markdown renderer applies. This template used to override it with `unsafe-any`, because rosetta's plain `html` format stripped classes and iframes; that kept the embeds but removed the save-time sanitizing gate. BUG-278 moved the application's policy into the baseline instead. `content.raw` stays `unsafe-any`, since it holds Markdown source.

**`tagPaths` names `data.tags`, and it is written here rather than inherited.** `Template.Inherit` deliberately does not pass `TagPaths` down, so extending article-base brings none, and `Stream.Save` skips `CalculateTags` entirely when the list is empty — which would leave the Hashtags field in the `properties` form storing a value nothing ever reads. The two go together, and `TestArticleRemoteTemplate_TagsAreEnabled` checks both ends.

One consequence is worth knowing before tagging a documentation page. Tags are extracted only from `data.tags`, but `applyHashtagLinks` then rewrites `content.HTML`, linkifying every literal occurrence of those names in the body. Tag an article `#include` and the `#include` in its C samples becomes a link to a search page. That is the same trade every other article Template makes; what is specific here is that the body arrives from somebody else's file, so the author tagging the article may not be the person who wrote the text it rewrites.

**Nothing edits the body.** The remote file is the source of truth, so an editable body would invite a change that the next synchronization discards without saying so. `properties` edits the Stream's own label, token, summary, icon, and hashtags; front matter in the remote file overrides the first three on the next sync.

[../../../service/template_articleRemote_test.go](../../../service/template_articleRemote_test.go) pins all three against the **resolved** template, because reading this file alone would prove nothing — article-base declares the same properties, so only the merged result says which one won.

### `widgets`, `widget`, `style`, and `properties` keep article-base's `with-draft` wrapper

All four are inherited untouched, and that is load-bearing rather than incidental. A draft reaches the live page only through `promote-draft`, so these actions are correct exactly while Promote works. An earlier revision overrode all four to drop the wrapper, because `promote-draft` had been neutralized and a layout change would otherwise have saved into a draft, reported success, and never appeared. Both halves of that are gone. `TestArticleRemoteTemplate_LayoutActionsUseDrafts` pins them against being overridden again.

### Saving the source record IS the request to synchronize

There is no "sync" step and no flag. `StreamSource.Save` writes `LOADING` and queues one signature-deduplicated task, so the **Sync Now** button is a pipeline containing nothing but `{do:"save"}`. A repeat costs one conditional `GET` that most forges answer with a `304`, so the cheap case is genuinely free.

The consequence to know: a caller that saves many `StreamSource` records in a loop fans out one outbound fetch per record, with nothing at the call site to say so. The rule is written on `Save` itself in [../../../service/streamSource.go](../../../service/streamSource.go).

### The settings screen renders from the Stream builder, not from inside `with-stream-source`

`build.Model` — the builder that `with-stream-source` switches to — returns `false` from `UserCan` and `""` from `Permalink` and `BasePath`. A settings page rendered inside the container would therefore have no working action URLs and no permission checks, and every button on it would be dead. [edit.html](edit.html) and [edit-status.html](edit-status.html) instead render from the Stream and reach the record through the `.StreamSource` accessor on `build.Stream`, which returns an EMPTY record when the Stream has none yet.

The status card is its own action and its own file because three things ask for it: `edit` renders it with `.View`, the SSE listener re-fetches it when a sync lands, and **Sync Now** answers with it directly. Each of those swaps it into `#edit-status` — which every one of them must name, because theme-default's `<body>` carries `hx-target="main"` and an element that inherits it replaces the whole settings screen with a status card.

That empty record is deliberately not `model.NewStreamSource()`: the constructor mints a webhook token, and a BSON decode leaves alone any field the stored document does not carry, so a load target built that way can hand back a stored record wearing a token nobody installed. See [../../../model/AGENTS.md](../../../model/AGENTS.md).

### Nothing polls, so an uninstalled webhook is an article that silently stops updating

A static file cannot offer a subscription, so the webhook URL on the settings screen has to be pasted into the repository by hand. Until somebody does, the article holds whatever its save-time synchronization fetched, and nothing anywhere reports that. That is why `edit-status.html` shows `Status` and the time of the last check at the top of the settings screen: a record nobody finished configuring has to read as unconfigured rather than as working.

The token is shared on purpose — give several articles the same token and one webhook refreshes all of them.
