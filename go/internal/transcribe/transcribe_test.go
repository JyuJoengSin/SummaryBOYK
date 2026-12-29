package transcribe

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"summaryboyk/internal/summary"
)

func TestParseWhisperJSON(t *testing.T) {
	data := []byte(`{
		"result": {"language": "zh"},
		"transcription": [
			{"offsets": {"from": 0, "to": 1190}, "text": "第一段"},
			{"offsets": {"from": 1200, "to": 2500}, "text": "  第二段  "},
			{"offsets": {"from": 2500, "to": 2600}, "text": "   "}
		]
	}`)
	tr, err := ParseWhisperJSON(data)
	if err != nil {
		t.Fatalf("ParseWhisperJSON: %v", err)
	}
	if tr.Language != "zh" {
		t.Errorf("language = %q", tr.Language)
	}
	if len(tr.Segments) != 2 {
		t.Fatalf("segments = %d, want 2: %+v", len(tr.Segments), tr.Segments)
	}
	if tr.Segments[0].Start != 0 || tr.Segments[0].End != 1.19 {
		t.Errorf("seg0 = %+v", tr.Segments[0])
	}
	if tr.Segments[1].Text != "第二段" {
		t.Errorf("seg1 text = %q", tr.Segments[1].Text)
	}
	if tr.Text != "第一段\n第二段" {
		t.Errorf("text = %q", tr.Text)
	}
}

func TestParseWhisperJSONEmpty(t *testing.T) {
	if _, err := ParseWhisperJSON([]byte(`{"transcription":[]}`)); err == nil {
		t.Fatal("expected error for empty transcription")
	}
	if _, err := ParseWhisperJSON([]byte(`not json`)); err == nil {
		t.Fatal("expected error for invalid json")
	}
}

func TestPromptTextWithoutTimestamps(t *testing.T) {
	tr := &summary.Transcript{Text: "纯文本", Segments: []summary.TranscriptSeg{{Start: 0, End: 1, Text: "纯文本"}}}
	if got := PromptText(tr, false, 30); got != "纯文本" {
		t.Errorf("got %q", got)
	}
	if got := PromptText(nil, true, 30); got != "" {
		t.Errorf("nil transcript got %q", got)
	}
}

func TestPromptTextTimestampsGrouping(t *testing.T) {
	tr := &summary.Transcript{
		Segments: []summary.TranscriptSeg{
			{Start: 0, End: 5, Text: "开场"},
			{Start: 10, End: 20, Text: "继续"},
			{Start: 35, End: 40, Text: "下一段"},
			{Start: 70, End: 80, Text: "最后"},
		},
	}
	got := PromptText(tr, true, 30)
	lines := strings.Split(got, "\n")
	if len(lines) != 3 {
		t.Fatalf("lines = %d: %q", len(lines), got)
	}
	if lines[0] != "[00:00] 开场继续" {
		t.Errorf("line0 = %q", lines[0])
	}
	if lines[1] != "[00:35] 下一段" {
		t.Errorf("line1 = %q", lines[1])
	}
	if lines[2] != "[01:10] 最后" {
		t.Errorf("line2 = %q", lines[2])
	}
}

func TestPromptTextEnglishSpacing(t *testing.T) {
	tr := &summary.Transcript{
		Segments: []summary.TranscriptSeg{
			{Start: 0, End: 1, Text: "hello"},
			{Start: 1, End: 2, Text: "world"},
		},
	}
	got := PromptText(tr, true, 30)
	if !strings.Contains(got, "hello world") {
		t.Errorf("got %q", got)
	}
}

func TestFormatTimestamp(t *testing.T) {
	cases := map[float64]string{
		0:    "00:00",
		65:   "01:05",
		3661: "1:01:01",
		-5:   "00:00",
	}
	for in, want := range cases {
		if got := FormatTimestamp(in); got != want {
			t.Errorf("FormatTimestamp(%v) = %q, want %q", in, got, want)
		}
	}
}

func TestResolveModelMissingGivesGuidance(t *testing.T) {
	t.Setenv(EnvModel, filepath.Join(t.TempDir(), "missing.bin"))
	_, err := ResolveModel(Options{})
	if err == nil {
		t.Fatal("expected error for missing model")
	}
	if !strings.Contains(err.Error(), "brew install") && !strings.Contains(err.Error(), "curl") {
		t.Errorf("error should guide installation: %v", err)
	}
	if !strings.Contains(err.Error(), EnvModel) {
		t.Errorf("error should mention %s: %v", EnvModel, err)
	}
}

