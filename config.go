package main

import (
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	pluginID      = "llm-council"
	pluginName    = "LLM Council"
	pluginVersion = "1.1.0"
	pluginRepo    = "https://github.com/girayk/cpa-plugin-llm-council"

	defaultStage1TimeoutSeconds = 60
	defaultStage2TimeoutSeconds = 45
	defaultMinQuorum            = 2
	defaultConsensusThreshold   = 0.72
	minConsensusThreshold       = 0.30
	maxConsensusThreshold       = 0.99
)

type councilProfile struct {
	ID                  string   `yaml:"id" json:"id"`
	Description         string   `yaml:"description" json:"description"`
	Members             []string `yaml:"members" json:"members"`
	Chairman            string   `yaml:"chairman" json:"chairman"`
	EnablePeerReview    bool     `yaml:"enable_peer_review" json:"enable_peer_review"`
	ContextLength       int64    `yaml:"context_length" json:"context_length"`
	MaxCompletionTokens int64    `yaml:"max_completion_tokens" json:"max_completion_tokens"`
	StageMaxTokens      int      `yaml:"stage_max_tokens" json:"stage_max_tokens"`
	ShowRankFooter      bool     `yaml:"show_rank_footer" json:"show_rank_footer"`
}

type councilRole struct {
	Name        string `yaml:"name" json:"name"`
	Instruction string `yaml:"instruction" json:"instruction"`
}

type councilPreset struct {
	ID                  string        `yaml:"id" json:"id"`
	Name                string        `yaml:"name,omitempty" json:"name,omitempty"`
	Description         string        `yaml:"description,omitempty" json:"description,omitempty"`
	Fast                bool          `yaml:"fast" json:"fast"`
	Members             []string      `yaml:"members,omitempty" json:"members,omitempty"`
	MaxMembers          int           `yaml:"max_members,omitempty" json:"max_members,omitempty"`
	Chairman            string        `yaml:"chairman,omitempty" json:"chairman,omitempty"`
	DebateMode          bool          `yaml:"debate_mode" json:"debate_mode"`
	Roles               []councilRole `yaml:"roles,omitempty" json:"roles,omitempty"`
	ChairmanPrompt      string        `yaml:"chairman_prompt,omitempty" json:"chairman_prompt,omitempty"`
	OutputLanguage      string        `yaml:"output_language,omitempty" json:"output_language,omitempty"`
	ConsensusSkipStage2 *bool         `yaml:"consensus_skip_stage2,omitempty" json:"consensus_skip_stage2,omitempty"`
}

type councilConfig struct {
	Enabled              bool                `yaml:"enabled" json:"enabled"`
	LogPath              string              `yaml:"log_path" json:"log_path"`
	Profiles             []councilProfile    `yaml:"profiles" json:"profiles"`
	MemberFallbacks      map[string][]string `yaml:"member_fallbacks,omitempty" json:"member_fallbacks,omitempty"`
	Stage1TimeoutSeconds int                 `yaml:"stage1_timeout_seconds" json:"stage1_timeout_seconds"`
	Stage2TimeoutSeconds int                 `yaml:"stage2_timeout_seconds" json:"stage2_timeout_seconds"`
	MinQuorum            int                 `yaml:"min_quorum" json:"min_quorum"`
	DebateMode           bool                `yaml:"debate_mode" json:"debate_mode"`
	Roles                []councilRole       `yaml:"roles,omitempty" json:"roles,omitempty"`
	ChairmanPrompt       string              `yaml:"chairman_prompt,omitempty" json:"chairman_prompt,omitempty"`
	OutputLanguage       string              `yaml:"output_language,omitempty" json:"output_language,omitempty"`
	ConsensusSkipStage2  bool                `yaml:"consensus_skip_stage2" json:"consensus_skip_stage2"`
	ConsensusThreshold   float64             `yaml:"consensus_threshold" json:"consensus_threshold"`
	Presets              []councilPreset     `yaml:"presets" json:"presets"`
}

