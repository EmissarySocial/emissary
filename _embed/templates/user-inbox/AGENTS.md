# Default Inbox: Notes for Agents

The [README](README.md) describes how the inbox works. These are the rules that look removable but are not.

## A remote value goes only into an `href`

A remote actor's profile metadata, such as `$attachmentValue` in [browse-actor.html](browse-actor.html), renders only as an `href`, where html/template's URL filter blocks `javascript:` and `data:` links. Never put a remote value into hyperscript or any `script` attribute, where nothing filters it.

## Folder menu links spell out their own htmx attributes

Every link in [newsfeed-menu.html](newsfeed-menu.html) sets `hx-target`, `hx-swap` and `hx-push-url` itself. The menu sits inside the sidebar's own `hx-target` and the sort form's `hx-swap="none"`, which the links would otherwise inherit, and changing folders would stop swapping `<main>` with its view transition.

## The welcome is decided once, in index.html

The one-row `.Inbox.Top1` query in [index.html](index.html) is the only test for an empty, unfiltered inbox or folder. When it is empty, index.html passes `?welcome=inbox` or `?welcome=folder` to the list, and [list.html](list.html) and [list-social.html](list-social.html) render [newsfeed-welcome-inbox.html](newsfeed-welcome-inbox.html) or [newsfeed-welcome-folder.html](newsfeed-welcome-folder.html). The welcome carries its own heading and Follow Someone button, so index.html drops its heading row at 640px and wider (the row carries `mobile-show`). The row stays on a phone, because it holds the back link to the folder menu, and in a selected folder, because it holds Filter and Folder Settings. The welcome's follow link omits the folderId, so the follow modal defaults to the first folder.

## The Filter and Folder Settings buttons sit in the heading row

[index.html](index.html) puts them at the end of the heading row, not in a float beside it. Qwertylicious makes `.app .app-content` a flex column, and a flex container ignores `float`, so a floated button bar becomes its own row above the back link on a phone.

## A hidden profile is told its next step, not offered a Follow

A User whose profile is hidden cannot follow people (BUG-159), so `.UserIsPublic` decides what the inbox offers. For that User, both welcomes show [newsfeed-hidden.html](newsfeed-hidden.html) in place of the Follow pitch and button. index.html shows the same notice as a card above a list that is not a welcome, and the menu's Follow Someone renders disabled. The dot in [newsfeed-menu.html](newsfeed-menu.html) is a `model.FolderList`, so the flag travels on it, as `HasUnreadNotifications` does. Every other Follow link still opens `following-search` in user-settings, which shows the same explanation, so a new Follow link needs no check of its own.

## Hidden posts reveal through `?reveal=true`, one post at a time

Every view that draws a live post checks `Metadata.IsRuleHidden` and draws a placeholder for a hidden one, because asrules returns a post hidden by its content in full, with only the verdict stamped on it. Clicking a placeholder loads the view again with `?reveal=true`, and `Common.ActivityStream` lifts the hide only for the URL in `?url=`, so the hidden posts drawn around it stay hidden. A revealed post keeps its verdict, so the template decides from the request, not the document: [browse-parent.html](browse-parent.html) draws the post loaded from `?url=` and shows it when hidden only under `?reveal=true`, and [browse-ancestor.html](browse-ancestor.html) draws each parent, which is never revealed. A parent refused before its fetch is an empty document with no `inReplyTo`, so the climb ends at its placeholder; a parent hidden by its content was loaded, so the climb continues above it. qwertylicious' `qwerty-inbox` has its own copies of these templates.

## Every view of a post draws its LABEL chips

A post that a LABEL rule matches arrives with the labels in `Metadata.Labels`, and nothing marks it unless the view draws `Labels.Annotations` through `label-chips`. A new view of a post draws them too. Until BUG-004374 the only view that drew them was the `message` modal, so removing that modal left LABEL rules showing nothing. `TestUserInbox_ShowsLabelAnnotations` in [service/template_inboxLabels_test.go](../../../service/template_inboxLabels_test.go) covers the Social list, `browse-document`, and `browse-tree-reply`.

## Every way into a post opens `browse`

A list row, the "N Replies" link, and a hidden post's placeholder all open the `browse` modal. Do not add a second view of a post; extend `browse`. The inbox kept one until BUG-331, the `message` modal, and nobody noticed when it broke: its replies failed from August 2025, its Code button never worked, and its Prev and Next went nowhere after the `newsItemId` rename. `TestBuilderDots_UserInboxLinks` in [build/builderDots_test.go](../../../build/builderDots_test.go) fails when any link in this folder names an action that does not exist.

## The note form posts to itself

`annotation-editor` posts to its own `endpoint`, not to the modal, because an `as-modal` POST always closes the modal. After a save it renders [browse-annotation-modal.html](browse-annotation-modal.html), which redraws the whole modal so the Notes / Noted label is current.

## The Inbox redraws the browse modal, never `with-annotation`

The `view-html` that renders `browse-annotation-modal` sits after `with-annotation` closes, in both `annotation-editor` and `annotation-delete`. Inside `with-annotation` the dot is the Annotation's `Model` builder, and `.View "browse-annotation"` would render the whole Notes tab with it. That tab reaches `reply-button`, whose `CanReplyTo` only the Inbox has, so the save answered 500 after writing the note (BUG-330). In `annotation-delete` the redraw also waits on `?url=`, because only a document note's Delete link (from `annotation-editor`) carries it; an actor note's Delete closes its modal instead.

## `remove-event` shares a pipeline with `delete`

In `annotation-delete`, the `delete` step adds a `closeModal` event, and the `remove-event` that follows strips it so the browse modal stays open to be redrawn. Keep the two in the same branch: a `remove-event` anywhere else has no `closeModal` to remove.

## Older posts page by `createDate`, never by `readDate`

[list-before.html](list-before.html) sorts each page of read posts by `createDate`, so its "Older than" link pages with `createDate=LT:`. A cursor on any other field repeats some posts and skips others for good. `readDate` cannot serve as either: it is in seconds, and `folder-read` marks a whole folder read in one second, so a strict `LT:` skips the rest of a tied group (BUG-006086).

Every older page carries the `readDate=LT:` bound that the divider in [list.html](list.html) set, in Unix seconds (`.Now`), so a post read after the list loaded stays out. `folder-read` marks the new posts read a second after the page loads, and until BUG-006086 the bound was 1000 times too large, so the new posts appeared both above and below the divider.
