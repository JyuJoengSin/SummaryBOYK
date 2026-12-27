package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"summaryboyk/internal/config"
)

func newTestServer(t *testing.T, handler http.HandlerFunc) (*httptest.Server, config.Config) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	cfg := config.Config{
		Provider: "deepseek",
		BaseURL:  srv.URL,
		APIKey:   "test-key",
		Model:    "deepseek-flash",
	}
	return srv, cfg
}

func TestCompleteSendsThinkingDisabledAndParsesUsage(t *testing.T) {
	var received map[string]any
	var authHeader string
	_, cfg := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		authHeader = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&received)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"model": "deepseek-flash",
			"choices": [{"message": {"content": "{\"abstract\":\"A\"}"}}],
			"usage": {
				"prompt_tokens": 120,
				"completion_tokens": 40,
				"prompt_cache_hit_tokens": 100,
				"prompt_cache_miss_tokens": 20,
				"completion_tokens_details": {"reasoning_tokens": 0}
			}
		}`))
	})

	provider := NewOpenAICompatible(cfg)
	resp, err := provider.Complete(context.Background(), []Message{
		{Role: RoleSystem, Content: "sys"},
		{Role: RoleUser, Content: "user"},
	}, Options{Temperature: 0.3, JSONMode: true})
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}

	if authHeader != "Bearer test-key" {
		t.Fatalf("auth header = %q", authHeader)
	}
	if received["model"] != "deepseek-flash" {
		t.Fatalf("model = %v", received["model"])
	}
	thinking, ok := received["thinking"].(map[string]any)
	if !ok || thinking["type"] != "disabled" {
		t.Fatalf("expected thinking disabled, got %v", received["thinking"])
	}
	if _, ok := received["response_format"]; !ok {
		t.Fatal("expected response_format for JSON mode")
	}

	if resp.Content != `{"abstract":"A"}` {
		t.Fatalf("content = %q", resp.Content)
	}
	if resp.Usage == nil {
		t.Fatal("expected usage")
	}
	if resp.Usage.PromptTokens != 120 || resp.Usage.CompletionTokens != 40 ||
		resp.Usage.CacheHitTokens != 100 || resp.Usage.CacheMissTokens != 20 {
		t.Fatalf("unexpected usage: %+v", *resp.Usage)
	}
	if resp.Usage.Total() != 160 {
		t.Fatalf("total = %d", resp.Usage.Total())
	}
}

func TestCompleteThinkingEnabled(t *testing.T) {
	var received map[string]any
	_, cfg := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&received)
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
	})
	provider := NewOpenAICompatible(cfg)
	if _, err := provider.Complete(context.Background(), []Message{{Role: RoleUser, Content: "x"}}, Options{Thinking: true}); err != nil {
		t.Fatalf("Complete: %v", err)
	}
	thinking, _ := received["thinking"].(map[string]any)
	if thinking["type"] != "enabled" {
		t.Fatalf("expected thinking enabled, got %v", received["thinking"])
	}
}

func TestOpenAIProviderDoesNotSendThinking(t *testing.T) {
	var received map[string]any
	_, cfg := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&received)
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
	})
	cfg.Provider = "openai"
	provider := NewOpenAICompatible(cfg)
	if _, err := provider.Complete(context.Background(), []Message{{Role: RoleUser, Content: "x"}}, Options{}); err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if _, ok := received["thinking"]; ok {
		t.Fatal("openai provider should not send thinking field")
	}
}

func TestCompleteErrorsOnHTTPFailure(t *testing.T) {
	_, cfg := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"bad key"}`))
	})
	provider := NewOpenAICompatible(cfg)
	if _, err := provider.Complete(context.Background(), []Message{{Role: RoleUser, Content: "x"}}, Options{}); err == nil {
		t.Fatal("expected error for HTTP 401")
	}
}

func TestCompleteErrorsOnEmptyChoices(t *testing.T) {
	_, cfg := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[]}`))
	})
	provider := NewOpenAICompatible(cfg)
	if _, err := provider.Complete(context.Background(), []Message{{Role: RoleUser, Content: "x"}}, Options{}); err == nil {
		t.Fatal("expected error for empty choices")
	}
}

func TestListModels(t *testing.T) {
	_, cfg := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/models" || r.Method != http.MethodGet {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"deepseek-flash"},{"id":"deepseek-v4-pro"}]}`))
	})
	provider := NewOpenAICompatible(cfg)
	models, err := provider.ListModels(context.Background())
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if len(models) != 2 || models[0] != "deepseek-flash" || models[1] != "deepseek-v4-pro" {
		t.Fatalf("models = %v", models)
	}
}

func TestMockProviderProducesValidJSON(t *testing.T) {
	resp, err := MockProvider{}.Complete(context.Background(), []Message{
		{Role: RoleUser, Content: "第一句话。第二句话。第三句话。"},
	}, Options{})
	if err != nil {
		t.Fatalf("Mock Complete: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(resp.Content), &payload); err != nil {
		t.Fatalf("mock content is not JSON: %v", err)
	}
	if payload["abstract"] == "" || payload["keyPoints"] == nil {
		t.Fatalf("unexpected mock payload: %v", payload)
	}
	if resp.Usage == nil || resp.Usage.Total() <= 0 {
		t.Fatalf("expected mock usage, got %+v", resp.Usage)
	}
}

func TestNewUnknownProviderFallsBackToOpenAILoadError(t *testing.T) {
	if _, err := New("deepseek", map[string]string{
		"SUMMARYBOYK_CONFIG":            "/nonexistent/config.json",
		"SUMMARYBOYK_NO_CODEWHALE_AUTH": "1",
	}); err == nil {
		t.Fatal("expected missing key error")
	}
	p, err := New("mock", nil)
	if err != nil || p.Name() != "mock" {
		t.Fatalf("mock provider: %v, %v", p, err)
	}
}
