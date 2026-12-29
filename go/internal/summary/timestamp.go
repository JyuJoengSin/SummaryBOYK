package summary

import (
	"regexp"
	"strconv"
	"strings"
)

// leadingTimestampRe 匹配要点开头的时间戳：[mm:ss] 或 [h:mm:ss]。
var leadingTimestampRe = regexp.MustCompile(`^\s*\[(?:(\d{1,3}):)?(\d{1,2}):(\d{2})\]\s*`)

// splitLeadingTimestamp 把 "[00:35] 文本" 拆成秒数与剩余文本。
// 没有时间戳前缀时返回 (nil, 原文)。
func splitLeadingTimestamp(text string) (*float64, string) {
	loc := leadingTimestampRe.FindStringSubmatchIndex(text)
	if loc == nil {
		return nil, text
	}
	groups := leadingTimestampRe.FindStringSubmatch(text)
	rest := text[loc[1]:]

	var hours, minutes, seconds int
	if groups[1] != "" {
		hours, _ = strconv.Atoi(groups[1])
		minutes, _ = strconv.Atoi(groups[2])
		seconds, _ = strconv.Atoi(groups[3])
	} else {
		minutes, _ = strconv.Atoi(groups[2])
		seconds, _ = strconv.Atoi(groups[3])
	}
	total := float64(hours*3600 + minutes*60 + seconds)
	return &total, rest
}

// stripMetaKeepTimestamp 保留开头的时间戳，只对剩余文本做元话语剥离。
func stripMetaKeepTimestamp(text string) string {
	ts, rest := splitLeadingTimestamp(text)
	stripped := StripMeta(rest)
	if ts == nil {
		return strings.TrimSpace(stripped)
	}
	prefix := "[" + formatTimestampSeconds(*ts) + "] "
	return strings.TrimSpace(prefix + stripped)
}

// formatTimestampSeconds 把秒数格式化为 mm:ss（>=1 小时为 h:mm:ss），与 Markdown 渲染保持一致。
func formatTimestampSeconds(seconds float64) string {
	total := int(seconds)
	if total < 0 {
		total = 0
	}
	h := total / 3600
	m := (total % 3600) / 60
	s := total % 60
	if h > 0 {
		return strconv.Itoa(h) + ":" + pad2(m) + ":" + pad2(s)
	}
	return pad2(m) + ":" + pad2(s)
}

func pad2(n int) string {
	if n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}

// applyTimestamps 把 Parsed 里以 [mm:ss] 开头的要点拆成 Text + Timestamp。
// Parsed 的 KeyPoints 是纯字符串，这里返回带 Timestamp 的 KeyPoint 列表。
func applyTimestamps(points []string) []KeyPoint {
	out := make([]KeyPoint, 0, len(points))
	for _, raw := range points {
		ts, rest := splitLeadingTimestamp(raw)
		text := strings.TrimSpace(rest)
		if text == "" {
			continue
		}
		out = append(out, KeyPoint{Text: text, Timestamp: ts})
	}
	return out
}

// applySectionTimestamps 对 sections 里的要点做同样拆分（保留各自已有的 Timestamp）。
func applySectionTimestamps(sections []Section) []Section {
	out := make([]Section, 0, len(sections))
	for _, sec := range sections {
		points := make([]KeyPoint, 0, len(sec.Points))
		for _, pt := range sec.Points {
			if pt.Timestamp != nil {
				points = append(points, pt)
				continue
			}
			ts, rest := splitLeadingTimestamp(pt.Text)
			text := strings.TrimSpace(rest)
			if text == "" {
				continue
			}
			points = append(points, KeyPoint{Text: text, Timestamp: ts})
		}
		out = append(out, Section{Heading: sec.Heading, Points: points})
	}
	return out
}
