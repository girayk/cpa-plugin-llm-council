package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
	"gopkg.in/yaml.v3"
)

type fakeCouncilHost struct {
	mu            sync.Mutex
	catalog       []catalogEntry
	execCalls     []pluginapi.HostModelExecutionRequest
	streamCalls   []pluginapi.HostModelExecutionRequest
	emittedChunks [][]byte
	streamStep    int
	execFn        func(ctx context.Context, req pluginapi.HostModelExecutionRequest) (pluginapi.HostModelExecutionResponse, error)
}

func (f *fakeCouncilHost) Catalog() ([]catalogEntry, error)  { return f.catalog, nil }
func (f *fakeCouncilHost) Log(_, _ string, _ map[string]any) {}

func (f *fakeCouncilHost) Execute(req pluginapi.HostModelExecutionRequest) (pluginapi.HostModelExecutionResponse, error) {
	return f.ExecuteContext(context.Background(), req)
}

func (f *fakeCouncilHost) ExecuteContext(ctx context.Context, req pluginapi.HostModelExecutionRequest) (pluginapi.HostModelExecutionResponse, error) {
	f.mu.Lock()
	f.execCalls = append(f.execCalls, req)
	fn := f.execFn
	f.mu.Unlock()

	if fn != nil {
		return fn(ctx, req)
	}

	bodyStr := string(req.Body)
	var content string
	if strings.Contains(bodyStr, "llm_council_deliberation") {
		content = "Unified Chairman Synthesis combining all models."
	} else if strings.Contains(bodyStr, "FINAL RANKING:") {
		content = "Response B is most thorough, Response A is strong, Response C missed edge cases.\n\nFINAL RANKING:\n1. Response B\n2. Response A\n3. Response C"
	} else {
		content = "Independent expert answer from " + req.Model
	}

	respBody, _ := json.Marshal(map[string]any{
		"model":   req.Model,
		"choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": content}}},
	})
	return pluginapi.HostModelExecutionResponse{StatusCode: 200, Body: respBody}, nil
}

func (f *fakeCouncilHost) StartStream(req pluginapi.HostModelExecutionRequest) (pluginapi.HostModelStreamResponse, error) {
	f.mu.Lock()
	f.streamCalls = append(f.streamCalls, req)
	f.streamStep = 0
	f.mu.Unlock()
	return pluginapi.HostModelStreamResponse{StatusCode: 200, StreamID: "up-1"}, nil
}

func (f *fakeCouncilHost) ReadStream(_ string) (pluginapi.HostModelStreamReadResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.streamStep++
	if f.streamStep == 1 {
		return pluginapi.HostModelStreamReadResponse{
			Payload: []byte("data: {\"choices\":[{\"delta\":{\"content\":\"Synthesized\"}}]}\n\n"),
			Done:    false,
		}, nil
	}
	return pluginapi.HostModelStreamReadResponse{
		Payload: []byte("data: [DONE]\n\n"),
		Done:    true,
	}, nil
}

func (f *fakeCouncilHost) CloseStream(_ string) error { return nil }
func (f *fakeCouncilHost) Emit(_ string, payload []byte) error {
	f.mu.Lock()
	f.emittedChunks = append(f.emittedChunks, append([]byte(nil), payload...))
	f.mu.Unlock()
	return nil
}
func (f *fakeCouncilHost) ClosePluginStream(_, _ string) {}

func (f *fakeCouncilHost) execCallCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.execCalls)
}

func TestAutoDiscoverMembersAcrossFamilies(t *testing.T) {
	catalog := []catalogEntry{
		{Provider: "anthropic", Model: "claude-sonnet-4-5", Family: "claude"},
		{Provider: "anthropic", Model: "claude-opus-4-6", Family: "claude"},
		{Provider: "google", Model: "gemini-2.5-flash", Family: "gemini"},
		{Provider: "google", Model: "gemini-2.5-pro", Family: "gemini"},
		{Provider: "openai", Model: "gpt-image-1.5", Family: "openai"},
		{Provider: "openai", Model: "gpt-5.2-pro", Family: "openai"},
		{Provider: "qwen", Model: "qwen-audio-3.0-tts-plus", Family: "qwen"},
	}

	picked := autoDiscoverMembers(catalog, 3)
	if len(picked) != 3 {
		t.Fatalf("expected 3 auto-discovered members, got %v", picked)
	}
	if picked[0] != "claude-opus-4-6" || picked[1] != "gemini-2.5-pro" || picked[2] != "gpt-5.2-pro" {
		t.Fatalf("unexpected auto-discovered members: %v", picked)
	}
}

