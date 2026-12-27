package summary

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Parsed 是从模型输出解析出的结构化摘要。
type Parsed struct {
	Title     *string
	Abstract  string
	KeyPoints []string
	Sections  []Section
}

// ParseJSON 解析模型返回的 JSON。容忍 ```json 代码围栏与缺失字段。
func ParseJSON(raw string, fallbackTitle *string) (Parsed, error) {
	cleaned := stripCodeFence(raw)
	var dict map[string]any
	if err := json.Unmarshal([]byte(cleaned), &dict); err != nil {
		preview := []rune(cleaned)
		if len(preview) > 200 {
			preview = preview[:200]
		}
		return Parsed{}, fmt.Errorf("model did not return valid JSON: %s", string(preview))
	}

	out := Parsed{}
	if t, ok := dict["title"].(string); ok && t != "" {
		out.Title = &t
	} else {
		out.Title = fallbackTitle
	}
	if a, ok := dict["abstract"].(string); ok {
		out.Abstract = a
	}

	if items, ok := dict["keyPoints"].([]any); ok {
		for _, item := range items {
			switch v := item.(type) {
			case string:
				out.KeyPoints = append(out.KeyPoints, v)
			case map[string]any:
				if s, ok := v["text"].(string); ok {
					out.KeyPoints = append(out.KeyPoints, s)
				}
			}
		}
	}

	if items, ok := dict["sections"].([]any); ok {
		for _, item := range items {
			sec, ok := item.(map[string]any)
			if !ok {
				continue
			}
			heading, _ := sec["heading"].(string)
			var points []KeyPoint
			if rawPoints, ok := sec["points"].([]any); ok {
				for _, p := range rawPoints {
					if s, ok := p.(string); ok {
						points = append(points, KeyPoint{Text: s})
					}
				}
			}
			if heading == "" && len(points) == 0 {
				continue
			}
			out.Sections = append(out.Sections, Section{Heading: heading, Points: points})
		}
	}
	return out, nil
}

func stripCodeFence(raw string) string {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "```") {
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			s = s[i+1:]
		}
		if i := strings.LastIndex(s, "```"); i >= 0 {
			s = s[:i]
		}
		s = strings.TrimSpace(s)
	}
	return s
}

// Condense 对模型输出做机械式去重，防止摘要越总结越长：
//   - 短文本直接丢弃 sections；
//   - keyPoints 中与 abstract 重复（包含关系）的条目丢弃；
//   - keyPoints 内部互相包含的只保留一条；
//   - sections 里的要点同样与 abstract / keyPoints 去重。
func Condense(p Parsed, brief bool) Parsed {
	sections := p.Sections
	if brief {
		sections = nil
	}
	abstractKey := normalizeForDedup(p.Abstract)

	var keptPoints []string
	var keptKeys []string
	for _, point := range p.KeyPoints {
		key := normalizeForDedup(point)
		if key == "" {
			continue
		}
		if abstractKey != "" && (strings.Contains(abstractKey, key) || strings.Contains(key, abstractKey)) {
			continue
		}
		duplicate := false
		for _, k := range keptKeys {
			if strings.Contains(k, key) || strings.Contains(key, k) {
				duplicate = true
				break
			}
		}
		if duplicate {
			continue
		}
		keptKeys = append(keptKeys, key)
		keptPoints = append(keptPoints, point)
	}
	if brief && len(keptPoints) > 3 {
		keptPoints = keptPoints[:3]
	}

	known := append([]string{abstractKey}, keptKeys...)
	var filteredSections []Section
	for _, section := range sections {
		var points []KeyPoint
		for _, point := range section.Points {
			key := normalizeForDedup(point.Text)
			if key == "" {
				continue
			}
			if isKnown(known, key) {
				continue
			}
			points = append(points, point)
		}
		if len(points) == 0 {
			continue
		}
		filteredSections = append(filteredSections, Section{Heading: section.Heading, Points: points})
	}

	return Parsed{
		Title:     p.Title,
		Abstract:  p.Abstract,
		KeyPoints: keptPoints,
		Sections:  filteredSections,
	}
}

func isKnown(known []string, key string) bool {
	for _, k := range known {
		if k != "" && (strings.Contains(k, key) || strings.Contains(key, k)) {
			return true
		}
	}
	return false
}
