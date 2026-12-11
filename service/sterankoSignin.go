package service

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/queries"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/digital-dome/dome"
	"github.com/benpate/exp"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// signinLockoutWindow is the rolling window over which signin attempts are counted.
// The lockout is temporary: once no new attempts land inside it, signin works again.
const signinLockoutWindow = 15 * time.Minute

// signinLockoutThreshold is the number of passwords one counter may have tested, across
// ALL source IP addresses, within signinLockoutWindow before it is locked.
// RULE: Keep it below the Dome's per-IP cutoff of 6, or one client never reaches the lock or its notice (BUG-004373)
const signinLockoutThreshold = 5

// Prefixes of SigninAttempt.Key, one for each kind of counter
const (
	signinKeyUser  = "user:"  // a username that names a User, counted by the User's ID
	signinKeyEmail = "email:" // an email address that names a User, counted by the stored address
	signinKeyLogin = "login:" // a login that names no User, counted as typed without regard to case
)

// SterankoSigninService implements the steranko.SigninService interface.  This tells
// steranko which signin attempts to refuse after too many failed passwords.
type SterankoSigninService struct {
	userService       *User
	server            data.Server                            // opens the plain sessions that every attempt is read and written through
	digitalDome       func() *dome.Dome                      // resolved lazily: the Dome lives in the server factory
	clientIP          func(*http.Request) string             // resolves a request's client IP through the trusted-proxy strategy
	sendLockoutNotice func(data.Session, primitive.ObjectID) // emails a User that their account is locked
}

// signinAccount is the lockout counter that one typed login counts toward
type signinAccount struct {
	key          string             // SigninAttempt.Key of the counter
	folded       bool               // TRUE when the key is a typed login, counted without regard to case
	userID       primitive.ObjectID // the User the login names, or zero
	emailAddress string             // that User's stored email address, or empty
}

// NewSterankoSigninService returns a SterankoSigninService bound to the provided factory.
func NewSterankoSigninService(factory *Factory) SterankoSigninService {

	userService := factory.User()

	return SterankoSigninService{
		userService:       userService,
		server:            factory.Server(),
		digitalDome:       factory.DigitalDome, // method value -- not invoked until a signin path needs it
		clientIP:          factory.ClientIP,
		sendLockoutNotice: userService.NotifySigninLockout,
	}
}

// IsSigninLocked records this attempt, and returns TRUE when its counter has already
// tested signinLockoutThreshold passwords within the rolling lockout window.
func (s SterankoSigninService) IsSigninLocked(request *http.Request, login string) bool {

	const location = "service.SterankoSigninService.IsSigninLocked"

	// RULE: Fail closed. Every error below locks the attempt rather than allowing unlimited guessing.
	session, err := s.openSession(request)

	if err != nil {
		derp.Report(derp.Wrap(err, location, "Opening session"))
		return true
	}

	defer session.Close()

	// Find the counter this login counts toward
	account, err := s.resolveAccount(session, login)

	if err != nil {
		derp.Report(derp.Wrap(err, location, "Resolving signin account"))
		return true
	}

	// RULE: Record the attempt BEFORE counting, so that no concurrent attempt can count without it.
	// This is what holds a burst of parallel guesses to the threshold, on every server.
	attempt := model.NewSigninAttempt(account.key, login, s.clientIPOf(request), userAgentOf(request))

	if err := s.collection(session).Save(&attempt, ""); err != nil {
		derp.Report(derp.Wrap(err, location, "Saving signin attempt", account.userID))
		return true
	}

	// Drop this counter's attempts that have aged out of the window
	s.pruneExpiredAttempts(session, account)

	// Count the attempts in the window, this one included
	attemptCount, err := s.countRecentAttempts(session, account)

	if err != nil {
		derp.Report(derp.Wrap(err, location, "Counting recent signin attempts", account.userID))
		s.removeAttempt(session, &attempt)
		return true
	}

	// Within the threshold, the password will be tested
	if attemptCount <= signinLockoutThreshold {
		return false
	}

	// RULE: A refused attempt must not count, or a lock would renew itself for as long as anyone knocks
	s.removeAttempt(session, &attempt)

	// Penalize the requesting IP, which is what bans each IP of a distributed attack
	s.blockIP(request)

	return true
}

