// summaryboyk 是 SummaryBOYK 的 Go 核心 CLI。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"summaryboyk/internal/batch"
	"summaryboyk/internal/config"
	"summaryboyk/internal/extract"
	"summaryboyk/internal/features"
	"summaryboyk/internal/httpapi"
	"summaryboyk/internal/llm"
	"summaryboyk/internal/markdown"
	"summaryboyk/internal/ocr"
	"summaryboyk/internal/service"
	"summaryboyk/internal/setup"
	"summaryboyk/internal/summary"
	"summaryboyk/internal/transcribe"
	"summaryboyk/internal/tui"
)

func main() {
	args := os.Args[1:]
	if len(args) == 0 {
		usage()
		os.Exit(2)
	}
	cmd, rest := args[0], args[1:]

	var err error
	switch cmd {
	case "check":
		err = runCheck(rest)
	case "summarize":
		err = runSummarize(rest)
	case "serve":
		err = runServe(rest)
	case "batch":
		err = runBatch(rest)
	case "install":
		err = runInstall(rest)
	case "uninstall":
		err = runUninstall(rest)
	case "status":
		err = runStatus(rest)
	case "setup":
		err = runSetup(rest)
	case "help", "-h", "--help":
		usage()
		return
	default:
		fmt.Fprintf(os.Stderr, "Unknown command: %s\n", cmd)
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

// runCheck 验证 API 配置：打印脱敏后的配置并调用 GET /models（不消耗生成额度）。
func runCheck(args []string) error {
	var providerName string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--provider":
			if i+1 >= len(args) {
				return fmt.Errorf("missing value for --provider")
			}
			i++
			providerName = args[i]
		default:
			return fmt.Errorf("unknown option: %s", args[i])
		}
	}

	cfg, err := config.Load(providerName, nil)
	if err != nil {
		return err
	}
	fmt.Printf("provider: %s\n", cfg.Provider)
	fmt.Printf("baseURL:  %s\n", cfg.BaseURL)
	fmt.Printf("model:    %s\n", cfg.Model)
	fmt.Printf("apiKey:   %s (len %d)\n", config.MaskKey(cfg.APIKey), len(cfg.APIKey))
	fmt.Printf("config:   %s\n", config.DefaultConfigPath(currentEnv()))

	provider := llm.NewOpenAICompatible(cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	models, err := provider.ListModels(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("models:   %d available\n", len(models))
	for _, m := range models {
		if m == cfg.Model {
			fmt.Printf("OK: model %s is available\n", cfg.Model)
			return nil
		}
	}
	fmt.Printf("WARN: model %s not in /models list (continuing anyway)\n", cfg.Model)
	if len(models) > 0 {
		if len(models) > 10 {
			models = models[:10]
		}
		fmt.Printf("sample: %s\n", strings.Join(models, ", "))
	}
	return nil
}

// runSummarize 总结文本、HTML 或 URL，输出 Summary JSON 或 Markdown。
func runSummarize(args []string) error {
	opts := summary.DefaultOptions()
	var providerName, text, filePath, lang, pageURL, htmlText, baseURL, format, outPath string
	style := string(summary.StyleCondensed)
	format = "json"
	ocrFast := false

	value := func(i *int, name string) (string, error) {
		if *i+1 >= len(args) {
			return "", fmt.Errorf("missing value for %s", name)
		}
		*i++
		return args[*i], nil
	}
	for i := 0; i < len(args); i++ {
		var v string
		var err error
		switch args[i] {
		case "--provider":
			v, err = value(&i, "--provider")
			providerName = v
		case "--style":
			v, err = value(&i, "--style")
			style = v
		case "--language", "--lang":
			v, err = value(&i, "--language")
			lang = v
		case "--text":
			v, err = value(&i, "--text")
			text = v
		case "--file":
			v, err = value(&i, "--file")
			filePath = v
		case "--ocr-languages":
			v, err = value(&i, "--ocr-languages")
			if err == nil {
				opts.OCRLanguages = ocr.ParseLanguages(v)
			}
		case "--ocr-fast":
			ocrFast = true
		case "--html":
			v, err = value(&i, "--html")
			htmlText = v
		case "--url":
			v, err = value(&i, "--url")
			pageURL = v
		case "--base-url":
			v, err = value(&i, "--base-url")
			baseURL = v
		case "--format", "-f":
			v, err = value(&i, "--format")
			format = v
		case "--out", "-o":
			v, err = value(&i, "--out")
			outPath = v
		case "--chunk-size":
			v, err = value(&i, "--chunk-size")
			if err == nil {
				var n int
				if _, scanErr := fmt.Sscanf(v, "%d", &n); scanErr == nil && n > 0 {
					opts.ChunkSize = n
				}
			}
		default:
			return fmt.Errorf("unknown option: %s", args[i])
		}
		if err != nil {
			return err
		}
	}

	if style != string(summary.StyleCondensed) && style != string(summary.StyleOutline) {
		return fmt.Errorf("unknown style: %s", style)
	}
	if format != "json" && format != "markdown" && format != "md" {
		return fmt.Errorf("unknown format: %s (use json or markdown)", format)
	}
	opts.Style = summary.Style(style)
	opts.Language = lang

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
	defer cancel()

	// 输入归一化：text / html / url / image / video 五选一。
	var (
		kind       = "text"
		title      *string
		sourceURL  string
		transcript *summary.Transcript
		ocrResult  *summary.OCRResult
	)
	switch {
	case pageURL != "":
		extracted, err := extract.Fetch(ctx, pageURL, 30*time.Second)
		if err != nil {
			return err
		}
		text = extracted.Text
		kind = "html"
		sourceURL = pageURL
		if extracted.Title != "" {
			t := extracted.Title
			title = &t
		}
	case filePath != "" && isImageFile(filePath):
		if _, err := os.Stat(filePath); err != nil {
			return err
		}
		res, err := ocr.Recognize(ctx, filePath, ocr.Options{Languages: opts.OCRLanguages, Fast: ocrFast})
		if err != nil {
			return err
		}
		ocrResult = res
		text = res.Text
		kind = "screenshot"
		sourceURL = filePath
	case filePath != "" && isVideoFile(filePath):
		if _, err := os.Stat(filePath); err != nil {
			return err
		}
		tr, err := transcribe.Audio(ctx, filePath, transcribe.Options{})
		if err != nil {
			return err
		}
		transcript = tr
		text = transcribe.PromptText(tr, opts.IncludeTimestamps, 30)
		kind = "video"
		sourceURL = filePath
	case htmlText != "" || (filePath != "" && isHTMLFile(filePath)):
		if htmlText == "" {
			data, err := os.ReadFile(filePath)
			if err != nil {
				return err
			}
			htmlText = string(data)
		}
		var base *url.URL
		if baseURL != "" {
			parsed, err := url.Parse(baseURL)
			if err != nil {
				return fmt.Errorf("invalid --base-url: %w", err)
			}
			base = parsed
		}
		extracted, err := extract.FromHTML(htmlText, base)
		if err != nil {
			return err
		}
		text = extracted.Text
		kind = "html"
		sourceURL = baseURL
		if extracted.Title != "" {
			t := extracted.Title
			title = &t
		}
	default:
		if filePath != "" {
			data, err := os.ReadFile(filePath)
			if err != nil {
				return err
			}
			text = string(data)
		}
	}
	if strings.TrimSpace(text) == "" {
		return fmt.Errorf("input is empty (use --text, --file, --html or --url)")
	}

	provider, err := llm.New(providerName, nil)
	if err != nil {
		return err
	}
	s := summary.New(provider)
	result, err := s.Summarize(ctx, summary.Input{Kind: kind, Text: text, Title: title, Transcript: transcript, OCR: ocrResult}, opts)
	if err != nil {
		return err
	}

	var output string
	if format == "markdown" || format == "md" {
		output = markdown.Render(result, markdown.Options{
			SourceURL:     sourceURL,
			IncludeFooter: true,
		})
	} else {
		data, err := json.MarshalIndent(result, "", "  ")
		if err != nil {
			return err
		}
		output = string(data) + "\n"
	}

	if outPath != "" {
		if dir := filepath.Dir(outPath); dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
		}
		if err := os.WriteFile(outPath, []byte(output), 0o644); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "written: %s\n", outPath)
		return nil
	}
	fmt.Print(output)
	return nil
}

