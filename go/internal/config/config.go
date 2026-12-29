// Package config 解析 SummaryBOYK 的 provider 配置。
//
// 解析优先级：
//   - 密钥：SUMMARYBOYK_API_KEY > provider 惯用环境变量（DEEPSEEK_API_KEY / OPENAI_API_KEY）
//     > 配置文件 apiKey > codewhale auth 凭据库
//   - 端点：SUMMARYBOYK_BASE_URL > 配置文件 baseURL > provider 预设默认值
//   - 模型：SUMMARYBOYK_MODEL > 配置文件 model > provider 预设默认值
//   - provider：显式参数 > SUMMARYBOYK_PROVIDER > 配置文件 provider > "deepseek"
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// ErrMissingKey 表示所有来源都没有找到 API key。
var ErrMissingKey = errors.New("missing API key")

// Preset 描述一个 provider 的默认端点、默认模型与密钥来源。
type Preset struct {
	Name              string
	DefaultBaseURL    string
	DefaultModel      string
	EnvKey            string
	CodewhaleProvider string
}

var presets = map[string]Preset{
	"openai": {
		Name:              "openai",
		DefaultBaseURL:    "https://api.openai.com/v1",
		DefaultModel:      "gpt-4o-mini",
		EnvKey:            "OPENAI_API_KEY",
		CodewhaleProvider: "openai",
	},
	"deepseek": {
		Name:              "deepseek",
		DefaultBaseURL:    "https://api.deepseek.com",
		DefaultModel:      "deepseek-flash",
		EnvKey:            "DEEPSEEK_API_KEY",
		CodewhaleProvider: "deepseek",
	},
}

// PresetFor 返回指定名称的预设；未知名称返回 openai 预设。
func PresetFor(name string) Preset {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "deepseek":
		return presets["deepseek"]
	case "openai", "openai-compatible", "":
		return presets["openai"]
	default:
		return presets["openai"]
	}
}

// IsKnownProvider 报告名称是否是受支持的 OpenAI 兼容 provider 之一。
func IsKnownProvider(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "openai", "openai-compatible", "deepseek":
		return true
	default:
		return false
	}
}

// Config 是解析完成后的 provider 配置。
type Config struct {
	Provider string
	BaseURL  string
	APIKey   string
	Model    string
	Timeout  time.Duration
}

// FileConfig 对应 ~/.config/summaryboyk/config.json 的结构。
// Features 是启用的可选功能名（ocr / video-audio），由 setup / install 写入。
type FileConfig struct {
	Provider string   `json:"provider,omitempty"`
	APIKey   string   `json:"apiKey,omitempty"`
	BaseURL  string   `json:"baseURL,omitempty"`
	Model    string   `json:"model,omitempty"`
	Features []string `json:"features,omitempty"`
}

// DefaultConfigPath 返回配置文件路径（可用 SUMMARYBOYK_CONFIG 覆盖）。
func DefaultConfigPath(env map[string]string) string {
	if p := nonEmpty(env["SUMMARYBOYK_CONFIG"]); p != "" {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".", ".config", "summaryboyk", "config.json")
	}
	return filepath.Join(home, ".config", "summaryboyk", "config.json")
}

