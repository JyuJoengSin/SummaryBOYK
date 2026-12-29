// Package transcribe 把视频/音频转成带时间戳的文本：
// ffmpeg 抽取 16 kHz 单声道 wav → whisper-cli（whisper.cpp）转录 → 解析 JSON。
//
// 依赖外部二进制 ffmpeg 与 whisper-cli，以及 GGML 模型文件；缺失时返回带安装引导的错误。
// 音频全程在本机处理，不上传云端（BYOK 取向）。
package transcribe

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"summaryboyk/internal/summary"
)

// DefaultModelFile 是默认使用的 whisper.cpp 模型文件名。
const DefaultModelFile = "ggml-large-v3-turbo-q5_0.bin"

// ModelURL 是默认模型的下载地址（Hugging Face，ggerganov/whisper.cpp）。
const ModelURL = "https://huggingface.co/ggerganov/whisper.cpp/resolve/main/" + DefaultModelFile

// ModelSHA256 是默认模型的 SHA-256 校验值，用于下载后校验完整性。
const ModelSHA256 = "394221709cd5ad1f40c46e6031ca61bce88931e6e088c188294c6d5a55ffa7e2"

// EnvModel 是覆盖模型路径的环境变量名。
const EnvModel = "SUMMARYBOYK_WHISPER_MODEL"

// Options 控制一次转录。零值即可用：自动寻找 ffmpeg / whisper-cli 与默认模型。
type Options struct {
	// Model 是 GGML .bin 模型路径；空则按 EnvModel > 默认路径解析。
	Model string
	// Language 传给 whisper-cli -l；空则 auto（自动检测）。
	Language string
	// FFmpeg / Whisper 是二进制路径；空则从 PATH 查找。
	FFmpeg  string
	Whisper string
	// BlockSeconds 是 PromptText 聚合段落的时间窗口；0 取 30。
	BlockSeconds int
}

// DefaultModelPath 返回默认模型路径：~/Library/Application Support/summaryboyk/models/<DefaultModelFile>。
func DefaultModelPath(home string) string {
	return filepath.Join(home, "Library", "Application Support", "summaryboyk", "models", DefaultModelFile)
}

// DefaultModelTarget 返回当前用户的默认模型完整路径（HOME 取不到时返回错误）。
func DefaultModelTarget() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("cannot determine home dir: %w", err)
	}
	return DefaultModelPath(home), nil
}

// Dependency 描述一项转录依赖（外部二进制或模型文件）的就绪状态。
type Dependency struct {
	// Name 是依赖标识：ffmpeg / whisper-cli / model。
	Name string
	// Label 是面向用户的名称。
	Label string
	// Path 是找到的路径；未找到为空。
	Path string
	// OK 为 true 表示已就绪。
	OK bool
	// InstallCmd 是缺失时的安装命令（模型为下载地址说明）。
	InstallCmd string
}

// CheckDependencies 报告转录所需三项依赖（ffmpeg / whisper-cli / 模型）的就绪状态，
// 不返回错误：缺失项以 OK=false + InstallCmd 表示。
func CheckDependencies(opts Options) []Dependency {
	deps := make([]Dependency, 0, 3)
	for _, bin := range []struct{ name, label, cmd, configured string }{
		{"ffmpeg", "ffmpeg（抽取音频）", "brew install ffmpeg", opts.FFmpeg},
		{"whisper-cli", "whisper-cli（whisper.cpp 转录）", "brew install whisper-cpp", opts.Whisper},
	} {
		dep := Dependency{Name: bin.name, Label: bin.label}
		if p, err := ResolveBinary(bin.name, bin.configured); err == nil {
			dep.Path = p
			dep.OK = true
		} else {
			dep.InstallCmd = bin.cmd
		}
		deps = append(deps, dep)
	}
	modelDep := Dependency{
		Name:       "model",
		Label:      "whisper 模型（" + DefaultModelFile + "，约 574MB）",
		InstallCmd: "curl -L -o \"$HOME/Library/Application Support/summaryboyk/models/" + DefaultModelFile + "\" " + ModelURL,
	}
	if p, err := ResolveModel(opts); err == nil {
		modelDep.Path = p
		modelDep.OK = true
	}
	deps = append(deps, modelDep)
	return deps
}