// SigninFailure penalizes the source IP of a wrong password, and tells the owner when this failure locks
// their account.  The attempt itself was recorded by IsSigninLocked, which steranko always calls first.
func (s SterankoSigninService) SigninFailure(request *http.Request, login string) {

	const location = "service.SterankoSigninService.SigninFailure"

	s.blockIP(request)

	session, err := s.openSession(request)

	if err != nil {
		derp.Report(derp.Wrap(err, location, "Opening session"))
		return
	}

	defer session.Close()

	// Find the counter this login counts toward
	account, err := s.resolveAccount(session, login)

	if err != nil {
		derp.Report(derp.Wrap(err, location, "Resolving signin account"))
		return
	}

	// A login that names no User has no owner to notify
	if account.userID.IsZero() {
		return
	}

	// Count the failures in the window, this one included
	attemptCount, err := s.countRecentAttempts(session, account)

	if err != nil {
		derp.Report(derp.Wrap(err, location, "Counting recent signin attempts", account.userID))
		return
	}

	// Below the threshold, the account is still open
	if attemptCount < signinLockoutThreshold {
		return
	}

	// RULE: Notify on the failure that locks the account, not on a later refusal, which the Dome
	// may block before it reaches this service (BUG-004373)
	s.notifyOwner(session, account)
}

// SigninSuccess clears every attempt that counts toward the account that signed in,
// under its username and under its email address.
func (s SterankoSigninService) SigninSuccess(request *http.Request, login string) {

	const location = "service.SterankoSigninService.SigninSuccess"

	session, err := s.openSession(request)

	if err != nil {
		derp.Report(derp.Wrap(err, location, "Opening session"))
		return
	}

	defer session.Close()

	// Find the account that signed in
	account, err := s.resolveAccount(session, login)

	if err != nil {
		derp.Report(derp.Wrap(err, location, "Resolving signin account"))
		return
	}

	// A login that names no User has no account to clear
	if account.userID.IsZero() {
		return
	}

	if err := s.clearAccount(session, account.userID, account.emailAddress); err != nil {
		derp.Report(derp.Wrap(err, location, "Clearing signin attempts", account.userID))
	}
}

// ClearSigninAttempts removes every signin attempt that counts toward the provided User's
// lockout, under their username and under their email address.
func (s SterankoSigninService) ClearSigninAttempts(ctx context.Context, user *model.User) error {

	const location = "service.SterankoSigninService.ClearSigninAttempts"

	// RULE: A User is required
	if user == nil {
		return derp.Internal(location, "User must not be nil")
	}

	// RULE: Clear outside any transaction, where every server sees it at once
	session, err := s.serverSession(ctx)

	if err != nil {
		return derp.Wrap(err, location, "Opening session")
	}

	defer session.Close()

	if err := s.clearAccount(session, user.UserID, user.EmailAddress); err != nil {
		return derp.Wrap(err, location, "Clearing signin attempts", user.UserID)
	}

	return nil
}

// resolveAccount returns the counter that the provided login counts toward.  A username and
// an email address count separately, so a lock under one reveals nothing about the other.
func (s SterankoSigninService) resolveAccount(session data.Session, login string) (signinAccount, error) {

	const location = "service.SterankoSigninService.resolveAccount"

	// A blank login names no User, so it needs no lookup
	if strings.TrimSpace(login) == "" {
		return signinAccount{key: signinKeyLogin + login, folded: true}, nil
	}

	// Try the login as a username.  Usernames hold no "@", so no login can match both fields
	user := model.NewUser()

	if err := s.userService.LoadByUsername(session, login, &user); err == nil {
		return signinAccount{key: signinKeyUser + user.UserID.Hex(), userID: user.UserID, emailAddress: user.EmailAddress}, nil
	} else if !derp.IsNotFound(err) {
		return signinAccount{}, derp.Wrap(err, location, "Loading User by username")
	}

	// Try the login as an email address, which Users may share, so the address is the key
	user = model.NewUser()

	if err := s.userService.LoadByEmail(session, login, &user); err == nil {
		key := signinKeyEmail + model.NormalizeEmailAddress(user.EmailAddress)
		return signinAccount{key: key, userID: user.UserID, emailAddress: user.EmailAddress}, nil
	} else if !derp.IsNotFound(err) {
		return signinAccount{}, derp.Wrap(err, location, "Loading User by email address")
	}

	// A login that names no User counts as typed, folded the way the lookups fold it
	return signinAccount{key: signinKeyLogin + login, folded: true}, nil
}

// countRecentAttempts returns the number of attempts that count toward the provided
// account within the rolling lockout window.
func (s SterankoSigninService) countRecentAttempts(session data.Session, account signinAccount) (int64, error) {

	cutoff := time.Now().Add(-signinLockoutWindow).UnixMilli()
	criteria := exp.Equal("key", account.key).And(exp.GreaterThan("createDate", cutoff))

	// A typed login ignores case, as the User lookups do, so its spellings share one counter
	if account.folded {
		return s.collection(session).Count(criteria, option.CaseSensitive(false))
	}

	return s.collection(session).Count(criteria)
}

