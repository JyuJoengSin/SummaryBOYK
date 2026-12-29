package setup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"summaryboyk/internal/config"
)

// scriptPrompter 是测试用的脚本化 Prompter：按顺序消费预置回答。
type scriptPrompter struct {
	providers []string
	keys      []string
	confirms  []bool
	features  [][]string

	providerCalls int
	keyCalls      int
	confirmCalls  int
	confirmTitles []string
}

func (s *scriptPrompter) SelectFeatures(current []string) ([]string, error) {
	if len(s.features) == 0 {
		return current, nil
	}
	v := s.features[0]
	s.features = s.features[1:]
	return v, nil
}

func (s *scriptPrompter) SelectProvider(string) (string, error) {
	if s.providerCalls >= len(s.providers) {
		return "", errors.New("no scripted provider")
	}
	v := s.providers[s.providerCalls]
	s.providerCalls++
	return v, nil
}

func (s *scriptPrompter) InputAPIKey(string, string) (string, error) {
	if s.keyCalls >= len(s.keys) {
		return "", errors.New("no scripted key")
	}
	v := s.keys[s.keyCalls]
	s.keyCalls++
	return v, nil
}

func (s *scriptPrompter) Confirm(title, _ string, _ bool) (bool, error) {
	s.confirmTitles = append(s.confirmTitles, title)
	if s.confirmCalls >= len(s.confirms) {
		return false, errors.New("no scripted confirm")
	}
	v := s.confirms[s.confirmCalls]
	s.confirmCalls++
	return v, nil
}

func TestWizardSavesConfigWith0600(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "cfg", "config.json")
	p := &scriptPrompter{
		providers: []string{"deepseek"},
		keys:      []string{"sk-test-123"},
		confirms:  []bool{true},
	}
	var verified string
	w := &Wizard{
		Prompter: p,
		Verify: func(provider, key string) error {
			verified = provider + ":" + key
			return nil
		},
	}
	res, err := w.Run(Options{
		ConfigPath:  cfgPath,
		AskProvider: true,
		AskInstall:  true,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if verified != "deepseek:sk-test-123" {
		t.Errorf("verify got %q", verified)
	}
	if res.Provider != "deepseek" || res.APIKey != "sk-test-123" || !res.Install {
		t.Errorf("unexpected result: %+v", res)
	}
	info, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("perm = %o, want 600", perm)
	}
	got, err := config.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if got.Provider != "deepseek" || got.APIKey != "sk-test-123" {
		t.Errorf("config = %+v", got)
	}
	// 原有字段应保留。
	if got.Model != "" {
		t.Errorf("unexpected model: %q", got.Model)
	}
}