func TestResolveModelUsesEnv(t *testing.T) {
	dir := t.TempDir()
	model := filepath.Join(dir, "custom.bin")
	if err := os.WriteFile(model, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(EnvModel, model)
	got, err := ResolveModel(Options{})
	if err != nil {
		t.Fatalf("ResolveModel: %v", err)
	}
	if got != model {
		t.Errorf("got %q, want %q", got, model)
	}
	// opts.Model 优先于环境变量。
	other := filepath.Join(dir, "other.bin")
	if err := os.WriteFile(other, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err = ResolveModel(Options{Model: other})
	if err != nil || got != other {
		t.Errorf("opts.Model priority: got %q err %v", got, err)
	}
}

func TestResolveBinaryMissingGivesGuidance(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // 让 LookPath 找不到
	old := fallbackDirs
	fallbackDirs = nil // 不扫描本机 Homebrew 目录
	t.Cleanup(func() { fallbackDirs = old })
	_, err := ResolveBinary("whisper-cli", "")
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "brew install whisper-cpp") {
		t.Errorf("missing install guidance: %v", err)
	}
	if !strings.Contains(err.Error(), "curl") || !strings.Contains(err.Error(), EnvModel) {
		t.Errorf("missing model guidance: %v", err)
	}
	_, err = ResolveBinary("ffmpeg", "")
	if err == nil || !strings.Contains(err.Error(), "brew install ffmpeg") {
		t.Errorf("ffmpeg guidance: %v", err)
	}
}

func TestAudioRejectsMissingFile(t *testing.T) {
	if _, err := Audio(context.Background(), filepath.Join(t.TempDir(), "nope.mp4"), Options{}); err == nil {
		t.Fatal("expected error for missing file")
	}
	if _, err := Audio(context.Background(), "", Options{}); err == nil {
		t.Fatal("expected error for empty path")
	}
}

func TestCheckDependenciesReportsMissing(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	old := fallbackDirs
	fallbackDirs = nil
	t.Cleanup(func() { fallbackDirs = old })
	t.Setenv(EnvModel, filepath.Join(t.TempDir(), "missing.bin"))
	deps := CheckDependencies(Options{})
	if len(deps) != 3 {
		t.Fatalf("deps = %d, want 3", len(deps))
	}
	for _, dep := range deps {
		if dep.OK {
			t.Errorf("dep %s should be missing", dep.Name)
		}
		if dep.InstallCmd == "" {
			t.Errorf("dep %s missing install guidance", dep.Name)
		}
	}
}

func TestEnsureModelExistingVerifiedSkipsDownload(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "model.bin")
	content := []byte("fake-model")
	if err := os.WriteFile(target, content, 0o644); err != nil {
		t.Fatal(err)
	}
	oldSum := modelSHA256
	modelSHA256 = sha256Hex(content)
	t.Cleanup(func() { modelSHA256 = oldSum })
	// 不应发起任何网络请求：URL 指向不可达地址。
	t.Setenv(EnvModelURL, "http://127.0.0.1:1/never")
	if err := EnsureModel(context.Background(), target, nil); err != nil {
		t.Fatalf("EnsureModel: %v", err)
	}
}

func TestEnsureModelDownloadsAndVerifies(t *testing.T) {
	content := []byte("downloaded-model-bytes")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(content)
	}))
	defer srv.Close()
	t.Setenv(EnvModelURL, srv.URL)
	oldSum := modelSHA256
	modelSHA256 = sha256Hex(content)
	t.Cleanup(func() { modelSHA256 = oldSum })

	target := filepath.Join(t.TempDir(), "nested", "model.bin")
	var reports int
	if err := EnsureModel(context.Background(), target, func(downloaded, total int64) {
		reports++
		if downloaded != int64(len(content)) || total != int64(len(content)) {
			t.Errorf("progress = %d/%d", downloaded, total)
		}
	}); err != nil {
		t.Fatalf("EnsureModel: %v", err)
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != string(content) {
		t.Fatalf("model content = %q err=%v", got, err)
	}
	if reports < 1 {
		t.Errorf("progress callback not called")
	}
	if _, err := os.Stat(target + ".part"); !os.IsNotExist(err) {
		t.Errorf("part file left behind")
	}
}

func TestEnsureModelRejectsChecksumMismatch(t *testing.T) {
	content := []byte("corrupted")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(content)
	}))
	defer srv.Close()
	t.Setenv(EnvModelURL, srv.URL)
	oldSum := modelSHA256
	modelSHA256 = strings.Repeat("0", 64)
	t.Cleanup(func() { modelSHA256 = oldSum })

	target := filepath.Join(t.TempDir(), "model.bin")
	err := EnsureModel(context.Background(), target, nil)
	if err == nil || !strings.Contains(err.Error(), "校验失败") {
		t.Fatalf("expected checksum error, got %v", err)
	}
	if _, statErr := os.Stat(target); !os.IsNotExist(statErr) {
		t.Errorf("target should not exist after checksum failure")
	}
	if _, statErr := os.Stat(target + ".part"); !os.IsNotExist(statErr) {
		t.Errorf("part file should be removed")
	}
}

func TestEnsureModelRejectsHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	t.Setenv(EnvModelURL, srv.URL)
	target := filepath.Join(t.TempDir(), "model.bin")
	if err := EnsureModel(context.Background(), target, nil); err == nil || !strings.Contains(err.Error(), "HTTP 404") {
		t.Fatalf("expected HTTP 404 error, got %v", err)
	}
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
