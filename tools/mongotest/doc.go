// Package mongotest lets a test use the local MongoDB, and skips the test when there is none.
//
// CI runs without a MongoDB server, and a probe of an address with nothing behind it waits out
// its whole timeout before it fails. A helper that probed once per test therefore made every
// test wait, and the waits added up to most of each package's time in CI. This package asks
// each address once per test binary, and every later test reuses the answer.
//
// Require skips a test unless a server answers. RequireReplicaSet also skips it unless that
// server belongs to a replica set, which transactions and change streams both need. Both skip
// in -short mode without asking. This package is for tests, but it lives outside a _test.go
// file so that every package can share one implementation.
package mongotest
