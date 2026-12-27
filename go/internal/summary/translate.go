package summary

import (
	"encoding/json"
	"fmt"
	"strings"
)

// isChineseTarget 判断目标语言是否是中文。
func isChineseTarget(language string) bool {
	l := strings.ToLower(strings.TrimSpace(language))
	return l == "zh" || strings.HasPrefix(l, "zh-") || strings.HasPrefix(l, "zh_") || l == "chinese" || l == "中文"
}

// TranslateSystem 构造把摘要翻译成目标语言的提示词。
func TranslateSystem(target string) string {
	return fmt.Sprintf(`你是专业翻译。你会收到一份摘要 JSON（title / abstract / keyPoints / sections）。请把它完整翻译成 %s。

硬性规则：
- 只翻译给定内容，不得增删信息，不得补充解释，不得加入“译文：”之类的字样；
- 专有名词、人名、机构名、产品/技术名、数字与日期保持准确，必要时保留原文并用括号给出译名；
- keyPoints 与 sections 的条数、顺序与原文严格一致；
- 直接陈述内容，不要出现“作者/本文/文章……”这类转述；
- 输出必须是 JSON 对象，结构完全不变：
{
  "title": "...",
  "abstract": "...",
  "keyPoints": ["..."],
  "sections": [{"heading": "...", "points": ["..."]}]
}
只输出 JSON，不要其他文字。`, target)
}

// TranslateUser 构造翻译请求的用户消息。
func TranslateUser(summaryJSON string) string {
	return "需要翻译的摘要 JSON：\n" + summaryJSON
}

// summaryToJSON 把 Parsed 序列化为模型可继续处理的 JSON。
func summaryToJSON(p Parsed) string {
	title := ""
	if p.Title != nil {
		title = *p.Title
	}
	payload := map[string]any{
		"title":     title,
		"abstract":  p.Abstract,
		"keyPoints": p.KeyPoints,
		"sections":  p.Sections,
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return ""
	}
	return string(data)
}