// EnsureModel 确保默认模型存在于 target（空则用默认路径）：
// 已存在且 SHA-256 匹配则直接返回；否则下载到临时 .part 文件，校验 SHA-256 后原子重命名。
// progress 可为 nil；下载失败或校验不通过时不会留下半截模型文件。
func EnsureModel(ctx context.Context, target string, progress func(downloaded, total int64)) error {
	if strings.TrimSpace(target) == "" {
		p, err := DefaultModelTarget()
		if err != nil {
			return err
		}
		target = p
	}
	if ok, _ := fileMatchesSHA256(target, modelSHA256); ok {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return fmt.Errorf("cannot create model dir: %w", err)
	}

	url := strings.TrimSpace(os.Getenv(EnvModelURL))
	if url == "" {
		url = ModelURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "summaryboyk")
	client := &http.Client{Timeout: 0} // 大文件下载：由 ctx 控制超时/取消
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("下载模型失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("下载模型失败：HTTP %d", resp.StatusCode)
	}

	tmp := target + ".part"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("cannot write model: %w", err)
	}
	h := sha256.New()
	w := &progressWriter{writer: io.MultiWriter(f, h), total: resp.ContentLength, progress: progress}
	_, copyErr := io.Copy(w, resp.Body)
	closeErr := f.Close()
	if copyErr != nil {
		os.Remove(tmp)
		return fmt.Errorf("下载模型失败：%w", copyErr)
	}
	if closeErr != nil {
		os.Remove(tmp)
		return fmt.Errorf("cannot write model: %w", closeErr)
	}
	if got := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(got, modelSHA256) {
		os.Remove(tmp)
		return fmt.Errorf("模型校验失败：SHA-256 = %s，期望 %s", got, modelSHA256)
	}
	if err := os.Rename(tmp, target); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// EnvModelURL 是覆盖模型下载地址的环境变量名（测试或镜像用）。
const EnvModelURL = "SUMMARYBOYK_WHISPER_MODEL_URL"

// modelSHA256 是下载校验期望值；包级变量便于测试替换。
var modelSHA256 = ModelSHA256

func fileMatchesSHA256(path, want string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return false, err
	}
	return strings.EqualFold(hex.EncodeToString(h.Sum(nil)), want), nil
}

type progressWriter struct {
	writer   io.Writer
	total    int64
	written  int64
	last     int64
	progress func(downloaded, total int64)
}

func (w *progressWriter) Write(p []byte) (int, error) {
	n, err := w.writer.Write(p)
	w.written += int64(n)
	// 每 8 MiB 回报一次进度，避免刷屏。
	if w.progress != nil && (w.written-w.last >= 8<<20 || w.written == w.total) {
		w.last = w.written
		w.progress(w.written, w.total)
	}
	return n, err
}

// ResolveModel 按 opts.Model > SUMMARYBOYK_WHISPER_MODEL > 默认路径 解析模型并确认文件存在。
func ResolveModel(opts Options) (string, error) {
	if p := strings.TrimSpace(opts.Model); p != "" {
		if err := checkModelFile(p); err != nil {
			return "", err
		}
		return p, nil
	}
	if p := strings.TrimSpace(os.Getenv(EnvModel)); p != "" {
		if err := checkModelFile(p); err != nil {
			return "", err
		}
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("cannot determine home dir: %w", err)
	}
	p := DefaultModelPath(home)
	if err := checkModelFile(p); err != nil {
		return "", err
	}
	return p, nil
}

func checkModelFile(path string) error {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return fmt.Errorf(
			"whisper 模型文件不存在：%s\n"+
				"下载模型（约 574MB）：\n"+
				"  curl -L -o %q %s\n"+
				"或用环境变量 %s 指向已有的 .bin 模型",
			path, path, ModelURL, EnvModel,
		)
	}
	return nil
}

