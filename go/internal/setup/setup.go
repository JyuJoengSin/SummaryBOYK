// Package setup 提供 SummaryBOYK 的交互式初始配置向导（基于 charmbracelet/huh）。
//
// 向导只在终端（TTY）下运行：选择提供方 → 输入 API key（掩码，不回显）→
// 用 GET /models 验证 → 选择可选功能（OCR / 视频提取音频，缺失依赖可现场引导安装）→
// 写入 ~/.config/summaryboyk/config.json（目录 0700、文件 0600）→
// 可选安装 LaunchAgent 常驻服务。问答通过 Prompter 接口抽象，测试可替换为脚本实现。
package setup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/charmbracelet/huh"
	xterm "github.com/charmbracelet/x/term"

	"summaryboyk/internal/config"
	"summaryboyk/internal/features"
	"summaryboyk/internal/llm"
)

// ErrCancelled 表示用户中途取消（Ctrl+C 或 ESC）。
var ErrCancelled = errors.New("已取消")

// 支持的 provider 名称；与 config 包预设保持一致。
const (
	ProviderDeepSeek = "deepseek"
	ProviderOpenAI   = "openai"
)

type providerMeta struct {
	Label   string
	KeyURL  string
	KeyHint string
}

var providers = map[string]providerMeta{
	ProviderDeepSeek: {
		Label:   "DeepSeek",
		KeyURL:  "https://platform.deepseek.com/api_keys",
		KeyHint: "sk-...",
	},
	ProviderOpenAI: {
		Label:   "OpenAI 兼容",
		KeyURL:  "https://platform.openai.com/api-keys",
		KeyHint: "sk-...",
	},
}

func metaFor(provider string) providerMeta {
	if m, ok := providers[strings.ToLower(strings.TrimSpace(provider))]; ok {
		return m
	}
	return providerMeta{Label: provider, KeyURL: "", KeyHint: ""}
}

// Prompter 抽象交互问答；HuhPrompter 是默认实现，测试可注入脚本实现。
// InputAPIKey 的 current 是已有密钥（可为空）：留空回车表示保留已有密钥。
type Prompter interface {
	SelectProvider(current string) (string, error)
	InputAPIKey(provider, current string) (string, error)
	SelectFeatures(current []string) ([]string, error)
	Confirm(title, description string, value bool) (bool, error)
}

// HuhPrompter 使用 huh 表单渲染交互问答。
type HuhPrompter struct {
	// In/Out 为空时分别使用 os.Stdin/os.Stdout（huh 默认）。
	In  io.Reader
	Out io.Writer
}

func (h HuhPrompter) form(fields ...huh.Field) *huh.Form {
	f := huh.NewForm(huh.NewGroup(fields...)).
		WithTheme(huh.ThemeCharm()).
		WithShowHelp(true)
	if h.In != nil {
		f = f.WithInput(h.In)
	}
	if h.Out != nil {
		f = f.WithOutput(h.Out)
	}
	return f
}

func runForm(form *huh.Form) error {
	if err := form.Run(); err != nil {
		if errors.Is(err, huh.ErrUserAborted) {
			return ErrCancelled
		}
		return fmt.Errorf("interactive form: %w", err)
	}
	return nil
}

// SelectProvider 让用户在 DeepSeek（推荐）与 OpenAI 兼容端点之间选择。
func (h HuhPrompter) SelectProvider(current string) (string, error) {
	provider := strings.ToLower(strings.TrimSpace(current))
	if provider == "" || !isSelectable(provider) {
		provider = ProviderDeepSeek
	}
	form := h.form(
		huh.NewSelect[string]().
			Title("选择 LLM 提供方").
			Description("优先 DeepSeek；也可使用任意 OpenAI 兼容端点（OpenAI / Kimi / Ollama 等）").
			Options(
				huh.NewOption("DeepSeek（推荐，默认模型 deepseek-flash）", ProviderDeepSeek),
				huh.NewOption("OpenAI 兼容（OpenAI / Kimi / Ollama 等）", ProviderOpenAI),
			).
			Value(&provider),
	)
	if err := runForm(form); err != nil {
		return "", err
	}
	return provider, nil
}

func isSelectable(provider string) bool {
	_, ok := providers[provider]
	return ok
}

// InputAPIKey 以掩码方式读取 API key（不回显）。
// current 非空时允许留空回车保留已有密钥；否则必须输入非空值。
func (h HuhPrompter) InputAPIKey(provider, current string) (string, error) {
	meta := metaFor(provider)
	var key string
	desc := "粘贴后按 Enter；只写入本机配置文件（权限 0600）"
	switch {
	case current != "":
		desc = "已保存 " + config.MaskKey(current) + "；留空回车保留，输入新值则替换"
	case meta.KeyURL != "":
		desc = "在 " + meta.KeyURL + " 创建；粘贴后按 Enter；只写入本机配置文件（权限 0600）"
	}
	form := h.form(
		huh.NewInput().
			Title("输入 " + meta.Label + " 的 API Key").
			Description(desc).
			Placeholder(meta.KeyHint).
			EchoMode(huh.EchoModePassword).
			Validate(func(s string) error {
				if strings.TrimSpace(s) == "" && current == "" {
					return errors.New("API key 不能为空")
				}
				return nil
			}).
			Value(&key),
	)
	if err := runForm(form); err != nil {
		return "", err
	}
	return key, nil
}

