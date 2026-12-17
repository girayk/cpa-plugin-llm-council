package main

import (
	_ "embed"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

//go:embed dashboard.html
var councilDashboardHTML []byte

//go:embed logo.png
var councilLogoPNG []byte

const (
	mgmtBasePath      = "/v0/management/plugins/" + pluginID
	mgmtDashboardPath = "/v0/resource/plugins/" + pluginID + "/config"
	mgmtLogoPath      = "/v0/resource/plugins/" + pluginID + "/logo.png"
)

type managementRegistrationResponse struct {
	Routes    []managementRoute `json:"routes,omitempty"`
	Resources []resourceRoute   `json:"resources,omitempty"`
}

type managementRoute struct {
	Method      string `json:"Method"`
	Path        string `json:"Path"`
	Description string `json:"Description,omitempty"`
}

type resourceRoute struct {
	Path        string `json:"Path"`
	Menu        string `json:"Menu,omitempty"`
	Description string `json:"Description,omitempty"`
}

func councilManagementRegistration() managementRegistrationResponse {
	return managementRegistrationResponse{
		Routes: []managementRoute{
			{Method: http.MethodGet, Path: "/plugins/" + pluginID + "/catalog", Description: "List live chat models registered in CLIProxyAPI grouped by family."},
			{Method: http.MethodGet, Path: "/plugins/" + pluginID + "/effective-config", Description: "Read active LLM Council configuration and resolved auto-discovered defaults."},
			{Method: http.MethodGet, Path: "/plugins/" + pluginID + "/runs", Description: "List recent LLM Council 3-stage deliberation transcripts."},
		},
		Resources: []resourceRoute{
			{
				Path:        "/config",
				Menu:        "LLM Council",
				Description: "Configure council member models, chairman, peer review settings, and inspect 3-stage deliberations.",
			},
			{
				Path: "/logo.png",
			},
		},
	}
}

func handleManagementRequest(p *llmCouncilPlugin, host modelHost, req pluginapi.ManagementRequest) pluginapi.ManagementResponse {
	path := strings.TrimRight(strings.TrimSpace(req.Path), "/")

	if path == mgmtDashboardPath {
		return pluginapi.ManagementResponse{
			StatusCode: http.StatusOK,
			Headers:    http.Header{"Content-Type": []string{"text/html; charset=utf-8"}},
			Body:       councilDashboardHTML,
		}
	}

	if path == mgmtLogoPath {
		return pluginapi.ManagementResponse{
			StatusCode: http.StatusOK,
			Headers: http.Header{
				"Content-Type":  []string{"image/png"},
				"Cache-Control": []string{"public, max-age=86400"},
			},
			Body: councilLogoPNG,
		}
	}

	if path == mgmtBasePath+"/catalog" {
		var catalog []catalogEntry
		if host != nil {
			if c, err := host.Catalog(); err == nil {
				catalog = c
			}
		}
		chatModels := make([]catalogEntry, 0, len(catalog))
		for _, item := range catalog {
			if !isNonChatSpecialtyModel(item.Model) {
				chatModels = append(chatModels, item)
			}
		}
		autoMembers := autoDiscoverMembers(catalog, 3)
		autoChairman := ""
		if len(autoMembers) > 0 {
			autoChairman = autoMembers[0]
		}
		return jsonMgmtResponse(http.StatusOK, map[string]any{
			"models":          chatModels,
			"all_models":      catalog,
			"auto_discovered": map[string]any{"members": autoMembers, "chairman": autoChairman},
		})
	}

	if path == mgmtBasePath+"/effective-config" {
		if p == nil {
			return jsonMgmtResponse(http.StatusOK, map[string]any{
				"config":          defaultCouncilConfig(),
				"default_roles":   defaultCouncilRoles(),
				"default_presets": defaultCouncilPresets(),
			})
		}
		p.mu.Lock()
		cfg := p.config
		p.mu.Unlock()
		var catalog []catalogEntry
		if host != nil {
			if c, err := host.Catalog(); err == nil {
				catalog = c
			}
		}
		resolved := make([]map[string]any, 0, len(cfg.Profiles)+len(cfg.Presets))
		seen := make(map[string]bool, len(cfg.Profiles)+len(cfg.Presets))
		for _, prof := range cfg.Profiles {
			m, ch := resolveProfileModels(prof, cfg, catalog)
			seen[strings.ToLower(prof.ID)] = true
			resolved = append(resolved, map[string]any{
				"id":       prof.ID,
				"kind":     "profile",
				"members":  m,
				"chairman": ch,
			})
		}
		for _, preset := range cfg.Presets {
			if !isValidModelID(preset.ID) || seen[strings.ToLower(preset.ID)] {
				continue
			}
			if target, ok := cfg.resolveTarget(preset.ID); ok {
				m, ch := resolveTargetModels(target, cfg, catalog)
				resolved = append(resolved, map[string]any{
					"id":       preset.ID,
					"kind":     "preset",
					"members":  m,
					"chairman": ch,
				})
			}
		}
		return jsonMgmtResponse(http.StatusOK, map[string]any{
			"config":          cfg,
			"resolved":        resolved,
			"default_roles":   defaultCouncilRoles(),
			"default_presets": defaultCouncilPresets(),
		})
	}

	if path == mgmtBasePath+"/runs" {
		if p == nil {
			return jsonMgmtResponse(http.StatusOK, map[string]any{"runs": []any{}})
		}
		p.mu.Lock()
		list := append([]councilRunRecord(nil), p.runs...)
		p.mu.Unlock()
		return jsonMgmtResponse(http.StatusOK, map[string]any{"runs": list})
	}

	return jsonMgmtResponse(http.StatusNotFound, map[string]any{"error": "not found: " + path})
}

func jsonMgmtResponse(status int, payload any) pluginapi.ManagementResponse {
	b, _ := json.Marshal(payload)
	return pluginapi.ManagementResponse{
		StatusCode: status,
		Headers:    http.Header{"Content-Type": []string{"application/json"}},
		Body:       b,
	}
}