// 包级变量便于测试覆盖；launchd 启动的进程 PATH 可能不含 Homebrew。
var fallbackDirs = []string{"/opt/homebrew/bin", "/usr/local/bin"}

// ResolveBinary 返回外部二进制路径；找不到时给出安装引导。
func ResolveBinary(name, configured string) (string, error) {
	if p := strings.TrimSpace(configured); p != "" {
		if err := checkExecutable(p); err != nil {
			return "", fmt.Errorf("%s not executable: %s", name, p)
		}
		return p, nil
	}
	if p, err := exec.LookPath(name); err == nil {
		return p, nil
	}
	for _, dir := range fallbackDirs {
		candidate := filepath.Join(dir, name)
		if err := checkExecutable(candidate); err == nil {
			return candidate, nil
		}
	}
	switch name {
	case "whisper-cli":
		return "", fmt.Errorf(
			"转录需要 whisper-cli（whisper.cpp），但未找到。\n"+
				"  安装：brew install whisper-cpp\n"+
				"  下载模型（约 574MB）：curl -L -o \"$HOME/Library/Application Support/summaryboyk/models/%s\" %s\n"+
				"  或用环境变量 %s 指向已有的 .bin 模型",
			DefaultModelFile, ModelURL, EnvModel)
	case "ffmpeg":
		return "", fmt.Errorf("ffmpeg 未安装（需要抽取音频流）：\n  brew install ffmpeg")
	default:
		return "", fmt.Errorf("%s not found in PATH", name)
	}
}

func checkExecutable(p string) error {
	info, err := os.Stat(p)
	if err != nil {
		return err
	}
	if info.IsDir() || info.Mode()&0o111 == 0 {
		return fmt.Errorf("not executable")
	}
	return nil
}

// Audio 把视频/音频文件转成带时间戳的转录文本。
// 流程：ffmpeg 抽 16 kHz 单声道 wav → whisper-cli -l auto -oj → 解析 JSON。
func Audio(ctx context.Context, inputPath string, opts Options) (*summary.Transcript, error) {
	if strings.TrimSpace(inputPath) == "" {
		return nil, fmt.Errorf("input path is empty")
	}
	info, err := os.Stat(inputPath)
	if err != nil || info.IsDir() {
		return nil, fmt.Errorf("input file not found: %s", inputPath)
	}
	ffmpeg, err := ResolveBinary("ffmpeg", opts.FFmpeg)
	if err != nil {
		return nil, err
	}
	whisper, err := ResolveBinary("whisper-cli", opts.Whisper)
	if err != nil {
		return nil, err
	}
	model, err := ResolveModel(opts)
	if err != nil {
		return nil, err
	}
	lang := strings.TrimSpace(opts.Language)
	if lang == "" {
		lang = "auto"
	}

	tmpDir, err := os.MkdirTemp("", "summaryboyk-transcribe-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)

	wav := filepath.Join(tmpDir, "audio.wav")
	// -vn：丢弃视频流；16k 单声道是 whisper 的输入格式。
	ff := exec.CommandContext(ctx, ffmpeg, "-y", "-loglevel", "error", "-i", inputPath, "-vn", "-ar", "16000", "-ac", "1", "-f", "wav", wav)
	if out, err := ff.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("ffmpeg 抽取音频失败：%w: %s", err, tailText(string(out), 300))
	}

	outBase := filepath.Join(tmpDir, "out")
	wc := exec.CommandContext(ctx, whisper, "-m", model, "-f", wav, "-l", lang, "-oj", "-of", outBase, "-np")
	if out, err := wc.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("whisper-cli 转录失败：%w: %s", err, tailText(string(out), 500))
	}

	data, err := os.ReadFile(outBase + ".json")
	if err != nil {
		return nil, fmt.Errorf("whisper-cli 未生成转录 JSON：%w", err)
	}
	return ParseWhisperJSON(data)
}

