package httpapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"summaryboyk/internal/llm"
	"summaryboyk/internal/summary"
)

func newTestHandler() http.Handler {
	return NewHandler(llm.MockProvider{})
}

func postJSON(t *testing.T, h http.Handler, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestHealth(t *testing.T) {
	h := newTestHandler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"status":"ok"`) {
		t.Fatalf("body = %s", rec.Body.String())
	}
	// 无 Origin（curl/CLI）时不下发 CORS 头。
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("unexpected CORS header without Origin: %q", got)
	}
}

func TestCORSReflectsExtensionOrigin(t *testing.T) {
	h := newTestHandler()
	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	req.Header.Set("Origin", "safari-web-extension://abc")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "safari-web-extension://abc" {
		t.Fatalf("Allow-Origin = %q", got)
	}
}

func TestRejectsForeignOrigin(t *testing.T) {
	h := newTestHandler()
	for _, origin := range []string{"https://evil.example", "http://127.0.0.1:8080"} {
		for _, method := range []string{http.MethodGet, http.MethodOptions, http.MethodPost} {
			req := httptest.NewRequest(method, "/summarize", strings.NewReader(`{"kind":"text","content":"x"}`))
			req.Header.Set("Origin", origin)
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Errorf("%s %s: status = %d, want 403", method, origin, rec.Code)
			}
			if rec.Header().Get("Access-Control-Allow-Origin") != "" {
				t.Errorf("%s %s: unexpected CORS header", method, origin)
			}
		}
	}
}

func TestRequiresJSONContentType(t *testing.T) {
	h := newTestHandler()
	for _, path := range []string{"/summarize", "/export"} {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"kind":"text","content":"x"}`))
		req.Header.Set("Content-Type", "text/plain")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnsupportedMediaType {
			t.Errorf("%s: status = %d, want 415", path, rec.Code)
		}
	}
}

func TestOptionsPreflight(t *testing.T) {
	h := newTestHandler()
	req := httptest.NewRequest(http.MethodOptions, "/summarize", nil)
	req.Header.Set("Origin", "safari-web-extension://test")
	req.Header.Set("Access-Control-Request-Method", "POST")
	req.Header.Set("Access-Control-Request-Headers", "content-type")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d", rec.Code)
	}
	for _, key := range []string{"Access-Control-Allow-Origin", "Access-Control-Allow-Methods", "Access-Control-Allow-Headers", "Access-Control-Max-Age"} {
		if rec.Header().Get(key) == "" {
			t.Fatalf("missing header %s", key)
		}
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("preflight should have empty body")
	}
}