// Confirm 询问一个是/否问题；value 为默认选中值。
func (h HuhPrompter) Confirm(title, description string, value bool) (bool, error) {
	form := h.form(
		huh.NewConfirm().
			Title(title).
			Description(description).
			Affirmative("是").
			Negative("否").
			Value(&value),
	)
	if err := runForm(form); err != nil {
		return false, err
	}
	return value, nil
}

// SelectFeatures 让用户多选可选功能（OCR / 视频提取音频）。
// 选项描述附带当前依赖状态；current 为已启用的功能（初始选中）。
func (h HuhPrompter) SelectFeatures(current []string) ([]string, error) {
	selected := make([]string, 0, len(current))
	valid := make(map[string]bool, len(current))
	for _, f := range current {
		if features.Known(f) {
			selected = append(selected, strings.ToLower(strings.TrimSpace(f)))
			valid[strings.ToLower(strings.TrimSpace(f))] = true
		}
	}
	if len(selected) == 0 {
		// 默认：OCR 本机就绪即可选；视频转录依赖已全部就绪时也默认选中。
		if features.Ready(features.OCR) {
			selected = append(selected, features.OCR)
		}
		if features.Ready(features.VideoAudio) {
			selected = append(selected, features.VideoAudio)
		}
	}

	options := make([]huh.Option[string], 0, len(features.All()))
	for _, info := range features.All() {
		status, ok := features.StatusLine(info)
		label := info.Label + " — " + info.Description
		if !ok {
			label += "（" + status + "）"
		}
		options = append(options, huh.NewOption(label, info.Name).Selected(valid[info.Name]))
	}

	form := h.form(
		huh.NewMultiSelect[string]().
			Title("选择可选功能").
			Description("空格勾选/取消，回车确认；缺失依赖会询问是否现在安装；可留空只做文本总结").
			Options(options...).
			Value(&selected),
	)
	if err := runForm(form); err != nil {
		return nil, err
	}
	return features.Normalize(selected)
}

