package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const maxStoredRuns = 60

type councilRunRecord struct {
	ID               string          `json:"id"`
	Timestamp        int64           `json:"ts"`
	ProfileID        string          `json:"profile_id"`
	RequestedModel   string          `json:"requested_model,omitempty"`
	Preset           string          `json:"preset,omitempty"`
	DebateMode       bool            `json:"debate_mode,omitempty"`
	Chairman         string          `json:"chairman"`
	UserQuery        string          `json:"user_query"`
	Stage1           []stage1Result  `json:"stage1"`
	Stage2           []stage2Result  `json:"stage2,omitempty"`
	Stage2Skipped    bool            `json:"stage2_skipped,omitempty"`
	Stage2SkipReason string          `json:"stage2_skip_reason,omitempty"`
	ConsensusScore   float64         `json:"consensus_score,omitempty"`
	AggregateRanks   []aggregateRank `json:"aggregate_ranks,omitempty"`
	Stage1Ms         int64           `json:"stage1_ms"`
	Stage2Ms         int64           `json:"stage2_ms"`
	Stage3Ms         int64           `json:"stage3_ms"`
	TotalMs          int64           `json:"total_ms"`
	DurationMs       int64           `json:"duration_ms"`
	SkippedToolLoop  bool            `json:"skipped_tool_loop,omitempty"`
	Status           int             `json:"status"`
}

type modelHost interface {
	Execute(pluginapi.HostModelExecutionRequest) (pluginapi.HostModelExecutionResponse, error)
	StartStream(pluginapi.HostModelExecutionRequest) (pluginapi.HostModelStreamResponse, error)
	ReadStream(string) (pluginapi.HostModelStreamReadResponse, error)
	CloseStream(string) error
	Emit(string, []byte) error
	ClosePluginStream(string, string)
	Catalog() ([]catalogEntry, error)
	Log(level, message string, fields map[string]any)
}

type llmCouncilPlugin struct {
	mu     sync.Mutex
	config councilConfig
	runs   []councilRunRecord
}

func newLLMCouncilPlugin(configYAML []byte, prev *llmCouncilPlugin) (*llmCouncilPlugin, pluginapi.Metadata, error) {
	cfg, err := decodeCouncilConfig(configYAML)
	if err != nil {
		return nil, pluginapi.Metadata{}, err
	}
	p := &llmCouncilPlugin{
		config: cfg,
		runs:   make([]councilRunRecord, 0, 32),
	}
	if prev != nil {
		prev.mu.Lock()
		p.runs = append(p.runs, prev.runs...)
		prev.mu.Unlock()
	}

	meta := pluginapi.Metadata{
		Name:             pluginName,
		Version:          pluginVersion,
		Author:           "girayk",
		GitHubRepository: pluginRepo,
		Logo:             mgmtLogoPath,
		ConfigFields: []pluginapi.ConfigField{
			{Name: "enabled", Type: pluginapi.ConfigFieldTypeBoolean, Description: "Enable LLM Council."},
			{Name: "log_path", Type: pluginapi.ConfigFieldTypeString, Description: "JSONL path for full 3-stage council transcripts."},
			{Name: "profiles", Type: pluginapi.ConfigFieldTypeArray, Description: "Council virtual model profiles (members, chairman, enable_peer_review, show_rank_footer). Leave members/chairman empty for automatic live-catalog discovery."},
			{Name: "member_fallbacks", Type: pluginapi.ConfigFieldTypeObject, Description: "Optional per-model fallback list if a council member is unavailable."},
			{Name: "stage1_timeout_seconds", Type: pluginapi.ConfigFieldTypeInteger, Description: "Per-member timeout in seconds for Stage 1 (0 disables extra per-call timeout)."},
			{Name: "stage2_timeout_seconds", Type: pluginapi.ConfigFieldTypeInteger, Description: "Per-member timeout in seconds for Stage 2 (0 disables extra per-call timeout)."},
			{Name: "min_quorum", Type: pluginapi.ConfigFieldTypeInteger, Description: "Minimum successful Stage 1 responses required to proceed (clamped to member count)."},
			{Name: "debate_mode", Type: pluginapi.ConfigFieldTypeBoolean, Description: "Assign distinct persona roles to Stage 1 members."},
			{Name: "roles", Type: pluginapi.ConfigFieldTypeArray, Description: "Custom debate mode roles ({name, instruction}). Defaults to built-in personas when empty."},
			{Name: "chairman_prompt", Type: pluginapi.ConfigFieldTypeString, Description: "Optional custom synthesis instruction appended to the Stage 3 Chairman prompt."},
			{Name: "output_language", Type: pluginapi.ConfigFieldTypeString, Description: "Optional output language lock for the Stage 3 Chairman (empty matches user language)."},
			{Name: "consensus_skip_stage2", Type: pluginapi.ConfigFieldTypeBoolean, Description: "Skip Stage 2 peer review when Stage 1 responses reach consensus similarity threshold."},
			{Name: "consensus_threshold", Type: pluginapi.ConfigFieldTypeNumber, Description: "Minimum pairwise TF cosine similarity (0.30-0.99) required to skip Stage 2."},
			{Name: "presets", Type: pluginapi.ConfigFieldTypeArray, Description: "Virtual model presets (council-review, council-arch, council-quick, or custom)."},
		},
	}
	return p, meta, nil
}

