package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type catalogEntry struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Family   string `json:"family"`
}

type stage1Result struct {
	Model     string `json:"model"`
	Label     string `json:"label"`
	Content   string `json:"content"`
	LatencyMs int64  `json:"latency_ms"`
	Error     string `json:"error,omitempty"`
}

type stage2Result struct {
	ReviewerModel string   `json:"reviewer_model"`
	Critique      string   `json:"critique"`
	ParsedRanking []string `json:"parsed_ranking"`
	LatencyMs     int64    `json:"latency_ms"`
	Error         string   `json:"error,omitempty"`
}

type aggregateRank struct {
	Model       string  `json:"model"`
	Label       string  `json:"label"`
	AverageRank float64 `json:"average_rank"`
	Votes       int     `json:"votes"`
}

type councilDeliberation struct {
	ProfileID       string          `json:"profile_id"`
	Chairman        string          `json:"chairman"`
	UserQuery       string          `json:"user_query"`
	Stage1          []stage1Result  `json:"stage1"`
	Stage2          []stage2Result  `json:"stage2,omitempty"`
	AggregateRanks  []aggregateRank `json:"aggregate_ranks,omitempty"`
	Stage1Ms        int64           `json:"stage1_ms"`
	Stage2Ms        int64           `json:"stage2_ms"`
	SkippedToolLoop bool            `json:"skipped_tool_loop,omitempty"`
}

type chatMsg struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type extractedRequest struct {
	IsToolLoop   bool
	UserQuery    string
	CleanHistory []chatMsg
}

func detectFamily(modelID string) string {
	m := strings.ToLower(strings.TrimSpace(modelID))
	switch {
	case strings.Contains(m, "claude") || strings.Contains(m, "opus") || strings.Contains(m, "sonnet") || strings.Contains(m, "haiku"):
		return "claude"
	case strings.Contains(m, "gemini"):
		return "gemini"
	case strings.HasPrefix(m, "gpt-") || strings.HasPrefix(m, "o1") || strings.HasPrefix(m, "o3") || strings.HasPrefix(m, "o4") || strings.Contains(m, "codex"):
		return "openai"
	case strings.Contains(m, "qwen"):
		return "qwen"
	case strings.Contains(m, "deepseek"):
		return "deepseek"
	case strings.Contains(m, "grok"):
		return "xai"
	case strings.Contains(m, "glm"):
		return "glm"
	case strings.Contains(m, "llama"):
		return "meta"
	case strings.Contains(m, "mistral"):
		return "mistral"
	default:
		return "other"
	}
}

func isNonChatSpecialtyModel(modelID string) bool {
	m := strings.ToLower(strings.TrimSpace(modelID))
	if m == "" || m == "auto" || strings.HasPrefix(m, "smart-auto") || strings.HasPrefix(m, "auto-") || strings.HasPrefix(m, "council") {
		return true
	}
	for _, kw := range []string{
		"image", "audio", "tts", "asr", "whisper", "realtime", "embed",
		"moderation", "banana", "tab_", "auto-review", "rerank",
	} {
		if strings.Contains(m, kw) {
			return true
		}
	}
	return false
}

func modelQualityScore(modelID string) int {
	m := strings.ToLower(modelID)
	score := 50
	if strings.Contains(m, "opus") || strings.Contains(m, "pro") || strings.Contains(m, "max") || strings.Contains(m, "neon") || strings.Contains(m, "astra") {
		score += 30
	} else if strings.Contains(m, "sonnet") || strings.Contains(m, "hydrogen") || strings.Contains(m, "sol") || strings.Contains(m, "plus") {
		score += 20
	}
	if strings.HasSuffix(m, "-high") || strings.Contains(m, "-high") {
		score += 12
	} else if strings.HasSuffix(m, "-medium") {
		score += 6
	} else if strings.HasSuffix(m, "-xhigh") {
		score += 8
	}
	if strings.Contains(m, "flash") || strings.Contains(m, "mini") || strings.Contains(m, "lite") || strings.Contains(m, "haiku") || strings.HasSuffix(m, "-low") {
		score -= 20
	}
	return score
}

