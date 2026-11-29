#ActivityStream Normalizer

This is an opinionated library that normalizes ActivityStreams 2.0 objects into a standard format that works for Emissary.

## What a host may say

A document is normalized only into something the host that served it may vouch for.

- **A wrapper speaks only for objects on its own host.** A `Create`, an `Update`, or an empty `Page` normally becomes the object it carries. When that object's id is on another host, the result is a reference instead: the wrapper's own `type`, `id`, `actor` and `published`, with `object` reduced to the object's id. A reader that wants the object loads it by that id, from its own host.
- **A post is credited only to an actor on its own host.** A post whose `attributedTo` (or, when it has none, its wrapper's `actor`) resolves to an actor on another host is refused with a `Forbidden` error.
- **Normalizing never changes a document's host.** `Client.Load` refuses any normalized document whose id is on another host than the one it fetched.

Hosts are compared without scheme or port, the same comparison the cache and the fetch layer make. See `tools/AGENTS.md` for the reasoning.
