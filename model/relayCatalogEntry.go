package model

import "net/url"

// RelayCatalogEntry describes one relay that the relay catalog suggests to domain owners
type RelayCatalogEntry struct {
	Inbox    string `json:"inbox"`    // URL of the relay's inbox, where the Follow is sent
	Software string `json:"software"` // Name of the software that the relay runs, as its nodeinfo reports it
	Sites    int    `json:"sites"`    // Number of sites that the relay served when it was surveyed
	Policy   string `json:"policy"`   // Who may subscribe, one of the RelayPolicy* constants
	Location string `json:"location"` // Place the relay serves, if it names one
	Focus    string `json:"focus"`    // Audience, language, or subject the relay states, if any
}

// Host returns the hostname of this relay's inbox
func (entry RelayCatalogEntry) Host() string {

	if parsed, err := url.Parse(entry.Inbox); err == nil {
		return parsed.Hostname()
	}

	return ""
}

// PolicyLabel returns a human-friendly description of who may subscribe to this relay
func (entry RelayCatalogEntry) PolicyLabel() string {

	switch entry.Policy {

	case RelayPolicyOpen:
		return "Open to all"

	case RelayPolicyApproval:
		return "Operator approves each site"

	case RelayPolicyAllowlist:
		return "Ask the operator first"
	}

	return "Policy not stated"
}