// autoDiscoverMembers picks up to maxCount strong chat models from distinct families
// in the user's live CLIProxyAPI catalog so the plugin works out-of-the-box for any setup.
func autoDiscoverMembers(catalog []catalogEntry, maxCount int) []string {
	if maxCount <= 0 {
		maxCount = 3
	}
	bestByFamily := make(map[string]string)
	bestScore := make(map[string]int)

	for _, entry := range catalog {
		if isNonChatSpecialtyModel(entry.Model) {
			continue
		}
		fam := entry.Family
		if fam == "" {
			fam = detectFamily(entry.Model)
		}
		sc := modelQualityScore(entry.Model)
		cur, exists := bestByFamily[fam]
		if !exists || sc > bestScore[fam] || (sc == bestScore[fam] && entry.Model > cur) {
			bestByFamily[fam] = entry.Model
			bestScore[fam] = sc
		}
	}

	preferredOrder := []string{"claude", "gemini", "openai", "deepseek", "qwen", "xai", "glm", "meta", "mistral", "other"}
	selected := make([]string, 0, maxCount)
	for _, fam := range preferredOrder {
		if m, ok := bestByFamily[fam]; ok {
			selected = append(selected, m)
			if len(selected) >= maxCount {
				return selected
			}
		}
	}

	// If user only has 1 family, fill remaining slots with next highest-scoring distinct models
	if len(selected) < maxCount {
		seen := make(map[string]bool)
		for _, m := range selected {
			seen[m] = true
		}
		candidates := make([]catalogEntry, 0, len(catalog))
		for _, entry := range catalog {
			if !isNonChatSpecialtyModel(entry.Model) && !seen[entry.Model] {
				candidates = append(candidates, entry)
			}
		}
		slices.SortFunc(candidates, func(a, b catalogEntry) int {
			sa, sb := modelQualityScore(a.Model), modelQualityScore(b.Model)
			if sa != sb {
				return sb - sa
			}
			return strings.Compare(b.Model, a.Model)
		})
		for _, c := range candidates {
			if !seen[c.Model] {
				seen[c.Model] = true
				selected = append(selected, c.Model)
				if len(selected) >= maxCount {
					break
				}
			}
		}
	}
	return selected
}

func resolveProfileModels(profile councilProfile, cfg councilConfig, catalog []catalogEntry) (members []string, chairman string) {
	liveSet := make(map[string]bool, len(catalog))
	for _, c := range catalog {
		liveSet[c.Model] = true
	}

	resolveOne := func(preferred string) string {
		preferred = strings.TrimSpace(preferred)
		if preferred == "" {
			return ""
		}
		if len(liveSet) == 0 || liveSet[preferred] {
			return preferred
		}
		for _, fb := range cfg.MemberFallbacks[preferred] {
			if liveSet[fb] {
				return fb
			}
		}
		return ""
	}

	seen := make(map[string]bool)
	for _, m := range profile.Members {
		if resolved := resolveOne(m); resolved != "" && !seen[resolved] {
			seen[resolved] = true
			members = append(members, resolved)
		}
	}

	// Auto-discover from live catalog when no configured members were set or available
	if len(members) == 0 && len(catalog) > 0 {
		members = autoDiscoverMembers(catalog, 3)
	}

	chairman = resolveOne(profile.Chairman)
	if chairman == "" {
		if len(members) > 0 {
			chairman = members[0]
		} else if profile.Chairman != "" {
			chairman = profile.Chairman
		}
	}
	return members, chairman
}

func extractTextFromAny(val any) string {
	switch v := val.(type) {
	case string:
		return v
	case []any:
		parts := make([]string, 0, len(v))
		for _, item := range v {
			switch p := item.(type) {
			case string:
				if p != "" {
					parts = append(parts, p)
				}
			case map[string]any:
				typ, _ := p["type"].(string)
				if typ == "text" || typ == "input_text" || typ == "output_text" || typ == "" {
					if t, ok := p["text"].(string); ok && t != "" {
						parts = append(parts, t)
					} else if c, ok := p["content"].(string); ok && c != "" {
						parts = append(parts, c)
					}
				}
			}
		}
		return strings.Join(parts, "\n")
	default:
		return ""
	}
}

func allToolResults(content any) bool {
	arr, ok := content.([]any)
	if !ok || len(arr) == 0 {
		return false
	}
	for _, item := range arr {
		m, ok := item.(map[string]any)
		if !ok {
			return false
		}
		if typ, _ := m["type"].(string); typ != "tool_result" {
			return false
		}
	}
	return true
}

