package camper

import "time"

// lookupTimeout is the time allowed for one lookup, including every request that it makes
const lookupTimeout = 10 * time.Second

// maxResponseSize is the most that will be read from a remote server for one document, in bytes
const maxResponseSize = 256 << 10

// maxTemplateLength is the longest intent template that will be populated, in bytes
const maxTemplateLength = 4 << 10

// maxPopulatedLength is the longest URL that a populated template may produce, in bytes
const maxPopulatedLength = 1 << 20
