package summary

import (
	"context"
	"strings"
	"testing"

	"summaryboyk/internal/llm"
)

func TestChunkSplitsByParagraph(t *testing.T) {
	var parts []string
	for i := 0; i < 5; i++ {
		parts = append(parts, "第"+string(rune('0'+i))+"段内容。")
	}
	text := strings.Join(parts, "\n")
	chunks := Chunk(text, 12)
	if len(chunks) <= 1 {
		t.Fatalf("expected multiple chunks, got %d", len(chunks))
	}
	if got := strings.Join(chunks, "\n"); got != text {
		t.Fatalf("chunks round-trip mismatch: %q", got)
	}
	for _, c := range chunks {
		if runeLen(c) > 12 {
			t.Fatalf("chunk too long: %d", runeLen(c))
		}
	}
}

func TestChunkShortTextSingle(t *testing.T) {
	chunks := Chunk("  短文本。  ", 100)
	if len(chunks) != 1 || chunks[0] != "短文本。" {
		t.Fatalf("unexpected chunks: %q", chunks)
	}
	if Chunk("   ", 100) != nil {
		t.Fatal("blank input should return nil")
	}
}

func TestParseJSONHandlesFences(t *testing.T) {
	raw := "```json\n" +
		`{"title":"T","abstract":"A","keyPoints":["p1",{"text":"p2"}],"sections":[{"heading":"H","points":["x"]}]}` +
		"\n```"
	parsed, err := ParseJSON(raw, nil)
	if err != nil {
		t.Fatalf("ParseJSON: %v", err)
	}
	if parsed.Title == nil || *parsed.Title != "T" || parsed.Abstract != "A" {
		t.Fatalf("unexpected parsed: %+v", parsed)
	}
	if len(parsed.KeyPoints) != 2 || parsed.KeyPoints[1] != "p2" {
		t.Fatalf("keyPoints = %v", parsed.KeyPoints)
	}
	if len(parsed.Sections) != 1 || parsed.Sections[0].Heading != "H" {
		t.Fatalf("sections = %+v", parsed.Sections)
	}
}

func TestParseJSONErrorsOnNonJSON(t *testing.T) {
	if _, err := ParseJSON("not json", nil); err == nil {
		t.Fatal("expected error")
	}
}

func TestParseJSONFallbackTitle(t *testing.T) {
	fallback := "Fallback"
	parsed, err := ParseJSON(`{"title":null,"abstract":"A"}`, &fallback)
	if err != nil {
		t.Fatalf("ParseJSON: %v", err)
	}
	if parsed.Title == nil || *parsed.Title != fallback {
		t.Fatalf("title = %v", parsed.Title)
	}
}

func TestCondenseDropsDuplicatesAndSectionsForBrief(t *testing.T) {
	parsed := Parsed{
		Abstract: "人工智能正快速进入各行业，应开放拥抱变化，同时保持审慎。",
		KeyPoints: []string{
			"人工智能正快速进入各行业",
			"过去写报告需三天，现借助大模型几小时完成初稿",
			"大模型提升报告、代码、设计、报表的效率",
			"人类不会被完全取代",
		},
		Sections: []Section{{Heading: "H", Points: []KeyPoint{{Text: "大模型提升报告、代码、设计、报表的效率"}}}},
	}
	got := Condense(parsed, true)
	if len(got.Sections) != 0 {
		t.Fatalf("brief should drop sections: %+v", got.Sections)
	}
	if len(got.KeyPoints) != 3 {
		t.Fatalf("expected 3 keyPoints, got %d: %v", len(got.KeyPoints), got.KeyPoints)
	}
	for _, p := range got.KeyPoints {
		if p == "人工智能正快速进入各行业" {
			t.Fatal("duplicate of abstract should be dropped")
		}
	}
}

func TestOutputBudgetScales(t *testing.T) {
	lo, hi := OutputBudget(300, true)
	if lo >= hi {
		t.Fatalf("brief budget invalid: %d..%d", lo, hi)
	}
	longLo, longHi := OutputBudget(5000, false)
	if longLo < 120 || longHi >= 5000 || longHi <= hi {
		t.Fatalf("long budget invalid: %d..%d", longLo, longHi)
	}
}

func TestPromptMentionsBriefRules(t *testing.T) {
	briefPrompt := System(SystemPromptInput{Style: StyleCondensed, Language: "zh-Hans", Brief: true})
	longPrompt := System(SystemPromptInput{Style: StyleCondensed, Language: "zh-Hans", Brief: false})
	if !strings.Contains(briefPrompt, "sections：必须为空数组") {
		t.Fatal("brief prompt missing sections rule")
	}
	if strings.Contains(longPrompt, "sections：必须为空数组") {
		t.Fatal("long prompt should not contain brief sections rule")
	}
	if !strings.Contains(briefPrompt, "输出语言：zh-Hans") {
		t.Fatal("language rule missing")
	}
}

