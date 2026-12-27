#ActivityStream Normalizer

This is an opinionated library that normalizes ActivityStreams 2.0 objects into a standard format that works for Emissary.

## What a host may say

A document is normalized only into something the host that served it may vouch for.

- **A wrapper speaks only for objects on its own host.** A `Create`, an `Update`, or an empty `Page` normally becomes the object it carries. When that object's id is on another host, the result is a reference instead: the wrapper's own `type`, `id`, `actor` and `published`, with `object` reduced to the object's id. A reader that wants the object loads it by that id, from its own host.
- **A post is credited only to an actor on its own host.** A post whose `attributedTo` (or, when it has none, its wrapper's `actor`) resolves to an actor on another host is refused with a `Forbidden` error.
- **Normalizing never changes a document's host.** `Client.Load` refuses any normalized document whose id is on another host than the one it fetched.

Hosts are compared without scheme or port, the same comparison the cache and the fetch layer make. See `tools/AGENTS.md` for the reasoning.

## What a document responds to

`Stamp` writes a document's `relationType` and `relationHref`, which the cache indexes so a document's responses can be listed.

- **A `Like`, `Dislike`, or `Announce`** responds to its object.
- **An object with an `inReplyTo`** is a `Reply` to that document.
- **Any other object with a `Link` attachment** is a `Link` to the page the first such Link names (`LinkedURL`). FEP-8967 and Mastodon put a post's preview card there, and Lemmy a link post's address, so this is the page the post is about. It does not mean the post shares the page. `Link` is Emissary's word, because ActivityPub has none.
- **A `Create` or any other wrapper** responds to nothing, because the object inside is cached and counted on its own.

`IsPublic` says whether anyone may read a post. It reads the post's `to` and `cc`, or on a normalized copy, which keeps no addressing, the stored `visibility` word.
