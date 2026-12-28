package service

import (
	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/form"
)

// ruleActionGroups maps each rule-action lookup group's name to its rule type and audience
var ruleActionGroups = map[string]struct {
	ruleType   string
	serverWide bool
}{
	"rule-actions-actor":         {ruleType: model.RuleTypeActor},
	"rule-actions-domain":        {ruleType: model.RuleTypeDomain},
	"rule-actions-tag":           {ruleType: model.RuleTypeTag},
	"rule-actions-server-actor":  {ruleType: model.RuleTypeActor, serverWide: true},
	"rule-actions-server-domain": {ruleType: model.RuleTypeDomain, serverWide: true},
	"rule-actions-server-tag":    {ruleType: model.RuleTypeTag, serverWide: true},
}

// ruleActionDescriptions holds what each Action does, by rule type and audience (false = one User)
var ruleActionDescriptions = map[string]map[bool][3]string{

	// Label, Mute, Block
	model.RuleTypeActor: {
		false: {
			"Their posts still appear, behind a content warning.",
			"Their posts are hidden from your newsfeed. They can still follow you and see your posts. (one-way)",
			"Their posts are refused, and your posts are no longer delivered to them. (two-way)",
		},
		true: {
			"Their posts still appear for everyone here, behind a content warning.",
			"Their posts are hidden from every newsfeed on this server. They can still follow people here.",
			"Their posts are refused, and nobody here can deliver posts to them.",
		},
	},

	model.RuleTypeDomain: {
		false: {
			"Posts from this server still appear, behind a content warning.",
			"Posts from this server are hidden from your newsfeed. People there can still follow you and see your posts. (one-way)",
			"Posts from this server are refused, and your posts are no longer delivered to anyone there. (two-way)",
		},
		true: {
			"Posts from this server still appear for everyone here, behind a content warning.",
			"Posts from this server are hidden from every newsfeed on this server.",
			"Posts from this server are refused, and nobody here can deliver posts to anyone there.",
		},
	},

	model.RuleTypeTag: {
		false: {
			"Posts with this hashtag still appear, behind a content warning.",
			"Posts with this hashtag are hidden from your newsfeed.",
			"Posts with this hashtag are hidden from your newsfeed. Saving the rule also removes replies and reactions with this hashtag from your own posts.",
		},
		true: {
			"Posts with this hashtag still appear for everyone here, behind a content warning.",
			"Posts with this hashtag are hidden from every newsfeed on this server.",
			"Posts with this hashtag are hidden from every newsfeed on this server. Saving the rule also removes replies and reactions with this hashtag from everyone's posts.",
		},
	},
}

// ruleActionCodes returns the Label, Mute, and Block choices for one rule type, worded for its audience
func ruleActionCodes(ruleType string, serverWide bool) []form.LookupCode {

	descriptions := ruleActionDescriptions[ruleType][serverWide]

	return []form.LookupCode{
		{Value: model.RuleActionLabel, Icon: "tag", Label: "Label", Description: descriptions[0]},
		{Value: model.RuleActionMute, Icon: "mic-mute", Label: "Mute", Description: descriptions[1]},
		{Value: model.RuleActionBlock, Icon: "ban", Label: "Block", Description: descriptions[2]},
	}
}

// actorRuleButtons returns the quick editor's choices: Allow (no rule), then a User's person-rule actions
func actorRuleButtons() []form.LookupCode {

	allow := form.LookupCode{Value: "", Icon: "check-circle", Label: "Allow", Description: "No rule. You see their posts, and they see yours."}

	return append([]form.LookupCode{allow}, ruleActionCodes(model.RuleTypeActor, false)...)
}