func extractConversation(protocol string, rawBody []byte) extractedRequest {
	var body map[string]any
	if err := json.Unmarshal(rawBody, &body); err != nil || body == nil {
		return extractedRequest{}
	}

	var history []chatMsg
	var lastUser string
	isToolLoop := false

	switch protocol {
	case "openai-response":
		if inp, ok := body["input"].(string); ok {
			t := strings.TrimSpace(inp)
			lastUser = t
			history = append(history, chatMsg{Role: "user", Content: t})
		} else if items, ok := body["input"].([]any); ok {
			if len(items) > 0 {
				if last, ok := items[len(items)-1].(map[string]any); ok {
					if typ, _ := last["type"].(string); typ == "function_call_output" {
						isToolLoop = true
					}
				}
			}
			for _, it := range items {
				m, ok := it.(map[string]any)
				if !ok {
					continue
				}
				role, _ := m["role"].(string)
				if role != "user" && role != "assistant" {
					continue
				}
				txt := strings.TrimSpace(extractTextFromAny(m["content"]))
				if txt == "" {
					continue
				}
				if role == "user" {
					lastUser = txt
				}
				history = append(history, chatMsg{Role: role, Content: clipText(txt, 6000)})
			}
		}

	case "gemini":
		if contents, ok := body["contents"].([]any); ok {
			if len(contents) > 0 {
				if last, ok := contents[len(contents)-1].(map[string]any); ok {
					if parts, ok := last["parts"].([]any); ok && len(parts) > 0 {
						allFn := true
						for _, p := range parts {
							pm, ok := p.(map[string]any)
							if !ok || pm["functionResponse"] == nil {
								allFn = false
								break
							}
						}
						isToolLoop = allFn
					}
				}
			}
			for _, it := range contents {
				m, ok := it.(map[string]any)
				if !ok {
					continue
				}
				role, _ := m["role"].(string)
				txt := strings.TrimSpace(extractTextFromAny(m["parts"]))
				if txt == "" {
					continue
				}
				if role == "model" {
					history = append(history, chatMsg{Role: "assistant", Content: clipText(txt, 6000)})
				} else {
					lastUser = txt
					history = append(history, chatMsg{Role: "user", Content: clipText(txt, 6000)})
				}
			}
		}

	default:
		msgs, _ := body["messages"].([]any)
		if len(msgs) > 0 {
			if last, ok := msgs[len(msgs)-1].(map[string]any); ok {
				role, _ := last["role"].(string)
				if role == "tool" || role == "function" || (role == "user" && allToolResults(last["content"])) {
					isToolLoop = true
				}
			}
		}
		for _, it := range msgs {
			m, ok := it.(map[string]any)
			if !ok {
				continue
			}
			role, _ := m["role"].(string)
			if role != "user" && role != "assistant" {
				continue
			}
			txt := strings.TrimSpace(extractTextFromAny(m["content"]))
			if txt == "" {
				continue
			}
			if role == "user" {
				lastUser = txt
			}
			history = append(history, chatMsg{Role: role, Content: clipText(txt, 6000)})
		}
	}

	if len(history) > 12 {
		history = history[len(history)-12:]
	}

	return extractedRequest{
		IsToolLoop:   isToolLoop,
		UserQuery:    lastUser,
		CleanHistory: history,
	}
}

func clipText(s string, maxChars int) string {
	if len(s) <= maxChars {
		return s
	}
	return s[:maxChars] + "\n...[truncated]"
}