func (p *llmCouncilPlugin) RegisterModels() pluginapi.ModelRegistrationResponse {
	p.mu.Lock()
	cfg := p.config
	p.mu.Unlock()

	resp := pluginapi.ModelRegistrationResponse{Provider: pluginID}
	if !cfg.Enabled {
		return resp
	}
	resp.Models = make([]pluginapi.ModelInfo, 0, len(cfg.Profiles)+len(cfg.Presets))
	seen := make(map[string]bool, len(cfg.Profiles)+len(cfg.Presets))
	for _, prof := range cfg.Profiles {
		id := strings.TrimSpace(prof.ID)
		key := strings.ToLower(id)
		if !isValidModelID(id) || seen[key] {
			continue
		}
		seen[key] = true
		resp.Models = append(resp.Models, pluginapi.ModelInfo{
			ID:                  id,
			Object:              "model",
			OwnedBy:             pluginID,
			DisplayName:         id,
			Name:                id,
			Description:         prof.Description,
			ContextLength:       prof.ContextLength,
			InputTokenLimit:     prof.ContextLength,
			MaxCompletionTokens: prof.MaxCompletionTokens,
			OutputTokenLimit:    prof.MaxCompletionTokens,
			UserDefined:         true,
		})
	}
	base := cfg.primaryProfile()
	for _, preset := range cfg.Presets {
		id := strings.TrimSpace(preset.ID)
		key := strings.ToLower(id)
		if !isValidModelID(id) || seen[key] {
			continue
		}
		seen[key] = true
		desc := strings.TrimSpace(preset.Description)
		if desc == "" {
			desc = strings.TrimSpace(preset.Name)
		}
		resp.Models = append(resp.Models, pluginapi.ModelInfo{
			ID:                  id,
			Object:              "model",
			OwnedBy:             pluginID,
			DisplayName:         id,
			Name:                id,
			Description:         desc,
			ContextLength:       base.ContextLength,
			InputTokenLimit:     base.ContextLength,
			MaxCompletionTokens: base.MaxCompletionTokens,
			OutputTokenLimit:    base.MaxCompletionTokens,
			UserDefined:         true,
		})
	}
	return resp
}

func (p *llmCouncilPlugin) RouteModel(req pluginapi.ModelRouteRequest) pluginapi.ModelRouteResponse {
	p.mu.Lock()
	cfg := p.config
	p.mu.Unlock()

	if !cfg.Enabled {
		return pluginapi.ModelRouteResponse{Handled: false}
	}
	if _, ok := cfg.resolveTarget(req.RequestedModel); !ok {
		return pluginapi.ModelRouteResponse{Handled: false}
	}
	return pluginapi.ModelRouteResponse{
		Handled:    true,
		TargetKind: pluginapi.ModelRouteTargetSelf,
		Reason:     pluginID + ":matched",
	}
}

type executionBody struct {
	body             []byte
	entryProtocol    string
	responseProtocol string
}