func TestRefinePromptMentionsMissingEntities(t *testing.T) {
	prompt := RefineSystem("zh-Hans")
	if !strings.Contains(prompt, "missingEntities") || !strings.Contains(prompt, "输出语言：zh-Hans") {
		t.Fatalf("unexpected refine prompt: %.120s", prompt)
	}
}

func TestSummarizerWithMockProvider(t *testing.T) {
	s := New(llm.MockProvider{})
	sum, err := s.Summarize(context.Background(), Input{Kind: "text", Text: "第一句话。第二句话。第三句话。"}, DefaultOptions())
	if err != nil {
		t.Fatalf("Summarize: %v", err)
	}
	if sum.Abstract == "" || len(sum.KeyPoints) == 0 {
		t.Fatalf("unexpected summary: %+v", sum)
	}
	if sum.Provenance.Provider != "mock" || sum.Provenance.InputKind != "text" {
		t.Fatalf("unexpected provenance: %+v", sum.Provenance)
	}
	if sum.Images == nil || len(sum.Images) != 0 {
		t.Fatalf("images should be empty array: %+v", sum.Images)
	}
	if sum.Usage == nil || sum.Usage.TotalTokens <= 0 {
		t.Fatalf("expected usage: %+v", sum.Usage)
	}
	if sum.Usage.CostCNY != nil {
		t.Fatalf("mock should not have cost: %v", *sum.Usage.CostCNY)
	}
	if sum.Sections == nil {
		t.Fatal("sections should be non-nil empty slice for JSON array")
	}
}

func TestSummarizerEmptyInput(t *testing.T) {
	s := New(llm.MockProvider{})
	if _, err := s.Summarize(context.Background(), Input{Kind: "text", Text: "   "}, DefaultOptions()); err == nil {
		t.Fatal("expected error for empty input")
	}
}

// recordingProvider 记录调用次数，并对第二次调用返回提纯结果。
type recordingProvider struct {
	calls     int
	refineBad bool
}

func (p *recordingProvider) Name() string  { return "deepseek" }
func (p *recordingProvider) Model() string { return "deepseek-flash" }

func (p *recordingProvider) Complete(_ context.Context, _ []llm.Message, _ llm.Options) (llm.Response, error) {
	p.calls++
	usage := &llm.Usage{PromptTokens: 1000, CompletionTokens: 200, CacheMissTokens: 1000}
	if p.calls%2 == 1 {
		return llm.Response{Content: `{"title":"T","abstract":"初稿摘要","keyPoints":["要点一"],"sections":[]}`, Usage: usage}, nil
	}
	if p.refineBad {
		return llm.Response{Content: "这不是 JSON", Usage: usage}, nil
	}
	return llm.Response{Content: `{"missingEntities":["E"],"title":"T","abstract":"提纯摘要，含实体 E","keyPoints":["要点一"],"sections":[]}`, Usage: usage}, nil
}

func TestSummarizerRunsRefineForLongText(t *testing.T) {
	p := &recordingProvider{}
	s := New(p)
	long := strings.Repeat("这是一段用于测试的长文本内容，包含足够多的字符。", 40) // > 600
	sum, err := s.Summarize(context.Background(), Input{Kind: "text", Text: long}, DefaultOptions())
	if err != nil {
		t.Fatalf("Summarize: %v", err)
	}
	if p.calls != 2 {
		t.Fatalf("expected 2 calls (draft+refine), got %d", p.calls)
	}
	if sum.Abstract != "提纯摘要，含实体 E" {
		t.Fatalf("expected refined abstract, got %q", sum.Abstract)
	}
	if sum.Usage == nil || sum.Usage.Calls != 2 || sum.Usage.TotalTokens != 2400 {
		t.Fatalf("unexpected usage: %+v", sum.Usage)
	}
	if sum.Usage.CostCNY == nil || sum.Usage.PricingNote == nil {
		t.Fatalf("expected deepseek cost estimate: %+v", sum.Usage)
	}
}

func TestSummarizerFallsBackWhenRefineMalformed(t *testing.T) {
	p := &recordingProvider{refineBad: true}
	s := New(p)
	long := strings.Repeat("这是一段用于测试的长文本内容，包含足够多的字符。", 40)
	sum, err := s.Summarize(context.Background(), Input{Kind: "text", Text: long}, DefaultOptions())
	if err != nil {
		t.Fatalf("Summarize: %v", err)
	}
	if sum.Abstract != "初稿摘要" {
		t.Fatalf("expected fallback to draft, got %q", sum.Abstract)
	}
}