func isHTMLFile(path string) bool {
	lower := strings.ToLower(path)
	return strings.HasSuffix(lower, ".html") || strings.HasSuffix(lower, ".htm") || strings.HasSuffix(lower, ".xhtml")
}

// isImageFile 判断路径是否是需要 OCR 的图片文件（交给系统 Vision 框架）。
func isImageFile(path string) bool {
	lower := strings.ToLower(path)
	for _, ext := range []string{".png", ".jpg", ".jpeg", ".heic", ".heif", ".tif", ".tiff", ".bmp", ".webp", ".gif"} {
		if strings.HasSuffix(lower, ext) {
			return true
		}
	}
	return false
}

// isVideoFile 判断路径是否是需要转录的视频/音频文件（交给 ffmpeg + whisper-cli）。
func isVideoFile(path string) bool {
	lower := strings.ToLower(path)
	for _, ext := range []string{".mp4", ".mov", ".m4v", ".mkv", ".webm", ".avi", ".flv", ".ts", ".m4a", ".mp3", ".wav", ".aac", ".flac", ".ogg"} {
		if strings.HasSuffix(lower, ext) {
			return true
		}
	}
	return false
}

// runServe 启动本地 HTTP 服务。默认只绑定 127.0.0.1，不向局域网暴露主机与 API key。
func runServe(args []string) error {
	port := 8787
	host := "127.0.0.1"
	var providerName string
	value := func(i *int, name string) (string, error) {
		if *i+1 >= len(args) {
			return "", fmt.Errorf("missing value for %s", name)
		}
		*i++
		return args[*i], nil
	}
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--port":
			v, err := value(&i, "--port")
			if err != nil {
				return err
			}
			var n int
			if _, scanErr := fmt.Sscanf(v, "%d", &n); scanErr != nil || n <= 0 || n > 65535 {
				return fmt.Errorf("invalid --port: %s", v)
			}
			port = n
		case "--host":
			v, err := value(&i, "--host")
			if err != nil {
				return err
			}
			host = v
		case "--provider":
			v, err := value(&i, "--provider")
			if err != nil {
				return err
			}
			providerName = v
		default:
			return fmt.Errorf("unknown option: %s", args[i])
		}
	}

	provider, err := llm.New(providerName, nil)
	if err != nil {
		return err
	}

	addr := net.JoinHostPort(host, fmt.Sprintf("%d", port))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("cannot listen on %s: %w", addr, err)
	}

	srv := &http.Server{
		Handler:           httpapi.NewHandler(provider),
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	fmt.Printf("SummaryBOYK Go server listening on http://%s (provider=%s, model=%s)\n", addr, provider.Name(), provider.Model())
	if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}