func extractExecutionBody(req pluginapi.ExecutorRequest) executionBody {
	source := normalizeProtocol(req.SourceFormat)
	format := normalizeProtocol(req.Format)
	if len(req.OriginalRequest) > 0 {
		entry := firstNonEmpty(source, inferProtocol(req.OriginalRequest), format, "openai")
		return executionBody{
			body:             bytes.Clone(req.OriginalRequest),
			entryProtocol:    entry,
			responseProtocol: firstNonEmpty(source, entry),
		}
	}
	if len(req.Payload) > 0 {
		entry := firstNonEmpty(format, inferProtocol(req.Payload), source, "openai")
		return executionBody{
			body:             bytes.Clone(req.Payload),
			entryProtocol:    entry,
			responseProtocol: firstNonEmpty(source, entry),
		}
	}
	entry := firstNonEmpty(source, format, "openai")
	return executionBody{entryProtocol: entry, responseProtocol: firstNonEmpty(source, entry)}
}

func cloneValues(v url.Values) url.Values {
	if v == nil {
		return nil
	}
	out := make(url.Values, len(v))
	for k, vals := range v {
		out[k] = append([]string(nil), vals...)
	}
	return out
}

func (p *llmCouncilPlugin) saveRun(cfg councilConfig, delib councilDeliberation, stage3Ms, totalMs int64, status int, host modelHost) {
	now := time.Now()
	rec := councilRunRecord{
		ID:               fmt.Sprintf("council-%d", now.UnixMilli()),
		Timestamp:        now.UnixMilli(),
		ProfileID:        delib.ProfileID,
		RequestedModel:   delib.RequestedModel,
		Preset:           delib.Preset,
		DebateMode:       delib.DebateMode,
		Chairman:         delib.Chairman,
		UserQuery:        clipText(delib.UserQuery, 400),
		Stage1:           delib.Stage1,
		Stage2:           delib.Stage2,
		Stage2Skipped:    delib.Stage2Skipped,
		Stage2SkipReason: delib.Stage2SkipReason,
		ConsensusScore:   delib.ConsensusScore,
		AggregateRanks:   delib.AggregateRanks,
		Stage1Ms:         delib.Stage1Ms,
		Stage2Ms:         delib.Stage2Ms,
		Stage3Ms:         stage3Ms,
		TotalMs:          totalMs,
		DurationMs:       totalMs,
		SkippedToolLoop:  delib.SkippedToolLoop,
		Status:           status,
	}

	p.mu.Lock()
	p.runs = append(p.runs, rec)
	if len(p.runs) > maxStoredRuns {
		p.runs = p.runs[len(p.runs)-maxStoredRuns:]
	}
	p.mu.Unlock()

	if cfg.LogPath != "" {
		go appendRunJSONL(cfg.LogPath, rec)
	}
	if host != nil {
		fields := map[string]any{
			"profile":        delib.ProfileID,
			"chairman":       delib.Chairman,
			"members":        len(delib.Stage1),
			"stage1_ms":      delib.Stage1Ms,
			"stage2_ms":      delib.Stage2Ms,
			"stage3_ms":      stage3Ms,
			"total_ms":       totalMs,
			"tool_loop":      delib.SkippedToolLoop,
			"stage2_skipped": delib.Stage2Skipped,
			"status":         status,
		}
		if delib.Preset != "" {
			fields["preset"] = delib.Preset
		}
		if delib.ConsensusScore > 0 {
			fields["consensus_score"] = delib.ConsensusScore
		}
		host.Log("info", "llm-council completed", fields)
	}
}

func appendRunJSONL(logPath string, rec councilRunRecord) {
	b, err := json.Marshal(rec)
	if err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(logPath), 0o755)
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(b, '\n'))
}

func (p *llmCouncilPlugin) liveCatalog(host modelHost) []catalogEntry {
	if host == nil {
		return nil
	}
	cat, err := host.Catalog()
	if err != nil {
		return nil
	}
	return cat
}

func statusCodeFromErr(err error) int {
	var se statusError
	if errors.As(err, &se) && se.status > 0 {
		return se.status
	}
	if errors.Is(err, context.Canceled) {
		return 499
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return http.StatusGatewayTimeout
	}
	return http.StatusBadGateway
}