// Load 按优先级解析配置。providerOverride 为空时读取环境变量/配置文件。
// env 为 nil 时使用当前进程环境。
func Load(providerOverride string, env map[string]string) (Config, error) {
	if env == nil {
		env = currentEnv()
	}
	file, err := loadConfigFile(env)
	if err != nil {
		return Config{}, err
	}

	providerName := firstNonEmpty(providerOverride, env["SUMMARYBOYK_PROVIDER"], file.Provider, "deepseek")
	preset := PresetFor(providerName)

	key := firstNonEmpty(
		env["SUMMARYBOYK_API_KEY"],
		env[preset.EnvKey],
		file.APIKey,
	)
	if key == "" {
		key = codewhaleKey(preset, env)
	}
	if key == "" {
		hint := ""
		if preset.CodewhaleProvider != "" {
			hint = " / codewhale auth --provider " + preset.CodewhaleProvider
		}
		envHint := ""
		if preset.EnvKey != "" {
			envHint = " / " + preset.EnvKey
		}
		return Config{}, fmt.Errorf(
			"%w: SUMMARYBOYK_API_KEY is not set (env%s%s / %s)",
			ErrMissingKey, envHint, hint, DefaultConfigPath(env),
		)
	}

	base := firstNonEmpty(env["SUMMARYBOYK_BASE_URL"], file.BaseURL, preset.DefaultBaseURL)
	model := firstNonEmpty(env["SUMMARYBOYK_MODEL"], file.Model, preset.DefaultModel)

	return Config{
		Provider: preset.Name,
		BaseURL:  strings.TrimRight(base, "/"),
		APIKey:   key,
		Model:    model,
		Timeout:  120 * time.Second,
	}, nil
}

// loadConfigFile 读取 JSON 配置；文件不存在返回零值，文件损坏返回错误。
func loadConfigFile(env map[string]string) (FileConfig, error) {
	return ReadFile(DefaultConfigPath(env))
}

// ReadFile 读取指定路径的 JSON 配置；文件不存在返回零值，文件损坏返回错误。
func ReadFile(path string) (FileConfig, error) {
	var cfg FileConfig
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, nil
		}
		return cfg, fmt.Errorf("cannot read config %s: %w", path, err)
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("invalid config JSON at %s: %w", path, err)
	}
	return cfg, nil
}

// Save 把配置写入 path：目录 0700、文件 0600（含密钥，不能交给同机其他用户读）。
func Save(path string, cfg FileConfig) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("cannot create config dir %s: %w", dir, err)
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("cannot write config %s: %w", tmp, err)
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// codewhaleKey 通过本机 codewhale CLI 读取已保存的 API key；任何失败都返回空串。
func codewhaleKey(preset Preset, env map[string]string) string {
	if nonEmpty(env["SUMMARYBOYK_NO_CODEWHALE_AUTH"]) != "" || preset.CodewhaleProvider == "" {
		return ""
	}
	bin := nonEmpty(env["SUMMARYBOYK_CODEWHALE_BIN"])
	if bin == "" {
		if p, err := exec.LookPath("codewhale"); err == nil {
			bin = p
		}
	}
	if bin == "" {
		for _, candidate := range []string{
			"/opt/homebrew/bin/codewhale",
			"/usr/local/bin/codewhale",
		} {
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
				bin = candidate
				break
			}
		}
	}
	if bin == "" {
		return ""
	}

	cmd := exec.Command(bin, "auth", "print-api-key", "--provider", preset.CodewhaleProvider)
	cmd.Env = envSlice(env)
	cmd.Stderr = nil
	// 容错：不继承 stdin，避免终端阻塞。
	cmd.Stdin = nil
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// envSlice 把环境映射转成 os.Environ 风格的切片；未在 map 中给出的键保留进程环境。
func envSlice(env map[string]string) []string {
	if len(env) == 0 {
		return os.Environ()
	}
	merged := make(map[string]string)
	for _, kv := range os.Environ() {
		if i := strings.IndexByte(kv, '='); i > 0 {
			merged[kv[:i]] = kv[i+1:]
		}
	}
	for k, v := range env {
		merged[k] = v
	}
	out := make([]string, 0, len(merged))
	for k, v := range merged {
		out = append(out, k+"="+v)
	}
	return out
}

func currentEnv() map[string]string {
	m := make(map[string]string)
	for _, kv := range os.Environ() {
		if i := strings.IndexByte(kv, '='); i > 0 {
			m[kv[:i]] = kv[i+1:]
		}
	}
	return m
}

func nonEmpty(s string) string {
	return strings.TrimSpace(s)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

// MaskKey 返回脱敏后的密钥展示，如 sk-1…b18b。
func MaskKey(key string) string {
	if len(key) <= 8 {
		return "***"
	}
	return key[:4] + "…" + key[len(key)-4:]
}