// runBatch 批量总结一个文件（或 stdin）里的链接：默认走 TUI，--no-tui 走纯文本。
func runBatch(args []string) error {
	opts := summary.DefaultOptions()
	var providerName, filePath, lang, exportDir, style string
	style = string(summary.StyleCondensed)
	concurrency := 2
	plain := false
	var outPath string

	value := func(i *int, name string) (string, error) {
		if *i+1 >= len(args) {
			return "", fmt.Errorf("missing value for %s", name)
		}
		*i++
		return args[*i], nil
	}
	for i := 0; i < len(args); i++ {
		var v string
		var err error
		switch args[i] {
		case "--provider":
			v, err = value(&i, "--provider")
			providerName = v
		case "--style":
			v, err = value(&i, "--style")
			style = v
		case "--language", "--lang":
			v, err = value(&i, "--language")
			lang = v
		case "--concurrency":
			v, err = value(&i, "--concurrency")
			if err == nil {
				var n int
				if _, scanErr := fmt.Sscanf(v, "%d", &n); scanErr == nil && n > 0 {
					concurrency = n
				}
			}
		case "--chunk-size":
			v, err = value(&i, "--chunk-size")
			if err == nil {
				var n int
				if _, scanErr := fmt.Sscanf(v, "%d", &n); scanErr == nil && n > 0 {
					opts.ChunkSize = n
				}
			}
		case "--out", "-o":
			v, err = value(&i, "--out")
			outPath = v
		case "--export-dir":
			v, err = value(&i, "--export-dir")
			exportDir = v
		case "--no-tui", "--plain":
			plain = true
		case "-":
			filePath = ""
		default:
			if strings.HasPrefix(args[i], "-") {
				return fmt.Errorf("unknown option: %s", args[i])
			}
			if filePath != "" {
				return fmt.Errorf("unexpected argument: %s", args[i])
			}
			filePath = args[i]
		}
		if err != nil {
			return err
		}
	}
	if style != string(summary.StyleCondensed) && style != string(summary.StyleOutline) {
		return fmt.Errorf("unknown style: %s", style)
	}
	opts.Style = summary.Style(style)
	opts.Language = lang

	var inputText string
	if filePath != "" && filePath != "-" {
		data, err := os.ReadFile(filePath)
		if err != nil {
			return err
		}
		inputText = string(data)
	} else {
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			return err
		}
		inputText = string(data)
	}
	urls := batch.ExtractURLs(inputText)
	if len(urls) == 0 {
		return fmt.Errorf("no URLs found in input")
	}

	provider, err := llm.New(providerName, nil)
	if err != nil {
		return err
	}
	runner := batch.NewRunner(summary.New(provider), opts, concurrency)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	events := runner.Run(ctx, urls)

	if plain {
		return runBatchPlain(ctx, runner, urls, events, exportDir, outPath)
	}

	if exportDir == "" {
		exportDir = tui.ExportDir()
	}
	model := tui.NewModel(ctx, runner, urls, events, exportDir)
	p := tea.NewProgram(model, tea.WithAltScreen())
	_, err = p.Run()
	return err
}

