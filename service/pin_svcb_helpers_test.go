package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/tools/postcommit"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/data"
	mongodb "github.com/benpate/data-mongo"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/mongo"
)

/******************************************
 * Shared helpers for the svcb pinning tests
 *
 * A session on a throwaway database in the local
 * replica set, and a wrapper that fails the named
 * collection methods so that each error branch can
 * be reached without breaking the database.
 ******************************************/

// svcbNewSession returns a throwaway database, a session on it that spools every post-commit task, and the spool
func svcbNewSession(t *testing.T) (*mongo.Database, data.Session, *postcommit.Tasks) {

	t.Helper()

	database := newDomainTestDatabase(t)

	session, err := mongodb.NewServer(database).Session(t.Context())
	require.NoError(t, err)

	tasks := postcommit.NewTasks()

	return database, spooledSession{Session: session, tasks: tasks}, tasks
}

// svcbFault is the synthetic error that a svcbFaultSession returns
var svcbFault = derp.Internal("service.svcbFaultSession", "Synthetic failure")

// svcbFaultRule fails a collection method once it has been called "skip" times
type svcbFaultRule struct {
	skip int   // Number of calls that succeed first
	err  error // The error to return, or nil for svcbFault
}

// svcbFaultSession wraps a session, and fails each collection method named as "Collection.Method"
type svcbFaultSession struct {
	data.Session
	faults map[string]*svcbFaultRule
}

// svcbFailing returns a session that fails every named "Collection.Method" with svcbFault.
// A collection that is not named is returned unwrapped.
func svcbFailing(session data.Session, names ...string) svcbFaultSession {

	faults := make(map[string]*svcbFaultRule, len(names))

	for _, name := range names {
		faults[name] = &svcbFaultRule{}
	}

	return svcbFaultSession{Session: session, faults: faults}
}

// svcbFailingAfter returns a session that fails the named "Collection.Method" after it has succeeded "skip" times
func svcbFailingAfter(session data.Session, name string, skip int) svcbFaultSession {
	return svcbFaultSession{Session: session, faults: map[string]*svcbFaultRule{name: {skip: skip}}}
}

// svcbFailingWith returns a session that fails the named "Collection.Method" with the provided error
func svcbFailingWith(session data.Session, name string, err error) svcbFaultSession {
	return svcbFaultSession{Session: session, faults: map[string]*svcbFaultRule{name: {err: err}}}
}

// Collection returns the collection with this session's faults applied, or unwrapped when it has none
func (session svcbFaultSession) Collection(name string) data.Collection {

	collection := session.Session.Collection(name)

	for key := range session.faults {
		if strings.HasPrefix(key, name+".") {
			return svcbFaultCollection{Collection: collection, name: name, faults: session.faults}
		}
	}

	return collection
}

// svcbFaultCollection passes each call to the wrapped collection unless its method is named as a fault
type svcbFaultCollection struct {
	data.Collection
	name   string
	faults map[string]*svcbFaultRule
}

// fault returns the synthetic error when the named method of this collection is due to fail, or nil
func (collection svcbFaultCollection) fault(method string) error {

	rule, exists := collection.faults[collection.name+"."+method]

	if !exists {
		return nil
	}

	if rule.skip > 0 {
		rule.skip--
		return nil
	}

	if rule.err != nil {
		return rule.err
	}

	return svcbFault
}

// Count fails when "Count" is a fault
func (collection svcbFaultCollection) Count(criteria exp.Expression, options ...option.Option) (int64, error) {

	if err := collection.fault("Count"); err != nil {
		return 0, err
	}

	return collection.Collection.Count(criteria, options...)
}

// Query fails when "Query" is a fault
func (collection svcbFaultCollection) Query(target any, criteria exp.Expression, options ...option.Option) error {

	if err := collection.fault("Query"); err != nil {
		return err
	}

	return collection.Collection.Query(target, criteria, options...)
}