type whisperJSON struct {
	Result struct {
		Language string `json:"language"`
	} `json:"result"`
	Transcription []struct {
		Offsets struct {
			From int `json:"from"`
			To   int `json:"to"`
		} `json:"offsets"`
		Text string `json:"text"`
	} `json:"transcription"`
}

// ParseWhisperJSON 解析 whisper-cli -oj 的输出为 Transcript。
// offsets 单位是毫秒，转换为秒；空文本片段会被丢弃。
func ParseWhisperJSON(data []byte) (*summary.Transcript, error) {
	var raw whisperJSON
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("invalid whisper JSON: %w", err)
	}
	out := &summary.Transcript{
		Language: strings.TrimSpace(raw.Result.Language),
		Segments: make([]summary.TranscriptSeg, 0, len(raw.Transcription)),
	}
	lines := make([]string, 0, len(raw.Transcription))
	for _, seg := range raw.Transcription {
		text := strings.TrimSpace(seg.Text)
		if text == "" {
			continue
		}
		out.Segments = append(out.Segments, summary.TranscriptSeg{
			Start: float64(seg.Offsets.From) / 1000,
			End:   float64(seg.Offsets.To) / 1000,
			Text:  text,
		})
		lines = append(lines, text)
	}
	out.Text = strings.Join(lines, "\n")
	if strings.TrimSpace(out.Text) == "" {
		return nil, fmt.Errorf("音频中没有识别出任何文本（可能是静音或语言不受支持）")
	}
	return out, nil
}

// PromptText 把转录结果转成给 LLM 的正文。
// includeTimestamps 为 false 时直接用纯文本；为 true 时按时间窗口聚合成段落，每段以 [mm:ss] 开头，
// 让模型能在要点里引用时间（配合 opts.IncludeTimestamps）。
func PromptText(tr *summary.Transcript, includeTimestamps bool, blockSeconds int) string {
	if tr == nil {
		return ""
	}
	if !includeTimestamps {
		return tr.Text
	}
	if blockSeconds <= 0 {
		blockSeconds = 30
	}
	var b strings.Builder
	var cur strings.Builder
	var blockStart float64
	hasBlock := false
	flush := func() {
		text := strings.TrimSpace(cur.String())
		cur.Reset()
		if text == "" {
			return
		}
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString("[" + FormatTimestamp(blockStart) + "] " + text)
	}
	for _, seg := range tr.Segments {
		text := strings.TrimSpace(seg.Text)
		if text == "" {
			continue
		}
		if !hasBlock {
			hasBlock = true
			blockStart = seg.Start
		}
		if seg.Start-blockStart >= float64(blockSeconds) {
			flush()
			blockStart = seg.Start
		}
		if cur.Len() > 0 {
			// 中文片段直接相接，英文等用空格分开。
			if needSpaceBetween(cur.String(), text) {
				cur.WriteString(" ")
			}
		}
		cur.WriteString(text)
	}
	flush()
	if b.Len() == 0 {
		return tr.Text
	}
	return b.String()
}

func needSpaceBetween(prev, next string) bool {
	if prev == "" || next == "" {
		return false
	}
	pr := []rune(prev)
	nr := []rune(next)
	if len(pr) == 0 || len(nr) == 0 {
		return false
	}
	return isASCIIWord(pr[len(pr)-1]) && isASCIIWord(nr[0])
}

func isASCIIWord(r rune) bool {
	return r < 128 && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9')
}

// FormatTimestamp 把秒数格式化为 mm:ss（>=1 小时为 h:mm:ss）。
func FormatTimestamp(seconds float64) string {
	total := int(seconds)
	if total < 0 {
		total = 0
	}
	h := total / 3600
	m := (total % 3600) / 60
	s := total % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%02d:%02d", m, s)
}

func tailText(s string, n int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return "…" + string(r[len(r)-n:])
}
