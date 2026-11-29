package dataset

import (
	"slices"
	"sync"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/delta"
)

// Relays returns the relay catalog that ships with Emissary, ranked by the number of sites each relay serves.
// Each relay is switched off and has no ID, because the sync gives each domain's copy an ID of its own.
func Relays() []model.Relay {

	// RULE: Clone, so that no caller can change the list every other caller reads
	return slices.Clone(relays())
}

// relays builds the list once. Its source is the survey in RELAYS §1.3 in emissary-specs, taken on 2026-11-02 and revised on 2026-11-29.
var relays = sync.OnceValue(func() []model.Relay {

	result := []model.Relay{
		{InboxURL: "https://relay.intahnet.co.uk/inbox", Software: "activity-relay", Sites: 1651, Policy: model.RelayPolicyUnknown, Location: "", Focus: ""},
		{InboxURL: "https://relay.an.exchange/inbox", Software: "activityrelay", Sites: 1054, Policy: model.RelayPolicyOpen, Location: "", Focus: ""},
		{InboxURL: "https://relay.toot.io/inbox", Software: "activity-relay", Sites: 902, Policy: model.RelayPolicyOpen, Location: "", Focus: "general"},
		{InboxURL: "https://relay.minecloud.ro/inbox", Software: "aoderelay", Sites: 719, Policy: model.RelayPolicyOpen, Location: "", Focus: ""},
		{InboxURL: "https://relay.froth.zone/inbox", Software: "activityrelay", Sites: 689, Policy: model.RelayPolicyOpen, Location: "", Focus: ""},
		{InboxURL: "https://rel.re/inbox", Software: "relre", Sites: 581, Policy: model.RelayPolicyOpen, Location: "", Focus: "general"},
		{InboxURL: "https://relay.dresden.network/inbox", Software: "activity-relay", Sites: 500, Policy: model.RelayPolicyUnknown, Location: "", Focus: ""},
		{InboxURL: "https://mastodon-relay.thedoodleproject.net/inbox", Software: "aoderelay", Sites: 476, Policy: model.RelayPolicyAllowlist, Location: "", Focus: ""},
		{InboxURL: "https://relay.101010.pl/inbox", Software: "aoderelay", Sites: 449, Policy: model.RelayPolicyOpen, Location: "", Focus: ""},
		{InboxURL: "https://relay.mycrowd.ca/inbox", Software: "aoderelay", Sites: 432, Policy: model.RelayPolicyOpen, Location: "", Focus: "English-primary servers under 5,000 users"},
		{InboxURL: "https://relay.infosec.exchange/inbox", Software: "aoderelay", Sites: 425, Policy: model.RelayPolicyApproval, Location: "", Focus: ""},
		{InboxURL: "https://hashtag-relay.dtp-mstdn.jp/inbox", Software: "selective-relay", Sites: 419, Policy: model.RelayPolicyOpen, Location: "", Focus: "posts with hashtags"},
		{InboxURL: "https://mastodon-relay.moew.science/inbox", Software: "coma", Sites: 414, Policy: model.RelayPolicyOpen, Location: "", Focus: "Chinese"},
		{InboxURL: "https://relay.nya.one/inbox", Software: "activity-relay", Sites: 308, Policy: model.RelayPolicyUnknown, Location: "", Focus: ""},
		{InboxURL: "https://relay.gay/inbox", Software: "aoderelay", Sites: 288, Policy: model.RelayPolicyOpen, Location: "", Focus: "queer communities"},
		{InboxURL: "https://fedi-relay.gyptazy.com/inbox", Software: "aoderelay", Sites: 286, Policy: model.RelayPolicyOpen, Location: "", Focus: "tech"},
		{InboxURL: "https://relay.kanoa.de/inbox", Software: "aoderelay", Sites: 282, Policy: model.RelayPolicyOpen, Location: "", Focus: "German"},
		{InboxURL: "https://relay.toot.yukimochi.jp/inbox", Software: "activity-relay", Sites: 280, Policy: model.RelayPolicyApproval, Location: "", Focus: "Japanese"},
		{InboxURL: "https://relay.fedibird.com/inbox", Software: "pub-relay", Sites: 249, Policy: model.RelayPolicyUnknown, Location: "", Focus: ""},
		{InboxURL: "https://relay.misskey.gg/inbox", Software: "aoderelay", Sites: 248, Policy: model.RelayPolicyOpen, Location: "", Focus: ""},
		{InboxURL: "https://relay.dico.gg/inbox", Software: "aoderelay", Sites: 247, Policy: model.RelayPolicyOpen, Location: "", Focus: ""},
		{InboxURL: "https://relay.mastodon.nu/inbox", Software: "aoderelay", Sites: 201, Policy: model.RelayPolicyOpen, Location: "Scandinavia", Focus: ""},
		{InboxURL: "https://relay.1d4.us/inbox", Software: "activityrelay", Sites: 164, Policy: model.RelayPolicyUnknown, Location: "", Focus: ""},
		{InboxURL: "https://relay.publicsquare.global/inbox", Software: "aoderelay", Sites: 158, Policy: model.RelayPolicyOpen, Location: "", Focus: "English-primary servers"},
		{InboxURL: "https://relay.fedi.agency/inbox", Software: "activityrelay", Sites: 119, Policy: model.RelayPolicyOpen, Location: "", Focus: "general"},
		{InboxURL: "https://activityrelay.beep.computer/inbox", Software: "activity-relay", Sites: 109, Policy: model.RelayPolicyApproval, Location: "", Focus: "French"},
		{InboxURL: "https://relay.glauca.space/inbox", Software: "aoderelay", Sites: 107, Policy: model.RelayPolicyOpen, Location: "", Focus: ""},
		{InboxURL: "https://relay.isle.moe/inbox", Software: "activity-relay", Sites: 102, Policy: model.RelayPolicyUnknown, Location: "", Focus: ""},
		{InboxURL: "https://relay.dragon-fly.club/inbox", Software: "activity-relay", Sites: 93, Policy: model.RelayPolicyUnknown, Location: "", Focus: "Chinese"},
		{InboxURL: "https://relay.asonix.dog/inbox", Software: "aoderelay", Sites: 90, Policy: model.RelayPolicyAllowlist, Location: "", Focus: "furry"},
		{InboxURL: "https://relay.wagnersnetz.de/inbox", Software: "activity-relay", Sites: 84, Policy: model.RelayPolicyOpen, Location: "", Focus: ""},
		{InboxURL: "https://relay.shc.kanagawa.jp/inbox", Software: "activityrelay", Sites: 79, Policy: model.RelayPolicyUnknown, Location: "Shonan, Japan", Focus: ""},
		{InboxURL: "https://de.relay.pfalz.social/inbox", Software: "aoderelay", Sites: 57, Policy: model.RelayPolicyAllowlist, Location: "", Focus: "German"},
		{InboxURL: "https://pub-relay.shc.kanagawa.jp/inbox", Software: "pub-relay", Sites: 50, Policy: model.RelayPolicyUnknown, Location: "", Focus: ""},
		{InboxURL: "https://relay.synth.download/inbox", Software: "aoderelay", Sites: 49, Policy: model.RelayPolicyAllowlist, Location: "", Focus: "synths, furry, tech, LGBTQIA+"},
		{InboxURL: "https://relay.mstdn.ro/inbox", Software: "aoderelay", Sites: 45, Policy: model.RelayPolicyOpen, Location: "", Focus: "Romanian"},
		{InboxURL: "https://relay.wig.gl/inbox", Software: "activity-relay", Sites: 29, Policy: model.RelayPolicyUnknown, Location: "", Focus: ""},
		{InboxURL: "https://relay.social.net.ua/inbox", Software: "activityrelay", Sites: 27, Policy: model.RelayPolicyUnknown, Location: "", Focus: ""},
		{InboxURL: "https://relay.bark.lgbt/inbox", Software: "aoderelay", Sites: 25, Policy: model.RelayPolicyOpen, Location: "", Focus: "furry, LGBTQ+"},
		{InboxURL: "https://open.relay.social.techniverse.net/inbox", Software: "aoderelay", Sites: 24, Policy: model.RelayPolicyOpen, Location: "Germany, Austria, Switzerland", Focus: ""},
		{InboxURL: "https://relay.bolha.one/inbox", Software: "aoderelay", Sites: 23, Policy: model.RelayPolicyAllowlist, Location: "", Focus: "Portuguese"},
		{InboxURL: "https://relay.fedimins.net/inbox", Software: "aoderelay", Sites: 21, Policy: model.RelayPolicyAllowlist, Location: "", Focus: "German-speaking admins"},
		{InboxURL: "https://relay-new.activitypub.ca/inbox", Software: "activityrelay", Sites: 20, Policy: model.RelayPolicyUnknown, Location: "", Focus: "all posts or chosen hashtags"},
		{InboxURL: "https://relay.witter.cz/inbox", Software: "activityrelay", Sites: 19, Policy: model.RelayPolicyApproval, Location: "", Focus: "Czech"},
		{InboxURL: "https://aprelay.real-ity.com/inbox", Software: "activityrelay", Sites: 18, Policy: model.RelayPolicyUnknown, Location: "", Focus: ""},
		{InboxURL: "https://relay.mp-development.de/inbox", Software: "activityrelay", Sites: 18, Policy: model.RelayPolicyUnknown, Location: "", Focus: ""},
		{InboxURL: "https://relay.activitypub.ca/inbox", Software: "activityrelay", Sites: 17, Policy: model.RelayPolicyAllowlist, Location: "Canada", Focus: ""},
		{InboxURL: "https://relay.retronerd.at/inbox", Software: "aoderelay", Sites: 14, Policy: model.RelayPolicyOpen, Location: "", Focus: ""},
		{InboxURL: "https://relay.social.seattle.wa.us/inbox", Software: "activity-relay", Sites: 14, Policy: model.RelayPolicyUnknown, Location: "", Focus: ""},
		{InboxURL: "https://relay.kryta.app/inbox", Software: "aoderelay", Sites: 11, Policy: model.RelayPolicyOpen, Location: "", Focus: ""},
		{InboxURL: "https://relay.universeodon.com/inbox", Software: "aoderelay", Sites: 10, Policy: model.RelayPolicyAllowlist, Location: "", Focus: ""},
		{InboxURL: "https://relay.fedi.cr/inbox", Software: "aoderelay", Sites: 9, Policy: model.RelayPolicyAllowlist, Location: "Latin America", Focus: "small servers"},
		{InboxURL: "https://relay.rollenspiel.monster/inbox", Software: "aoderelay", Sites: 8, Policy: model.RelayPolicyAllowlist, Location: "", Focus: "roleplay"},
		{InboxURL: "https://relay.darmstadt.social/inbox", Software: "activityrelay", Sites: 7, Policy: model.RelayPolicyUnknown, Location: "Rhine-Main, Germany", Focus: "German"},
		{InboxURL: "https://relay.libori.social/inbox", Software: "aoderelay", Sites: 7, Policy: model.RelayPolicyAllowlist, Location: "", Focus: "church, German-speaking"},
		{InboxURL: "https://relay.fro.ge/inbox", Software: "aoderelay", Sites: 7, Policy: model.RelayPolicyOpen, Location: "", Focus: "general"},
		{InboxURL: "https://relay.organica.social/inbox", Software: "aoderelay", Sites: 7, Policy: model.RelayPolicyAllowlist, Location: "", Focus: "Portuguese, partner instances"},
		{InboxURL: "https://relay.wansaw.com/inbox", Software: "wansawrelay", Sites: 4, Policy: model.RelayPolicyOpen, Location: "", Focus: "general"},
		{InboxURL: "https://relay.hadan.social/inbox", Software: "aoderelay", Sites: 4, Policy: model.RelayPolicyOpen, Location: "", Focus: "German"},
		{InboxURL: "https://relayap.com/inbox", Software: "cf-activity-relay", Sites: 3, Policy: model.RelayPolicyUnknown, Location: "", Focus: "general"},
		{InboxURL: "https://relay.argentwolf.org/inbox", Software: "activity-relay", Sites: 2, Policy: model.RelayPolicyOpen, Location: "", Focus: "general"},
		{InboxURL: "https://relay.manalejandro.com/inbox", Software: "cf-activity-relay", Sites: 0, Policy: model.RelayPolicyUnknown, Location: "", Focus: "general"},
	}

	// RULE: Switch every relay off, because a Relay with no state reads as switched on
	for index := range result {
		result[index].StateID = delta.NewString(model.RelayStateOff)
	}

	return result
})
