# Share: Notes for Agents

The [README](README.md) describes the template. These are the rules that look removable but are not.

## The post keeps the page's address in its text

The composer starts with the page's address as text, and `process-content`'s `add-links` turns it into a link. A server that ignores the `Link` attachment, as Mastodon did before it read FEP-8967 attachments, still shows a preview card for the first link in a post's content, so the text is what reaches it. Do not move the address into the attachment alone.