func callCouncilMember(host modelHost, model string, messages []chatMsg, maxTokens int) (string, int64, error) {
	reqBody, _ := json.Marshal(map[string]any{
		"model":      model,
		"stream":     false,
		"max_tokens": maxTokens,
		"messages":   messages,
	})
	started := time.Now()
	resp, err := host.Execute(pluginapi.HostModelExecutionRequest{
		EntryProtocol: "openai",
		ExitProtocol:  "openai",
		Model:         model,
		Stream:        false,
		Body:          reqBody,
	})
	elapsed := time.Since(started).Milliseconds()
	if err != nil {
		return "", elapsed, err
	}
	if resp.StatusCode != 0 && (resp.StatusCode < 200 || resp.StatusCode >= 300) {
		return "", elapsed, fmt.Errorf("HTTP %d: %s", resp.StatusCode, clipText(strings.TrimSpace(string(resp.Body)), 240))
	}

	var parsed struct {
		Choices []struct {
			Message struct {
				Content any `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(resp.Body, &parsed); err != nil {
		return "", elapsed, fmt.Errorf("decode response: %w", err)
	}
	if len(parsed.Choices) == 0 {
		return "", elapsed, fmt.Errorf("empty choices")
	}
	content := strings.TrimSpace(extractTextFromAny(parsed.Choices[0].Message.Content))
	if content == "" {
		return "", elapsed, fmt.Errorf("empty content")
	}
	return content, elapsed, nil
}

var (
	reFinalRankingHeader = regexp.MustCompile(`(?i)FINAL\s+RANKING\s*:`)
	reResponseLabel      = regexp.MustCompile(`Response\s+([A-Z])`)
)

func parseRankingFromText(text string, validLabels []string) []string {
	valid := make(map[string]bool, len(validLabels))
	for _, l := range validLabels {
		valid[l] = true
	}

	section := text
	if loc := reFinalRankingHeader.FindStringIndex(text); loc != nil {
		section = text[loc[1]:]
	}

	matches := reResponseLabel.FindAllStringSubmatch(section, -1)
	seen := make(map[string]bool)
	out := make([]string, 0, len(validLabels))
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		lbl := "Response " + m[1]
		if valid[lbl] && !seen[lbl] {
			seen[lbl] = true
			out = append(out, lbl)
		}
	}
	return out
}

func computeAggregateRankings(stage1 []stage1Result, stage2 []stage2Result) []aggregateRank {
	labelToModel := make(map[string]string, len(stage1))
	for _, s := range stage1 {
		if s.Error == "" && s.Content != "" {
			labelToModel[s.Label] = s.Model
		}
	}

	sumPos := make(map[string]int)
	counts := make(map[string]int)
	for _, r := range stage2 {
		if r.Error != "" {
			continue
		}
		for pos, lbl := range r.ParsedRanking {
			if _, ok := labelToModel[lbl]; ok {
				sumPos[lbl] += (pos + 1)
				counts[lbl]++
			}
		}
	}

	ranks := make([]aggregateRank, 0, len(labelToModel))
	for lbl, model := range labelToModel {
		avg := 99.0
		if c := counts[lbl]; c > 0 {
			avg = float64(sumPos[lbl]) / float64(c)
		}
		ranks = append(ranks, aggregateRank{
			Model:       model,
			Label:       lbl,
			AverageRank: avg,
			Votes:       counts[lbl],
		})
	}
	slices.SortFunc(ranks, func(a, b aggregateRank) int {
		if a.AverageRank < b.AverageRank {
			return -1
		}
		if a.AverageRank > b.AverageRank {
			return 1
		}
		return strings.Compare(a.Label, b.Label)
	})
	return ranks
}

func runCouncilDeliberation(profile councilProfile, cfg councilConfig, extracted extractedRequest, catalog []catalogEntry, host modelHost) councilDeliberation {
	members, chairman := resolveProfileModels(profile, cfg, catalog)
	delib := councilDeliberation{
		ProfileID: profile.ID,
		Chairman:  chairman,
		UserQuery: extracted.UserQuery,
	}

	if extracted.IsToolLoop {
		delib.SkippedToolLoop = true
		return delib
	}
	if len(members) == 0 {
		return delib
	}

	stage1Msgs := make([]chatMsg, 0, len(extracted.CleanHistory)+1)
	stage1Msgs = append(stage1Msgs, chatMsg{
		Role:    "system",
		Content: "You are an independent expert member of an LLM Council. Give your most accurate, insightful, well-structured answer directly. Do not mention being in a council.",
	})
	stage1Msgs = append(stage1Msgs, extracted.CleanHistory...)
	if len(stage1Msgs) == 1 {
		stage1Msgs = append(stage1Msgs, chatMsg{Role: "user", Content: extracted.UserQuery})
	}

	// Stage 1: Parallel first opinions
	s1Start := time.Now()
	s1Results := make([]stage1Result, len(members))
	var wg1 sync.WaitGroup
	for i, model := range members {
		wg1.Add(1)
		go func(idx int, m string) {
			defer wg1.Done()
			label := fmt.Sprintf("Response %c", 'A'+idx)
			content, ms, err := callCouncilMember(host, m, stage1Msgs, profile.StageMaxTokens)
			res := stage1Result{
				Model:     m,
				Label:     label,
				Content:   content,
				LatencyMs: ms,
			}
			if err != nil {
				res.Error = err.Error()
			}
			s1Results[idx] = res
		}(i, model)
	}
	wg1.Wait()
	delib.Stage1 = s1Results
	delib.Stage1Ms = time.Since(s1Start).Milliseconds()

	var validStage1 []stage1Result
	var validLabels []string
	for _, r := range s1Results {
		if r.Error == "" && r.Content != "" {
			validStage1 = append(validStage1, r)
			validLabels = append(validLabels, r.Label)
		}
	}

	// Stage 2: Parallel anonymous peer review & ranking
	if profile.EnablePeerReview && len(validStage1) >= 2 {
		s2Start := time.Now()
		var sb strings.Builder
		sb.WriteString("You are evaluating different anonymized responses to the following user request:\n\n")
		sb.WriteString("User Request:\n")
		sb.WriteString(clipText(extracted.UserQuery, 3000))
		sb.WriteString("\n\nHere are the anonymized responses from different models:\n\n")
		for _, r := range validStage1 {
			sb.WriteString(fmt.Sprintf("=== %s ===\n%s\n\n", r.Label, clipText(r.Content, 4500)))
		}
		sb.WriteString(`Your task:
1. Briefly critique each response individually — highlight concrete technical strengths, bugs, missed edge cases, or flaws.
2. At the very end, provide your exact ranking from best to worst in this EXACT format:

FINAL RANKING:
1. Response X
2. Response Y
...

Be objective and concise.`)

		reviewPrompt := sb.String()
		s2Results := make([]stage2Result, len(members))
		var wg2 sync.WaitGroup
		for i, reviewer := range members {
			wg2.Add(1)
			go func(idx int, revModel string) {
				defer wg2.Done()
				critique, ms, err := callCouncilMember(host, revModel, []chatMsg{
					{Role: "system", Content: "You are a strict, impartial peer reviewer evaluating anonymized model outputs for technical accuracy and completeness."},
					{Role: "user", Content: reviewPrompt},
				}, 1400)
				res := stage2Result{
					ReviewerModel: revModel,
					Critique:      critique,
					LatencyMs:     ms,
				}
				if err != nil {
					res.Error = err.Error()
				} else {
					res.ParsedRanking = parseRankingFromText(critique, validLabels)
				}
				s2Results[idx] = res
			}(i, reviewer)
		}
		wg2.Wait()
		delib.Stage2 = s2Results
		delib.Stage2Ms = time.Since(s2Start).Milliseconds()
		delib.AggregateRanks = computeAggregateRankings(validStage1, s2Results)
	}

	return delib
}

func buildChairmanPromptAddon(delib councilDeliberation, showRankFooter bool) string {
	var validS1 []stage1Result
	for _, r := range delib.Stage1 {
		if r.Error == "" && r.Content != "" {
			validS1 = append(validS1, r)
		}
	}
	if len(validS1) == 0 {
		return ""
	}

	var sb strings.Builder
	sb.WriteString("\n\n<llm_council_deliberation>\n")
	sb.WriteString("You are the Chairman of an LLM Council. Multiple independent models have already analyzed the user's request below")
	if len(delib.Stage2) > 0 {
		sb.WriteString(" and anonymously peer-reviewed/ranked each other's answers")
	}
	sb.WriteString(".\n\n")

	sb.WriteString("## Stage 1 — Individual Model Opinions\n\n")
	for _, r := range validS1 {
		sb.WriteString(fmt.Sprintf("### %s (%s)\n%s\n\n", r.Label, r.Model, clipText(r.Content, 4500)))
	}

	if len(delib.Stage2) > 0 {
		sb.WriteString("## Stage 2 — Anonymous Peer Reviews & Consensus Ranking\n\n")
		if len(delib.AggregateRanks) > 0 {
			sb.WriteString("Aggregate Ranking (lower average rank is better):\n")
			for i, rk := range delib.AggregateRanks {
				if rk.Votes > 0 {
					sb.WriteString(fmt.Sprintf("%d. %s (%s) — avg rank %.2f (%d votes)\n", i+1, rk.Label, rk.Model, rk.AverageRank, rk.Votes))
				}
			}
			sb.WriteString("\n")
		}
		for _, rev := range delib.Stage2 {
			if rev.Error == "" && rev.Critique != "" {
				sb.WriteString(fmt.Sprintf("### Peer Review by %s\n%s\n\n", rev.ReviewerModel, clipText(rev.Critique, 1600)))
			}
		}
	}

	sb.WriteString("## Your Task as Chairman\n")
	sb.WriteString("Synthesize ALL of the above into ONE clear, accurate, comprehensive final response for the user:\n")
	sb.WriteString("- Keep the strongest insights and fix any bugs or missed edge cases flagged in peer review.\n")
	sb.WriteString("- Resolve contradictions explicitly with the most technically sound decision.\n")
	sb.WriteString("- Respond naturally in the same language as the user's prompt. Do NOT dump the raw Stage 1/2 drafts verbatim.\n")
	if showRankFooter && len(delib.AggregateRanks) > 0 {
		sb.WriteString("- At the very bottom, add a single compact markdown line summarizing the council consensus order.\n")
	}
	sb.WriteString("</llm_council_deliberation>")
	return sb.String()
}

func injectChairmanBody(protocol string, rawBody []byte, chairmanModel string, addon string) []byte {
	if len(bytes.TrimSpace(rawBody)) == 0 {
		return bytes.Clone(rawBody)
	}
	var body map[string]any
	if err := json.Unmarshal(rawBody, &body); err != nil || body == nil {
		return bytes.Clone(rawBody)
	}
	if _, hasModel := body["model"]; hasModel && chairmanModel != "" {
		body["model"] = chairmanModel
	}

	if addon != "" {
		switch protocol {
		case "openai-response":
			if inp, ok := body["input"].(string); ok {
				body["input"] = inp + addon
			} else if items, ok := body["input"].([]any); ok {
				for i := len(items) - 1; i >= 0; i-- {
					if m, ok := items[i].(map[string]any); ok {
						if role, _ := m["role"].(string); role == "user" {
							appendTextToMsg(m, addon)
							break
						}
					}
				}
			}
		case "gemini":
			if contents, ok := body["contents"].([]any); ok {
				for i := len(contents) - 1; i >= 0; i-- {
					if m, ok := contents[i].(map[string]any); ok {
						if role, _ := m["role"].(string); role == "user" || role == "" {
							if parts, ok := m["parts"].([]any); ok {
								m["parts"] = append(parts, map[string]any{"text": addon})
							}
							break
						}
					}
				}
			}
		default:
			if msgs, ok := body["messages"].([]any); ok {
				for i := len(msgs) - 1; i >= 0; i-- {
					if m, ok := msgs[i].(map[string]any); ok {
						if role, _ := m["role"].(string); role == "user" {
							appendTextToMsg(m, addon)
							break
						}
					}
				}
			}
		}
	}

	encoded, err := json.Marshal(body)
	if err != nil {
		return bytes.Clone(rawBody)
	}
	return encoded
}

func appendTextToMsg(msg map[string]any, addon string) {
	if s, ok := msg["content"].(string); ok {
		msg["content"] = s + addon
		return
	}
	if arr, ok := msg["content"].([]any); ok {
		msg["content"] = append(arr, map[string]any{"type": "text", "text": addon})
		return
	}
	msg["content"] = addon
}

func inferProtocol(rawBody []byte) string {
	var body map[string]any
	if err := json.Unmarshal(rawBody, &body); err != nil || body == nil {
		return ""
	}
	if _, ok := body["input"]; ok {
		return "openai-response"
	}
	if _, ok := body["instructions"]; ok {
		return "openai-response"
	}
	if _, ok := body["system"]; ok {
		return "claude"
	}
	if _, ok := body["messages"]; ok {
		return "openai"
	}
	if _, ok := body["contents"]; ok {
		return "gemini"
	}
	return ""
}

func normalizeProtocol(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "anthropic":
		return "claude"
	case "responses", "openai-responses", "openai_responses":
		return "openai-response"
	case "chat-completions", "chat_completions", "openai-chat-completions", "openai_chat_completions":
		return "openai"
	case "gemini-cli":
		return "interactions"
	default:
		return strings.ToLower(strings.TrimSpace(raw))
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

func sanitizeNestedHeaders(headers http.Header) http.Header {
	if headers == nil {
		return nil
	}
	out := make(http.Header)
	for key, values := range headers {
		lower := strings.ToLower(strings.TrimSpace(key))
		if lower == "" || lower == "authorization" || lower == "proxy-authorization" ||
			lower == "cookie" || lower == "set-cookie" || lower == "x-api-key" ||
			lower == "api-key" || lower == "apikey" || lower == "x-goog-api-key" ||
			lower == "host" || lower == "content-length" ||
			strings.Contains(lower, "api-key") || strings.Contains(lower, "token") ||
			strings.Contains(lower, "secret") || strings.Contains(lower, "credential") {
			continue
		}
		out[key] = append([]string(nil), values...)
	}
	return out
}

func cloneHeader(h http.Header) http.Header {
	if h == nil {
		return nil
	}
	out := make(http.Header, len(h))
	for k, v := range h {
		out[k] = append([]string(nil), v...)
	}
	return out
}
