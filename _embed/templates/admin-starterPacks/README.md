# Starter Packs

Admin console page for the Starter Packs that new Users are offered during onboarding, served at `/admin/starterPacks` under the "People > Onboarding" tab. The model is `StarterPack`, so `handler/admin.go` loads the record named by the URL's objectID and builds the page with `build.NewStarterPack`; all actions are owner-only.

An admin pastes the link to a remote ActivityPub Collection and tags it with interests. Saving queues `SyncStarterPack`, which copies the Collection's name, author, and up to 200 accounts, and the daily schedule refreshes every pack. A failed sync keeps the last good accounts and shows its reason in [list.html](list.html). [index.html](index.html) draws the on/off switch from [admin-onboarding](../admin-onboarding/README.md) above the list.
