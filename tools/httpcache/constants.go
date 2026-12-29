package httpcache

import "time"

// metadataMarker is used to mark a cache entry that contains response metadata
const metadataMarker = "::META"

// headSeparator is used to separate URL from the header values in a cache key
const headSeparator = "::HEAD::"

// maxEntrySize is the largest entry that will be stored, in bytes, counting its key and its value
const maxEntrySize = 256 << 10

// maxRemoteTTL is the longest lifetime that a remote server can request for its own response
const maxRemoteTTL = 1 * time.Hour