func TestSummarizeText(t *testing.T) {
	h := newTestHandler()
	rec := postJSON(t, h, "/summarize", `{"kind":"text","content":"第一句话。第二句话。第三句话。","options":{"style":"condensed"}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("invalid JSON response: %v", err)
	}
	for _, key := range []string{"title", "abstract", "keyPoints", "sections", "images", "provenance", "usage"} {
		if _, ok := out[key]; !ok {
			t.Errorf("missing field %q", key)
		}
	}
	prov, _ := out["provenance"].(map[string]any)
	if prov["provider"] != "mock" || prov["inputKind"] != "text" {
		t.Fatalf("provenance = %v", prov)
	}
}

func TestSummarizeOptionsDefaults(t *testing.T) {
	// 选项缺失时回退默认值；旧客户端发送 keepImages 不应报错。
	h := newTestHandler()
	rec := postJSON(t, h, "/summarize", `{"kind":"text","content":"第一句话。第二句话。","options":{"keepImages":true}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
}

func TestSummarizeInvalidJSON(t *testing.T) {
	h := newTestHandler()
	rec := postJSON(t, h, "/summarize", "not json")
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"error"`) {
		t.Fatalf("body = %s", rec.Body.String())
	}
}

func TestSummarizeValidationErrors(t *testing.T) {
	h := newTestHandler()
	cases := []string{
		`{"kind":"text","content":""}`,
		`{"content":"x"}`,
		`{"kind":"text","content":"x","options":{"style":"bogus"}}`,
		`{"kind":"screenshot","content":"aGVsbG8="}`,
		`{"kind":"video","path":"/tmp/x.mp4"}`,
		`{"kind":"weird","content":"x"}`,
	}
	for _, body := range cases {
		rec := postJSON(t, h, "/summarize", body)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("body %s: status = %d, want 422", body, rec.Code)
		}
	}
}

func TestSummarizeHTML(t *testing.T) {
	h := newTestHandler()
	page := `<!doctype html><html><head><title>测试文章</title></head><body><nav>导航</nav><article><h1>测试文章</h1><p>` +
		strings.Repeat("这是一段正文内容，包含足够多的信息用于测试 HTML 正文提取。", 10) +
		`</p></article></body></html>`
	payload, _ := json.Marshal(map[string]any{
		"kind":    "html",
		"content": page,
		"baseURL": "https://example.com/a",
	})
	rec := postJSON(t, h, "/summarize", string(payload))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Title      string `json:"title"`
		Provenance struct {
			InputKind string `json:"inputKind"`
		} `json:"provenance"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if out.Provenance.InputKind != "html" {
		t.Fatalf("inputKind = %q", out.Provenance.InputKind)
	}
	if out.Title != "测试文章" {
		t.Fatalf("title = %q", out.Title)
	}
}

func TestNotFound(t *testing.T) {
	h := newTestHandler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/nope", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestRequestTooLarge(t *testing.T) {
	h := newTestHandler()
	big := strings.Repeat("a", MaxRequestBytes+10)
	body := `{"kind":"text","content":"` + big + `"}`
	rec := postJSON(t, h, "/summarize", body)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestExportWritesMarkdown(t *testing.T) {
	dir := t.TempDir()
	h := &Handler{summarizer: summary.New(llm.MockProvider{}), ExportDir: dir}
	rec := postJSON(t, h, "/export", `{"markdown":"# 标题\n\n正文","filename":"测试 文件/名"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !strings.HasSuffix(out.Path, "测试-文件-名.md") {
		t.Fatalf("path = %q", out.Path)
	}
	data, err := os.ReadFile(out.Path)
	if err != nil {
		t.Fatalf("read export: %v", err)
	}
	if string(data) != "# 标题\n\n正文" {
		t.Fatalf("content = %q", data)
	}
}

func TestExportDefaultFilename(t *testing.T) {
	dir := t.TempDir()
	h := &Handler{summarizer: summary.New(llm.MockProvider{}), ExportDir: dir}
	rec := postJSON(t, h, "/export", `{"markdown":"# 无标题"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	var out struct {
		Path string `json:"path"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if !strings.Contains(filepath.Base(out.Path), "summaryboyk-") || !strings.HasSuffix(out.Path, ".md") {
		t.Fatalf("path = %q", out.Path)
	}
}

func TestExportValidation(t *testing.T) {
	h := &Handler{summarizer: summary.New(llm.MockProvider{}), ExportDir: t.TempDir()}
	if rec := postJSON(t, h, "/export", `{"markdown":"  "}`); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("empty markdown: status = %d", rec.Code)
	}
	if rec := postJSON(t, h, "/export", `not json`); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("bad json: status = %d", rec.Code)
	}
}

func TestSummarizeTextWithTitle(t *testing.T) {
	h := newTestHandler()
	rec := postJSON(t, h, "/summarize", `{"kind":"text","content":"第一句话。第二句话。第三句话。","title":"外部标题"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Title string `json:"title"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out.Title != "外部标题" {
		t.Fatalf("title = %q", out.Title)
	}
}

func TestSummarizeScreenshotValidation(t *testing.T) {
	h := newTestHandler()
	cases := []string{
		`{"kind":"screenshot"}`,
		`{"kind":"screenshot","content":""}`,
		`{"kind":"screenshot","content":"!!!not-base64!!!"}`,
		`{"kind":"screenshot","path":"/nonexistent/image.png"}`,
	}
	for _, body := range cases {
		rec := postJSON(t, h, "/summarize", body)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("body %s: status = %d, want 422 (%s)", body, rec.Code, rec.Body.String())
		}
	}
}

func TestSummarizeScreenshotByPath(t *testing.T) {
	path := writeOCRSamplePNG(t)
	h := newTestHandler()
	payload, _ := json.Marshal(map[string]any{"kind": "screenshot", "path": path})
	rec := postJSON(t, h, "/summarize", string(payload))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	var out struct {
		OCR        *struct{ Text string } `json:"ocr"`
		Provenance struct {
			InputKind string `json:"inputKind"`
			HadOCR    bool   `json:"hadOCR"`
		} `json:"provenance"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if out.OCR == nil || !strings.Contains(strings.ToUpper(out.OCR.Text), "HELLO") {
		t.Fatalf("ocr = %+v", out.OCR)
	}
	if out.Provenance.InputKind != "screenshot" || !out.Provenance.HadOCR {
		t.Fatalf("provenance = %+v", out.Provenance)
	}
}

func TestSummarizeScreenshotBase64DataURL(t *testing.T) {
	path := writeOCRSamplePNG(t)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	content := "data:image/png;base64," + base64.StdEncoding.EncodeToString(data)
	h := newTestHandler()
	payload, _ := json.Marshal(map[string]any{"kind": "screenshot", "content": content})
	rec := postJSON(t, h, "/summarize", string(payload))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(strings.ToUpper(rec.Body.String()), "HELLO") {
		t.Fatalf("response does not contain OCR text: %s", rec.Body.String())
	}
}

// writeOCRSamplePNG 生成一张写着 HELLO 的 PNG，用于 OCR 测试（不依赖外部资源）。
func writeOCRSamplePNG(t *testing.T) string {
	t.Helper()
	glyphs := map[rune][]string{
		'H': {"10001", "10001", "10001", "11111", "10001", "10001", "10001"},
		'E': {"11111", "10000", "10000", "11110", "10000", "10000", "11111"},
		'L': {"10000", "10000", "10000", "10000", "10000", "10000", "11111"},
		'O': {"01110", "10001", "10001", "10001", "10001", "10001", "01110"},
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
	path := filepath.Join(t.TempDir(), "hello.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	return path
}
