// Package httpapi 提供本地 HTTP 接口：
//   - GET  /health      → {"status":"ok"}
//   - POST /summarize   → Summary JSON；请求体为 SummaryRequest JSON
//   - POST /export      → 把 Markdown 写入 ~/Downloads/SummaryBOYK，返回 {"path":...}
//   - OPTIONS *         → 204 + CORS 头（Safari 扩展/userscript 跨源预检）
//
// 安全策略：只对 Safari Web Extension 来源（safari-web-extension://）返回 CORS 头；
// 带其他 Origin 的请求一律 403；POST 必须带 Content-Type: application/json。
// 这样普通网页无法通过简单请求（text/plain 等，无预检）消耗本机服务的 API 额度。
package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"summaryboyk/internal/extract"
	"summaryboyk/internal/llm"
	"summaryboyk/internal/ocr"
	"summaryboyk/internal/summary"
	"summaryboyk/internal/transcribe"
)

// MaxRequestBytes 限制请求体大小（10 MiB），覆盖 base64 截图与整页 HTML。
const MaxRequestBytes = 10 << 20

// Request 是 POST /summarize 的请求体。
type Request struct {
	Kind    string  `json:"kind"`
	Content *string `json:"content,omitempty"`
	BaseURL *string `json:"baseURL,omitempty"`
	Path    *string `json:"path,omitempty"`
	// Title 是可选的已知标题（如调用方已提取出的页面标题）。
	Title   *string         `json:"title,omitempty"`
	Options *RequestOptions `json:"options,omitempty"`
}

// RequestOptions 控制 /summarize 的选项；缺失字段回退默认值。
// 旧客户端可能仍发送 keepImages，解码时忽略。
type RequestOptions struct {
	Language          string `json:"language,omitempty"`
	Style             string `json:"style,omitempty"`
	IncludeTimestamps *bool  `json:"includeTimestamps,omitempty"`
	ChunkSize         *int   `json:"chunkSize,omitempty"`
	KeepImages        *bool  `json:"keepImages,omitempty"`
	// OCRLanguages 是图片 OCR 的识别语言（例如 ["zh-Hans","en-US"]）；缺省用默认语言。
	OCRLanguages []string `json:"ocrLanguages,omitempty"`
	// OCRFast 为 true 时用 Vision 快速识别级别。
	OCRFast *bool `json:"ocrFast,omitempty"`
}

// Handler 实现 http.Handler。
// ExportDir 为空时使用 ~/Downloads/SummaryBOYK。
// AllowedOriginPrefixes 为空时只允许 safari-web-extension:// 前缀的 Origin。
type Handler struct {
	summarizer            *summary.Summarizer
	ExportDir             string
	AllowedOriginPrefixes []string
}

var defaultAllowedOriginPrefixes = []string{"safari-web-extension://"}

// originAllowed 判断请求的 Origin 是否允许。空 Origin（curl / CLI / 非浏览器）放行。
func (h *Handler) originAllowed(origin string) bool {
	if origin == "" {
		return true
	}
	prefixes := h.AllowedOriginPrefixes
	if len(prefixes) == 0 {
		prefixes = defaultAllowedOriginPrefixes
	}
	for _, p := range prefixes {
		if strings.HasPrefix(origin, p) {
			return true
		}
	}
	return false
}

// NewHandler 根据 provider 构造 HTTP 处理器。
func NewHandler(provider llm.Provider) *Handler {
	return &Handler{summarizer: summary.New(provider)}
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	origin := r.Header.Get("Origin")
	if !h.originAllowed(origin) {
		// 不给 CORS 头，直接拒绝：浏览器页面发起的跨源请求到此为止。
		log.Printf("%s %s -> 403 origin=%s (blocked)", r.Method, r.URL.Path, origin)
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "origin not allowed"})
		return
	}
	if origin != "" {
		// 只回显校验通过的 Origin（按 Origin 反射，而非通配符）。
		h := w.Header()
		h.Set("Access-Control-Allow-Origin", origin)
		h.Add("Vary", "Origin")
		h.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		h.Set("Access-Control-Allow-Headers", "Content-Type")
		h.Set("Access-Control-Max-Age", "600")
	}
	// Safari 扩展/userscript 跨源调用本地服务会先发 OPTIONS 预检。
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/health":
		writeJSON(sw, http.StatusOK, map[string]string{"status": "ok"})
	case r.Method == http.MethodPost && r.URL.Path == "/summarize":
		h.handleSummarize(sw, r)
	case r.Method == http.MethodPost && r.URL.Path == "/export":
		h.handleExport(sw, r)
	default:
		writeJSON(sw, http.StatusNotFound, map[string]string{"error": "not found"})
	}
	// 访问日志：只记录方法、路径、状态与耗时，不记录正文与密钥。
	log.Printf("%s %s -> %d (%s) origin=%s", r.Method, r.URL.Path, sw.status, time.Since(start).Round(time.Millisecond), origin)
}