// runBatchPlain 是不带 TUI 的顺序输出模式：适合重定向到文件或管道。
func runBatchPlain(ctx context.Context, runner *batch.Runner, urls []string, events <-chan batch.Event, exportDir, outPath string) error {
	jobs := make([]batch.Job, len(urls))
	for i, u := range urls {
		jobs[i] = batch.Job{URL: u, Status: batch.StatusPending}
	}
	for ev := range events {
		if ev.Index >= 0 && ev.Index < len(jobs) {
			jobs[ev.Index] = ev.Job
		}
		switch ev.Job.Status {
		case batch.StatusDone:
			j := ev.Job
			title := j.Title
			if title == "" && j.Summary != nil && j.Summary.Title != nil {
				title = *j.Summary.Title
			}
			if title == "" {
				title = j.URL
			}
			fmt.Printf("[%d/%d] ✔ %s\n", ev.Index+1, len(jobs), title)
			if j.Summary != nil {
				fmt.Println(markdown.Render(*j.Summary, markdown.Options{SourceURL: j.URL, IncludeFooter: true}))
			}
		case batch.StatusFailed:
			fmt.Printf("[%d/%d] ✘ %s\n    %s\n", ev.Index+1, len(jobs), ev.Job.URL, ev.Job.Err)
		}
	}
	_ = ctx

	totals := batch.Aggregate(jobs)
	fmt.Printf("\n完成 %d / %d，失败 %d，共 %d tokens", totals.Done, totals.Total, totals.Failed, totals.Tokens)
	if totals.HasCost {
		fmt.Printf("，≈ ¥%.4f", totals.CostCNY)
	}
	fmt.Println()

	if outPath != "" {
		if dir := filepath.Dir(outPath); dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
		}
		var b strings.Builder
		for i, j := range jobs {
			if j.Summary == nil {
				continue
			}
			if b.Len() > 0 {
				b.WriteString("\n\n---\n\n")
			}
			b.WriteString(strings.TrimRight(markdown.Render(*j.Summary, markdown.Options{SourceURL: j.URL, IncludeFooter: true}), "\n"))
			_ = i
		}
		if err := os.WriteFile(outPath, []byte(b.String()+"\n"), 0o644); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "written: %s\n", outPath)
	}
	return nil
}

