package nodeinfo

import "time"

// RelationPrefix is the common prefix shared by every NodeInfo schema relation type
const RelationPrefix = "http://nodeinfo.diaspora.software/ns/schema/" // NOSONAR: a name that the standard defines, never requested

// RelationVersion10 is the relation type for a NodeInfo 1.0 document
const RelationVersion10 = "http://nodeinfo.diaspora.software/ns/schema/1.0" // NOSONAR: a name that the standard defines, never requested

// RelationVersion11 is the relation type for a NodeInfo 1.1 document
const RelationVersion11 = "http://nodeinfo.diaspora.software/ns/schema/1.1" // NOSONAR: a name that the standard defines, never requested

// RelationVersion20 is the relation type for a NodeInfo 2.0 document
const RelationVersion20 = "http://nodeinfo.diaspora.software/ns/schema/2.0" // NOSONAR: a name that the standard defines, never requested

// RelationVersion21 is the relation type for a NodeInfo 2.1 document
const RelationVersion21 = "http://nodeinfo.diaspora.software/ns/schema/2.1" // NOSONAR: a name that the standard defines, never requested

// loadTimeout is the time allowed for one Load, including every request that it makes
const loadTimeout = 10 * time.Second

// maxLinks is the number of documents that one Load will request, one for each published schema version
const maxLinks = 4

// maxResponseSize is the most that will be read from a remote server for one document, in bytes
const maxResponseSize = 256 << 10
