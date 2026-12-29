// Package ocr 从图片中识别文字。
//
// macOS 上直接通过 cgo 调用系统 Vision 框架（VNRecognizeTextRequest），
// 没有外部二进制、没有模型下载，识别全程在本机完成。
// 非 macOS 或 CGO_ENABLED=0 的构建会编译为桩实现，返回 ErrUnsupported。
package ocr

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"summaryboyk/internal/summary"
)

// EnvLanguages 覆盖默认识别语言（逗号分隔，例如 "zh-Hans,en-US"）。
const EnvLanguages = "SUMMARYBOYK_OCR_LANGUAGES"

// DefaultLanguages 是默认识别语言：简体中文、繁体中文与英文。
// 不依赖 Vision 的自动语言检测：混合排版与小字号下自动检测容易误判（实测会把中文识别成拼音字母）。
var DefaultLanguages = []string{"zh-Hans", "zh-Hant", "en-US"}

// ErrUnsupported 表示当前平台或构建不支持 OCR。
var ErrUnsupported = errors.New("OCR 仅支持 macOS（系统 Vision 框架，需要 cgo 构建）")

// ErrEmpty 表示图片中没有识别出任何文字。
var ErrEmpty = errors.New("图片中没有识别出文字")

// Options 控制一次 OCR 识别。
type Options struct {
	// Languages 是识别语言（Vision 语言代码，例如 zh-Hans / en-US）；空则按 EnvLanguages > DefaultLanguages 解析。
	Languages []string
	// Fast 为 true 时使用快速识别级别（更快，精度略低）。
	Fast bool
}

// Line 是识别出的单行文字。
type Line struct {
	Text       string
	Confidence float64
}

// ResolveLanguages 按 opts.Languages > SUMMARYBOYK_OCR_LANGUAGES > DefaultLanguages 解析识别语言。
func ResolveLanguages(opts Options) []string {
	if langs := normalizeLanguages(opts.Languages); len(langs) > 0 {
		return langs
	}
	if env := strings.TrimSpace(os.Getenv(EnvLanguages)); env != "" {
		if langs := normalizeLanguages(strings.Split(env, ",")); len(langs) > 0 {
			return langs
		}
	}
	return append([]string(nil), DefaultLanguages...)
}

// ParseLanguages 把逗号分隔的语言字符串拆成列表（供 CLI / 配置使用）。
func ParseLanguages(raw string) []string {
	return normalizeLanguages(strings.Split(raw, ","))
}

func normalizeLanguages(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, item := range in {
		lang := strings.TrimSpace(item)
		if lang == "" {
			continue
		}
		key := strings.ToLower(lang)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, lang)
	}
	return out
}

// Recognize 识别图片文件中的文字。图片格式取决于系统 ImageIO（PNG / JPEG / HEIC / TIFF / BMP 等）。
func Recognize(ctx context.Context, path string, opts Options) (*summary.OCRResult, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("image path is empty")
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return nil, fmt.Errorf("image file not found: %s", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return RecognizeBytes(ctx, data, opts)
}

// RecognizeBytes 识别内存中的图片数据（例如 HTTP 传入的 base64 截图）。
func RecognizeBytes(ctx context.Context, data []byte, opts Options) (*summary.OCRResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, errors.New("image data is empty")
	}
	langs := ResolveLanguages(opts)
	lines, err := recognize(data, langs, opts.Fast)
	if err != nil {
		return nil, err
	}
	return buildResult(lines, langs)
}

func buildResult(lines []Line, langs []string) (*summary.OCRResult, error) {
	result := &summary.OCRResult{
		Lines:     make([]summary.OCRLine, 0, len(lines)),
		Languages: append([]string(nil), langs...),
	}
	texts := make([]string, 0, len(lines))
	for _, line := range lines {
		text := strings.TrimSpace(line.Text)
		if text == "" {
			continue
		}
		result.Lines = append(result.Lines, summary.OCRLine{Text: text, Confidence: line.Confidence})
		texts = append(texts, text)
	}
	if len(texts) == 0 {
		return nil, ErrEmpty
	}
	result.Text = strings.Join(texts, "\n")
	return result, nil
}