// runInstall 把当前二进制安装为 macOS LaunchAgent 常驻服务。
// 流程：检查/引导密钥 → 复制二进制 → 写 plist → launchctl bootstrap → 探测 /health。
func runInstall(args []string) error {
	port := 8787
	host := "127.0.0.1"
	var providerName, apiKey, featuresRaw string
	featuresSet := false
	value := func(i *int, name string) (string, error) {
		if *i+1 >= len(args) {
			return "", fmt.Errorf("missing value for %s", name)
		}
		*i++
		return args[*i], nil
	}
	for i := 0; i < len(args); i++ {
		var v string
		var err error
		switch args[i] {
		case "--port":
			v, err = value(&i, "--port")
			if err == nil {
				var n int
				if _, scanErr := fmt.Sscanf(v, "%d", &n); scanErr != nil || n <= 0 || n > 65535 {
					return fmt.Errorf("invalid --port: %s", v)
				}
				port = n
			}
		case "--host":
			v, err = value(&i, "--host")
			if err == nil {
				host = v
			}
		case "--provider":
			v, err = value(&i, "--provider")
			if err == nil {
				providerName = strings.TrimSpace(v)
			}
		case "--api-key":
			v, err = value(&i, "--api-key")
			if err == nil {
				apiKey = strings.TrimSpace(v)
			}
		case "--features":
			v, err = value(&i, "--features")
			if err == nil {
				featuresRaw = v
				featuresSet = true
			}
		default:
			return fmt.Errorf("unknown option: %s", args[i])
		}
		if err != nil {
			return err
		}
	}

	env := currentEnv()
	cfgPath := config.DefaultConfigPath(env)
	fileCfg, err := config.ReadFile(cfgPath)
	if err != nil {
		return err
	}

	provider := providerName
	if provider == "" {
		provider = strings.TrimSpace(env["SUMMARYBOYK_PROVIDER"])
	}
	if provider == "" {
		provider = strings.TrimSpace(fileCfg.Provider)
	}
	if provider == "" {
		// 项目偏好：LLM 优先 DeepSeek；可用 --provider 覆盖。
		provider = "deepseek"
	}
	provider = strings.ToLower(provider)
	if !config.IsKnownProvider(provider) {
		return fmt.Errorf("unsupported provider: %s", provider)
	}

	cfgDirty := false
	if providerName != "" || fileCfg.Provider == "" {
		if fileCfg.Provider != provider {
			fileCfg.Provider = provider
			cfgDirty = true
		}
	}
	if apiKey != "" && fileCfg.APIKey != apiKey {
		fileCfg.APIKey = apiKey
		cfgDirty = true
	}
	if featuresSet {
		picked, ferr := features.ParseList(featuresRaw)
		if ferr != nil {
			return ferr
		}
		if !sameStrings(fileCfg.Features, picked) {
			fileCfg.Features = picked
			cfgDirty = true
		}
	}

	// 密钥引导：LaunchAgent 不继承当前 shell 的环境变量，
	// 所以服务能读到的密钥只能来自配置文件或 codewhale auth。
	if _, err := config.Load(provider, envWithoutAPIKeys(env)); err != nil {
		if !errors.Is(err, config.ErrMissingKey) {
			return err
		}
		if shellCfg, shellErr := config.Load(provider, env); shellErr == nil {
			// 当前 shell 环境变量里有密钥，但 LaunchAgent 看不到：写入配置文件（0600）。
			if fileCfg.APIKey != shellCfg.APIKey {
				fileCfg.APIKey = shellCfg.APIKey
				cfgDirty = true
			}
			fmt.Printf("API key 来自当前环境，已写入 %s（0600）；LaunchAgent 不继承 shell 环境变量\n", cfgPath)
		} else if setup.IsTerminal(os.Stdin.Fd()) {
			w := &setup.Wizard{
				Verify:         func(p, k string) error { return setup.VerifyKey(p, k, fileCfg.BaseURL) },
				InstallFeature: func(ctx context.Context, name string) error { return features.Install(ctx, name, os.Stderr) },
				Out:            os.Stderr,
			}
			res, werr := w.Run(setup.Options{
				Provider:    provider,
				ConfigPath:  cfgPath,
				File:        fileCfg,
				AskFeatures: !featuresSet,
				FeaturesSet: featuresSet,
				Features:    fileCfg.Features,
			})
			if werr != nil {
				if errors.Is(werr, setup.ErrCancelled) {
					return fmt.Errorf("已取消，未安装")
				}
				return werr
			}
			fileCfg = res.File
			cfgDirty = false
		} else {
			return fmt.Errorf("missing API key: 请设置 %s 环境变量/登录 codewhale auth，或用 --api-key 传入，或先运行 summaryboyk setup", presetEnvKey(provider))
		}
	}
	if cfgDirty {
		if err := config.Save(cfgPath, fileCfg); err != nil {
			return err
		}
	}
	// 命令行 / 配置里启用的功能：把缺失依赖提示出来（不自动安装，避免 install 隐藏长时间网络/brew 操作）。
	for _, name := range fileCfg.Features {
		if hint := features.InstallHint(name); hint != "" {
			fmt.Fprintf(os.Stderr, "注意：功能 %s 依赖未就绪：\n%s\n  可运行 summaryboyk setup 或手动安装。\n", name, hint)
		}
	}

	exe, err := resolveExecutable()
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	return installService(home, exe, provider, host, port)
}

