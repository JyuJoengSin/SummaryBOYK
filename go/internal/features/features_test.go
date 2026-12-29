package features

import (
	"strings"
	"testing"
)

func TestNormalizeDedupAndOrder(t *testing.T) {
	got, err := Normalize([]string{" OCR ", "video-audio", "ocr", ""})
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if len(got) != 2 || got[0] != "ocr" || got[1] != "video-audio" {
		t.Fatalf("got %v", got)
	}
}

func TestNormalizeRejectsUnknown(t *testing.T) {
	if _, err := Normalize([]string{"ghost"}); err == nil {
		t.Fatal("expected error for unknown feature")
	}
	if _, err := ParseList("ocr,bogus"); err == nil {
		t.Fatal("expected error for unknown feature in ParseList")
	}
	if got, err := ParseList("   "); err != nil || len(got) != 0 {
		t.Fatalf("blank ParseList = %v, %v", got, err)
	}
}

func TestKnown(t *testing.T) {
	if !Known(OCR) || !Known(VideoAudio) || !Known(" OCR ") {
		t.Fatal("known features should be recognized")
	}
	if Known("other") {
		t.Fatal("unknown feature should not be known")
	}
}

func TestAllReportsDeps(t *testing.T) {
	all := All()
	if len(all) != 2 {
		t.Fatalf("expected 2 features, got %d", len(all))
	}
	seen := map[string]bool{}
	for _, info := range all {
		seen[info.Name] = true
		if info.Label == "" || info.Description == "" || len(info.Deps) == 0 {
			t.Errorf("incomplete feature info: %+v", info)
		}
		line, ok := StatusLine(info)
		if line == "" {
			t.Errorf("empty status line for %s", info.Name)
		}
		if ok != Ready(info.Name) {
			t.Errorf("StatusLine(%s) ok=%v but Ready=%v", info.Name, ok, Ready(info.Name))
		}
	}
	if !seen[OCR] || !seen[VideoAudio] {
		t.Fatalf("missing features: %v", seen)
	}
}

func TestInstallHintForUnknown(t *testing.T) {
	if hint := InstallHint("ghost"); hint != "" {
		t.Fatalf("hint = %q", hint)
	}
	if err := EnsureDeps("ghost"); err == nil || !strings.Contains(err.Error(), "未知功能") {
		t.Fatalf("err = %v", err)
	}
}

func TestInstallRejectsUnknown(t *testing.T) {
	if err := Install(t.Context(), "ghost", nil); err == nil {
		t.Fatal("expected error for unknown feature")
	}
}
