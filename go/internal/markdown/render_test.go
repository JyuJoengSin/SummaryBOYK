package markdown

import (
	"strings"
	"testing"

	"summaryboyk/internal/summary"
)

func TestRenderFullSummary(t *testing.T) {
	title := "文章标题"
	cost := 0.00990608
	note := "deepseek-flash（空闲时段）"
	ts := 75.0
	s := summary.Summary{
		Title:    &title,
		Abstract: "这是一段概述。",
		KeyPoints: []summary.KeyPoint{
			{Text: "第一条要点"},
			{Text: "带时间戳的要点", Timestamp: &ts},
		},
		Sections: []summary.Section{
			{Heading: "小节一", Points: []summary.KeyPoint{{Text: "小节要点"}}},
		},
		Provenance: summary.Provenance{Provider: "deepseek", Model: "deepseek-flash"},
		Usage: &summary.UsageSummary{
			Calls: 2, TotalTokens: 8958, CostCNY: &cost, PricingNote: &note,
		},
	}
	got := Render(s, Options{SourceURL: "https://example.com/a", IncludeFooter: true})

	for _, want := range []string{
		"# 文章标题",
		"这是一段概述。",
		"- 第一条要点",
		"- [01:15] 带时间戳的要点",
		"## 小节一",
		"- 小节要点",
		"来源：https://example.com/a",
		"模型：deepseek · deepseek-flash",
		"8958 tokens",
		"≈ ¥0.009906",
		"deepseek-flash（空闲时段）",
		"2 次调用",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "\n\n\n") {
		t.Errorf("unexpected triple newline:\n%s", got)
	}
}

func TestRenderNoFooterNoTitle(t *testing.T) {
	s := summary.Summary{Abstract: "只有概述。", KeyPoints: []summary.KeyPoint{}}
	got := Render(s, Options{})
	if strings.HasPrefix(got, "# ") {
		t.Fatalf("should not render title heading: %q", got)
	}
	if strings.Contains(got, "---") || strings.Contains(got, "来源：") {
		t.Fatalf("footer should be omitted: %q", got)
	}
	if got != "只有概述。\n" {
		t.Fatalf("unexpected output: %q", got)
	}
}

func TestFormatCost(t *testing.T) {
	if got := formatCost(0.00990608); got != "0.009906" {
		t.Fatalf("formatCost small = %q", got)
	}
	if got := formatCost(0.5); got != "0.5000" {
		t.Fatalf("formatCost large = %q", got)
	}
}

func TestFormatTimestamp(t *testing.T) {
	cases := map[float64]string{0: "00:00", 75: "01:15", 3661: "1:01:01"}
	for in, want := range cases {
		if got := formatTimestamp(in); got != want {
			t.Errorf("formatTimestamp(%v) = %q, want %q", in, got, want)
		}
	}
}