// requireJSON 要求 POST 请求声明 application/json。
// 普通网页无法在不触发预检的情况下设置该 Content-Type，预检也会被 Origin 检查拦下，
// 因此可阻止跨站简单请求（text/plain 等）消耗本机服务的额度。
func requireJSON(w http.ResponseWriter, r *http.Request) bool {
	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	if !strings.HasPrefix(ct, "application/json") {
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "Content-Type must be application/json"})
		return false
	}
	return true
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

// ExportRequest 是 POST /export 的请求体。
type ExportRequest struct {
	Markdown string `json:"markdown"`
	// Filename 可选，不含扩展名；不合法字符会被替换。
	Filename string `json:"filename,omitempty"`
}

var unsafeFilenameChars = regexp.MustCompile(`[\\/:*?"<>|\s]+`)

func (h *Handler) handleExport(w http.ResponseWriter, r *http.Request) {
	if !requireJSON(w, r) {
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxRequestBytes))
	if err != nil {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "request body too large"})
		return
	}
	var req ExportRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "invalid request JSON: " + err.Error()})
		return
	}
	if strings.TrimSpace(req.Markdown) == "" {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "markdown is empty"})
		return
	}
	dir := h.ExportDir
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		dir = filepath.Join(home, "Downloads", "SummaryBOYK")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	name := strings.TrimSpace(req.Filename)
	name = unsafeFilenameChars.ReplaceAllString(name, "-")
	name = strings.Trim(name, "-.")
	runes := []rune(name)
	if len(runes) > 60 {
		name = string(runes[:60])
	}
	if name == "" {
		name = "summaryboyk-" + time.Now().Format("20060102-150405")
	}
	if !strings.HasSuffix(strings.ToLower(name), ".md") {
		name += ".md"
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(req.Markdown), 0o644); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"path": path})
}

func (h *Handler) handleSummarize(w http.ResponseWriter, r *http.Request) {
	if !requireJSON(w, r) {
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxRequestBytes))
	if err != nil {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "request body too large"})
		return
	}
	var req Request
	if err := json.Unmarshal(body, &req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "invalid request JSON: " + err.Error()})
		return
	}

	input, opts, err := toInputContext(r.Context(), req)
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
		return
	}

	// 请求断开时取消上游调用。
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	result, err := h.summarizer.Summarize(ctx, input, opts)
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// toInputContext 同 toInput，但 video 输入需要 ffmpeg/whisper-cli 转录，
// screenshot 输入需要调用本地 OCR（macOS Vision）识别图片文字。
func toInputContext(ctx context.Context, req Request) (summary.Input, summary.Options, error) {
	switch strings.ToLower(strings.TrimSpace(req.Kind)) {
	case "video":
		return toVideoInput(ctx, req)
	case "screenshot":
		return toScreenshotInput(ctx, req)
	default:
		return toInput(req)
	}
}

// toVideoInput 处理 kind=video：path 指向本机视频/音频，ffmpeg + whisper-cli 转录。
func toVideoInput(ctx context.Context, req Request) (summary.Input, summary.Options, error) {
	opts := requestOptions(req.Options)
	if err := validateStyle(opts); err != nil {
		return summary.Input{}, opts, err
	}
	var path string
	if req.Path != nil {
		path = strings.TrimSpace(*req.Path)
	}
	if path == "" {
		return summary.Input{}, opts, errors.New("video input requires path")
	}
	tr, err := transcribe.Audio(ctx, path, transcribe.Options{})
	if err != nil {
		return summary.Input{}, opts, err
	}
	text := transcribe.PromptText(tr, opts.IncludeTimestamps, 30)
	in := summary.Input{Kind: "video", Text: text, Transcript: tr}
	if req.Title != nil && strings.TrimSpace(*req.Title) != "" {
		t := strings.TrimSpace(*req.Title)
		in.Title = &t
	}
	return in, opts, nil
}