type resolvedTarget struct {
	Profile             councilProfile
	PresetID            string
	RequestedModel      string
	MaxMembers          int
	DebateMode          bool
	Roles               []councilRole
	ChairmanPrompt      string
	OutputLanguage      string
	ConsensusSkipStage2 bool
}

func defaultCouncilRoles() []councilRole {
	return []councilRole{
		{
			Name:        "Architect",
			Instruction: "Focus on system design, modularity, scalability, long-term maintainability, and architectural trade-offs.",
		},
		{
			Name:        "Security & Edge-Case Critic",
			Instruction: "Act as a devil's advocate: scrutinize attack surfaces, failure modes, race conditions, hidden assumptions, and missing validation.",
		},
		{
			Name:        "Pragmatic Engineer",
			Instruction: "Favor the simplest maintainable solution, low operational cost, clarity, shipping speed, and avoiding over-engineering.",
		},
		{
			Name:        "Performance & Reliability Reviewer",
			Instruction: "Evaluate latency, throughput, memory usage, observability, fault tolerance, and graceful degradation paths.",
		},
	}
}

func defaultCouncilPresets() []councilPreset {
	return []councilPreset{
		{
			ID:             "council-review",
			Name:           "Code & Design Review",
			Description:    "3-stage debate council focused on bugs, security, edge cases, and maintainability.",
			Fast:           false,
			Members:        []string{},
			Chairman:       "",
			DebateMode:     true,
			ChairmanPrompt: "Prioritize concrete correctness bugs, security vulnerabilities, race conditions, and edge cases over style nitpicks. Group findings by severity and conclude with clear, actionable fixes.",
		},
		{
			ID:             "council-arch",
			Name:           "Architecture Decision",
			Description:    "3-stage debate council focused on architecture trade-offs, scalability, and risk analysis.",
			Fast:           false,
			Members:        []string{},
			Chairman:       "",
			DebateMode:     true,
			ChairmanPrompt: "Compare the architectural options across scalability, complexity, operational cost, and failure modes. Deliver one decisive recommendation with explicit trade-offs, key risks, and concrete next steps.",
		},
		{
			ID:             "council-quick",
			Name:           "Quick Verdict",
			Description:    "Fast 2-stage council using up to 2 active members for a concise, direct verdict.",
			Fast:           true,
			Members:        []string{},
			MaxMembers:     2,
			Chairman:       "",
			DebateMode:     false,
			ChairmanPrompt: "Keep the final answer crisp, direct, and concise. Lead with the recommended verdict and include only the essential reasoning.",
		},
	}
}

func defaultCouncilConfig() councilConfig {
	home, _ := os.UserHomeDir()
	logPath := ""
	if home != "" {
		logPath = filepath.Join(home, ".cli-proxy-api", "llm-council-history.jsonl")
	}
	return councilConfig{
		Enabled: true,
		LogPath: logPath,
		// Members & Chairman are empty by default: when unset, LLM Council automatically
		// discovers up to 3 distinct-family chat models from your live CLIProxyAPI catalog.
		// You can select exact models anytime in the Config UI or in config.yaml.
		Profiles: []councilProfile{
			{
				ID:                  "council",
				Description:         "3-stage LLM Council (Parallel First Opinions -> Anonymous Peer Review & Ranking -> Chairman Synthesis)",
				Members:             []string{},
				Chairman:            "",
				EnablePeerReview:    true,
				ContextLength:       400000,
				MaxCompletionTokens: 65536,
				StageMaxTokens:      4096,
				ShowRankFooter:      false,
			},
			{
				ID:                  "council-fast",
				Description:         "2-stage Fast LLM Council (Parallel First Opinions -> Direct Chairman Synthesis)",
				Members:             []string{},
				Chairman:            "",
				EnablePeerReview:    false,
				ContextLength:       400000,
				MaxCompletionTokens: 65536,
				StageMaxTokens:      3072,
				ShowRankFooter:      false,
			},
		},
		MemberFallbacks:      map[string][]string{},
		Stage1TimeoutSeconds: defaultStage1TimeoutSeconds,
		Stage2TimeoutSeconds: defaultStage2TimeoutSeconds,
		MinQuorum:            defaultMinQuorum,
		DebateMode:           false,
		Roles:                []councilRole{},
		ChairmanPrompt:       "",
		OutputLanguage:       "",
		ConsensusSkipStage2:  false,
		ConsensusThreshold:   defaultConsensusThreshold,
		Presets:              defaultCouncilPresets(),
	}
}

