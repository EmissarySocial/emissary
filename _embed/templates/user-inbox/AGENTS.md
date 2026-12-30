# Default Inbox: Notes for Agents

The [README](README.md) describes how the inbox works. These are the rules that look removable but are not.

## A remote value goes only into an `href`

A remote actor's profile metadata, such as `$attachmentValue` in [browse-actor.html](browse-actor.html), renders only as an `href`, where html/template's URL filter blocks `javascript:` and `data:` links. Never put a remote value into hyperscript or any `script` attribute, where nothing filters it.

## Folder menu links spell out their own htmx attributes

Every link in [newsfeed-menu.html](newsfeed-menu.html) sets `hx-target`, `hx-swap` and `hx-push-url` itself. The folder links sit inside the sort form's `hx-swap="none"`, which they would otherwise inherit, and changing folders would stop swapping `<main>` with its view transition.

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

## The player builds its own frame, and never shows a provider's markup

[player.html](player.html) writes the `<iframe>` itself, from one https address that `service.setLinkPlayer` checked, with a fixed `sandbox` and `allow` list. A provider's oEmbed HTML never reaches the page: sherlock rebuilds a single clean iframe from it, and a messier answer is refused, because the `LinkPreview` service runs `metadata.Get` with sandbox embeds off. Do not add a `{{$player.HTML}}` or anything like it. The sandbox keeps `allow-same-origin` only because the frame is always on the provider's origin, never this one.

## Play is offered only for a video or audio page, and is guessed only for a feed item

`.MayPlay` answers from the `LinkPreview` cache when the page has been read. Until then it offers Play only for a feed item on a known oEmbed provider, and reads any other feed item's page in the background, so the next view knows. An ActivityPub post is never guessed at: Mastodon publishes an oEmbed frame for every post, and a play button on every post would be wrong. A frame plays only when the page's kind is video or audio, for the same reason.

## The sidebar is redrawn only with its page

[newsfeed-sidebar.html](newsfeed-sidebar.html) has no request of its own. index.html and annotations.html draw it inside `<main>`, so every folder change and every `refreshPage` draws it again, and nothing else does (Ben, 2026-12-20). Until then it fetched itself on a `refreshSidebar` event, which `folder-read`, `message-read`, and the scroll-past read sent. So an unread dot is current as of the last page drawn, with one exception: the open folder shows none, because `folder-read` marks it read a second after it opens. Do not bring back a sidebar request to make the dots live; the SSE step will do that.

## A folder that is loading shows a note, and the note polls itself

A new follow stays `LOADING` until its first poll ends, so a folder with no posts yet would otherwise show the welcome or a blank page. [index.html](index.html) skips the welcome while the open folder has a loading follow and passes `&loading=true` to the list, which then draws nothing in place of "This inbox is empty". The sidebar spins a loading folder's icon. Both read the count each Folder stores (`Folder.LoadingCount`), which `FolderList.LoadingCount` adds up for "My Inbox". The service recounts it whenever a follow starts or stops loading, and checks each load ten minutes after it began: a stalled load is restarted, and one that keeps stalling is marked failed at its third stall, about thirty minutes after the follow (see [service/AGENTS.md](../../../service/AGENTS.md)).

[folder-status.html](folder-status.html) draws the note, and while anything loads it fetches itself again every two seconds, with `?refreshPage=true`. When a poll finds nothing loading, that parameter makes it send `refreshPage`, which draws the arrived posts and clears the sidebar's spinners. A spinner on a folder that is not open stops at the next page drawn after its posts arrive. A folder with nothing loading draws an empty element that does not poll. Polling is a placeholder: the next step moves it to an SSE message (Ben, 2026-12-20).

## A feed item with no picture borrows its page's

The cards in all three layouts, and the browse modal, load [link-preview.html](link-preview.html) for a feed item that has no image of its own. It takes the item's id, never a page address: `Inbox.FeedItemLinkPreview` loads the item, refuses anything that is not a feed item, and only then reads the page the item links to, through the same `LinkPreview` cache as the player. So the route cannot be used to make the server fetch a page of a visitor's choosing. It adds the page's summary when the item has no text of its own. Every caller gets the same markup and nothing tells it which layout is asking: the newspaper takes only the picture, with `hx-select="img"`, and its `.newspaper-thumbnail` box sizes it (see [stylesheet/link-preview.css](stylesheet/link-preview.css)).

