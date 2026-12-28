package activitypub_application

import (
	"github.com/EmissarySocial/hannibal/router"
)

// inboxRouter defines the package-level router for application/ActivityPub requests
var inboxRouter = router.New[Context]()