// resolveExecutable 返回当前二进制的真实路径（解开符号链接）。
func resolveExecutable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if real, evalErr := filepath.EvalSymlinks(exe); evalErr == nil {
		return real, nil
	}
	return exe, nil
}

// installService 复制二进制、写 LaunchAgent 并确认健康检查通过，打印安装摘要。
func installService(home, exe, provider, host string, port int) error {
	mgr := service.NewManager(home)
	res, err := mgr.Install(exe, service.Spec{Home: home, Provider: provider, Host: host, Port: port})
	if err != nil {
		return err
	}

	fmt.Printf("installed: %s\n", service.Label)
	fmt.Printf("provider:  %s\n", provider)
	fmt.Printf("binary:    %s\n", res.BinaryPath)
	fmt.Printf("plist:     %s\n", res.PlistPath)
	fmt.Printf("logs:      %s\n", res.StdoutLog)
	if res.PID > 0 {
		fmt.Printf("pid:       %d\n", res.PID)
	}
	fmt.Printf("health:    ok (http://%s/health)\n", net.JoinHostPort(displayHost(host), fmt.Sprint(port)))
	if port != 8787 {
		fmt.Printf("注意：userscript 默认连接 8787；改端口需同步修改 userscripts/src/main.js 的 SERVICE 并重建脚本\n")
	}
	return nil
}

// runSetup 运行交互式配置向导：选 provider → 输入/验证 API key → 选择可选功能（OCR / 视频提取音频）→ 保存配置 → 可选安装常驻服务。
func runSetup(args []string) error {
	port := 8787
	host := "127.0.0.1"
	var providerName, featuresRaw string
	noVerify, noInstall := false, false
	featuresSet := false
	value := func(i *int, name string) (string, error) {
		if *i+1 >= len(args) {
			return "", fmt.Errorf("missing value for %s", name)
		}
		*i++
		return args[*i], nil
	}
	for i := 0; i < len(args); i++ {
		var v string
		var err error
		switch args[i] {
		case "--provider":
			v, err = value(&i, "--provider")
			if err == nil {
				providerName = strings.TrimSpace(v)
			}
		case "--port":
			v, err = value(&i, "--port")
			if err == nil {
				var n int
				if _, scanErr := fmt.Sscanf(v, "%d", &n); scanErr != nil || n <= 0 || n > 65535 {
					return fmt.Errorf("invalid --port: %s", v)
				}
				port = n
			}
		case "--host":
			v, err = value(&i, "--host")
			if err == nil {
				host = v
			}
		case "--no-verify":
			noVerify = true
		case "--no-install":
			noInstall = true
		case "--features":
			v, err = value(&i, "--features")
			if err == nil {
				featuresRaw = v
				featuresSet = true
			}
		default:
			return fmt.Errorf("unknown option: %s", args[i])
		}
		if err != nil {
			return err
		}
	}
	if !setup.IsTerminal(os.Stdin.Fd()) {
		return fmt.Errorf("setup 需要交互终端（TTY）；非交互场景请用环境变量或配置文件")
	}

	env := currentEnv()
	cfgPath := config.DefaultConfigPath(env)
	fileCfg, err := config.ReadFile(cfgPath)
	if err != nil {
		return err
	}
	provider := providerName
	if provider == "" {
		provider = strings.TrimSpace(env["SUMMARYBOYK_PROVIDER"])
	}
	if provider == "" {
		provider = strings.TrimSpace(fileCfg.Provider)
	}
	if provider == "" {
		provider = "deepseek"
	}
	provider = strings.ToLower(provider)
	if !config.IsKnownProvider(provider) {
		return fmt.Errorf("unsupported provider: %s", provider)
	}

	w := &setup.Wizard{
		Verify:         func(p, k string) error { return setup.VerifyKey(p, k, fileCfg.BaseURL) },
		InstallFeature: func(ctx context.Context, name string) error { return features.Install(ctx, name, os.Stdout) },
		Out:            os.Stdout,
	}
	var forcedFeatures []string
	if featuresSet {
		forcedFeatures, err = features.ParseList(featuresRaw)
		if err != nil {
			return err
		}
	}
	res, err := w.Run(setup.Options{
		Provider:    provider,
		AskProvider: providerName == "",
		ConfigPath:  cfgPath,
		File:        fileCfg,
		SkipVerify:  noVerify,
		AskFeatures: !featuresSet,
		FeaturesSet: featuresSet,
		Features:    forcedFeatures,
		AskInstall:  !noInstall,
	})
	if err != nil {
		if errors.Is(err, setup.ErrCancelled) {
			return fmt.Errorf("已取消")
		}
		return err
	}
	if !res.Install {
		fmt.Println("未安装常驻服务；之后可用 summaryboyk install 安装，或 summaryboyk serve 前台启动")
		return nil
	}
	exe, err := resolveExecutable()
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	return installService(home, exe, res.Provider, host, port)
}

