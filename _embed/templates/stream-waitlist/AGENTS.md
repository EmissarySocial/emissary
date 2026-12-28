# stream-waitlist — Notes for AI Agents

See [README.md](README.md) for what the waitlist is. Anyone may create a waitlist entry, and every entry holds a visitor's email address, so the rules below are what keep those addresses private. [service/template_waitlist_test.go](../../../service/template_waitlist_test.go) pins each one.

## An entry is private because its `view` names only `owner`

`Stream.Save` copies the groups behind an entry's `view` roles into `defaultAllow`, and every listing filters on that field: `.Children`, the `widget-children` widget an author can drop on this page, search indexing, and ActivityPub fetches. `owner` maps to no group, so `defaultAllow` stays empty and only domain owners, who skip the filter, ever see an entry. Adding any role to an entry's `view` publishes every entry to that audience. `author` is the worst choice, because an entry's author is the signed-in visitor who joined, not the page's author, so it would show them the owner's status and notes about them.

## Never set `shareWithChildren` on the waitlist

`Stream.Save` would copy the published page's sharing, which includes the anonymous group, onto every entry. One line in this `template.hjson` would make the whole list public.

## Anonymous `create` is contained by `containedBy` and the pinned `template:`

An entry's `create` grants `anonymous` because `add-stream` checks the child's `create` roles for the visitor. Two things keep that grant on this page: `join` names `template: waitlist-entry`, and the entry's `containedBy` names only the `waitlist` role. Any other template that declares `templateRole: waitlist`, here or in another package, could host anonymous entries through its own `add-stream`. The test checks only the templates embedded here.

## `create` runs only on a new entry, so only a domain owner changes a saved one

`create` is an ordinary action, so anyone it grants can also post to `/<entryId>/create` on an entry that already exists. Its first step is `{do:"require", condition:"{{.IsNew}}"}`, which answers 400 there, before `set-data` can replace the address or reset the status. Keep it first. `TestWaitlistEntryTemplate_CreateRefusesASavedEntry` pins it.

## `join` opens exactly when `view` does

Both grant `anonymous` through `stateRoles` on `published` alone, so an unpublished waitlist takes no signups from the public. Change them together.

## The signup form is hand-written, and its field names are the entry's `from-form` list

`set-data` with `from-form` reads the request body only, while the `edit` step also merges the query string, which would let a crafted link add text to a visitor's entry. So `view.html` posts its own form, and each input's `name` must be one of the paths in the entry's `create` step. An input that is not listed is silently ignored, and a listed path with no input is saved empty, or refused when the schema requires it.

## No duplicate-email check, on purpose

Answering "already on the list" would tell anyone whether an address has joined. A read-then-write check also cannot stop two servers from saving the same address at once (see the root [AGENTS.md](../../../AGENTS.md)). Duplicates are left for the owner to remove.
