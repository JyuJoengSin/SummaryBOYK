package summary

import (
	"context"
	"fmt"
	"strings"
	"time"

	"summaryboyk/internal/lang"
	"summaryboyk/internal/llm"
	"summaryboyk/internal/pricing"
)

// Summarizer 编排总结管线：归一化文本 → 分块 → LLM（Chain-of-Density 两轮）→ 结构化 Summary。
type Summarizer struct {
	provider llm.Provider
	now      func() time.Time
}

// New 构造 Summarizer。
func New(provider llm.Provider) *Summarizer {
	return &Summarizer{provider: provider, now: time.Now}
}

// Input 是归一化后的待总结内容。
type Input struct {
	// Kind 是输入类型：text / html / screenshot / video。
	Kind string
	// Text 是待总结正文。
	Text string
	// Title 是可选的已知标题（例如 HTML <title>）。
	Title *string
	// Transcript 是视频/音频转录结果；非空时原样写入输出并标记 hadTranscript。
	Transcript *Transcript
	// OCR 是图片 OCR 结果；非空时原样写入输出并标记 hadOCR。
	OCR *OCRResult
}

// Summarize 执行总结。流程参考 Chain-of-Density（arXiv:2309.04269）：
// 初稿 → 找遗漏实体 → 等长提纯（仅单块长文）。
func (s *Summarizer) Summarize(ctx context.Context, in Input, opts Options) (Summary, error) {
	text := strings.TrimSpace(in.Text)
	if text == "" {
		return Summary{}, fmt.Errorf("input is empty")
	}
	if opts.Style == "" {
		opts.Style = StyleCondensed
	}
	if opts.ChunkSize <= 0 {
		opts.ChunkSize = 8000
	}

	chunks := Chunk(text, opts.ChunkSize)
	sourceLen := runeLen(text)
	brief := sourceLen <= BriefCharacterLimit

	// 外文→中文流程：先在原文语言下总结（保住实体与术语），再单独翻译成中文。
	sourceLang := lang.Detect(text)
	needTranslate := isChineseTarget(opts.Language) && sourceLang != lang.Chinese
	summaryLanguage := opts.Language
	if needTranslate {
		summaryLanguage = ""
	}
	systemPrompt := System(SystemPromptInput{
		Style:        opts.Style,
		Language:     summaryLanguage,
		Brief:        brief,
		SourceLength: sourceLen,
		Timestamps:   in.Kind == "video" && opts.IncludeTimestamps,
		OCR:          in.OCR != nil,
	})

	var usage llm.Usage
	calls := 0
	complete := func(messages []llm.Message) (string, error) {
		resp, err := s.provider.Complete(ctx, messages, llm.Options{
			Temperature: 0.3,
			JSONMode:    true,
			Thinking:    false,
		})
		if err != nil {
			return "", err
		}
		calls++
		if resp.Usage != nil {
			usage = usage.Add(*resp.Usage)
		}
		return resp.Content, nil
	}

	var rawFinal string
	if len(chunks) == 1 {
		draft, err := complete([]llm.Message{
			{Role: llm.RoleSystem, Content: systemPrompt},
			{Role: llm.RoleUser, Content: User(chunks[0], in.Title)},
		})
		if err != nil {
			return Summary{}, err
		}
		if brief {
			rawFinal = draft
		} else {
			// 长文出初稿后再做一次等长提纯：补遗漏实体、删空话；提纯结果解析失败则回退初稿。
			refined, err := complete([]llm.Message{
				{Role: llm.RoleSystem, Content: RefineSystem(summaryLanguage)},
				{Role: llm.RoleUser, Content: RefineUser(chunks[0], draft)},
			})
			if err == nil && parseable(refined) {
				rawFinal = refined
			} else {
				rawFinal = draft
			}
		}
	} else {
		partials := make([]string, 0, len(chunks))
		for _, chunk := range chunks {
			partial, err := complete([]llm.Message{
				{Role: llm.RoleSystem, Content: systemPrompt},
				{Role: llm.RoleUser, Content: chunk},
			})
			if err != nil {
				return Summary{}, err
			}
			partials = append(partials, partial)
		}
		merged, err := complete(ReduceMessages(partials, summaryLanguage, sourceLen))
		if err != nil {
			return Summary{}, err
		}
		rawFinal = merged
	}

	parsed, err := ParseJSON(rawFinal, in.Title)
	if err != nil {
		return Summary{}, err
	}
	parsed = Condense(stripMetaParsed(parsed), brief)

	if needTranslate {
		if translated, ok := s.translate(ctx, complete, parsed, opts.Language); ok {
			parsed = translated
		}
	}
	condensed := parsed

	// 视频要点开头的 [mm:ss] 拆成 KeyPoint.Timestamp，正文不保留前缀。
	keyPoints := make([]KeyPoint, 0, len(condensed.KeyPoints))
	for _, p := range condensed.KeyPoints {
		ts, rest := splitLeadingTimestamp(p)
		text := strings.TrimSpace(rest)
		if text == "" {
			continue
		}
		keyPoints = append(keyPoints, KeyPoint{Text: text, Timestamp: ts})
	}
	sections := condensed.Sections
	if sections == nil {
		sections = []Section{}
	}
	if in.Kind == "video" && opts.IncludeTimestamps {
		sections = applySectionTimestamps(sections)
	}
	title := condensed.Title
	if title == nil {
		title = in.Title
	}

	out := Summary{
		Title:      title,
		Abstract:   condensed.Abstract,
		KeyPoints:  keyPoints,
		Sections:   sections,
		Images:     []ImageRef{},
		Transcript: in.Transcript,
		OCR:        in.OCR,
		Provenance: Provenance{
			InputKind:     in.Kind,
			Provider:      s.provider.Name(),
			Model:         s.provider.Model(),
			ProcessedAt:   s.now().UTC(),
			HadOCR:        in.OCR != nil,
			HadTranscript: in.Transcript != nil,
		},
		Usage: s.usageSummary(usage, calls),
	}
	return out, nil
}

