package model

// ActorSearch is the outcome of a search for accounts and feeds
type ActorSearch struct {
	Actors  []ActorSummary // The accounts and feeds found
	Problem string         // Why the address searched for could not be followed, for the person searching
}
