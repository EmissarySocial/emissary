package build

import "time"

// ActionMethod enumerates the HTTP methods that can be performed on Actions
type ActionMethod uint8

// ActionMethodGet signifies a GET operation on an action
const ActionMethodGet ActionMethod = 0

// ActionMethodPost signifies a POST operation on an action
const ActionMethodPost ActionMethod = 1

// feedMaxItems is the number of child streams in an RSS, Atom, or JSON feed, matching the HTML child list
const feedMaxItems = 60

// roleEditor is the Role that Templates give to the people who may change a Stream they did not write
const roleEditor = "editor"

// maxTreeDepth is the most ancestors NextAfterParent climbs before giving up
const maxTreeDepth = 32

// inboxLinkPreviewTimeout bounds the page read behind a borrowed picture or a click on Play, the oEmbed hop included
const inboxLinkPreviewTimeout = 20 * time.Second

// notificationTabAll is the "type" query param of the All tab, which lists every notification type
const notificationTabAll = "ALL"