func TestThreeStageCouncilAutoDiscoveryAndStream(t *testing.T) {
	// Zero hardcoded models in config — relies 100% on live catalog auto-discovery!
	p, _, err := newLLMCouncilPlugin([]byte("enabled: true\nlog_path: \"\"\n"), nil)
	if err != nil {
		t.Fatalf("newLLMCouncilPlugin: %v", err)
	}
	h := &fakeCouncilHost{
		catalog: []catalogEntry{
			{Provider: "claude", Model: "claude-opus-5-5-high", Family: "claude"},
			{Provider: "antigravity", Model: "gemini-4-neon-high", Family: "gemini"},
			{Provider: "codex", Model: "gpt-6.3-astra", Family: "openai"},
		},
	}

	// 1. Full 3-stage non-streaming council
	body1, _ := json.Marshal(map[string]any{
		"model":    "council",
		"messages": []map[string]any{{"role": "user", "content": "Compare Raft vs Paxos"}},
	})
	resp, err := p.executeWithHost(pluginapi.ExecutorRequest{
		Model:           "council",
		SourceFormat:    "openai",
		OriginalRequest: body1,
	}, h)
	if err != nil {
		t.Fatalf("council execute failed: %v", err)
	}
	if !strings.Contains(string(resp.Payload), "Unified Chairman Synthesis") {
		t.Fatalf("expected chairman synthesis, got: %s", string(resp.Payload))
	}
	if len(h.execCalls) != 7 {
		t.Fatalf("expected 7 calls (3 S1 + 3 S2 + 1 S3), got %d", len(h.execCalls))
	}
	if len(p.runs) != 1 || p.runs[0].AggregateRanks[0].Model != "gemini-4-neon-high" {
		t.Fatalf("expected Response B (gemini-4-neon-high) ranked #1, got %+v", p.runs)
	}

	// 2. Streaming council-fast (3 S1 + 1 Chairman stream)
	h.execCalls = nil
	body2, _ := json.Marshal(map[string]any{
		"model":    "council-fast",
		"stream":   true,
		"messages": []map[string]any{{"role": "user", "content": "Design Go error handling"}},
	})
	ready := false
	err = p.executeStreamWithHost(context.Background(), pluginapi.ExecutorRequest{
		Model:           "council-fast",
		SourceFormat:    "openai",
		OriginalRequest: body2,
	}, "client-1", h, func() { ready = true })
	if err != nil {
		t.Fatalf("council-fast stream failed: %v", err)
	}
	if !ready || len(h.execCalls) != 3 || len(h.streamCalls) != 1 {
		t.Fatalf("unexpected stream calls: ready=%v exec=%d stream=%d", ready, len(h.execCalls), len(h.streamCalls))
	}

	// 3. Tool-call loop bypasses Stages 1 & 2
	h.execCalls = nil
	body3, _ := json.Marshal(map[string]any{
		"model": "council",
		"messages": []map[string]any{
			{"role": "user", "content": "Edit file"},
			{"role": "assistant", "content": nil, "tool_calls": []map[string]any{{"id": "tc1"}}},
			{"role": "tool", "tool_call_id": "tc1", "content": "ok"},
		},
	})
	_, err = p.executeWithHost(pluginapi.ExecutorRequest{
		Model:           "council",
		SourceFormat:    "openai",
		OriginalRequest: body3,
	}, h)
	if err != nil {
		t.Fatalf("tool loop failed: %v", err)
	}
	if len(h.execCalls) != 1 {
		t.Fatalf("expected 1 direct Chairman call during tool loop, got %d", len(h.execCalls))
	}

	// 4. Management /catalog and /config page
	catResp := handleManagementRequest(p, h, pluginapi.ManagementRequest{Method: http.MethodGet, Path: mgmtBasePath + "/catalog"})
	if catResp.StatusCode != http.StatusOK || !strings.Contains(string(catResp.Body), "gemini-4-neon-high") {
		t.Fatalf("unexpected catalog management response: %d %s", catResp.StatusCode, string(catResp.Body))
	}
	htmlResp := handleManagementRequest(p, h, pluginapi.ManagementRequest{Method: http.MethodGet, Path: mgmtDashboardPath})
	if htmlResp.StatusCode != http.StatusOK || !strings.Contains(string(htmlResp.Body), "LLM Council") {
		t.Fatalf("unexpected dashboard HTML response: %d", htmlResp.StatusCode)
	}
}

func makeJSONResp(model, content string) pluginapi.HostModelExecutionResponse {
	b, _ := json.Marshal(map[string]any{
		"model":   model,
		"choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": content}}},
	})
	return pluginapi.HostModelExecutionResponse{StatusCode: 200, Body: b}
}

