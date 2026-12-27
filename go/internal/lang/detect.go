// Package lang 用轻量启发式检测文本的主要语言，供“外文先总结再翻译”流程使用。
package lang

import "unicode"

// Language 是检测到的语言代码（BCP-47 风格，简化为常见几种）。
type Language string

const (
	Chinese  Language = "zh"
	Japanese Language = "ja"
	Korean   Language = "ko"
	English  Language = "en"
	Other    Language = "other"
)

// Detect 返回文本的主要语言。判断依据是各类文字字符的占比；
// 空文本或无法判断时返回 Other。
func Detect(text string) Language {
	var han, kana, hangul, latin, cyrillic, other int
	for _, r := range text {
		switch {
		case unicode.Is(unicode.Han, r):
			han++
		case unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r):
			kana++
		case unicode.Is(unicode.Hangul, r):
			hangul++
		case unicode.Is(unicode.Latin, r):
			latin++
		case unicode.Is(unicode.Cyrillic, r):
			cyrillic++
		case unicode.IsLetter(r):
			other++
		}
	}
	total := han + kana + hangul + latin + cyrillic + other
	if total == 0 {
		return Other
	}
	// 日文：假名是显著特征（哪怕汉字很多）。
	if kana > 0 && kana*10 >= total {
		return Japanese
	}
	// 韩文：谚文为主。
	if hangul > 0 && hangul*2 >= total {
		return Korean
	}
	// 中文：汉字为主（排除少量日文假名）。
	if han > 0 && han*2 >= total {
		return Chinese
	}
	if latin*2 >= total {
		return English
	}
	if cyrillic*2 >= total {
		return Other
	}
	return Other
}

// IsChinese 报告文本是否以中文为主。
func IsChinese(text string) bool { return Detect(text) == Chinese }