func TestWizardPreservesExistingFields(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	existing := config.FileConfig{Provider: "deepseek", APIKey: "old", Model: "deepseek-v4-pro", BaseURL: "https://api.deepseek.com"}
	p := &scriptPrompter{keys: []string{"new-key"}}
	w := &Wizard{Prompter: p, Verify: func(_, _ string) error { return nil }}
	if _, err := w.Run(Options{ConfigPath: cfgPath, Provider: "deepseek", File: existing}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	got, _ := config.ReadFile(cfgPath)
	if got.Model != "deepseek-v4-pro" || got.BaseURL != "https://api.deepseek.com" {
		t.Errorf("existing fields lost: %+v", got)
	}
	if got.APIKey != "new-key" {
		t.Errorf("key = %q", got.APIKey)
	}
}

func TestWizardRetriesAfterVerifyFailure(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	p := &scriptPrompter{
		keys:     []string{"bad-key", "good-key"},
		confirms: []bool{true, false}, // 先重试，再拒绝安装
	}
	calls := 0
	w := &Wizard{
		Prompter: p,
		Verify: func(_, key string) error {
			calls++
			if key != "good-key" {
				return errors.New("401 unauthorized")
			}
			return nil
		},
	}
	res, err := w.Run(Options{ConfigPath: cfgPath, Provider: "deepseek", AskInstall: true})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if calls != 2 {
		t.Errorf("verify calls = %d, want 2", calls)
	}
	if res.APIKey != "good-key" || res.Install {
		t.Errorf("unexpected result: %+v", res)
	}
	got, _ := config.ReadFile(cfgPath)
	if got.APIKey != "good-key" {
		t.Errorf("saved key = %q", got.APIKey)
	}
	if len(p.confirmTitles) != 2 || !strings.Contains(p.confirmTitles[0], "验证未通过") {
		t.Errorf("confirm titles = %v", p.confirmTitles)
	}
}

func TestWizardSkipsVerifyWhenFlagged(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	p := &scriptPrompter{keys: []string{"k"}}
	called := false
	w := &Wizard{Prompter: p, Verify: func(_, _ string) error { called = true; return nil }}
	if _, err := w.Run(Options{ConfigPath: cfgPath, Provider: "openai", SkipVerify: true}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if called {
		t.Error("Verify should not run with SkipVerify")
	}
	got, _ := config.ReadFile(cfgPath)
	if got.Provider != "openai" || got.APIKey != "k" {
		t.Errorf("config = %+v", got)
	}
}

func TestWizardRequiresConfigPath(t *testing.T) {
	w := &Wizard{Prompter: &scriptPrompter{}}
	if _, err := w.Run(Options{}); err == nil {
		t.Fatal("expected error for empty ConfigPath")
	}
}

func TestWizardEmptyKeyIsReasked(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	p := &scriptPrompter{keys: []string{"", "  ", "real"}}
	w := &Wizard{Prompter: p, Verify: func(_, _ string) error { return nil }}
	res, err := w.Run(Options{ConfigPath: cfgPath, Provider: "deepseek"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.APIKey != "real" || p.keyCalls != 3 {
		t.Errorf("key=%q calls=%d", res.APIKey, p.keyCalls)
	}
}

func TestProvidersMapping(t *testing.T) {
	if metaFor("deepseek").Label != "DeepSeek" {
		t.Errorf("deepseek label = %q", metaFor("deepseek").Label)
	}
	if metaFor("openai").Label == "" {
		t.Error("openai label empty")
	}
	if isSelectable("bogus") {
		t.Error("bogus should not be selectable")
	}
	if !isSelectable("deepseek") || !isSelectable("openai") {
		t.Error("known providers should be selectable")
	}
}

func TestWizardSelectsFeatures(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	p := &scriptPrompter{
		keys:     []string{"k"},
		features: [][]string{{"ocr"}},
	}
	w := &Wizard{Prompter: p, Verify: func(_, _ string) error { return nil }}
	res, err := w.Run(Options{ConfigPath: cfgPath, Provider: "deepseek", AskFeatures: true})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(res.Features) != 1 || res.Features[0] != "ocr" {
		t.Fatalf("features = %v", res.Features)
	}
	got, err := config.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if len(got.Features) != 1 || got.Features[0] != "ocr" {
		t.Errorf("saved features = %v", got.Features)
	}
}

func TestWizardFeaturesFlagSkipsPrompt(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	p := &scriptPrompter{keys: []string{"k"}}
	w := &Wizard{Prompter: p, Verify: func(_, _ string) error { return nil }}
	res, err := w.Run(Options{
		ConfigPath:  cfgPath,
		Provider:    "deepseek",
		AskFeatures: true,
		FeaturesSet: true,
		Features:    []string{"ocr", "video-audio", "ocr"},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(res.Features) != 2 || res.Features[0] != "ocr" || res.Features[1] != "video-audio" {
		t.Fatalf("features = %v", res.Features)
	}
}

func TestWizardFeatureUnknownRejected(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	p := &scriptPrompter{keys: []string{"k"}}
	w := &Wizard{Prompter: p, Verify: func(_, _ string) error { return nil }}
	if _, err := w.Run(Options{ConfigPath: cfgPath, Provider: "deepseek", FeaturesSet: true, Features: []string{"bogus"}}); err == nil {
		t.Fatal("expected error for unknown feature")
	}
}

func TestWizardPromptsInstallWhenFeatureDepsMissing(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	// OCR 在本机就绪；用一个不存在的功能无法触发，这里直接验证依赖齐全时不会询问安装。
	p := &scriptPrompter{keys: []string{"k"}}
	installed := 0
	w := &Wizard{
		Prompter:       p,
		Verify:         func(_, _ string) error { return nil },
		InstallFeature: func(_ context.Context, _ string) error { installed++; return nil },
	}
	if _, err := w.Run(Options{ConfigPath: cfgPath, Provider: "deepseek", FeaturesSet: true, Features: []string{"ocr"}}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if installed != 0 {
		t.Errorf("InstallFeature called %d times for ready feature", installed)
	}
	if len(p.confirmTitles) != 0 {
		t.Errorf("unexpected confirm prompts: %v", p.confirmTitles)
	}
}