// toScreenshotInput 处理 kind=screenshot：content 为 base64 图片（可带 data URL 前缀），
// 或 path 指向本机图片文件。OCR 在本机用系统 Vision 完成，图片不上传。
func toScreenshotInput(ctx context.Context, req Request) (summary.Input, summary.Options, error) {
	opts := requestOptions(req.Options)
	if err := validateStyle(opts); err != nil {
		return summary.Input{}, opts, err
	}
	ocrOpts := ocr.Options{Languages: opts.OCRLanguages}
	if req.Options != nil && req.Options.OCRFast != nil {
		ocrOpts.Fast = *req.Options.OCRFast
	}

	var (
		res *summary.OCRResult
		err error
	)
	switch {
	case req.Content != nil && strings.TrimSpace(*req.Content) != "":
		data, derr := decodeImageBase64(*req.Content)
		if derr != nil {
			return summary.Input{}, opts, derr
		}
		res, err = ocr.RecognizeBytes(ctx, data, ocrOpts)
	case req.Path != nil && strings.TrimSpace(*req.Path) != "":
		res, err = ocr.Recognize(ctx, strings.TrimSpace(*req.Path), ocrOpts)
	default:
		return summary.Input{}, opts, errors.New("screenshot input requires content (base64 image) or path")
	}
	if err != nil {
		return summary.Input{}, opts, err
	}
	in := summary.Input{Kind: "screenshot", Text: res.Text, OCR: res}
	if req.Title != nil && strings.TrimSpace(*req.Title) != "" {
		t := strings.TrimSpace(*req.Title)
		in.Title = &t
	}
	return in, opts, nil
}

// decodeImageBase64 解码 base64 图片，兼容 data URL 前缀与无填充编码。
func decodeImageBase64(raw string) ([]byte, error) {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "data:") {
		if idx := strings.Index(s, ","); idx >= 0 {
			s = s[idx+1:]
		}
	}
	s = strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\n', '\r', '\t':
			return -1
		}
		return r
	}, s)
	if s == "" {
		return nil, errors.New("image content is empty")
	}
	data, err := base64.StdEncoding.DecodeString(s)
	if err == nil {
		return data, nil
	}
	data, rawErr := base64.RawStdEncoding.DecodeString(s)
	if rawErr != nil {
		return nil, fmt.Errorf("invalid base64 image content: %w", err)
	}
	return data, nil
}

func requestOptions(o *RequestOptions) summary.Options {
	opts := summary.DefaultOptions()
	if o == nil {
		return opts
	}
	if o.Language != "" {
		opts.Language = o.Language
	}
	if o.Style != "" {
		opts.Style = summary.Style(o.Style)
	}
	if o.IncludeTimestamps != nil {
		opts.IncludeTimestamps = *o.IncludeTimestamps
	}
	if o.ChunkSize != nil && *o.ChunkSize > 0 {
		opts.ChunkSize = *o.ChunkSize
	}
	if len(o.OCRLanguages) > 0 {
		opts.OCRLanguages = append([]string(nil), o.OCRLanguages...)
	}
	return opts
}

func validateStyle(opts summary.Options) error {
	if opts.Style != summary.StyleCondensed && opts.Style != summary.StyleOutline {
		return fmt.Errorf("unknown style: %s", opts.Style)
	}
	return nil
}

// toInput 把请求归一化为 Summarizer 输入与选项。
func toInput(req Request) (summary.Input, summary.Options, error) {
	opts := requestOptions(req.Options)
	if err := validateStyle(opts); err != nil {
		return summary.Input{}, opts, err
	}

	content := ""
	if req.Content != nil {
		content = *req.Content
	}

	switch strings.ToLower(strings.TrimSpace(req.Kind)) {
	case "text":
		if strings.TrimSpace(content) == "" {
			return summary.Input{}, opts, errors.New("input is empty")
		}
		in := summary.Input{Kind: "text", Text: content}
		if req.Title != nil && strings.TrimSpace(*req.Title) != "" {
			t := strings.TrimSpace(*req.Title)
			in.Title = &t
		}
		return in, opts, nil

	case "html":
		if strings.TrimSpace(content) == "" {
			return summary.Input{}, opts, errors.New("input is empty")
		}
		var base *url.URL
		if req.BaseURL != nil && *req.BaseURL != "" {
			parsed, err := url.Parse(*req.BaseURL)
			if err != nil {
				return summary.Input{}, opts, fmt.Errorf("invalid baseURL: %w", err)
			}
			base = parsed
		}
		extracted, err := extract.FromHTML(content, base)
		if err != nil {
			return summary.Input{}, opts, err
		}
		var title *string
		if extracted.Title != "" {
			t := extracted.Title
			title = &t
		} else if req.Title != nil && strings.TrimSpace(*req.Title) != "" {
			t := strings.TrimSpace(*req.Title)
			title = &t
		}
		return summary.Input{Kind: "html", Text: extracted.Text, Title: title}, opts, nil

	case "screenshot":
		return summary.Input{}, opts, errors.New("screenshot input requires OCR; handled by toInputContext")
	case "video":
		return summary.Input{}, opts, errors.New("video input requires transcription; handled by toInputContext")
	case "":
		return summary.Input{}, opts, errors.New("missing kind")
	default:
		return summary.Input{}, opts, fmt.Errorf("unsupported input: %s", req.Kind)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}
