package service

import (
	"regexp"
	"slices"
)

// GroupDegradeProfile controls one answer-based check, never the calibrated
// minimal probe. It has no endpoint, credentials or transport overrides.
type GroupDegradeProfile struct {
	Model  string `json:"model"`
	Effort string `json:"effort"`
}

var groupDegradeModelName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:/-]{0,127}$`)

func (profile GroupDegradeProfile) valid() bool {
	switch profile.Effort {
	case "none", "minimal", "low", "medium", "high", "xhigh", "max":
		return groupDegradeModelName.MatchString(profile.Model)
	}
	return false
}

// CheckProfile resolves the same settings for an outgoing request and its
// persisted account marker. Missing entries use the pre-existing defaults.
func (p GroupDegradePolicy) CheckProfile(key string) GroupDegradeProfile {
	if key == groupCheckQuick {
		return GroupDegradeProfile{Model: GroupDegradeProbeModel, Effort: "minimal"}
	}
	if profile, ok := p.CheckProfiles[key]; ok {
		return profile
	}
	switch key {
	case groupCheckKnowledgeDate:
		return GroupDegradeProfile{Model: GroupDegradeAnswerModel, Effort: "xhigh"}
	case groupCheckAnswer, groupCheckDingdong:
		return GroupDegradeProfile{Model: GroupDegradeAnswerModel, Effort: "low"}
	}
	return GroupDegradeProfile{}
}

// Older workers reject the profiled mode rather than silently running a
// different model and acting on the resulting verdict during a rollout.
func (p GroupDegradePolicy) validProfiles() bool {
	if p.Mode != "profiled" {
		return len(p.CheckProfiles) == 0
	}
	if len(p.CheckProfiles) == 0 || len(p.CheckProfiles) > 3 {
		return false
	}
	for key, profile := range p.CheckProfiles {
		if key != groupCheckAnswer && key != groupCheckDingdong && key != groupCheckKnowledgeDate {
			return false
		}
		selected := slices.Contains(p.Checks, key) || (key == groupCheckAnswer && p.VerifyAnswer)
		if !profile.valid() || !selected {
			return false
		}
	}
	return true
}
