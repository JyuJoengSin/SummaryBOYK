package summary

import (
	"strings"
	"unicode"
)

// Chunk 按字符（rune）上限切分长文本，优先在段落/句子边界断开。
func Chunk(text string, maxChars int) []string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return nil
	}
	if maxChars <= 0 || runeLen(trimmed) <= maxChars {
		return []string{trimmed}
	}

	var chunks []string
	var current strings.Builder
	curLen := 0

	flush := func() {
		if curLen > 0 {
			chunks = append(chunks, current.String())
			current.Reset()
			curLen = 0
		}
	}

	for _, paragraph := range strings.Split(trimmed, "\n") {
		paragraph = strings.TrimSpace(paragraph)
		if paragraph == "" {
			continue
		}
		pLen := runeLen(paragraph)
		if pLen > maxChars {
			flush()
			chunks = append(chunks, splitLongParagraph(paragraph, maxChars)...)
			continue
		}
		if curLen > 0 && curLen+pLen+1 > maxChars {
			flush()
		}
		if curLen > 0 {
			current.WriteByte('\n')
			curLen++
		}
		current.WriteString(paragraph)
		curLen += pLen
	}
	flush()
	return chunks
}

func splitLongParagraph(paragraph string, maxChars int) []string {
	var out []string
	var current strings.Builder
	curLen := 0

	flush := func() {
		if curLen > 0 {
			out = append(out, current.String())
			current.Reset()
			curLen = 0
		}
	}

	for _, sentence := range splitByRunes(paragraph, ".。!！?？;；\n") {
		sentence = strings.TrimSpace(sentence)
		if sentence == "" {
			continue
		}
		sLen := runeLen(sentence)
		if sLen > maxChars {
			flush()
			runes := []rune(sentence)
			for start := 0; start < len(runes); start += maxChars {
				end := min(start+maxChars, len(runes))
				out = append(out, string(runes[start:end]))
			}
			continue
		}
		if curLen > 0 && curLen+sLen+1 > maxChars {
			flush()
		}
		current.WriteString(sentence)
		curLen += sLen
	}
	flush()
	return out
}

func splitByRunes(s string, seps string) []string {
	var out []string
	var cur strings.Builder
	for _, r := range s {
		if strings.ContainsRune(seps, r) {
			out = append(out, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteRune(r)
	}
	out = append(out, cur.String())
	return out
}

func runeLen(s string) int { return len([]rune(s)) }

// normalizeForDedup 去掉空白与标点，用于包含关系判断。
func normalizeForDedup(text string) string {
	var b strings.Builder
	for _, r := range text {
		if unicode.IsSpace(r) || unicode.IsPunct(r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
