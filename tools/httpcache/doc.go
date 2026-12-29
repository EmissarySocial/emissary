// Package httpcache caches outbound HTTP responses.
//
// HTTPMiddleware is an http.RoundTripper that sits in a client's transport chain: it answers
// a repeated GET from the cache instead of re-fetching it, which matters most for
// ActivityPub, where rendering one page can touch the same remote actor many times.
//
// Storage is pluggable behind the HTTPCache adapter.  Two are shipped -- an in-process Otter
// cache and a shared Redis cache -- so a single server and a fleet can use the same
// middleware.  Every GET response is stored, with a TTL per entry, unless it is larger than
// maxEntrySize.  A remote server's own max-age is honored up to maxRemoteTTL.
package httpcache