// clearAccount removes every attempt that counts toward the provided User, under their
// username and under their email address.
func (s SterankoSigninService) clearAccount(session data.Session, userID primitive.ObjectID, emailAddress string) error {

	const location = "service.SterankoSigninService.clearAccount"

	keys := []string{signinKeyUser + userID.Hex()}

	if address := model.NormalizeEmailAddress(emailAddress); address != "" {
		keys = append(keys, signinKeyEmail+address)
	}

	if err := s.collection(session).HardDelete(exp.In("key", keys)); err != nil {
		return derp.Wrap(err, location, "Removing signin attempts", userID)
	}

	return nil
}

// removeAttempt hard-deletes one attempt, reporting any error, because a refused attempt
// must not count toward the lockout.
func (s SterankoSigninService) removeAttempt(session data.Session, attempt *model.SigninAttempt) {

	const location = "service.SterankoSigninService.removeAttempt"

	if err := s.collection(session).HardDelete(exp.Equal("_id", attempt.SigninAttemptID)); err != nil {
		derp.Report(derp.Wrap(err, location, "Removing signin attempt", attempt.SigninAttemptID))
	}
}

// pruneExpiredAttempts hard-deletes the provided account's attempts that have aged out of the
// lockout window.  Errors are reported but not returned, because this is opportunistic cleanup.
func (s SterankoSigninService) pruneExpiredAttempts(session data.Session, account signinAccount) {

	const location = "service.SterankoSigninService.pruneExpiredAttempts"

	cutoff := time.Now().Add(-signinLockoutWindow).UnixMilli()

	if err := s.collection(session).HardDelete(exp.Equal("key", account.key).And(exp.LessThan("createDate", cutoff))); err != nil {
		derp.Report(derp.Wrap(err, location, "Pruning expired signin attempts", account.userID))
	}
}

// notifyOwner emails the User that a locked counter names, at most once per lockout window
// across every server.
func (s SterankoSigninService) notifyOwner(session data.Session, account signinAccount) {

	const location = "service.SterankoSigninService.notifyOwner"

	// A login that names no User has no owner to notify
	if account.userID.IsZero() {
		return
	}

	// RULE: The notice is claimed with one conditional update, because only the database can decide
	// which of several servers refusing at once sends it (see AGENTS.md)
	now := time.Now()
	claimed, err := queries.ClaimSigninLockoutNotice(session, account.userID, now.UnixMilli(), now.Add(-signinLockoutWindow).UnixMilli())

	if err != nil {
		derp.Report(derp.Wrap(err, location, "Claiming signin lockout notice", account.userID))
		return
	}

	// Another refusal already sent this window's notice
	if !claimed {
		return
	}

	// RULE: A service built without a sender sends nothing
	if s.sendLockoutNotice == nil {
		return
	}

	s.sendLockoutNotice(session, account.userID)
}

// openSession returns a plain session for the request's attempts.  It is never the request's
// transaction, because another server must see each attempt the moment it is written.
func (s SterankoSigninService) openSession(request *http.Request) (data.Session, error) {

	if request == nil {
		return s.serverSession(context.Background())
	}

	return s.serverSession(request.Context())
}

// serverSession returns a plain session on the Domain database for the provided context.
func (s SterankoSigninService) serverSession(ctx context.Context) (data.Session, error) {

	const location = "service.SterankoSigninService.serverSession"

	// RULE: A service built without a database cannot record anything
	if s.server == nil {
		return nil, derp.Internal(location, "Database server must not be nil")
	}

	session, err := s.server.Session(ctx)

	if err != nil {
		return nil, derp.Wrap(err, location, "Opening database session")
	}

	// RULE: A nil session would panic on first use
	if session == nil {
		return nil, derp.Internal(location, "Database session is nil")
	}

	return session, nil
}

// blockIP records one abuse event against the request's client IP in the Digital
// Dome. It tolerates a nil request (the steranko interface always supplies one, but
// callers and tests may not).
func (s SterankoSigninService) blockIP(request *http.Request) {

	if request != nil {
		s.digitalDome().Block(request)
	}
}

// clientIPOf resolves the request's client IP using the configured trusted-proxy
// strategy, returning "" for a nil request.
func (s SterankoSigninService) clientIPOf(request *http.Request) string {

	if request == nil {
		return ""
	}

	return s.clientIP(request)
}

// userAgentOf returns the request's User-Agent header, or "" for a nil request.
func userAgentOf(request *http.Request) string {

	if request == nil {
		return ""
	}

	return request.UserAgent()
}

// collection returns the SigninAttempt collection for the provided database session
func (s SterankoSigninService) collection(session data.Session) data.Collection {
	return session.Collection("SigninAttempt")
}