func (p *llmCouncilPlugin) executeWithHost(req pluginapi.ExecutorRequest, host modelHost) (pluginapi.ExecutorResponse, error) {
	if host == nil {
		return pluginapi.ExecutorResponse{}, statusError{status: http.StatusBadGateway, message: "host callback unavailable"}
	}
	p.mu.Lock()
	cfg := p.config
	p.mu.Unlock()

	target, ok := cfg.resolveTarget(req.Model)
	if !ok {
		return pluginapi.ExecutorResponse{}, statusError{status: http.StatusBadRequest, message: "unknown council profile: " + req.Model}
	}
	profile := target.Profile

	totalStart := time.Now()
	bodyInfo := extractExecutionBody(req)
	extracted := extractConversation(bodyInfo.entryProtocol, bodyInfo.body)
	catalog := p.liveCatalog(host)

	delib, delibErr := runCouncilDeliberation(context.Background(), target, cfg, extracted, catalog, host)
	if delibErr != nil {
		p.saveRun(cfg, delib, 0, time.Since(totalStart).Milliseconds(), statusCodeFromErr(delibErr), host)
		return pluginapi.ExecutorResponse{}, delibErr
	}
	if delib.Chairman == "" {
		return pluginapi.ExecutorResponse{}, statusError{status: http.StatusServiceUnavailable, message: "no eligible chairman model found in CLIProxyAPI catalog; select models in the LLM Council config panel"}
	}

	addon := ""
	if !delib.SkippedToolLoop {
		addon = buildChairmanPromptAddon(delib, profile.ShowRankFooter, target.ChairmanPrompt, target.OutputLanguage)
	}
	chairmanBody := injectChairmanBody(bodyInfo.entryProtocol, bodyInfo.body, delib.Chairman, addon)

	s3Start := time.Now()
	resp, err := host.Execute(pluginapi.HostModelExecutionRequest{
		EntryProtocol: bodyInfo.entryProtocol,
		ExitProtocol:  bodyInfo.responseProtocol,
		Model:         delib.Chairman,
		Stream:        false,
		Body:          chairmanBody,
		Headers:       sanitizeNestedHeaders(req.Headers),
		Query:         cloneValues(req.Query),
		Alt:           req.Alt,
	})
	s3Ms := time.Since(s3Start).Milliseconds()
	totalMs := time.Since(totalStart).Milliseconds()

	if err != nil {
		p.saveRun(cfg, delib, s3Ms, totalMs, http.StatusBadGateway, host)
		return pluginapi.ExecutorResponse{}, err
	}
	status := resp.StatusCode
	if status == 0 {
		status = http.StatusOK
	}
	p.saveRun(cfg, delib, s3Ms, totalMs, status, host)
	if status >= 400 {
		return pluginapi.ExecutorResponse{}, statusError{status: status, message: fmt.Sprintf("chairman %s returned HTTP %d", delib.Chairman, status)}
	}
	hdrs := cloneHeader(resp.Headers)
	if hdrs == nil {
		hdrs = make(http.Header)
	}
	hdrs.Set("X-Council-Profile", profile.ID)
	hdrs.Set("X-Council-Chairman", delib.Chairman)
	meta := map[string]any{
		"council_profile": profile.ID,
		"chairman":        delib.Chairman,
	}
	if target.PresetID != "" {
		hdrs.Set("X-Council-Preset", target.PresetID)
		meta["preset"] = target.PresetID
	}
	return pluginapi.ExecutorResponse{
		Payload:  resp.Body,
		Headers:  hdrs,
		Metadata: meta,
	}, nil
}