func (s *Summarizer) usageSummary(usage llm.Usage, calls int) *UsageSummary {
	total := usage.Total()
	if calls == 0 && total == 0 {
		return nil
	}
	out := &UsageSummary{
		Calls:            calls,
		PromptTokens:     usage.PromptTokens,
		CompletionTokens: usage.CompletionTokens,
		CacheHitTokens:   usage.CacheHitTokens,
		CacheMissTokens:  usage.CacheMissTokens,
		TotalTokens:      total,
	}
	if s.provider.Name() == "deepseek" && total > 0 {
		est := pricing.EstimateCost(
			usage.CacheHitTokens, usage.CacheMissTokens, usage.CompletionTokens,
			s.provider.Model(), s.now(),
		)
		cost := est.CostCNY
		period := "空闲时段"
		if est.Peak {
			period = "高峰时段"
		}
		note := fmt.Sprintf("%s（%s）", est.Model, period)
		out.CostCNY = &cost
		out.PricingNote = &note
	}
	return out
}

func parseable(raw string) bool {
	_, err := ParseJSON(raw, nil)
	return err == nil
}

// translate 把摘要翻译成目标语言；解析失败或出错时返回 ok=false，调用方保留原语言结果。
func (s *Summarizer) translate(
	ctx context.Context,
	complete func([]llm.Message) (string, error),
	parsed Parsed,
	target string,
) (Parsed, bool) {
	input := summaryToJSON(parsed)
	if input == "" {
		return Parsed{}, false
	}
	raw, err := complete([]llm.Message{
		{Role: llm.RoleSystem, Content: TranslateSystem(target)},
		{Role: llm.RoleUser, Content: TranslateUser(input)},
	})
	if err != nil {
		return Parsed{}, false
	}
	translated, err := ParseJSON(raw, parsed.Title)
	if err != nil {
		return Parsed{}, false
	}
	return stripMetaParsed(translated), true
}
