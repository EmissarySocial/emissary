package model

import "time"

// SigninAttemptRetention is how long an attempt is kept before MongoDB deletes it.
// It must outlast the lockout window, or an attempt would stop counting too soon.
const SigninAttemptRetention = 24 * time.Hour
