# Search

Admin console page for search-index maintenance, served at `/admin/search` under the "Search > Indexes" sub-menu. [template.hjson](template.hjson) declares `model: Search`, which `handler/admin.go` builds with the same `build.NewDomain` builder used by the other Domain-scoped admin pages. Both actions are owner-only.

- **`index`** ([index.html](index.html)) holds the **Rebuild Search Index** button, which posts to `/admin/search-index/rebuild` (`handler.PostSearchIndexRebuild`), and the **Re-Index ActivityStream Cache** button, which posts to `/admin/reindex-activitystream-cache`. Both routes are registered in `server.go` outside the template pipeline.
- **`status`** ([status.html](status.html)) draws the latest rebuild's progress from `Domain.SearchIndex()`. The index page loads it on open and again on the `refreshSearchIndexStatus` event that the rebuild route sends, and it reloads itself every two seconds while a rebuild is running.

The rebuild runs in queued batches on any server, and reports progress through the Domain record. How it works is in the `service` package's README and AGENTS.md. Extends `admin-common` for the shared menubar partial.
