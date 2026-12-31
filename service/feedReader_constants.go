package service

import "time"

// feedFetchTimeout is the time limit for one request for a feed
const feedFetchTimeout = 30 * time.Second

// feedMaxResponseSize is the largest feed, in bytes, that is read.  A hostile feed can use several
// hundred times its size in memory, so the longest podcast feeds are refused.
const feedMaxResponseSize int64 = 4 << 20

// feedMinimumInterval is the shortest time between two fetches of one feed, whatever it asks for
const feedMinimumInterval = 30 * time.Minute

// feedMaximumInterval is the longest time between two fetches of one feed, and the interval of
// a feed that says nothing about itself
const feedMaximumInterval = 24 * time.Hour

// feedItemLifetime is how long a stored item is kept after the last fetch that listed it.  The
// cache's daily purge removes it two days later.
const feedItemLifetime = 400 * 24 * time.Hour

// feedMinimumWait is the shortest time before a Following's next poll of a feed that is already due
const feedMinimumWait = time.Minute

// headerFeedDue is the stored header that names when a cached feed is next fetched, in Unix seconds
const headerFeedDue = "X-Emissary-Feed-Due"

// headerETag is the validator that a feed's server gave its last response
const headerETag = "ETag"

// headerLastModified is the date that a feed's server gave its last response
const headerLastModified = "Last-Modified"

// headerCacheControl is the stored header that holds a feed's interval, as the cache reads it
const headerCacheControl = "Cache-Control"
