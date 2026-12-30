package consumer

// maxCrawlDepth is how many documents CrawlUpReplyTree climbs before it stops, because a remote server
// can invent "inReplyTo" links without end. The limits on a down-crawl are in crawlThread.go.
const maxCrawlDepth = 32