## A picture already in the text is not drawn again

An RSS item that names no artwork gets the first `<img>` of its own content as its `image`, so a card that draws both shows the same picture twice, as XKCD's did (2026-12-29). The social list, the search results, the magazine, and the browse modal therefore draw `image` only when `hasImage` finds no picture in the text. Test the text the view actually draws: the magazine prefers the summary, so testing its `Content` would leave an article with a plain summary and no picture at all. The newspaper is the exception, because its thumbnail sits beside a short excerpt. A post whose `image` differs from the pictures in its text shows only the ones in its text.

## Every image in the browse modal reserves its box before it loads

An image whose `width` and `height` are known is drawn with both as attributes, `width:100%`, and `height:auto`, so the browser sizes its box from them before a byte arrives. An image with no size is drawn in a 16:9 box with `object-fit:cover`, which crops it rather than letting the page shift when it loads (Ben, 2026-12-20). Every one has `loading="lazy"`. Each case is its own `<img>` inside an `if`, because the minifier mangles an action placed between a tag's attributes. A sized image is also capped by a `max-height` and cropped beyond it, so a feed that claims a 1-by-10,000 image cannot stretch the page. Feed items carry a size only when the feed gave one: sherlock's `feed` package reads it from Media RSS or from an `<img>` in the item's content.

## A post's own HTML is drawn inside `.remote-html`

The images inside a post's `Content` are the author's markup, so no template can put a class on them. Every view that draws `Content` in full wraps it in `.remote-html`, and [stylesheet/remote-html.css](stylesheet/remote-html.css) holds those images to the width of the card. `htmlMinimal` keeps an image's `width` and `height`, and with `height:auto` the browser takes the aspect ratio from them, so a sized image reserves its box before it loads and is never squashed. The rule sits in `:where()` so that any class beats it: the pictures the templates draw themselves share the wrapper, and `.content img` in its place would undo their `max-width-512`.

Raise the `?v=` on the inbox stylesheet in [annotations.html](annotations.html), [index.html](index.html), and [search.html](search.html) together whenever a file in [stylesheet/](stylesheet/) changes. The bundle is cached for an hour, so without a new number a browser draws new markup with old rules. This number belongs to the inbox alone, not to the themes' shared one.

## A feed item offers Share where a post offers Reply, and lists the posts that link to it where a post lists replies

A feed receives nothing, so a feed item has no Reply. [browse-document.html](browse-document.html) offers **Share** in its place, which opens [browse-share.html](browse-share.html), and the `share` action posts an `outbox-share` Stream whose `sharedUrl` is the item's article, never the item's own `<feed>#<hash>` id, which no server answers. [browse-tree.html](browse-tree.html) lists the posts that link to that article under the item, in place of a replies collection the item does not have. `Inbox.LinkingPostIDs` reads them from the ActivityStream cache's relation index, which every post with a `Link` attachment joins: FEP-8967 and Mastodon put a post's preview card there, and Lemmy a link post's address. So a Mastodon post whose card is the article is listed beside the viewer's own shares, and the list says "link" rather than "share" for that reason (Ben, 2026-12-26). Only public posts and the viewer's own are listed, because the cache holds every post a follower was sent, and nothing else checks who may read one (Ben, 2026-12-20).

The viewer's own shares are also read from their Streams, because the outbox task writes a share into the cache only after its save commits, and `share` redirects back to the tree at once. Both URLs in the `share` action pass `.Permalink` through `urlquery`, because the item's id holds a `#` that would otherwise end the query string. The OS share menu button is labeled **Send**, so it is not confused with Share, and on a feed item it sends the article's address.

## Older posts page by `createDate`, never by `readDate`

[list-before.html](list-before.html) sorts each page of read posts by `createDate`, so its "Older than" link pages with `createDate=LT:`. A cursor on any other field repeats some posts and skips others for good. `readDate` cannot serve as either: it is in seconds, and `folder-read` marks a whole folder read in one second, so a strict `LT:` skips the rest of a tied group (BUG-006086).

Every older page carries the `readDate=LT:` bound that the divider in [list.html](list.html) set, in Unix seconds (`.Now`), so a post read after the list loaded stays out. `folder-read` marks the new posts read a second after the page loads, and until BUG-006086 the bound was 1000 times too large, so the new posts appeared both above and below the divider.
