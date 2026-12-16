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
	pluginVersion = "0.1.0"
	pluginRepo    = "https://github.com/girayk/cpa-plugin-llm-council"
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

type councilConfig struct {
	Enabled         bool                `yaml:"enabled" json:"enabled"`
	LogPath         string              `yaml:"log_path" json:"log_path"`
	Profiles        []councilProfile    `yaml:"profiles" json:"profiles"`
	MemberFallbacks map[string][]string `yaml:"member_fallbacks,omitempty" json:"member_fallbacks,omitempty"`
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
		MemberFallbacks: map[string][]string{},
	}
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
	return cfg, nil
}

func (c councilConfig) matchProfile(requested string) (councilProfile, bool) {
	req := strings.ToLower(strings.TrimSpace(requested))
	for _, p := range c.Profiles {
		if strings.ToLower(strings.TrimSpace(p.ID)) == req {
			return p, true
		}
	}
	return councilProfile{}, false
}
