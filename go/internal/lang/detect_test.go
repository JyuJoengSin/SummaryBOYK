package lang

import "testing"

func TestDetect(t *testing.T) {
	cases := []struct {
		text string
		want Language
	}{
		{"人工智能正在改变各行各业，大模型提升了知识工作的效率。", Chinese},
		{"Remote work boosts productivity but raises onboarding costs for new hires.", English},
		{"これは日本語のテキストです。ひらがなとカタカナが含まれます。", Japanese},
		{"한국어 텍스트입니다. 한글이 포함되어 있습니다.", Korean},
		{"", Other},
		{"12345 !!!", Other},
	}
	for _, c := range cases {
		if got := Detect(c.text); got != c.want {
			t.Errorf("Detect(%.30q) = %v, want %v", c.text, got, c.want)
		}
	}
	if !IsChinese("这是一段中文。") || IsChinese("This is English.") {
		t.Fatal("IsChinese failed")
	}
}
