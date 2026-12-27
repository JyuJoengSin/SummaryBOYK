// Package llm 实现 LLMProvider 抽象与 OpenAI 兼容 provider（含 DeepSeek）。
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"summaryboyk/internal/config"
)

// Role 是消息角色。
type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
)

// Message 是一条对话消息。
type Message struct {
	Role    Role   `json:"role"`
	Content string `json:"content"`
}

// Options 控制单次生成。
type Options struct {
	Temperature float64
	MaxTokens   int
	JSONMode    bool
	// Thinking 是否开启 DeepSeek 思考模式。默认关闭：推理 token 按输出计费且会挤占正文。
	Thinking bool
}

// Usage 是单次调用的 token 用量，取自 API 响应的 usage 字段。
type Usage struct {
	PromptTokens     int
	CompletionTokens int
	CacheHitTokens   int
	CacheMissTokens  int
	ReasoningTokens  int
}

// Add 累加用量。
func (u Usage) Add(o Usage) Usage {
	return Usage{
		PromptTokens:     u.PromptTokens + o.PromptTokens,
		CompletionTokens: u.CompletionTokens + o.CompletionTokens,
		CacheHitTokens:   u.CacheHitTokens + o.CacheHitTokens,
		CacheMissTokens:  u.CacheMissTokens + o.CacheMissTokens,
		ReasoningTokens:  u.ReasoningTokens + o.ReasoningTokens,
	}
}

// Total 返回输入 + 输出 token 总数。
func (u Usage) Total() int { return u.PromptTokens + u.CompletionTokens }

// Response 是一次补全的结果。
type Response struct {
	Content string
	Model   string
	Usage   *Usage
}

// Provider 是所有总结引擎的统一抽象。
type Provider interface {
	Name() string
	Model() string
	Complete(ctx context.Context, messages []Message, opts Options) (Response, error)
}

// OpenAICompatible 实现任何 OpenAI 格式的 /chat/completions 端点。
type OpenAICompatible struct {
	cfg    config.Config
	client *http.Client
}

// NewOpenAICompatible 根据配置构造 provider。
func NewOpenAICompatible(cfg config.Config) *OpenAICompatible {
	return &OpenAICompatible{
		cfg: cfg,
		client: &http.Client{
			Timeout: cfg.Timeout,
		},
	}
}

func (p *OpenAICompatible) Name() string  { return p.cfg.Provider }
func (p *OpenAICompatible) Model() string { return p.cfg.Model }

// ModelInfo 校验 /models 响应。
type ModelInfo struct {
	ID string `json:"id"`
}

// ListModels 调用 GET {baseURL}/models，用于验证密钥与端点（不消耗生成额度）。
func (p *OpenAICompatible) ListModels(ctx context.Context) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.cfg.BaseURL+"/models", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+p.cfg.APIKey)

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("provider request failed: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("provider failure: HTTP %d: %s", resp.StatusCode, truncate(string(body), 500))
	}

	var payload struct {
		Data []ModelInfo `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("cannot decode models response: %w", err)
	}
	ids := make([]string, 0, len(payload.Data))
	for _, m := range payload.Data {
		ids = append(ids, m.ID)
	}
	return ids, nil
}

// Complete 调用 /chat/completions。
func (p *OpenAICompatible) Complete(ctx context.Context, messages []Message, opts Options) (Response, error) {
	body := map[string]any{
		"model":       p.cfg.Model,
		"messages":    messages,
		"temperature": opts.Temperature,
	}
	if opts.MaxTokens > 0 {
		body["max_tokens"] = opts.MaxTokens
	}
	if opts.JSONMode {
		body["response_format"] = map[string]any{"type": "json_object"}
	}
	// DeepSeek 默认开启思考模式（effort=high），思考模式下 temperature 无效且推理 token 按输出计费。
	if p.cfg.Provider == "deepseek" {
		thinking := "disabled"
		if opts.Thinking {
			thinking = "enabled"
		}
		body["thinking"] = map[string]string{"type": thinking}
	}

	raw, err := json.Marshal(body)
	if err != nil {
		return Response{}, fmt.Errorf("cannot encode request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.cfg.BaseURL+"/chat/completions", bytes.NewReader(raw))
	if err != nil {
		return Response{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+p.cfg.APIKey)

	resp, err := p.client.Do(req)
	if err != nil {
		return Response{}, fmt.Errorf("provider request failed: %w", err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Response{}, fmt.Errorf("provider failure: HTTP %d: %s", resp.StatusCode, truncate(string(respBody), 500))
	}

	var decoded struct {
		Model   string `json:"model"`
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage *struct {
			PromptTokens        int `json:"prompt_tokens"`
			CompletionTokens    int `json:"completion_tokens"`
			PromptCacheHit      int `json:"prompt_cache_hit_tokens"`
			PromptCacheMiss     int `json:"prompt_cache_miss_tokens"`
			PromptTokensDetails *struct {
				CachedTokens int `json:"cached_tokens"`
			} `json:"prompt_tokens_details"`
			CompletionTokensDetails *struct {
				ReasoningTokens int `json:"reasoning_tokens"`
			} `json:"completion_tokens_details"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(respBody, &decoded); err != nil {
		return Response{}, fmt.Errorf("cannot decode chat response: %w", err)
	}
	if len(decoded.Choices) == 0 {
		return Response{}, errors.New("invalid model response: empty choices")
	}

	out := Response{
		Content: decoded.Choices[0].Message.Content,
		Model:   decoded.Model,
	}
	if out.Model == "" {
		out.Model = p.cfg.Model
	}

	if u := decoded.Usage; u != nil {
		hit := u.PromptCacheHit
		if hit == 0 && u.PromptTokensDetails != nil {
			hit = u.PromptTokensDetails.CachedTokens
		}
		miss := u.PromptCacheMiss
		if miss == 0 {
			miss = max(0, u.PromptTokens-hit)
		}
		reasoning := 0
		if u.CompletionTokensDetails != nil {
			reasoning = u.CompletionTokensDetails.ReasoningTokens
		}
		out.Usage = &Usage{
			PromptTokens:     u.PromptTokens,
			CompletionTokens: u.CompletionTokens,
			CacheHitTokens:   hit,
			CacheMissTokens:  miss,
			ReasoningTokens:  reasoning,
		}
	}
	return out, nil
}