func normalizeRoles(roles []councilRole) []councilRole {
	if len(roles) == 0 {
		return []councilRole{}
	}
	out := make([]councilRole, 0, len(roles))
	for _, r := range roles {
		name := strings.TrimSpace(r.Name)
		inst := strings.TrimSpace(r.Instruction)
		if name == "" && inst == "" {
			continue
		}
		if name == "" {
			name = "Reviewer"
		}
		out = append(out, councilRole{Name: name, Instruction: inst})
	}
	return out
}

func normalizeMembers(members []string) []string {
	if len(members) == 0 {
		return []string{}
	}
	out := make([]string, 0, len(members))
	for _, m := range members {
		if m = strings.TrimSpace(m); m != "" {
			out = append(out, m)
		}
	}
	return out
}

func isValidModelID(id string) bool {
	id = strings.TrimSpace(id)
	return id != "" && !strings.ContainsAny(id, " \t\r\n")
}

func decodeCouncilConfig(rawYAML []byte) (councilConfig, error) {
	cfg := defaultCouncilConfig()
	if len(strings.TrimSpace(string(rawYAML))) == 0 {
		return cfg, nil
	}
	if err := yaml.Unmarshal(rawYAML, &cfg); err != nil {
		return councilConfig{}, err
	}
	if len(cfg.Profiles) == 0 {
		cfg.Profiles = defaultCouncilConfig().Profiles
	}
	for i := range cfg.Profiles {
		cfg.Profiles[i].ID = strings.TrimSpace(cfg.Profiles[i].ID)
		cfg.Profiles[i].Chairman = strings.TrimSpace(cfg.Profiles[i].Chairman)
		cfg.Profiles[i].Members = normalizeMembers(cfg.Profiles[i].Members)
		if cfg.Profiles[i].ContextLength <= 0 {
			cfg.Profiles[i].ContextLength = 400000
		}
		if cfg.Profiles[i].MaxCompletionTokens <= 0 {
			cfg.Profiles[i].MaxCompletionTokens = 65536
		}
		if cfg.Profiles[i].StageMaxTokens <= 0 {
			cfg.Profiles[i].StageMaxTokens = 4096
		}
	}
	if cfg.MemberFallbacks == nil {
		cfg.MemberFallbacks = map[string][]string{}
	}
	if cfg.Stage1TimeoutSeconds < 0 {
		cfg.Stage1TimeoutSeconds = 0
	}
	if cfg.Stage2TimeoutSeconds < 0 {
		cfg.Stage2TimeoutSeconds = 0
	}
	if cfg.MinQuorum < 1 {
		cfg.MinQuorum = 1
	}
	if cfg.ConsensusThreshold < minConsensusThreshold {
		cfg.ConsensusThreshold = minConsensusThreshold
	} else if cfg.ConsensusThreshold > maxConsensusThreshold {
		cfg.ConsensusThreshold = maxConsensusThreshold
	}
	cfg.Roles = normalizeRoles(cfg.Roles)
	cfg.ChairmanPrompt = strings.TrimSpace(cfg.ChairmanPrompt)
	cfg.OutputLanguage = strings.TrimSpace(cfg.OutputLanguage)

	if len(cfg.Presets) == 0 {
		cfg.Presets = defaultCouncilPresets()
	} else {
		for i := range cfg.Presets {
			cfg.Presets[i].ID = strings.TrimSpace(cfg.Presets[i].ID)
			cfg.Presets[i].Name = strings.TrimSpace(cfg.Presets[i].Name)
			cfg.Presets[i].Description = strings.TrimSpace(cfg.Presets[i].Description)
			cfg.Presets[i].Chairman = strings.TrimSpace(cfg.Presets[i].Chairman)
			cfg.Presets[i].Members = normalizeMembers(cfg.Presets[i].Members)
			if cfg.Presets[i].MaxMembers < 0 {
				cfg.Presets[i].MaxMembers = 0
			}
			cfg.Presets[i].Roles = normalizeRoles(cfg.Presets[i].Roles)
			cfg.Presets[i].ChairmanPrompt = strings.TrimSpace(cfg.Presets[i].ChairmanPrompt)
			cfg.Presets[i].OutputLanguage = strings.TrimSpace(cfg.Presets[i].OutputLanguage)
		}
	}
	return cfg, nil
}

