package service

import (
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/queries"
	"github.com/benpate/data"
	"github.com/benpate/derp"
)

// ClaimSearchIndex records that a search index rebuild has started, unless another rebuild has
// reported progress since staleBefore.  It returns TRUE if this rebuild holds the claim.
func (service *Domain) ClaimSearchIndex(session data.Session, status model.DomainSearchIndex, staleBefore int64) (bool, error) {

	const location = "service.Domain.ClaimSearchIndex"

	writableDomain, err := queries.ClaimSearchIndex(session, status, staleBefore)

	if err != nil {
		return false, derp.Wrap(err, location, "Claiming search index rebuild")
	}

	return service.publishSearchIndex(writableDomain), nil
}

// SetSearchIndex records the progress of the search index rebuild that began at status.StartDate.
// It returns FALSE if a newer rebuild has claimed the Domain since.
func (service *Domain) SetSearchIndex(session data.Session, status model.DomainSearchIndex) (bool, error) {

	const location = "service.Domain.SetSearchIndex"

	writableDomain, err := queries.SetSearchIndex(session, status)

	if err != nil {
		return false, derp.Wrap(err, location, "Recording search index progress")
	}

	return service.publishSearchIndex(writableDomain), nil
}

// publishSearchIndex refreshes this server's cached Domain with one that a search index write
// returned, and returns TRUE if there was one.  Other servers hear the change through WatchDomain.
func (service *Domain) publishSearchIndex(writableDomain *model.WritableDomain) bool {

	// RULE: A blank record published here would make the next Save insert a second Domain
	if writableDomain == nil {
		return false
	}

	service.publish(*writableDomain)
	return true
}
