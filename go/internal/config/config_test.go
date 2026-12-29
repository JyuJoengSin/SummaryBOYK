package config

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func writeTempConfig(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadFromFile(t *testing.T) {
	path := writeTempConfig(t, `{"provider":"deepseek","apiKey":"file-key","baseURL":"https://file.example/v1","model":"file-model"}`)
	env := map[string]string{
		"SUMMARYBOYK_CONFIG":            path,
		"SUMMARYBOYK_NO_CODEWHALE_AUTH": "1",
	}
	cfg, err := Load("", env)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Provider != "deepseek" || cfg.APIKey != "file-key" || cfg.BaseURL != "https://file.example/v1" || cfg.Model != "file-model" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}

func TestEnvOverridesFile(t *testing.T) {
	path := writeTempConfig(t, `{"provider":"deepseek","apiKey":"file-key","baseURL":"https://file.example/v1","model":"file-model"}`)
	env := map[string]string{
		"SUMMARYBOYK_CONFIG":            path,
		"SUMMARYBOYK_API_KEY":           "env-key",
		"SUMMARYBOYK_MODEL":             "env-model",
		"SUMMARYBOYK_NO_CODEWHALE_AUTH": "1",
	}
	cfg, err := Load("", env)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.APIKey != "env-key" || cfg.Model != "env-model" || cfg.BaseURL != "https://file.example/v1" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}

func TestDeepSeekPresetDefaults(t *testing.T) {
	env := map[string]string{
		"SUMMARYBOYK_CONFIG":            "/nonexistent/config.json",
		"DEEPSEEK_API_KEY":              "ds-env-key",
		"SUMMARYBOYK_NO_CODEWHALE_AUTH": "1",
	}
	cfg, err := Load("deepseek", env)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Provider != "deepseek" || cfg.APIKey != "ds-env-key" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
	if cfg.BaseURL != "https://api.deepseek.com" || cfg.Model != "deepseek-flash" {
		t.Fatalf("unexpected preset defaults: %+v", cfg)
	}
}

func TestExplicitProviderOverridesEnv(t *testing.T) {
	env := map[string]string{
		"SUMMARYBOYK_CONFIG":            "/nonexistent/config.json",
		"SUMMARYBOYK_PROVIDER":          "deepseek",
		"SUMMARYBOYK_API_KEY":           "k",
		"SUMMARYBOYK_NO_CODEWHALE_AUTH": "1",
	}
	cfg, err := Load("openai", env)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Provider != "openai" || cfg.BaseURL != "https://api.openai.com/v1" || cfg.Model != "gpt-4o-mini" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}

func TestMissingKeyReturnsErrMissingKey(t *testing.T) {
	env := map[string]string{
		"SUMMARYBOYK_CONFIG":            "/nonexistent/config.json",
		"SUMMARYBOYK_NO_CODEWHALE_AUTH": "1",
	}
	_, err := Load("deepseek", env)
	if err == nil || !errors.Is(err, ErrMissingKey) {
		t.Fatalf("expected ErrMissingKey, got %v", err)
	}
}

func TestInvalidConfigJSONErrors(t *testing.T) {
	path := writeTempConfig(t, `{not json`)
	env := map[string]string{
		"SUMMARYBOYK_CONFIG":            path,
		"SUMMARYBOYK_API_KEY":           "k",
		"SUMMARYBOYK_NO_CODEWHALE_AUTH": "1",
	}
	if _, err := Load("", env); err == nil {
		t.Fatal("expected error for invalid config JSON")
	}
}

func TestMaskKey(t *testing.T) {
	if got := MaskKey("short"); got != "***" {
		t.Fatalf("MaskKey short = %q", got)
	}
	if got := MaskKey("sk-1234567890abcdef"); got != "sk-1…cdef" {
		t.Fatalf("MaskKey long = %q", got)
	}
}

func TestSaveAndReadFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "config.json")
	want := FileConfig{Provider: "deepseek", APIKey: "sk-test", Model: "deepseek-flash"}
	if err := Save(path, want); err != nil {
		t.Fatalf("Save: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("config perm = %o, want 600", perm)
	}
	got, err := ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if got.Provider != want.Provider || got.APIKey != want.APIKey || got.Model != want.Model || got.BaseURL != want.BaseURL || len(got.Features) != 0 {
		t.Errorf("ReadFile = %+v, want %+v", got, want)
	}
	// 覆盖写入应原子替换且保留 0600。
	want.Model = "deepseek-v4-pro"
	if err := Save(path, want); err != nil {
		t.Fatalf("Save overwrite: %v", err)
	}
	got, err = ReadFile(path)
	if err != nil || got.Model != "deepseek-v4-pro" {
		t.Fatalf("overwrite read = %+v, err=%v", got, err)
	}
	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Errorf("temp file left behind")
	}
}

func TestReadFileMissingReturnsZero(t *testing.T) {
	got, err := ReadFile(filepath.Join(t.TempDir(), "nope.json"))
	if err != nil {
		t.Fatalf("ReadFile missing: %v", err)
	}
	if got.Provider != "" || got.APIKey != "" || got.BaseURL != "" || got.Model != "" || len(got.Features) != 0 {
		t.Errorf("expected zero config, got %+v", got)
	}
}

func TestDefaultProviderIsDeepSeek(t *testing.T) {
	// 不传 provider、环境变量和配置文件里也没有 provider 时，默认走 deepseek。
	env := map[string]string{
		"SUMMARYBOYK_CONFIG":            "/nonexistent/config.json",
		"DEEPSEEK_API_KEY":              "ds-env-key",
		"SUMMARYBOYK_NO_CODEWHALE_AUTH": "1",
	}
	cfg, err := Load("", env)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Provider != "deepseek" || cfg.Model != "deepseek-flash" || cfg.BaseURL != "https://api.deepseek.com" {
		t.Fatalf("unexpected default config: %+v", cfg)
	}
}