func (c councilConfig) primaryProfile() councilProfile {
	for _, p := range c.Profiles {
		if strings.EqualFold(strings.TrimSpace(p.ID), "council") {
			return p
		}
	}
	if len(c.Profiles) > 0 {
		return c.Profiles[0]
	}
	return defaultCouncilConfig().Profiles[0]
}

func (c councilConfig) matchProfile(requested string) (councilProfile, bool) {
	req := strings.ToLower(strings.TrimSpace(requested))
	if req == "" {
		return councilProfile{}, false
	}
	for _, p := range c.Profiles {
		if strings.ToLower(strings.TrimSpace(p.ID)) == req {
			return p, true
		}
	}
	return councilProfile{}, false
}

func (c councilConfig) matchPreset(requested string) (councilPreset, bool) {
	req := strings.ToLower(strings.TrimSpace(requested))
	if req == "" {
		return councilPreset{}, false
	}
	for _, p := range c.Presets {
		if isValidModelID(p.ID) && strings.ToLower(strings.TrimSpace(p.ID)) == req {
			return p, true
		}
	}
	return councilPreset{}, false
}

func (c councilConfig) resolveTarget(requested string) (resolvedTarget, bool) {
	reqTrim := strings.TrimSpace(requested)
	if prof, ok := c.matchProfile(reqTrim); ok {
		return resolvedTarget{
			Profile:             prof,
			RequestedModel:      reqTrim,
			DebateMode:          c.DebateMode,
			Roles:               c.Roles,
			ChairmanPrompt:      c.ChairmanPrompt,
			OutputLanguage:      c.OutputLanguage,
			ConsensusSkipStage2: c.ConsensusSkipStage2,
		}, true
	}
	preset, ok := c.matchPreset(reqTrim)
	if !ok {
		return resolvedTarget{}, false
	}
	prof := c.primaryProfile()
	prof.ID = preset.ID
	if preset.Description != "" {
		prof.Description = preset.Description
	} else if preset.Name != "" {
		prof.Description = preset.Name
	}
	prof.EnablePeerReview = !preset.Fast
	maxMembers := 0
	if len(preset.Members) > 0 {
		prof.Members = append([]string(nil), preset.Members...)
	} else if preset.MaxMembers > 0 {
		maxMembers = preset.MaxMembers
	}
	if preset.Chairman != "" {
		prof.Chairman = preset.Chairman
	}
	roles := c.Roles
	if len(preset.Roles) > 0 {
		roles = preset.Roles
	}
	chairPrompt := c.ChairmanPrompt
	if preset.ChairmanPrompt != "" {
		chairPrompt = preset.ChairmanPrompt
	}
	outLang := c.OutputLanguage
	if preset.OutputLanguage != "" {
		outLang = preset.OutputLanguage
	}
	skipS2 := c.ConsensusSkipStage2
	if preset.ConsensusSkipStage2 != nil {
		skipS2 = *preset.ConsensusSkipStage2
	}
	return resolvedTarget{
		Profile:             prof,
		PresetID:            preset.ID,
		RequestedModel:      reqTrim,
		MaxMembers:          maxMembers,
		DebateMode:          c.DebateMode || preset.DebateMode,
		Roles:               roles,
		ChairmanPrompt:      chairPrompt,
		OutputLanguage:      outLang,
		ConsensusSkipStage2: skipS2,
	}, true
}