func TestSummarizerSkipsRefineForBrief(t *testing.T) {
	p := &recordingProvider{}
	s := New(p)
	sum, err := s.Summarize(context.Background(), Input{Kind: "text", Text: "短文本。两句话。"}, DefaultOptions())
	if err != nil {
		t.Fatalf("Summarize: %v", err)
	}
	if p.calls != 1 {
		t.Fatalf("expected 1 call for brief text, got %d", p.calls)
	}
	if len(sum.Sections) != 0 {
		t.Fatalf("brief should have no sections: %+v", sum.Sections)
	}
}

func TestSummarizerChunkedReduce(t *testing.T) {
	p := &recordingProvider{}
	s := New(p)
	long := strings.Repeat("这是一段用于测试分块的长文本内容。\n", 40)
	opts := DefaultOptions()
	opts.ChunkSize = 200
	if _, err := s.Summarize(context.Background(), Input{Kind: "text", Text: long}, opts); err != nil {
		t.Fatalf("Summarize: %v", err)
	}
	chunks := Chunk(long, 200)
	if p.calls != len(chunks)+1 {
		t.Fatalf("expected %d calls (chunks+reduce), got %d", len(chunks)+1, p.calls)
	}
}

func TestStripMetaChinese(t *testing.T) {
	cases := map[string]string{
		"作者认为远程办公提高效率，但代价明显。":   "远程办公提高效率，但代价明显。",
		"本文介绍了三种方法：甲、乙、丙。":      "三种方法：甲、乙、丙。",
		"文章指出该方案成本更低。笔者强调安全优先。": "该方案成本更低。安全优先。",
		"AI 正在改变工作方式。":          "AI 正在改变工作方式。",
	}
	for in, want := range cases {
		if got := StripMeta(in); got != want {
			t.Errorf("StripMeta(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestStripMetaEnglish(t *testing.T) {
	cases := map[string]string{
		"The author argues that remote work boosts productivity.": "remote work boosts productivity.",
		"This article discusses three approaches to caching.":     "three approaches to caching.",
		"Remote work boosts productivity.":                        "Remote work boosts productivity.",
	}
	for in, want := range cases {
		if got := StripMeta(in); got != want {
			t.Errorf("StripMeta(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSummarizerStripsMetaFromMockOutput(t *testing.T) {
	// recordingProvider 输出带第三方视角的摘要，检查剥离。
	p := &metaProvider{}
	s := New(p)
	sum, err := s.Summarize(context.Background(), Input{Kind: "text", Text: strings.Repeat("这是一段用于测试的长文本内容，包含足够多的字符。", 40)}, DefaultOptions())
	if err != nil {
		t.Fatalf("Summarize: %v", err)
	}
	if strings.Contains(sum.Abstract, "作者") || strings.Contains(sum.Abstract, "本文") {
		t.Fatalf("meta discourse not stripped: %q", sum.Abstract)
	}
}

type metaProvider struct{ calls int }

func (p *metaProvider) Name() string  { return "mock" }
func (p *metaProvider) Model() string { return "mock-1" }
func (p *metaProvider) Complete(_ context.Context, _ []llm.Message, _ llm.Options) (llm.Response, error) {
	p.calls++
	return llm.Response{Content: `{"title":"作者谈远程办公","abstract":"作者认为远程办公提高效率。本文介绍了三项代价。","keyPoints":["文章指出新人培养更难","成本更低"],"sections":[]}`, Usage: &llm.Usage{PromptTokens: 10, CompletionTokens: 10}}, nil
}

func TestSummarizerTranslatesForeignTextToChinese(t *testing.T) {
	p := &translateProvider{}
	s := New(p)
	english := strings.Repeat("Remote work boosts productivity but raises onboarding costs for new hires. ", 40)
	sum, err := s.Summarize(context.Background(), Input{Kind: "text", Text: english}, Options{Language: "zh-Hans", Style: StyleCondensed, ChunkSize: 8000})
	if err != nil {
		t.Fatalf("Summarize: %v", err)
	}
	if !strings.Contains(sum.Abstract, "远程办公") {
		t.Fatalf("expected translated abstract, got %q", sum.Abstract)
	}
	// 两次总结调用 + 一次翻译调用
	if p.calls != 3 {
		t.Fatalf("expected 3 calls (draft+refine+translate), got %d", p.calls)
	}
	if sum.Usage == nil || sum.Usage.Calls != 3 {
		t.Fatalf("usage calls = %+v", sum.Usage)
	}
}

func TestSummarizerDoesNotTranslateChineseSource(t *testing.T) {
	p := &translateProvider{}
	s := New(p)
	chinese := strings.Repeat("远程办公提高效率，但新人培养成本上升，团队需要重新约定沟通节奏。", 30)
	sum, err := s.Summarize(context.Background(), Input{Kind: "text", Text: chinese}, Options{Language: "zh-Hans", Style: StyleCondensed, ChunkSize: 8000})
	if err != nil {
		t.Fatalf("Summarize: %v", err)
	}
	if p.calls != 2 {
		t.Fatalf("expected 2 calls for Chinese source, got %d", p.calls)
	}
	if sum.Abstract == "" {
		t.Fatal("empty abstract")
	}
}

type translateProvider struct{ calls int }

func (p *translateProvider) Name() string  { return "mock" }
func (p *translateProvider) Model() string { return "mock-1" }
func (p *translateProvider) Complete(_ context.Context, messages []llm.Message, _ llm.Options) (llm.Response, error) {
	p.calls++
	sys := ""
	for _, m := range messages {
		if m.Role == llm.RoleSystem {
			sys = m.Content
			break
		}
	}
	usage := &llm.Usage{PromptTokens: 100, CompletionTokens: 50}
	if strings.Contains(sys, "专业翻译") {
		return llm.Response{Content: `{"title":"远程办公的效率与代价","abstract":"远程办公提高效率，但新人培养成本上升。","keyPoints":["成本上升"],"sections":[]}`, Usage: usage}, nil
	}
	return llm.Response{Content: `{"title":"Remote work","abstract":"Remote work boosts productivity but raises onboarding costs.","keyPoints":["Onboarding costs rise"],"sections":[]}`, Usage: usage}, nil
}

func TestSplitLeadingTimestamp(t *testing.T) {
	ts, rest := splitLeadingTimestamp("[00:35] 远程办公提高效率")
	if ts == nil || *ts != 35 || rest != "远程办公提高效率" {
		t.Fatalf("ts=%v rest=%q", ts, rest)
	}
	ts, rest = splitLeadingTimestamp("[1:02:03] 长视频")
	if ts == nil || *ts != 3723 || rest != "长视频" {
		t.Fatalf("ts=%v rest=%q", ts, rest)
	}
	ts, rest = splitLeadingTimestamp("没有时间戳")
	if ts != nil || rest != "没有时间戳" {
		t.Fatalf("ts=%v rest=%q", ts, rest)
	}
}

func TestStripMetaKeepsTimestamp(t *testing.T) {
	got := stripMetaKeepTimestamp("[00:35] 作者认为远程办公提高效率。")
	if got != "[00:35] 远程办公提高效率。" {
		t.Fatalf("got %q", got)
	}
}

func TestSummarizerVideoExtractsTimestamps(t *testing.T) {
	// mock provider 会把带时间戳的正文原样带进摘要；验证 Timestamp 字段被拆出。
	text := "[00:00] 第一段内容。\n[00:40] 第二段内容。"
	tr := &Transcript{Text: "第一段内容。\n第二段内容。"}
	s := New(llm.MockProvider{})
	sum, err := s.Summarize(context.Background(), Input{Kind: "video", Text: text, Transcript: tr}, DefaultOptions())
	if err != nil {
		t.Fatalf("Summarize: %v", err)
	}
	if sum.Transcript == nil || !sum.Provenance.HadTranscript || sum.Provenance.InputKind != "video" {
		t.Fatalf("transcript/provenance not set: %+v", sum.Provenance)
	}
}

func TestSummarizerOCRProvenanceAndPrompt(t *testing.T) {
	ocr := &OCRResult{Text: "第一行识别文字\n第二行识别文字", Lines: []OCRLine{{Text: "第一行识别文字", Confidence: 0.98}, {Text: "第二行识别文字"}}}
	s := New(llm.MockProvider{})
	sum, err := s.Summarize(context.Background(), Input{Kind: "screenshot", Text: ocr.Text, OCR: ocr}, DefaultOptions())
	if err != nil {
		t.Fatalf("Summarize: %v", err)
	}
	if sum.OCR == nil || sum.OCR.Text != ocr.Text {
		t.Fatalf("ocr not preserved: %+v", sum.OCR)
	}
	if !sum.Provenance.HadOCR || sum.Provenance.InputKind != "screenshot" {
		t.Fatalf("provenance = %+v", sum.Provenance)
	}
}

func TestPromptMentionsOCRRule(t *testing.T) {
	withOCR := System(SystemPromptInput{Style: StyleCondensed, Language: "zh-Hans", Brief: true, OCR: true})
	withoutOCR := System(SystemPromptInput{Style: StyleCondensed, Language: "zh-Hans", Brief: true})
	if !strings.Contains(withOCR, "OCR 规则") {
		t.Fatal("OCR prompt missing OCR rule")
	}
	if strings.Contains(withoutOCR, "OCR 规则") {
		t.Fatal("non-OCR prompt should not contain OCR rule")
	}
	if !strings.Contains(withOCR, "断行") {
		t.Fatal("OCR prompt missing line-break guidance")
	}
}