func (p *llmCouncilPlugin) executeStreamWithHost(ctx context.Context, req pluginapi.ExecutorRequest, pluginStreamID string, host modelHost, onReady func()) error {
	if host == nil {
		return statusError{status: http.StatusBadGateway, message: "host callback unavailable"}
	}
	p.mu.Lock()
	cfg := p.config
	p.mu.Unlock()

	target, ok := cfg.resolveTarget(req.Model)
	if !ok {
		return statusError{status: http.StatusBadRequest, message: "unknown council profile: " + req.Model}
	}
	profile := target.Profile

	totalStart := time.Now()
	bodyInfo := extractExecutionBody(req)
	extracted := extractConversation(bodyInfo.entryProtocol, bodyInfo.body)
	catalog := p.liveCatalog(host)

	// Open stream handler immediately; CLIProxyAPI's own native keep-alive handles the wait
	// while Stages 1 & 2 deliberate in parallel. Never emit raw SSE comment bytes via host.Emit
	// because CLIProxyAPI frames each emitted payload as "data: <payload>\n\n".
	if onReady != nil {
		onReady()
	}

	delib, delibErr := runCouncilDeliberation(ctx, target, cfg, extracted, catalog, host)
	if delibErr != nil {
		p.saveRun(cfg, delib, 0, time.Since(totalStart).Milliseconds(), statusCodeFromErr(delibErr), host)
		return delibErr
	}

	if ctx.Err() != nil {
		return ctx.Err()
	}
	if delib.Chairman == "" {
		return statusError{status: http.StatusServiceUnavailable, message: "no eligible chairman model found in CLIProxyAPI catalog"}
	}

	addon := ""
	if !delib.SkippedToolLoop {
		addon = buildChairmanPromptAddon(delib, profile.ShowRankFooter, target.ChairmanPrompt, target.OutputLanguage)
	}
	chairmanBody := injectChairmanBody(bodyInfo.entryProtocol, bodyInfo.body, delib.Chairman, addon)

	s3Start := time.Now()
	startResp, startErr := host.StartStream(pluginapi.HostModelExecutionRequest{
		EntryProtocol: bodyInfo.entryProtocol,
		ExitProtocol:  bodyInfo.responseProtocol,
		Model:         delib.Chairman,
		Stream:        true,
		Body:          chairmanBody,
		Headers:       sanitizeNestedHeaders(req.Headers),
		Query:         cloneValues(req.Query),
		Alt:           req.Alt,
	})
	if startErr != nil || startResp.StatusCode >= 400 || strings.TrimSpace(startResp.StreamID) == "" {
		if startResp.StreamID != "" {
			_ = host.CloseStream(startResp.StreamID)
		}
		p.saveRun(cfg, delib, time.Since(s3Start).Milliseconds(), time.Since(totalStart).Milliseconds(), startResp.StatusCode, host)
		if startErr != nil {
			return startErr
		}
		return statusError{status: startResp.StatusCode, message: fmt.Sprintf("chairman stream %s failed with HTTP %d", delib.Chairman, startResp.StatusCode)}
	}

	closeUpstream := sync.OnceFunc(func() {
		_ = host.CloseStream(startResp.StreamID)
	})
	stopCancel := context.AfterFunc(ctx, closeUpstream)
	defer func() {
		stopCancel()
		closeUpstream()
	}()

	for {
		if ctx.Err() != nil {
			p.saveRun(cfg, delib, time.Since(s3Start).Milliseconds(), time.Since(totalStart).Milliseconds(), 499, host)
			return ctx.Err()
		}
		chunk, readErr := host.ReadStream(startResp.StreamID)
		if readErr != nil {
			p.saveRun(cfg, delib, time.Since(s3Start).Milliseconds(), time.Since(totalStart).Milliseconds(), http.StatusBadGateway, host)
			return readErr
		}
		if strings.TrimSpace(chunk.Error) != "" {
			p.saveRun(cfg, delib, time.Since(s3Start).Milliseconds(), time.Since(totalStart).Milliseconds(), http.StatusBadGateway, host)
			return statusError{status: http.StatusBadGateway, message: chunk.Error}
		}
		if len(chunk.Payload) > 0 {
			if emitErr := host.Emit(pluginStreamID, chunk.Payload); emitErr != nil {
				return emitErr
			}
		}
		if chunk.Done {
			p.saveRun(cfg, delib, time.Since(s3Start).Milliseconds(), time.Since(totalStart).Milliseconds(), http.StatusOK, host)
			return nil
		}
	}
}

type statusError struct {
	status  int
	message string
}

func (e statusError) Error() string { return e.message }
