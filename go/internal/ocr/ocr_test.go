package ocr

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveLanguagesPriority(t *testing.T) {
	// 默认：中简、中繁、英文。
	got := ResolveLanguages(Options{})
	if len(got) != 3 || got[0] != "zh-Hans" {
		t.Fatalf("default languages = %v", got)
	}
	// 环境变量覆盖默认。
	t.Setenv(EnvLanguages, "ja-JP, en-US ,ja-JP,")
	got = ResolveLanguages(Options{})
	if len(got) != 2 || got[0] != "ja-JP" || got[1] != "en-US" {
		t.Fatalf("env languages = %v", got)
	}
	// opts 覆盖环境变量，并去重。
	got = ResolveLanguages(Options{Languages: []string{"zh-Hans", "zh-Hans", ""}})
	if len(got) != 1 || got[0] != "zh-Hans" {
		t.Fatalf("opts languages = %v", got)
	}
}

func TestParseLanguages(t *testing.T) {
	got := ParseLanguages("zh-Hans,en-US,, zh-Hant")
	if len(got) != 3 {
		t.Fatalf("ParseLanguages = %v", got)
	}
	if got := ParseLanguages("   "); got != nil && len(got) != 0 {
		t.Fatalf("blank languages = %v", got)
	}
}

func TestRecognizeRejectsMissingFile(t *testing.T) {
	if _, err := Recognize(context.Background(), filepath.Join(t.TempDir(), "nope.png"), Options{}); err == nil {
		t.Fatal("expected error for missing file")
	}
	if _, err := Recognize(context.Background(), "", Options{}); err == nil {
		t.Fatal("expected error for empty path")
	}
}

func TestRecognizeBytesRejectsEmpty(t *testing.T) {
	if _, err := RecognizeBytes(context.Background(), nil, Options{}); err == nil {
		t.Fatal("expected error for empty data")
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := RecognizeBytes(cancelled, []byte{1}, Options{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

// 用纯 Go 画一张“HELLO WORLD 12345”的位图，验证 macOS Vision 真能识别；
// 非 macOS / 无 cgo 构建时断言返回 ErrUnsupported。
func TestRecognizePNG(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hello.png")
	writeSamplePNG(t, path)

	res, err := Recognize(context.Background(), path, Options{})
	if !Available() {
		if !errors.Is(err, ErrUnsupported) {
			t.Fatalf("unsupported build should return ErrUnsupported, got %v", err)
		}
		return
	}
	if err != nil {
		t.Fatalf("Recognize: %v", err)
	}
	if len(res.Lines) == 0 || !strings.Contains(strings.ToUpper(res.Text), "HELLO") {
		t.Fatalf("unexpected OCR result: %+v", res)
	}
	if len(res.Languages) == 0 {
		t.Fatalf("languages not recorded: %+v", res)
	}
}

func TestBuildResultSkipsBlankLines(t *testing.T) {
	res, err := buildResult([]Line{{Text: "  第一行  "}, {Text: ""}, {Text: "第二行", Confidence: 0.9}}, []string{"zh-Hans"})
	if err != nil {
		t.Fatalf("buildResult: %v", err)
	}
	if res.Text != "第一行\n第二行" {
		t.Fatalf("text = %q", res.Text)
	}
	if len(res.Lines) != 2 || res.Lines[1].Confidence != 0.9 {
		t.Fatalf("lines = %+v", res.Lines)
	}
	if _, err := buildResult([]Line{{Text: "  "}}, nil); !errors.Is(err, ErrEmpty) {
		t.Fatalf("expected ErrEmpty, got %v", err)
	}
}

// writeSamplePNG 用 5x7 点阵字模绘制测试图片，不依赖任何外部资源。
func writeSamplePNG(t *testing.T, path string) {
	t.Helper()
	glyphs := map[rune][]string{
		'H': {"10001", "10001", "10001", "11111", "10001", "10001", "10001"},
		'E': {"11111", "10000", "10000", "11110", "10000", "10000", "11111"},
		'L': {"10000", "10000", "10000", "10000", "10000", "10000", "11111"},
		'O': {"01110", "10001", "10001", "10001", "10001", "10001", "01110"},
		' ': {"00000", "00000", "00000", "00000", "00000", "00000", "00000"},
	}
	text := "HELLO"
	scale := 16
	cw, ch := 5*scale, 7*scale
	img := image.NewGray(image.Rect(0, 0, len(text)*(cw+2*scale)+4*scale, ch+4*scale))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	for i, r := range text {
		for row, bits := range glyphs[r] {
			for col := 0; col < 5; col++ {
				if bits[col] != '1' {
					continue
				}
				for dy := 0; dy < scale; dy++ {
					for dx := 0; dx < scale; dx++ {
						x := 2*scale + i*(cw+2*scale) + col*scale + dx
						y := 2*scale + row*scale + dy
						img.SetGray(x, y, color.Gray{0})
					}
				}
			}
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create sample png: %v", err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("encode sample png: %v", err)
	}
}
