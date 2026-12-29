package summary

import (
	"regexp"
	"strings"
	"unicode"
)

// 元话语（meta-discourse）前缀：摘要里出现“作者认为……”“本文介绍了……”这类第三方视角的转述，
// 会让摘要变成“文章说的是什么”而不是直接陈述内容。这里在提示词约束之外，再做一层机械剥离作兜底。

var zhMetaPrefixes = []*regexp.Regexp{
	regexp.MustCompile(`^(?:原作者|作者|笔者|本文|文章|该文|该文章|文中|本文作者)\s*(?:主要|还|也|进一步|明确|反复|同时|从而|最后|首先|其次|总之|总的来说)?\s*(?:认为|指出|表示|强调|提到|提出|介绍|讨论|探讨|分析|总结|梳理|回顾|描述|发现|主张|呼吁|写道|称|说|讲述|阐述|论证|解释|提醒|警告|建议)[了]?[：:，,、\s]*`),
}

var enMetaPrefix = regexp.MustCompile(`(?i)^(?:the\s+)?(?:author|authors|writer|this\s+(?:article|paper|post|essay|piece|blog)|the\s+(?:article|paper|post|essay|piece|blog))\s+(?:argues|claims|states|notes|says|writes|discusses|explains|points\s+out|suggests|emphasizes|highlights|reviews|describes|explores|examines|mentions|contends|asserts)\s+(?:that\s+)?`)

// StripMeta 去掉句子开头的元话语前缀，尽量保留原意与标点。
// 例：“作者认为远程办公提高效率。”→“远程办公提高效率。”
func StripMeta(text string) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return text
	}
	var b strings.Builder
	var cur strings.Builder

	flush := func(delim rune) {
		seg := cur.String()
		cur.Reset()
		if seg != "" {
			b.WriteString(stripMetaSegment(seg))
		}
		if delim != 0 {
			b.WriteRune(delim)
		}
	}
	for _, r := range trimmed {
		switch r {
		case '。', '！', '？', '；', '\n':
			flush(r)
		default:
			cur.WriteRune(r)
		}
	}
	flush(0)
	return strings.TrimSpace(b.String())
}

func stripMetaSegment(seg string) string {
	s := strings.TrimLeftFunc(seg, unicode.IsSpace)
	for i := 0; i < 3; i++ {
		changed := false
		for _, re := range zhMetaPrefixes {
			if loc := re.FindStringIndex(s); loc != nil && loc[1] > 0 {
				s = strings.TrimLeftFunc(s[loc[1]:], func(r rune) bool {
					return unicode.IsSpace(r) || unicode.IsPunct(r)
				})
				changed = true
				break
			}
		}
		if !changed {
			if loc := enMetaPrefix.FindStringIndex(s); loc != nil && loc[1] > 0 {
				s = strings.TrimLeftFunc(s[loc[1]:], unicode.IsSpace)
				// 去掉前缀后句首小写化，避免 "Remote work ..." 变奇怪；仅当首字母是大写且第二个字母是小写时。
				runes := []rune(s)
				if len(runes) > 1 && unicode.IsUpper(runes[0]) && unicode.IsLower(runes[1]) {
					runes[0] = unicode.ToLower(runes[0])
					s = string(runes)
				}
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	return s
}

// stripMetaParsed 对摘要各文本字段应用 StripMeta。
func stripMetaParsed(p Parsed) Parsed {
	out := p
	if p.Title != nil {
		t := StripMeta(*p.Title)
		out.Title = &t
	}
	out.Abstract = StripMeta(p.Abstract)
	out.KeyPoints = make([]string, 0, len(p.KeyPoints))
	for _, k := range p.KeyPoints {
		s := stripMetaKeepTimestamp(k)
		if s != "" {
			out.KeyPoints = append(out.KeyPoints, s)
		}
	}
	out.Sections = make([]Section, 0, len(p.Sections))
	for _, sec := range p.Sections {
		s := sec
		s.Heading = StripMeta(sec.Heading)
		s.Points = make([]KeyPoint, 0, len(sec.Points))
		for _, pt := range sec.Points {
			pt.Text = stripMetaKeepTimestamp(pt.Text)
			s.Points = append(s.Points, pt)
		}
		out.Sections = append(out.Sections, s)
	}
	return out
}