// VerifyKey 用 GET /models 验证 key 是否有效（不消耗生成额度）。
func VerifyKey(provider, key, baseURL string) error {
	preset := config.PresetFor(provider)
	base := strings.TrimSpace(baseURL)
	if base == "" {
		base = preset.DefaultBaseURL
	}
	cfg := config.Config{
		Provider: preset.Name,
		BaseURL:  strings.TrimRight(base, "/"),
		APIKey:   key,
		Model:    preset.DefaultModel,
		Timeout:  30 * time.Second,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err := llm.NewOpenAICompatible(cfg).ListModels(ctx)
	return err
}

// Wizard 编排一次配置引导流程。
type Wizard struct {
	// Prompter 为空时使用 HuhPrompter。
	Prompter Prompter
	// Verify 为空时不做网络验证。
	Verify func(provider, key string) error
	// InstallFeature 安装/准备一个可选功能的依赖（如 brew install、下载模型）。
	// 为空时只打印安装命令，不自动安装。
	InstallFeature func(ctx context.Context, name string) error
	// Out 用于打印非表单的提示行；为空时丢弃。
	Out io.Writer
}

// Options 是一次引导的输入。
type Options struct {
	// Provider 是初始/已确定的提供方；空时取 deepseek。
	Provider string
	// AskProvider 为 true 时先让用户选择提供方。
	AskProvider bool
	// ConfigPath 是配置文件路径（必须非空）。
	ConfigPath string
	// File 是已读取的现有配置，向导只覆盖 provider 与 apiKey。
	File config.FileConfig
	// SkipVerify 为 true 时跳过 GET /models 验证。
	SkipVerify bool
	// AskInstall 为 true 时最后询问是否安装常驻服务。
	AskInstall bool
	// InstallTitle 覆盖询问安装时的标题；为空时用默认文案。
	InstallTitle string
	// AskFeatures 为 true 时让用户多选可选功能（OCR / 视频提取音频），
	// 并对缺失的依赖询问是否现在安装。
	AskFeatures bool
	// Features 指定功能（不询问）；FeaturesSet 为 true 时以它为准（可为空表示不启用任何功能）。
	Features    []string
	FeaturesSet bool
}

// Result 是向导结果；配置此时已写入 ConfigPath（0600）。
type Result struct {
	Provider string
	APIKey   string
	File     config.FileConfig
	Install  bool
	Features []string
}

// Run 执行向导：选择提供方（可选）→ 输入 key → 验证（可重试）→
// 选择可选功能（可选）→ 保存配置 → 询问安装（可选）。
func (w *Wizard) Run(opts Options) (Result, error) {
	if strings.TrimSpace(opts.ConfigPath) == "" {
		return Result{}, errors.New("setup: ConfigPath is required")
	}
	p := w.Prompter
	if p == nil {
		p = HuhPrompter{}
	}
	out := w.Out
	if out == nil {
		out = io.Discard
	}

	provider := strings.ToLower(strings.TrimSpace(opts.Provider))
	if provider == "" {
		provider = ProviderDeepSeek
	}
	if opts.AskProvider {
		chosen, err := p.SelectProvider(provider)
		if err != nil {
			return Result{}, err
		}
		provider = strings.ToLower(strings.TrimSpace(chosen))
	}

	file := opts.File
	file.Provider = provider

	existing := strings.TrimSpace(file.APIKey)
	key := existing
	for {
		entered, err := p.InputAPIKey(provider, existing)
		if err != nil {
			return Result{}, err
		}
		if t := strings.TrimSpace(entered); t != "" {
			key = t
		} else if existing != "" {
			key = existing
		} else {
			continue
		}
		if opts.SkipVerify || w.Verify == nil {
			break
		}
		if err := w.Verify(provider, key); err != nil {
			fmt.Fprintf(out, "验证失败：%v\n", err)
			retry, cerr := p.Confirm(
				"API key 验证未通过，要重新输入吗？",
				"选「否」将直接保存当前 key（例如当前网络暂时无法访问 API）",
				true,
			)
			if cerr != nil {
				return Result{}, cerr
			}
			if retry {
				continue
			}
			break
		}
		fmt.Fprintln(out, "✓ API key 验证通过（GET /models 成功，不消耗生成额度）")
		break
	}

	file.APIKey = key

	// 可选功能：OCR / 视频提取音频。
	// 优先级：opts.Features（命令行指定）> 向导多选（AskFeatures）> 已有配置。
	var selected []string
	switch {
	case opts.FeaturesSet:
		normalized, ferr := features.Normalize(opts.Features)
		if ferr != nil {
			return Result{}, ferr
		}
		selected = normalized
	case opts.AskFeatures:
		picked, ferr := p.SelectFeatures(file.Features)
		if ferr != nil {
			return Result{}, ferr
		}
		selected = picked
	default:
		selected = append([]string(nil), file.Features...)
	}
	selected, ferr := features.Normalize(selected)
	if ferr != nil {
		return Result{}, ferr
	}
	file.Features = selected

	// 对选中的功能逐项检查依赖：缺失时告知安装命令并询问是否现在安装。
	for _, name := range selected {
		if err := features.EnsureDeps(name); err == nil {
			fmt.Fprintf(out, "✓ 功能 %s 依赖已就绪\n", featureLabel(name))
			continue
		}
		fmt.Fprintf(out, "%s\n", describeMissingDeps(name))
		if w.InstallFeature == nil {
			continue
		}
		ans, cerr := p.Confirm(
			"现在安装「"+featureLabel(name)+"」的缺失依赖？",
			features.InstallPrompt(name),
			true,
		)
		if cerr != nil {
			return Result{}, cerr
		}
		if !ans {
			fmt.Fprintf(out, "  已跳过安装；之后可重新运行 summaryboyk setup，或按上面的命令手动安装\n")
			continue
		}
		if ierr := w.InstallFeature(context.Background(), name); ierr != nil {
			fmt.Fprintf(out, "安装失败：%v\n", ierr)
			continue
		}
		fmt.Fprintf(out, "✓ 功能 %s 依赖已安装\n", featureLabel(name))
	}

	if err := config.Save(opts.ConfigPath, file); err != nil {
		return Result{}, err
	}
	fmt.Fprintf(out, "✓ 配置已保存：%s（权限 0600）\n", opts.ConfigPath)

	install := false
	if opts.AskInstall {
		title := opts.InstallTitle
		if title == "" {
			title = "安装为常驻服务？"
		}
		ans, err := p.Confirm(
			title,
			"LaunchAgent：登录后自动启动、崩溃自动重启，Safari 脚本随时可用；之后可用 summaryboyk uninstall 卸载",
			true,
		)
		if err != nil {
			return Result{}, err
		}
		install = ans
	}

	return Result{Provider: provider, APIKey: key, File: file, Install: install, Features: selected}, nil
}

// IsTerminal 报告给定文件描述符是否是交互终端。
// 不用 os.ModeCharDevice 判断：/dev/null 也是字符设备，但并不是终端。
func IsTerminal(fd uintptr) bool {
	return xterm.IsTerminal(fd)
}

// featureLabel 返回功能的中文标签；未知功能名原样返回。
func featureLabel(name string) string {
	for _, info := range features.All() {
		if info.Name == name {
			return info.Label
		}
	}
	return name
}

// describeMissingDeps 返回功能缺失依赖的安装命令说明。
func describeMissingDeps(name string) string {
	return fmt.Sprintf("功能 %s 依赖未就绪：\n%s", featureLabel(name), features.InstallHint(name))
}