// Iterator fails when "Iterator" is a fault
func (collection svcbFaultCollection) Iterator(criteria exp.Expression, options ...option.Option) (data.Iterator, error) {

	if err := collection.fault("Iterator"); err != nil {
		return nil, err
	}

	return collection.Collection.Iterator(criteria, options...)
}

// Load fails when "Load" is a fault
func (collection svcbFaultCollection) Load(criteria exp.Expression, target data.Object, options ...option.Option) error {

	if err := collection.fault("Load"); err != nil {
		return err
	}

	return collection.Collection.Load(criteria, target, options...)
}

// Save fails when "Save" is a fault
func (collection svcbFaultCollection) Save(object data.Object, note string) error {

	if err := collection.fault("Save"); err != nil {
		return err
	}

	return collection.Collection.Save(object, note)
}

// Delete fails when "Delete" is a fault
func (collection svcbFaultCollection) Delete(object data.Object, note string) error {

	if err := collection.fault("Delete"); err != nil {
		return err
	}

	return collection.Collection.Delete(object, note)
}

// HardDelete fails when "HardDelete" is a fault
func (collection svcbFaultCollection) HardDelete(criteria exp.Expression) error {

	if err := collection.fault("HardDelete"); err != nil {
		return err
	}

	return collection.Collection.HardDelete(criteria)
}

// svcbFaultServer is a data.Server whose Session always fails, or returns a fixed session
type svcbFaultServer struct {
	session data.Session
	err     error
}

// Session returns the fixed session and error
func (server svcbFaultServer) Session(context.Context) (data.Session, error) {
	return server.session, server.err
}

// WithTransaction runs nothing, and returns the fixed error
func (server svcbFaultServer) WithTransaction(context.Context, data.TransactionCallbackFunc) (any, error) {
	return nil, server.err
}

// svcbClient is a streams.Client that serves fixed documents by URL, and fails every other URL
type svcbClient map[string]mapof.Any

// SetRootClient does nothing
func (client svcbClient) SetRootClient(streams.Client) {}

// Load returns the document stored for the URI, bound to this client, or a NotFound error
func (client svcbClient) Load(uri string, _ ...any) (streams.Document, error) {

	value, exists := client[uri]

	if !exists {
		return streams.NilDocument(), derp.NotFound("service.svcbClient.Load", "Document not found", uri)
	}

	return streams.NewDocument(value, streams.WithClient(client)), nil
}

// Save does nothing
func (client svcbClient) Save(streams.Document) error {
	return nil
}

// Delete does nothing
func (client svcbClient) Delete(string) error {
	return nil
}

// svcbIsFault returns TRUE if the error, or any error it wraps, is the synthetic svcbFault
func svcbIsFault(err error) bool {

	for ; err != nil; err = errors.Unwrap(err) {
		if strings.Contains(err.Error(), "service.svcbFaultSession") {
			return true
		}
	}

	return false
}

// svcbRequireFault fails the test unless the error wraps the synthetic svcbFault
func svcbRequireFault(t *testing.T, err error) {
	t.Helper()
	require.Error(t, err)
	require.True(t, svcbIsFault(err), "expected the synthetic failure, got %v", err)
}

// svcbCountingSession counts how often each collection is asked for, and can hand out one
// wrapped copy, which queries that need a MongoDB collection refuse
type svcbCountingSession struct {
	data.Session
	counts  map[string]int // Number of times each collection has been asked for
	breakAt map[string]int // The request, counted from 1, that receives a wrapped collection
}

// svcbCounting returns a counting session over the provided session
func svcbCounting(session data.Session) *svcbCountingSession {
	return &svcbCountingSession{Session: session, counts: make(map[string]int), breakAt: make(map[string]int)}
}

// Collection returns the named collection, wrapped when this request is the one to break
func (session *svcbCountingSession) Collection(name string) data.Collection {

	session.counts[name]++
	collection := session.Session.Collection(name)

	if session.breakAt[name] == session.counts[name] {
		return svcbFaultCollection{Collection: collection, name: name}
	}

	return collection
}
