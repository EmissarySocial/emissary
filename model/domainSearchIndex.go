package model

import (
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// DomainSearchIndexStateRunning means that a search index rebuild is in progress
const DomainSearchIndexStateRunning = "RUNNING"

// DomainSearchIndexStateDone means that the last search index rebuild finished
const DomainSearchIndexStateDone = "DONE"

// DomainSearchIndexStateError means that the last search index rebuild stopped on an error
const DomainSearchIndexStateError = "ERROR"

// DomainSearchIndexPhaseUsers is the rebuild phase that indexes every User
const DomainSearchIndexPhaseUsers = "USERS"

// DomainSearchIndexPhaseStreams is the rebuild phase that indexes every Stream
const DomainSearchIndexPhaseStreams = "STREAMS"

// DomainSearchIndexPhaseSweep is the rebuild phase that removes records the rebuild did not write
const DomainSearchIndexPhaseSweep = "SWEEP"

// DomainSearchIndex reports the progress of the latest search index rebuild for a Domain
type DomainSearchIndex struct {
	StateID       string             `json:"stateId"       bson:"stateId"`       // One of the DomainSearchIndexState* constants
	Phase         string             `json:"phase"         bson:"phase"`         // One of the DomainSearchIndexPhase* constants
	CursorID      primitive.ObjectID `json:"cursorId"      bson:"cursorId"`      // The last User or Stream ID that the current phase has indexed
	StartDate     int64              `json:"startDate"     bson:"startDate"`     // Unix epoch SECONDS when the rebuild began.  Also identifies the run.
	HeartbeatDate int64              `json:"heartbeatDate" bson:"heartbeatDate"` // Unix epoch SECONDS when the rebuild last reported progress
	FinishDate    int64              `json:"finishDate"    bson:"finishDate"`    // Unix epoch SECONDS when the rebuild finished, or zero
	TotalItems    int64              `json:"totalItems"    bson:"totalItems"`    // Number of Users and Streams counted when the rebuild began
	CompleteItems int64              `json:"completeItems" bson:"completeItems"` // Number of Users and Streams indexed so far
	RemovedItems  int64              `json:"removedItems"  bson:"removedItems"`  // Number of stale records that the sweep removed
	Message       string             `json:"message"       bson:"message"`       // Human-friendly description of the result, or of the error
}

// IsRunning returns TRUE if a rebuild is in progress and has reported progress since staleBefore
func (searchIndex DomainSearchIndex) IsRunning(staleBefore int64) bool {

	if searchIndex.StateID != DomainSearchIndexStateRunning {
		return false
	}

	return searchIndex.HeartbeatDate >= staleBefore
}

// PercentComplete returns the share of Users and Streams indexed so far, from 0 to 100
func (searchIndex DomainSearchIndex) PercentComplete() int {

	// RULE: Guard the division, and report a finished rebuild as whole
	if searchIndex.StateID == DomainSearchIndexStateDone {
		return 100
	}

	if searchIndex.TotalItems <= 0 {
		return 0
	}

	result := int((searchIndex.CompleteItems * 100) / searchIndex.TotalItems)

	// The total is counted once, so records created during the run can push the count past it
	return min(result, 100)
}
