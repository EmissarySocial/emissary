# Followers

Admin console page listing the external services that follow this server's search index (the built-in `@search` actor), served at `/admin/followers` under the "Search > Followers" sub-menu. [template.hjson](template.hjson) declares `model: Domain` so `handler/admin.go` builds it with `build.NewDomain`, and all actions are owner-only.

The `index` action renders [index.html](index.html), which shows subscribe-instruction cards for ActivityPub (`@search@hostname`) and RSS (`/@search/feed`) plus a table of current followers from `.Followers.ByName`. Each row opens `edit?followerId=…`.

The `edit` and `delete` actions wrap their steps in `with-follower`, which reads `followerId` from the query string and, on an admin route, loads only subscribers of the search index (`Follower.LoadSearchDomainFollower`). `edit` opens a modal whose body [edit.html](edit.html) shows the subscriber's name, address, method, and subscription date, with a button to remove it. `delete` asks for confirmation by name, soft-deletes the Follower, and refreshes the list. A removed server can subscribe again unless a server-wide block rule refuses its Follow. Extends `admin-common` for the shared menubar partial.