// runUninstall 停止并删除 LaunchAgent 与安装的二进制。
func runUninstall(args []string) error {
	purge := false
	for _, a := range args {
		switch a {
		case "--purge-logs":
			purge = true
		default:
			return fmt.Errorf("unknown option: %s", a)
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	mgr := service.NewManager(home)
	if err := mgr.Uninstall(purge); err != nil {
		return err
	}
	fmt.Printf("uninstalled: %s\n", service.Label)
	if purge {
		fmt.Printf("removed logs: %s\n", service.LogDir(home))
	} else {
		fmt.Printf("logs kept: %s（--purge-logs 可一并删除）\n", service.LogDir(home))
	}
	return nil
}

// runStatus 打印常驻服务的安装与健康状态。
func runStatus(args []string) error {
	port := 8787
	host := "127.0.0.1"
	value := func(i *int, name string) (string, error) {
		if *i+1 >= len(args) {
			return "", fmt.Errorf("missing value for %s", name)
		}
		*i++
		return args[*i], nil
	}
	for i := 0; i < len(args); i++ {
		var v string
		var err error
		switch args[i] {
		case "--port":
			v, err = value(&i, "--port")
			if err == nil {
				var n int
				if _, scanErr := fmt.Sscanf(v, "%d", &n); scanErr != nil || n <= 0 || n > 65535 {
					return fmt.Errorf("invalid --port: %s", v)
				}
				port = n
			}
		case "--host":
			v, err = value(&i, "--host")
			if err == nil {
				host = v
			}
		default:
			return fmt.Errorf("unknown option: %s", args[i])
		}
		if err != nil {
			return err
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	mgr := service.NewManager(home)
	st := mgr.Status(host, port)

	binaryState := "missing"
	if st.BinaryInstalled {
		binaryState = "installed"
	}
	plistState := "missing"
	if st.PlistPresent {
		plistState = "present"
	}
	fmt.Printf("label:   %s\n", service.Label)
	fmt.Printf("binary:  %s (%s)\n", service.BinaryPath(home), binaryState)
	fmt.Printf("plist:   %s (%s)\n", service.PlistPath(home), plistState)
	if st.Loaded {
		fmt.Printf("launchd: loaded (pid %d)\n", st.PID)
	} else {
		fmt.Printf("launchd: not loaded\n")
	}
	if st.Healthy {
		fmt.Printf("health:  ok (http://%s/health)\n", net.JoinHostPort(displayHost(host), fmt.Sprint(port)))
	} else {
		fmt.Printf("health:  unavailable (%s)\n", st.HealthErr)
	}
	return nil
}

// sameStrings 比较两个字符串切片是否等长且逐项相等（nil 与空切片视为相等）。
func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// envWithoutAPIKeys 返回去掉所有密钥类环境变量的副本，
// 用来模拟 LaunchAgent 启动时的环境（它不继承 shell 的 export）。
func envWithoutAPIKeys(env map[string]string) map[string]string {
	out := make(map[string]string, len(env))
	for k, v := range env {
		switch k {
		case "SUMMARYBOYK_API_KEY", "DEEPSEEK_API_KEY", "OPENAI_API_KEY":
			continue
		}
		out[k] = v
	}
	return out
}

func presetEnvKey(provider string) string {
	switch strings.ToLower(provider) {
	case "deepseek":
		return "DEEPSEEK_API_KEY"
	default:
		return "OPENAI_API_KEY"
	}
}

// displayHost 把通配监听地址转成可访问的回环地址用于打印。
func displayHost(host string) string {
	if host == "" || host == "0.0.0.0" || host == "::" || host == "[::]" {
		return "127.0.0.1"
	}
	return host
}

func currentEnv() map[string]string {
	m := make(map[string]string)
	for _, kv := range os.Environ() {
		if i := strings.IndexByte(kv, '='); i > 0 {
			m[kv[:i]] = kv[i+1:]
		}
	}
	return m
}

func usage() {
	fmt.Print(`Usage: summaryboyk <command> [options]

Commands:
  check       验证 API 配置（GET /models，不消耗生成额度）
  summarize   总结文本、HTML、URL、图片或视频/音频，输出 Summary JSON 或 Markdown
  serve       启动本地 HTTP 服务（默认 127.0.0.1:8787）
  batch       批量总结文件（或 stdin）里的链接：默认 TUI，--no-tui 纯文本
  install     安装为 macOS LaunchAgent 常驻服务（开机自启、崩溃重启）
  setup       交互式配置向导（TUI：选 provider → 输 key → 验证 → 选功能 → 存配置 → 可选安装）
  uninstall   停止并删除 LaunchAgent 与安装的二进制
  status      查看常驻服务的安装与健康状态
  help        显示帮助

setup options:
  --provider deepseek|openai   直接指定 provider（跳过选择步骤）
  --features LIST              可选功能逗号分隔：ocr,video-audio（跳过多选）
  --host ADDR                  监听地址（默认 127.0.0.1）
  --port N                     监听端口（默认 8787）
  --no-verify                  跳过 GET /models 验证
  --no-install                 末尾不询问是否安装常驻服务

install options:
  --provider deepseek|openai   写入配置的 provider（默认沿用已有配置，否则 deepseek）
  --api-key KEY                写入配置的密钥（不建议留在 shell 历史里）
  --features LIST              可选功能逗号分隔：ocr,video-audio
  --host ADDR                  监听地址（默认 127.0.0.1）
  --port N                     监听端口（默认 8787）

可选功能（features）：
  ocr             图片 OCR（macOS 系统 Vision 框架，本机处理）
  video-audio     视频/音频提取音轨并转录（ffmpeg + whisper-cli + 模型）

uninstall options:
  --purge-logs                 同时删除日志目录 ~/Library/Logs/summaryboyk

status options:
  --host ADDR
  --port N

check options:
  --provider openai|deepseek

serve options:
  --port N                监听端口（默认 8787）
  --host ADDR             监听地址（默认 127.0.0.1；非本机地址会暴露主机）
  --provider openai|deepseek|mock

batch options:
  --provider openai|deepseek|mock
  --style condensed|outline
  --language zh-Hans|en|...
  --concurrency N         并发数（默认 2）
  --export-dir DIR        导出目录（默认 ~/Downloads/SummaryBOYK）
  --out FILE              --no-tui 时把全部结果合并写入该 Markdown 文件
  --no-tui, --plain       纯文本输出（适合管道/重定向）
  [FILE|-]                链接文件（每行一个 URL 或混合文本），省略或 - 时读 stdin

summarize options:
  --provider openai|deepseek|mock
  --style condensed|outline
  --language zh-Hans|en|...
  --text "..."            直接传入文本
  --file path             文本文件，.html/.htm（按 HTML 提取），图片（OCR：PNG/JPG/HEIC 等），或视频/音频（ffmpeg + whisper 转录）
  --ocr-languages LIST    图片 OCR 识别语言（逗号分隔，默认 zh-Hans,zh-Hant,en-US）
  --ocr-fast              OCR 使用快速识别级别（更快，精度略低）
  --html "..."            传入 HTML 字符串
  --url URL               抓取网页并用 Readability 提取正文后总结
  --base-url URL          --html 的相对链接解析基准
  --format json|markdown  输出格式（默认 json）
  --out path              写入文件（默认打印到 stdout）
  --chunk-size N

Environment:
  SUMMARYBOYK_API_KEY, SUMMARYBOYK_BASE_URL, SUMMARYBOYK_MODEL, SUMMARYBOYK_CONFIG,
  SUMMARYBOYK_PROVIDER, SUMMARYBOYK_NO_CODEWHALE_AUTH,
  SUMMARYBOYK_OCR_LANGUAGES, SUMMARYBOYK_WHISPER_MODEL, SUMMARYBOYK_WHISPER_MODEL_URL
`)
}
