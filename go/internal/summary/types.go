// Package summary 实现总结管线：文本分块 → 提示词 → LLM（含 Chain-of-Density 提纯）→
// 结构化 Summary、后处理去重与费用汇总。
package summary

import "time"

// Style 是总结风格。
type Style string

const (
	// StyleCondensed 去修饰、去比喻、去举例；原文已简练则保留。
	StyleCondensed Style = "condensed"
	// StyleOutline 要点大纲。
	StyleOutline Style = "outline"
)

// Options 控制一次总结。
type Options struct {
	// Language 输出语言，例如 "zh-Hans"；空表示跟随原文。
	Language string
	Style    Style
	// IncludeTimestamps 视频要点附带时间戳（当前仅保留字段）。
	IncludeTimestamps bool
	// ChunkSize 单次送给模型的字符上限；超出则分块 map-reduce。
	ChunkSize int
}

// DefaultOptions 返回默认选项。
func DefaultOptions() Options {
	return Options{
		Style:             StyleCondensed,
		IncludeTimestamps: true,
		ChunkSize:         8000,
	}
}

// KeyPoint 是一条要点，可带视频时间戳（秒）。
type KeyPoint struct {
	Text      string   `json:"text"`
	Timestamp *float64 `json:"timestamp,omitempty"`
}

// Section 是按主题分组的要点。
type Section struct {
	Heading string     `json:"heading"`
	Points  []KeyPoint `json:"points"`
}

// ImageRef 保留以兼容输出结构；当前不解析图片，恒为空数组。
type ImageRef struct {
	URL     string `json:"url"`
	Caption string `json:"caption,omitempty"`
	Reason  string `json:"reason,omitempty"`
	Kind    string `json:"kind"`
}

// Transcript 是视频/音频转录结果（当前未实现）。
type Transcript struct {
	Text     string          `json:"text"`
	Segments []TranscriptSeg `json:"segments"`
	Language string          `json:"language,omitempty"`
}

// TranscriptSeg 是转录片段。
type TranscriptSeg struct {
	Start float64 `json:"start"`
	End   float64 `json:"end"`
	Text  string  `json:"text"`
}

// Provenance 记录本次总结的来源与处理信息。
type Provenance struct {
	InputKind     string    `json:"inputKind"`
	Provider      string    `json:"provider"`
	Model         string    `json:"model,omitempty"`
	ProcessedAt   time.Time `json:"processedAt"`
	HadOCR        bool      `json:"hadOCR"`
	HadTranscript bool      `json:"hadTranscript"`
}

// UsageSummary 是本次总结的 token 用量与费用估算。
type UsageSummary struct {
	Calls            int      `json:"calls"`
	PromptTokens     int      `json:"promptTokens"`
	CompletionTokens int      `json:"completionTokens"`
	CacheHitTokens   int      `json:"cacheHitTokens"`
	CacheMissTokens  int      `json:"cacheMissTokens"`
	TotalTokens      int      `json:"totalTokens"`
	CostCNY          *float64 `json:"costCNY,omitempty"`
	PricingNote      *string  `json:"pricingNote,omitempty"`
}

// Summary 是总结结果。
type Summary struct {
	Title      *string       `json:"title,omitempty"`
	Abstract   string        `json:"abstract"`
	KeyPoints  []KeyPoint    `json:"keyPoints"`
	Sections   []Section     `json:"sections"`
	Images     []ImageRef    `json:"images"`
	Transcript *Transcript   `json:"transcript,omitempty"`
	Provenance Provenance    `json:"provenance"`
	Usage      *UsageSummary `json:"usage,omitempty"`
}