func decodeChatMessages(t *testing.T, raw []byte) []chatMsg {
	t.Helper()
	var payload struct {
		Messages []chatMsg `json:"messages"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("unmarshal messages: %v", err)
	}
	return payload.Messages
}

func TestStage1TimeoutAndQuorumMet(t *testing.T) {
	t.Parallel()
	cfgYAML := `
enabled: true
log_path: ""
stage1_timeout_seconds: 1
stage2_timeout_seconds: 2
min_quorum: 2
`
	p, _, err := newLLMCouncilPlugin([]byte(cfgYAML), nil)
	if err != nil {
		t.Fatalf("newLLMCouncilPlugin: %v", err)
	}
	h := &fakeCouncilHost{
		catalog: []catalogEntry{
			{Provider: "p1", Model: "alpha-pro", Family: "claude"},
			{Provider: "p2", Model: "beta-pro", Family: "gemini"},
			{Provider: "p3", Model: "gamma-pro", Family: "openai"},
		},
		execFn: func(ctx context.Context, req pluginapi.HostModelExecutionRequest) (pluginapi.HostModelExecutionResponse, error) {
			msgs := decodeChatMessages(t, req.Body)
			last := msgs[len(msgs)-1].Content
			if strings.Contains(last, "llm_council_deliberation") {
				return makeJSONResp(req.Model, "Final synthesis with two survivors."), nil
			}
			if strings.Contains(last, "FINAL RANKING:") {
				return makeJSONResp(req.Model, "Good.\n\nFINAL RANKING:\n1. Response A\n2. Response B"), nil
			}
			if req.Model == "gamma-pro" {
				<-ctx.Done()
				return pluginapi.HostModelExecutionResponse{}, ctx.Err()
			}
			time.Sleep(15 * time.Millisecond)
			return makeJSONResp(req.Model, "Detailed answer from "+req.Model+" covering design and reliability."), nil
		},
	}

	reqBody, _ := json.Marshal(map[string]any{
		"model":    "council",
		"messages": []map[string]any{{"role": "user", "content": "Design a queue"}},
	})
	resp, err := p.executeWithHost(pluginapi.ExecutorRequest{
		Model:           "council",
		SourceFormat:    "openai",
		OriginalRequest: reqBody,
	}, h)
	if err != nil {
		t.Fatalf("expected quorum to succeed, got error: %v", err)
	}
	if !strings.Contains(string(resp.Payload), "Final synthesis with two survivors.") {
		t.Fatalf("unexpected payload: %s", string(resp.Payload))
	}
	if len(p.runs) != 1 {
		t.Fatalf("expected 1 stored run, got %d", len(p.runs))
	}
	run := p.runs[0]
	if run.DurationMs != run.TotalMs || run.TotalMs < 900 {
		t.Fatalf("expected duration_ms >= 900 matching total_ms, got total=%d duration=%d", run.TotalMs, run.DurationMs)
	}
	var foundTimedOut bool
	for _, s := range run.Stage1 {
		if s.Model == "gamma-pro" {
			foundTimedOut = s.TimedOut
			if !s.TimedOut || s.Error == "" || s.DurationMs < 900 {
				t.Fatalf("expected gamma-pro timeout recorded, got %+v", s)
			}
		} else if s.DurationMs < 10 {
			t.Fatalf("expected duration_ms recorded for %s, got %+v", s.Model, s)
		}
	}
	if !foundTimedOut {
		t.Fatalf("gamma-pro timeout entry missing from %+v", run.Stage1)
	}
	// Only the 2 Stage 1 survivors should be called for Stage 2
	if len(run.Stage2) != 2 {
		t.Fatalf("expected 2 Stage 2 reviewers, got %d", len(run.Stage2))
	}
}

func TestStage1BelowQuorumFailsCleanly(t *testing.T) {
	t.Parallel()
	cfgYAML := `
enabled: true
log_path: ""
stage1_timeout_seconds: 1
min_quorum: 2
`
	p, _, err := newLLMCouncilPlugin([]byte(cfgYAML), nil)
	if err != nil {
		t.Fatalf("newLLMCouncilPlugin: %v", err)
	}
	h := &fakeCouncilHost{
		catalog: []catalogEntry{
			{Provider: "p1", Model: "alpha-pro", Family: "claude"},
			{Provider: "p2", Model: "beta-pro", Family: "gemini"},
			{Provider: "p3", Model: "gamma-pro", Family: "openai"},
		},
		execFn: func(ctx context.Context, req pluginapi.HostModelExecutionRequest) (pluginapi.HostModelExecutionResponse, error) {
			switch req.Model {
			case "beta-pro":
				return pluginapi.HostModelExecutionResponse{StatusCode: 500, Body: []byte("upstream boom")}, nil
			case "gamma-pro":
				<-ctx.Done()
				return pluginapi.HostModelExecutionResponse{}, ctx.Err()
			default:
				return makeJSONResp(req.Model, "Only survivor answer."), nil
			}
		},
	}

	reqBody, _ := json.Marshal(map[string]any{
		"model":    "council",
		"messages": []map[string]any{{"role": "user", "content": "Test quorum failure"}},
	})
	_, err = p.executeWithHost(pluginapi.ExecutorRequest{
		Model:           "council",
		SourceFormat:    "openai",
		OriginalRequest: reqBody,
	}, h)
	if err == nil {
		t.Fatalf("expected quorum error, got nil")
	}
	msg := err.Error()
	if !strings.Contains(msg, "quorum not met") || !strings.Contains(msg, "beta-pro") || !strings.Contains(msg, "gamma-pro") {
		t.Fatalf("unexpected quorum error message: %s", msg)
	}
	var se statusError
	if !errors.As(err, &se) || se.status != http.StatusBadGateway {
		t.Fatalf("expected HTTP 502 statusError, got %T %v", err, err)
	}
	if len(p.runs) != 1 || p.runs[0].Status != http.StatusBadGateway {
		t.Fatalf("expected failed run recorded with 502, got %+v", p.runs)
	}
	if h.execCallCount() != 3 {
		t.Fatalf("expected only 3 Stage 1 calls (no Stage 2/3), got %d", h.execCallCount())
	}
}

func TestStage1QuorumAllTimeoutsAndStage2TimeoutAndClamp(t *testing.T) {
	t.Parallel()
	// 1. Clamp min_quorum to len(members) = 1
	pClamp, _, err := newLLMCouncilPlugin([]byte("enabled: true\nlog_path: \"\"\nmin_quorum: 5\n"), nil)
	if err != nil {
		t.Fatalf("newLLMCouncilPlugin: %v", err)
	}
	hClamp := &fakeCouncilHost{
		catalog: []catalogEntry{{Provider: "p1", Model: "solo-pro", Family: "claude"}},
	}
	reqBody, _ := json.Marshal(map[string]any{
		"model":    "council",
		"messages": []map[string]any{{"role": "user", "content": "Solo question"}},
	})
	if _, err := pClamp.executeWithHost(pluginapi.ExecutorRequest{Model: "council", SourceFormat: "openai", OriginalRequest: reqBody}, hClamp); err != nil {
		t.Fatalf("expected clamped quorum to succeed for solo member, got: %v", err)
	}

	// 2. Stage 2 timeout does not abort Stage 3
	pS2, _, err := newLLMCouncilPlugin([]byte("enabled: true\nlog_path: \"\"\nstage1_timeout_seconds: 5\nstage2_timeout_seconds: 1\nmin_quorum: 2\n"), nil)
	if err != nil {
		t.Fatalf("newLLMCouncilPlugin: %v", err)
	}
	hS2 := &fakeCouncilHost{
		catalog: []catalogEntry{
			{Provider: "p1", Model: "alpha-pro", Family: "claude"},
			{Provider: "p2", Model: "beta-pro", Family: "gemini"},
		},
		execFn: func(ctx context.Context, req pluginapi.HostModelExecutionRequest) (pluginapi.HostModelExecutionResponse, error) {
			msgs := decodeChatMessages(t, req.Body)
			last := msgs[len(msgs)-1].Content
			if strings.Contains(last, "llm_council_deliberation") {
				return makeJSONResp(req.Model, "Chairman done despite S2 timeout."), nil
			}
			if strings.Contains(last, "FINAL RANKING:") && req.Model == "beta-pro" {
				<-ctx.Done()
				return pluginapi.HostModelExecutionResponse{}, ctx.Err()
			}
			if strings.Contains(last, "FINAL RANKING:") {
				return makeJSONResp(req.Model, "FINAL RANKING:\n1. Response A\n2. Response B"), nil
			}
			return makeJSONResp(req.Model, "Stage 1 opinion from "+req.Model), nil
		},
	}
	if _, err := pS2.executeWithHost(pluginapi.ExecutorRequest{Model: "council", SourceFormat: "openai", OriginalRequest: reqBody}, hS2); err != nil {
		t.Fatalf("expected Stage 3 to succeed when 1 Stage 2 reviewer times out, got: %v", err)
	}
	var s2TimedOut bool
	for _, r := range pS2.runs[0].Stage2 {
		if r.ReviewerModel == "beta-pro" && r.TimedOut && r.DurationMs >= 900 {
			s2TimedOut = true
		}
	}
	if !s2TimedOut {
		t.Fatalf("expected beta-pro Stage 2 timeout recorded, got %+v", pS2.runs[0].Stage2)
	}

	// 3. All Stage 1 failures timed out -> HTTP 504
	p504, _, err := newLLMCouncilPlugin([]byte("enabled: true\nlog_path: \"\"\nstage1_timeout_seconds: 1\nmin_quorum: 2\n"), nil)
	if err != nil {
		t.Fatalf("newLLMCouncilPlugin: %v", err)
	}
	h504 := &fakeCouncilHost{
		catalog: []catalogEntry{
			{Provider: "p1", Model: "alpha-pro", Family: "claude"},
			{Provider: "p2", Model: "beta-pro", Family: "gemini"},
		},
		execFn: func(ctx context.Context, _ pluginapi.HostModelExecutionRequest) (pluginapi.HostModelExecutionResponse, error) {
			<-ctx.Done()
			return pluginapi.HostModelExecutionResponse{}, ctx.Err()
		},
	}
	_, err = p504.executeWithHost(pluginapi.ExecutorRequest{Model: "council", SourceFormat: "openai", OriginalRequest: reqBody}, h504)
	var se statusError
	if !errors.As(err, &se) || se.status != http.StatusGatewayTimeout {
		t.Fatalf("expected HTTP 504 when all Stage 1 members time out, got %T %v", err, err)
	}
}

func TestDebateModeRoleInjectionAndAnonymizedStage2(t *testing.T) {
	t.Parallel()
	cfgYAML := `
enabled: true
log_path: ""
debate_mode: true
`
	p, _, err := newLLMCouncilPlugin([]byte(cfgYAML), nil)
	if err != nil {
		t.Fatalf("newLLMCouncilPlugin: %v", err)
	}
	var mu sync.Mutex
	s1SystemByModel := map[string]string{}
	var s2UserPrompt, s3UserPrompt string
	h := &fakeCouncilHost{
		catalog: []catalogEntry{
			{Provider: "p1", Model: "alpha-pro", Family: "claude"},
			{Provider: "p2", Model: "beta-pro", Family: "gemini"},
			{Provider: "p3", Model: "gamma-pro", Family: "openai"},
		},
		execFn: func(_ context.Context, req pluginapi.HostModelExecutionRequest) (pluginapi.HostModelExecutionResponse, error) {
			msgs := decodeChatMessages(t, req.Body)
			last := msgs[len(msgs)-1].Content
			mu.Lock()
			if strings.Contains(last, "llm_council_deliberation") {
				s3UserPrompt = last
				mu.Unlock()
				return makeJSONResp(req.Model, "Debate synthesis."), nil
			}
			if strings.Contains(last, "FINAL RANKING:") {
				s2UserPrompt = last
				mu.Unlock()
				return makeJSONResp(req.Model, "FINAL RANKING:\n1. Response A\n2. Response B\n3. Response C"), nil
			}
			s1SystemByModel[req.Model] = msgs[0].Content
			mu.Unlock()
			return makeJSONResp(req.Model, "Distinct technical analysis covering key tradeoffs, failure modes, and constraints."), nil
		},
	}

	reqBody, _ := json.Marshal(map[string]any{
		"model":    "council",
		"messages": []map[string]any{{"role": "user", "content": "Review our auth flow"}},
	})
	if _, err := p.executeWithHost(pluginapi.ExecutorRequest{Model: "council", SourceFormat: "openai", OriginalRequest: reqBody}, h); err != nil {
		t.Fatalf("execute failed: %v", err)
	}
	if !strings.Contains(s1SystemByModel["alpha-pro"], "Architect") {
		t.Fatalf("expected Architect role for alpha-pro, got: %s", s1SystemByModel["alpha-pro"])
	}
	if !strings.Contains(s1SystemByModel["beta-pro"], "Security & Edge-Case Critic") {
		t.Fatalf("expected Security role for beta-pro, got: %s", s1SystemByModel["beta-pro"])
	}
	if !strings.Contains(s1SystemByModel["gamma-pro"], "Pragmatic Engineer") {
		t.Fatalf("expected Pragmatic role for gamma-pro, got: %s", s1SystemByModel["gamma-pro"])
	}
	if strings.Contains(s2UserPrompt, "Role:") || strings.Contains(s2UserPrompt, "alpha-pro") || strings.Contains(s2UserPrompt, "Architect") {
		t.Fatalf("Stage 2 prompt leaked identity/role: %s", s2UserPrompt)
	}
	if !strings.Contains(s2UserPrompt, "different assigned perspective") {
		t.Fatalf("expected perspective fairness note in Stage 2 prompt")
	}
	if !strings.Contains(s3UserPrompt, "Role: Architect") {
		t.Fatalf("expected role label in Stage 3 prompt, got: %s", s3UserPrompt)
	}
	run := p.runs[0]
	if !run.DebateMode || run.Stage1[0].Role != "Architect" || run.Stage1[1].Role != "Security & Edge-Case Critic" {
		t.Fatalf("expected debate_mode and roles recorded on run, got %+v", run.Stage1)
	}
}

func TestChairmanPromptAndOutputLanguageInjection(t *testing.T) {
	t.Parallel()
	cfgYAML := `
enabled: true
log_path: ""
chairman_prompt: "End with a Risk Checklist."
output_language: "Turkish"
`
	p, _, err := newLLMCouncilPlugin([]byte(cfgYAML), nil)
	if err != nil {
		t.Fatalf("newLLMCouncilPlugin: %v", err)
	}
	var s3Prompt string
	h := &fakeCouncilHost{
		catalog: []catalogEntry{
			{Provider: "p1", Model: "alpha-pro", Family: "claude"},
			{Provider: "p2", Model: "beta-pro", Family: "gemini"},
		},
		execFn: func(_ context.Context, req pluginapi.HostModelExecutionRequest) (pluginapi.HostModelExecutionResponse, error) {
			msgs := decodeChatMessages(t, req.Body)
			last := msgs[len(msgs)-1].Content
			if strings.Contains(last, "llm_council_deliberation") {
				s3Prompt = last
				return makeJSONResp(req.Model, "Turkce sentez."), nil
			}
			return makeJSONResp(req.Model, "Answer from "+req.Model), nil
		},
	}

	reqBody, _ := json.Marshal(map[string]any{
		"model":    "council-fast",
		"messages": []map[string]any{{"role": "user", "content": "Explain Raft"}},
	})
	if _, err := p.executeWithHost(pluginapi.ExecutorRequest{Model: "council-fast", SourceFormat: "openai", OriginalRequest: reqBody}, h); err != nil {
		t.Fatalf("execute failed: %v", err)
	}
	if !strings.Contains(s3Prompt, "Write the entire final synthesis in Turkish") {
		t.Fatalf("missing output_language instruction in Stage 3 prompt: %s", s3Prompt)
	}
	if !strings.Contains(s3Prompt, "End with a Risk Checklist.") {
		t.Fatalf("missing custom chairman_prompt in Stage 3 prompt: %s", s3Prompt)
	}
}

func TestConsensusShortCircuit(t *testing.T) {
	t.Parallel()
	// 1. Highly similar answers with consensus_skip_stage2: true -> skip Stage 2
	pSkip, _, _ := newLLMCouncilPlugin([]byte("enabled: true\nlog_path: \"\"\nconsensus_skip_stage2: true\nconsensus_threshold: 0.72\n"), nil)
	hSimilar := &fakeCouncilHost{
		catalog: []catalogEntry{
			{Provider: "p1", Model: "alpha-pro", Family: "claude"},
			{Provider: "p2", Model: "beta-pro", Family: "gemini"},
			{Provider: "p3", Model: "gamma-pro", Family: "openai"},
		},
		execFn: func(_ context.Context, req pluginapi.HostModelExecutionRequest) (pluginapi.HostModelExecutionResponse, error) {
			msgs := decodeChatMessages(t, req.Body)
			last := msgs[len(msgs)-1].Content
			if strings.Contains(last, "llm_council_deliberation") {
				return makeJSONResp(req.Model, "Chairman synthesis after consensus skip."), nil
			}
			if strings.Contains(last, "FINAL RANKING:") {
				t.Errorf("Stage 2 should have been skipped on high consensus")
			}
			return makeJSONResp(req.Model, "Use PostgreSQL with proper B-tree indexing, connection pooling via PgBouncer, and automated daily backups for reliable production workloads."), nil
		},
	}
	reqBody, _ := json.Marshal(map[string]any{
		"model":    "council",
		"messages": []map[string]any{{"role": "user", "content": "Best relational DB setup?"}},
	})
	if _, err := pSkip.executeWithHost(pluginapi.ExecutorRequest{Model: "council", SourceFormat: "openai", OriginalRequest: reqBody}, hSimilar); err != nil {
		t.Fatalf("execute failed: %v", err)
	}
	if len(hSimilar.execCalls) != 4 {
		t.Fatalf("expected 4 calls (3 S1 + 1 S3), got %d", len(hSimilar.execCalls))
	}
	run := pSkip.runs[0]
	if !run.Stage2Skipped || run.Stage2SkipReason != "consensus" || run.ConsensusScore < 0.99 {
		t.Fatalf("expected stage2_skipped with consensus score ~1.0, got %+v", run)
	}

	// 2. Divergent answers (1 dissenter) -> runs Stage 2
	pDiv, _, _ := newLLMCouncilPlugin([]byte("enabled: true\nlog_path: \"\"\nconsensus_skip_stage2: true\nconsensus_threshold: 0.72\n"), nil)
	hDiv := &fakeCouncilHost{
		catalog: hSimilar.catalog,
		execFn: func(_ context.Context, req pluginapi.HostModelExecutionRequest) (pluginapi.HostModelExecutionResponse, error) {
			msgs := decodeChatMessages(t, req.Body)
			last := msgs[len(msgs)-1].Content
			if strings.Contains(last, "llm_council_deliberation") {
				return makeJSONResp(req.Model, "Synthesis."), nil
			}
			if strings.Contains(last, "FINAL RANKING:") {
				return makeJSONResp(req.Model, "FINAL RANKING:\n1. Response A\n2. Response B\n3. Response C"), nil
			}
			if req.Model == "gamma-pro" {
				return makeJSONResp(req.Model, "Choose embedded SQLite in WAL mode on local NVMe storage with Litestream replication instead of running a separate database server."), nil
			}
			return makeJSONResp(req.Model, "Use PostgreSQL with proper B-tree indexing, connection pooling via PgBouncer, and automated daily backups for reliable production workloads."), nil
		},
	}
	if _, err := pDiv.executeWithHost(pluginapi.ExecutorRequest{Model: "council", SourceFormat: "openai", OriginalRequest: reqBody}, hDiv); err != nil {
		t.Fatalf("execute failed: %v", err)
	}
	if len(hDiv.execCalls) != 7 {
		t.Fatalf("expected 7 calls when 1 member diverges, got %d", len(hDiv.execCalls))
	}
	if pDiv.runs[0].Stage2Skipped || pDiv.runs[0].ConsensusScore >= 0.72 {
		t.Fatalf("expected Stage 2 not skipped on divergence, got %+v", pDiv.runs[0])
	}

	// 3. Tiny answers guard
	if score, ok := computeConsensusScore([]string{"Yes ok", "Yes ok"}); ok || score != 0 {
		t.Fatalf("expected tiny answers to return (0, false), got (%v, %v)", score, ok)
	}

	// 4. Disabled by default -> runs Stage 2 even for identical answers
	pOff, _, _ := newLLMCouncilPlugin([]byte("enabled: true\nlog_path: \"\"\n"), nil)
	hOff := &fakeCouncilHost{
		catalog: hSimilar.catalog,
		execFn: func(_ context.Context, req pluginapi.HostModelExecutionRequest) (pluginapi.HostModelExecutionResponse, error) {
			msgs := decodeChatMessages(t, req.Body)
			last := msgs[len(msgs)-1].Content
			if strings.Contains(last, "llm_council_deliberation") {
				return makeJSONResp(req.Model, "Synthesis."), nil
			}
			if strings.Contains(last, "FINAL RANKING:") {
				return makeJSONResp(req.Model, "FINAL RANKING:\n1. Response A\n2. Response B\n3. Response C"), nil
			}
			return makeJSONResp(req.Model, "Identical long answer text repeated across every single council member model without any difference."), nil
		},
	}
	if _, err := pOff.executeWithHost(pluginapi.ExecutorRequest{Model: "council", SourceFormat: "openai", OriginalRequest: reqBody}, hOff); err != nil {
		t.Fatalf("execute failed: %v", err)
	}
	if len(hOff.execCalls) != 7 || pOff.runs[0].Stage2Skipped {
		t.Fatalf("expected Stage 2 to run when consensus_skip_stage2 is false")
	}
}

func TestPresetsRegistrationRoutingAndOverrides(t *testing.T) {
	t.Parallel()
	cfgYAML := `
enabled: true
log_path: ""
consensus_skip_stage2: true
profiles:
  - id: council
    members: ["alpha-pro", "beta-pro", "gamma-pro"]
    chairman: "alpha-pro"
    enable_peer_review: true
`
	p, meta, err := newLLMCouncilPlugin([]byte(cfgYAML), nil)
	if err != nil {
		t.Fatalf("newLLMCouncilPlugin: %v", err)
	}
	if meta.Name != pluginName || meta.Version != "1.1.0" || meta.Author != "girayk" || meta.GitHubRepository != pluginRepo {
		t.Fatalf("unexpected plugin metadata: %+v", meta)
	}

	reg := p.RegisterModels()
	ids := map[string]bool{}
	for _, m := range reg.Models {
		ids[m.ID] = true
	}
	for _, expected := range []string{"council", "council-review", "council-arch", "council-quick"} {
		if !ids[expected] {
			t.Fatalf("expected virtual model %q registered, got %v", expected, ids)
		}
		route := p.RouteModel(pluginapi.ModelRouteRequest{RequestedModel: expected})
		if !route.Handled {
			t.Fatalf("expected RouteModel to handle %q", expected)
		}
	}
	if p.RouteModel(pluginapi.ModelRouteRequest{RequestedModel: "unknown-model"}).Handled {
		t.Fatalf("expected unknown model not handled")
	}

	// council-quick: fast 2-stage, inherits first 2 active members (alpha-pro, beta-pro)
	h := &fakeCouncilHost{
		catalog: []catalogEntry{
			{Provider: "p1", Model: "alpha-pro", Family: "claude"},
			{Provider: "p2", Model: "beta-pro", Family: "gemini"},
			{Provider: "p3", Model: "gamma-pro", Family: "openai"},
		},
	}
	reqBody, _ := json.Marshal(map[string]any{
		"model":    "council-quick",
		"messages": []map[string]any{{"role": "user", "content": "Quick check"}},
	})
	resp, err := p.executeWithHost(pluginapi.ExecutorRequest{Model: "council-quick", SourceFormat: "openai", OriginalRequest: reqBody}, h)
	if err != nil {
		t.Fatalf("council-quick failed: %v", err)
	}
	if len(h.execCalls) != 3 {
		t.Fatalf("expected 3 calls (2 S1 + 1 S3) for council-quick, got %d", len(h.execCalls))
	}
	if resp.Headers.Get("X-Council-Preset") != "council-quick" {
		t.Fatalf("expected X-Council-Preset header, got %q", resp.Headers.Get("X-Council-Preset"))
	}
	run := p.runs[0]
	if run.Preset != "council-quick" || run.RequestedModel != "council-quick" || len(run.Stage1) != 2 {
		t.Fatalf("unexpected council-quick run record: %+v", run)
	}
	if run.Stage1[0].Model != "alpha-pro" || run.Stage1[1].Model != "beta-pro" {
		t.Fatalf("expected first 2 active members, got %+v", run.Stage1)
	}

	// Custom preset overrides: deduplication, invalid ID skipped, consensus_skip_stage2 pointer override
	customYAML := `
enabled: true
log_path: ""
consensus_skip_stage2: true
profiles:
  - id: council
    members: ["alpha-pro", "beta-pro"]
    chairman: "alpha-pro"
    enable_peer_review: true
presets:
  - id: ""
    name: "Invalid empty"
  - id: "bad preset id"
    name: "Invalid whitespace"
  - id: "council"
    name: "Duplicate of profile"
  - id: "council-strict"
    name: "Strict Review"
    fast: false
    debate_mode: true
    chairman: "beta-pro"
    output_language: "German"
    consensus_skip_stage2: false
`
	pCustom, _, err := newLLMCouncilPlugin([]byte(customYAML), p)
	if err != nil {
		t.Fatalf("newLLMCouncilPlugin custom: %v", err)
	}
	// Hot-reconfigure preserves previous runs
	if len(pCustom.runs) != 1 {
		t.Fatalf("expected hot-reconfigure to preserve 1 prior run, got %d", len(pCustom.runs))
	}
	regCustom := pCustom.RegisterModels()
	if len(regCustom.Models) != 2 {
		t.Fatalf("expected 2 registered models (council + council-strict), got %+v", regCustom.Models)
	}
	var s3Prompt string
	hStrict := &fakeCouncilHost{
		catalog: h.catalog,
		execFn: func(_ context.Context, req pluginapi.HostModelExecutionRequest) (pluginapi.HostModelExecutionResponse, error) {
			msgs := decodeChatMessages(t, req.Body)
			last := msgs[len(msgs)-1].Content
			if strings.Contains(last, "llm_council_deliberation") {
				s3Prompt = last
				if req.Model != "beta-pro" {
					t.Errorf("expected chairman override beta-pro, got %s", req.Model)
				}
				return makeJSONResp(req.Model, "Deutsch."), nil
			}
			if strings.Contains(last, "FINAL RANKING:") {
				return makeJSONResp(req.Model, "FINAL RANKING:\n1. Response A\n2. Response B"), nil
			}
			return makeJSONResp(req.Model, "Identical long answer text repeated across both models to verify consensus override disables skip."), nil
		},
	}
	strictBody, _ := json.Marshal(map[string]any{
		"model":    "council-strict",
		"messages": []map[string]any{{"role": "user", "content": "Audit this"}},
	})
	if _, err := pCustom.executeWithHost(pluginapi.ExecutorRequest{Model: "council-strict", SourceFormat: "openai", OriginalRequest: strictBody}, hStrict); err != nil {
		t.Fatalf("council-strict failed: %v", err)
	}
	// 2 S1 + 2 S2 (override false prevented skip) + 1 S3 = 5
	if len(hStrict.execCalls) != 5 {
		t.Fatalf("expected 5 calls when preset overrides consensus_skip_stage2=false, got %d", len(hStrict.execCalls))
	}
	if !strings.Contains(s3Prompt, "German") {
		t.Fatalf("expected German output language override in Stage 3 prompt")
	}
	if !pCustom.runs[1].DebateMode {
		t.Fatalf("expected debate_mode active for council-strict")
	}
}

func TestConfigBackwardCompatAndRoundTrip(t *testing.T) {
	t.Parallel()
	// Legacy config omitting all new fields
	legacyYAML := `
enabled: true
profiles:
  - id: council
    members: ["custom-a", "custom-b"]
    chairman: "custom-b"
    enable_peer_review: true
`
	cfg, err := decodeCouncilConfig([]byte(legacyYAML))
	if err != nil {
		t.Fatalf("decode legacy: %v", err)
	}
	if cfg.Stage1TimeoutSeconds != 60 || cfg.Stage2TimeoutSeconds != 45 || cfg.MinQuorum != 2 {
		t.Fatalf("unexpected default timeouts/quorum: %+v", cfg)
	}
	if cfg.DebateMode || cfg.ConsensusSkipStage2 || cfg.ConsensusThreshold != 0.72 {
		t.Fatalf("unexpected default flags/threshold: %+v", cfg)
	}
	if len(cfg.Presets) != 3 {
		t.Fatalf("expected 3 default presets, got %d", len(cfg.Presets))
	}
	if len(cfg.Profiles[0].Members) != 2 || cfg.Profiles[0].Chairman != "custom-b" {
		t.Fatalf("legacy custom members/chairman not preserved: %+v", cfg.Profiles[0])
	}

	// Explicit zeros, falses, and clamping
	raw := `
enabled: false
stage1_timeout_seconds: 0
stage2_timeout_seconds: -5
min_quorum: 1
debate_mode: false
consensus_skip_stage2: false
consensus_threshold: 0.1
`
	cfg2, err := decodeCouncilConfig([]byte(raw))
	if err != nil {
		t.Fatalf("decode explicit zeros: %v", err)
	}
	if cfg2.Enabled || cfg2.Stage1TimeoutSeconds != 0 || cfg2.Stage2TimeoutSeconds != 0 || cfg2.MinQuorum != 1 {
		t.Fatalf("explicit false/0 not preserved: %+v", cfg2)
	}
	if cfg2.ConsensusThreshold != 0.30 {
		t.Fatalf("expected threshold clamped to 0.30, got %v", cfg2.ConsensusThreshold)
	}

	// JSON and YAML round-trip preserving explicit 0s
	jb, err := json.Marshal(cfg2)
	if err != nil {
		t.Fatalf("json marshal: %v", err)
	}
	fromJSON, err := decodeCouncilConfig(jb)
	if err != nil {
		t.Fatalf("decode from JSON: %v", err)
	}
	if fromJSON.Stage1TimeoutSeconds != 0 || fromJSON.Stage2TimeoutSeconds != 0 || fromJSON.MinQuorum != 1 || fromJSON.Enabled {
		t.Fatalf("JSON round-trip lost explicit zero/false: %+v", fromJSON)
	}

	yb, err := yaml.Marshal(cfg2)
	if err != nil {
		t.Fatalf("yaml marshal: %v", err)
	}
	fromYAML, err := decodeCouncilConfig(yb)
	if err != nil {
		t.Fatalf("decode from YAML: %v", err)
	}
	if fromYAML.Stage1TimeoutSeconds != 0 || fromYAML.Stage2TimeoutSeconds != 0 || fromYAML.MinQuorum != 1 || fromYAML.Enabled {
		t.Fatalf("YAML round-trip lost explicit zero/false: %+v", fromYAML)
	}

	// Upper clamp for consensus_threshold and lower clamp for min_quorum
	cfg3, err := decodeCouncilConfig([]byte("consensus_threshold: 2.5\nmin_quorum: 0\n"))
	if err != nil {
		t.Fatalf("decode clamp: %v", err)
	}
	if cfg3.ConsensusThreshold != 0.99 || cfg3.MinQuorum != 1 {
		t.Fatalf("unexpected clamped values: threshold=%v quorum=%d", cfg3.ConsensusThreshold, cfg3.MinQuorum)
	}
}
