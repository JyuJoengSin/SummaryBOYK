// Package markdown 把 Summary 渲染为 Markdown。
package markdown

import (
	"fmt"
	"strings"

	"summaryboyk/internal/summary"
)

// Options 控制 Markdown 输出。
type Options struct {
	// SourceURL 是原文链接（可选），写入文末来源行。
	SourceURL string
	// IncludeFooter 为 true 时在文末追加来源、模型与消耗信息。
	IncludeFooter bool
}

// Render 返回标准 Markdown：
//
//	# 标题
//
//	概述
//
//	- 要点
//
//	## 小节
//
//	- 要点
func Render(s summary.Summary, opts Options) string {
	var b strings.Builder

	title := ""
	if s.Title != nil {
		title = strings.TrimSpace(*s.Title)
	}
	if title != "" {
		b.WriteString("# " + title + "\n\n")
	}
	abstract := strings.TrimSpace(s.Abstract)
	if abstract != "" {
		b.WriteString(abstract + "\n")
	}
	if len(s.KeyPoints) > 0 {
		b.WriteString("\n")
		writePoints(&b, s.KeyPoints)
	}
	for _, section := range s.Sections {
		heading := strings.TrimSpace(section.Heading)
		if heading != "" {
			b.WriteString("\n## " + heading + "\n\n")
		} else {
			b.WriteString("\n")
		}
		writePoints(&b, section.Points)
	}

	if opts.IncludeFooter {
		if footer := renderFooter(s, opts.SourceURL); footer != "" {
			b.WriteString("\n---\n\n" + footer + "\n")
		}
	}

	out := b.String()
	// 压缩多余空行（保留单个空行）。
	for strings.Contains(out, "\n\n\n") {
		out = strings.ReplaceAll(out, "\n\n\n", "\n\n")
	}
	return strings.TrimRight(out, "\n") + "\n"
}

func writePoints(b *strings.Builder, points []summary.KeyPoint) {
	for _, point := range points {
		text := strings.TrimSpace(point.Text)
		if text == "" {
			continue
		}
		if point.Timestamp != nil {
			b.WriteString(fmt.Sprintf("- [%s] %s\n", formatTimestamp(*point.Timestamp), text))
			continue
		}
		b.WriteString("- " + text + "\n")
	}
}

func formatTimestamp(seconds float64) string {
	total := int(seconds)
	if total < 0 {
		total = 0
	}
	h := total / 3600
	m := (total % 3600) / 60
	s := total % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%02d:%02d", m, s)
}

func renderFooter(s summary.Summary, sourceURL string) string {
	var lines []string
	if sourceURL != "" {
		lines = append(lines, "来源："+sourceURL)
	}
	model := strings.TrimSpace(s.Provenance.Model)
	provider := strings.TrimSpace(s.Provenance.Provider)
	if provider != "" || model != "" {
		parts := make([]string, 0, 2)
		if provider != "" {
			parts = append(parts, provider)
		}
		if model != "" {
			parts = append(parts, model)
		}
		lines = append(lines, "模型："+strings.Join(parts, " · "))
	}
	if s.Usage != nil {
		var parts []string
		if s.Usage.TotalTokens > 0 {
			parts = append(parts, fmt.Sprintf("%d tokens", s.Usage.TotalTokens))
		}
		if s.Usage.CostCNY != nil {
			parts = append(parts, "≈ ¥"+formatCost(*s.Usage.CostCNY))
		}
		if s.Usage.PricingNote != nil && *s.Usage.PricingNote != "" {
			parts = append(parts, *s.Usage.PricingNote)
		}
		if s.Usage.Calls > 1 {
			parts = append(parts, fmt.Sprintf("%d 次调用", s.Usage.Calls))
		}
		if len(parts) > 0 {
			lines = append(lines, "消耗："+strings.Join(parts, " · "))
		}
	}
	return strings.Join(lines, "  \n")
}

func formatCost(cny float64) string {
	if cny >= 0.01 {
		return fmt.Sprintf("%.4f", cny)
	}
	s := fmt.Sprintf("%.6f", cny)
	s = strings.TrimRight(s, "0")
	s = strings.TrimRight(s, ".")
	return s
}