// MockProvider 是确定性测试桩：不联网，按固定规则生成结构化 JSON。
type MockProvider struct{}

func (MockProvider) Name() string  { return "mock" }
func (MockProvider) Model() string { return "mock-1" }

func (MockProvider) Complete(_ context.Context, messages []Message, _ Options) (Response, error) {
	userText := ""
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == RoleUser {
			userText = messages[i].Content
			break
		}
	}
	// 用户消息可能带前缀："标题：...\n\n正文：\n..."，解析时把前缀从正文里剔除。
	title := ""
	body := userText
	if strings.HasPrefix(body, "标题：") {
		if nl := strings.IndexByte(body, '\n'); nl >= 0 {
			title = strings.TrimSpace(body[len("标题："):nl])
			body = body[nl+1:]
		} else {
			title = strings.TrimSpace(body[len("标题："):])
			body = ""
		}
	}
	if strings.HasPrefix(body, "正文：") {
		body = body[len("正文："):]
	}
	body = strings.TrimSpace(body)

	sentences := splitSentences(body)
	abstract := strings.Join(limitStrings(sentences, 2), ". ")
	points := make([]map[string]string, 0, 3)
	for _, s := range limitStrings(sentences, 3) {
		points = append(points, map[string]string{"text": s})
	}
	if title == "" {
		title = "Untitled"
		if len(sentences) > 0 {
			title = sentences[0]
		}
	}
	payload := map[string]any{
		"title":     title,
		"abstract":  abstract,
		"keyPoints": points,
		"sections":  []any{},
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return Response{}, err
	}
	promptChars := 0
	for _, m := range messages {
		promptChars += len([]rune(m.Content))
	}
	usage := &Usage{
		PromptTokens:     promptChars / 2,
		CompletionTokens: len(data) / 2,
		CacheMissTokens:  promptChars / 2,
	}
	return Response{Content: string(data), Model: "mock-1", Usage: usage}, nil
}

func splitSentences(text string) []string {
	var out []string
	var cur strings.Builder
	for _, r := range text {
		switch r {
		case '.', '。', '\n':
			if s := strings.TrimSpace(cur.String()); s != "" {
				out = append(out, s)
			}
			cur.Reset()
		default:
			cur.WriteRune(r)
		}
	}
	if s := strings.TrimSpace(cur.String()); s != "" {
		out = append(out, s)
	}
	return out
}

func limitStrings(in []string, n int) []string {
	if len(in) > n {
		return in[:n]
	}
	return in
}

// New 根据名称构造 provider。支持 openai / openai-compatible / deepseek / mock。
func New(name string, env map[string]string) (Provider, error) {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "mock" {
		return MockProvider{}, nil
	}
	cfg, err := config.Load(name, env)
	if err != nil {
		return nil, err
	}
	return NewOpenAICompatible(cfg), nil
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
