package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type fakeCouncilHost struct {
	mu            sync.Mutex
	catalog       []catalogEntry
	execCalls     []pluginapi.HostModelExecutionRequest
	streamCalls   []pluginapi.HostModelExecutionRequest
	emittedChunks [][]byte
	streamStep    int
}

func (f *fakeCouncilHost) Catalog() ([]catalogEntry, error) { return f.catalog, nil }
func (f *fakeCouncilHost) Log(_, _ string, _ map[string]any) {}

func (f *fakeCouncilHost) Execute(req pluginapi.HostModelExecutionRequest) (pluginapi.HostModelExecutionResponse, error) {
	f.mu.Lock()
	f.execCalls = append(f.execCalls, req)
	f.mu.Unlock()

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
