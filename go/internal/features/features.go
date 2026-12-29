// Package features 定义 SummaryBOYK 的可选功能（OCR / 视频提取音频）及其依赖引导。
//
// 功能名会写入 ~/.config/summaryboyk/config.json 的 "features" 数组，
// 并可在 summaryboyk setup / install 时通过 --features 指定或由向导多选。
package features

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"summaryboyk/internal/ocr"
	"summaryboyk/internal/transcribe"
)

// 可选功能名（也是配置文件里 features 的取值）。
const (
	OCR        = "ocr"
	VideoAudio = "video-audio"
)

// Info 描述一项可选功能。
type Info struct {
	Name        string `json:"name"`
	Label       string `json:"label"`
	Description string `json:"description"`
	// Depends 是依赖状态（不安装任何东西，只做探测）。
	Deps []Dependency `json:"deps"`
}

// Dependency 是一项功能依赖的状态。
type Dependency struct {
	Name       string `json:"name"`
	Label      string `json:"label"`
	OK         bool   `json:"ok"`
	Path       string `json:"path,omitempty"`
	InstallCmd string `json:"installCmd,omitempty"`
	Detail     string `json:"detail,omitempty"`
}

// All 返回所有可选功能的元数据与当前依赖状态。
func All() []Info {
	return []Info{
		{
			Name:        OCR,
			Label:       "OCR 图片识别",
			Description: "识别截图/图片中的文字（macOS 系统 Vision 框架，本机处理，无需安装）",
			Deps:        ocrDeps(),
		},
		{
			Name:        VideoAudio,
			Label:       "视频提取音频（转录）",
			Description: "从视频/音频提取音轨并用 whisper.cpp 转录（ffmpeg + whisper-cli + 模型）",
			Deps:        videoDeps(),
		},
	}
}

// Known 报告功能名是否受支持。
func Known(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case OCR, VideoAudio:
		return true
	default:
		return false
	}
}

