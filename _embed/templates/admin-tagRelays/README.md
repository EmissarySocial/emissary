# Hashtag Relays

Admin console switches that choose which relays bring in posts for followed #hashtags: FediBuzz (`relay.fedi.buzz`), tags.pub, or both. They save `Domain.TagRelayBuzz` and `Domain.TagRelayTagsPub`, and have no page of their own: [admin-relays/index.html](../admin-relays/index.html) draws the `index` action inline, above the list of relays. Changing a switch queues `SyncTagRelays`, which follows every followed tag at the relays switched on and unfollows it at the ones switched off. Both are on for a new server.