// Normalize 规范化并去重功能列表；未知功能名会被报错。
func Normalize(names []string) ([]string, error) {
	seen := make(map[string]bool, len(names))
	out := make([]string, 0, len(names))
	for _, raw := range names {
		name := strings.ToLower(strings.TrimSpace(raw))
		if name == "" {
			continue
		}
		if !Known(name) {
			return nil, fmt.Errorf("未知功能：%s（可选：%s）", raw, strings.Join([]string{OCR, VideoAudio}, ", "))
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out, nil
}

// ParseList 解析逗号分隔的功能列表（例如 "ocr,video-audio"）。
func ParseList(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	return Normalize(strings.Split(raw, ","))
}

// Ready 报告某功能当前是否全部依赖就绪。
func Ready(name string) bool {
	for _, info := range All() {
		if info.Name != name {
			continue
		}
		for _, dep := range info.Deps {
			if !dep.OK {
				return false
			}
		}
		return true
	}
	return false
}

// StatusLine 返回每个功能的单行状态，供设置向导与 CLI 输出使用。
func StatusLine(info Info) (string, bool) {
	for _, dep := range info.Deps {
		if !dep.OK {
			return "缺少：" + dep.Label, false
		}
	}
	return "已就绪", true
}

// InstallPrompt 返回询问是否现在安装某功能缺失依赖的描述。
func InstallPrompt(name string) string {
	switch name {
	case VideoAudio:
		return "将执行 brew install（ffmpeg / whisper-cpp，如需要）并下载校验 whisper 模型（约 574MB）；选择「否」可之后手动安装"
	case OCR:
		return "OCR 使用 macOS 系统 Vision 框架，无需下载；选择「否」可之后手动处理"
	default:
		return "选择「否」可之后手动安装"
	}
}

// InstallHint 返回某功能缺失依赖的安装命令说明；依赖已全部就绪时返回空串。
func InstallHint(name string) string {
	for _, info := range All() {
		if info.Name != name {
			continue
		}
		var lines []string
		for _, dep := range info.Deps {
			if dep.OK {
				continue
			}
			line := "  - " + dep.Label
			if dep.InstallCmd != "" {
				line += "：" + dep.InstallCmd
			}
			lines = append(lines, line)
		}
		return strings.Join(lines, "\n")
	}
	return ""
}

// EnsureDeps 检查指定功能的依赖；缺失时返回带安装命令的错误，不自动安装。
func EnsureDeps(name string) error {
	hint := InstallHint(name)
	if hint == "" {
		for _, info := range All() {
			if info.Name == name {
				return nil
			}
		}
		return fmt.Errorf("未知功能：%s", name)
	}
	label := name
	for _, info := range All() {
		if info.Name == name {
			label = info.Label
			break
		}
	}
	return fmt.Errorf("%s 依赖未就绪：\n%s", label, hint)
}

// Install 安装/准备指定功能：全部依赖就绪时直接返回。
// 当前支持的自动安装：
//   - OCR：macOS 系统自带，无需安装；非 macOS 返回错误
//   - video-audio：用 brew 安装 ffmpeg 与 whisper-cpp，并用 transcribe.EnsureModel 下载校验模型
//
// Out 用于打印命令输出与进度；nil 时丢弃。
func Install(ctx context.Context, name string, out io.Writer) error {
	if out == nil {
		out = io.Discard
	}
	switch name {
	case OCR:
		if !ocr.Available() {
			return fmt.Errorf("OCR 需要 macOS 系统 Vision 框架（当前构建不可用）")
		}
		return nil
	case VideoAudio:
		return installVideo(ctx, out)
	default:
		return fmt.Errorf("未知功能：%s", name)
	}
}

func installVideo(ctx context.Context, out io.Writer) error {
	// 先查依赖，缺失的二进制用 brew 安装；模型用 EnsureModel 下载校验。
	for _, dep := range transcribe.CheckDependencies(transcribe.Options{}) {
		if dep.OK || dep.Name == "model" {
			continue
		}
		formula := ""
		switch dep.Name {
		case "ffmpeg":
			formula = "ffmpeg"
		case "whisper-cli":
			formula = "whisper-cpp"
		}
		if formula == "" {
			continue
		}
		if err := runBrew(ctx, formula, out); err != nil {
			return err
		}
	}
	// brew 安装后重新探测，确认二进制已可用（PATH 可能还未刷新，fallbackDirs 已覆盖 Homebrew 目录）。
	for _, dep := range transcribe.CheckDependencies(transcribe.Options{}) {
		if dep.Name == "model" || dep.OK {
			continue
		}
		return fmt.Errorf("%s 仍不可用；请手动执行：%s", dep.Label, dep.InstallCmd)
	}
	target, err := transcribe.DefaultModelTarget()
	if err != nil {
		return err
	}
	var lastReport int64
	err = transcribe.EnsureModel(ctx, target, func(downloaded, total int64) {
		if total > 0 {
			fmt.Fprintf(out, "  下载模型 %.0f%% (%d / %d MiB)\n", float64(downloaded)*100/float64(total), downloaded>>20, total>>20)
		} else if downloaded-lastReport >= 32<<20 {
			fmt.Fprintf(out, "  下载模型 %d MiB\n", downloaded>>20)
		}
		lastReport = downloaded
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "  ✓ whisper 模型就绪：%s\n", target)
	return nil
}

// runBrew 调用 brew install formula，并把输出转发到 out。
func runBrew(ctx context.Context, formula string, out io.Writer) error {
	brew := findBrew()
	if brew == "" {
		return fmt.Errorf("安装 %s 需要 Homebrew（brew），未找到；请先安装 Homebrew：https://brew.sh", formula)
	}
	fmt.Fprintf(out, "  执行 brew install %s ...\n", formula)
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, brew, "install", formula)
	cmd.Stdout = out
	cmd.Stderr = out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("brew install %s 失败：%w", formula, err)
	}
	return nil
}

func findBrew() string {
	if p, err := exec.LookPath("brew"); err == nil {
		return p
	}
	for _, candidate := range []string{"/opt/homebrew/bin/brew", "/usr/local/bin/brew"} {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return candidate
		}
	}
	return ""
}

func ocrDeps() []Dependency {
	dep := Dependency{Name: "vision", Label: "macOS Vision 框架", OK: ocr.Available()}
	if !dep.OK {
		dep.Detail = "OCR 仅支持 macOS（需要 cgo 构建）；当前构建不可用"
		dep.InstallCmd = "在 macOS 上构建（默认启用 cgo）"
	}
	return []Dependency{dep}
}

func videoDeps() []Dependency {
	deps := make([]Dependency, 0, 3)
	for _, d := range transcribe.CheckDependencies(transcribe.Options{}) {
		deps = append(deps, Dependency{
			Name:       d.Name,
			Label:      d.Label,
			OK:         d.OK,
			Path:       d.Path,
			InstallCmd: d.InstallCmd,
		})
	}
	return deps
}

// IsUnsupportedPlatform 将 ocr.ErrUnsupported 包装成可读错误（供调用方判断）。
func IsUnsupportedPlatform(err error) bool {
	return errors.Is(err, ocr.ErrUnsupported)
}
