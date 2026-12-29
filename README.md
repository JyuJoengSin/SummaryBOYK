# SummaryBOYK

面向网页文本与文章的压缩式总结工具：核心是一个 Go 程序，
通过 **CLI**、**本地 HTTP 服务** 和 **Safari Userscript** 三种入口暴露，可单独使用，也可作为更大 Workflow 的一环。

A compression-style summarizer for web pages and articles. The core is a single Go program
exposed through three entry points — **CLI**, **local HTTP service**, and **Safari Userscript** —
usable standalone or as one step in a larger workflow.

## 结构 / Structure

```
go/                               Go 核心（module summaryboyk，Go 1.24）
  cmd/summaryboyk/main.go          CLI：check / summarize / serve / batch / install / uninstall / status / setup
  internal/config                  配置解析（环境变量 → 配置文件 → codewhale auth）
  internal/llm                     LLMProvider 抽象、OpenAI 兼容 provider、MockProvider
  internal/pricing                 DeepSeek 官方价目估算（高峰/空闲）
  internal/extract                 Readability 正文提取 + URL 抓取
  internal/lang                    语言检测（外文先总结再翻译）
  internal/summary                 提示词、分块、两轮提纯、后处理去重、JSON 解析、视角修正
  internal/markdown                Summary → Markdown 渲染
  internal/httpapi                 GET /health、POST /summarize、POST /export（CORS）
  internal/transcribe              视频/音频转录：ffmpeg 抽音频 + whisper-cli（whisper.cpp）
  internal/service                 macOS LaunchAgent 常驻服务：install / uninstall / status
  internal/setup                   huh 交互式配置向导（provider / API key / 验证 / 安装）
  internal/batch                   批量调度：链接抽取、并发抓取+总结、汇总
  internal/tui                     bubbletea TUI（列表、全文、导出、费用）
userscripts/                      Safari Userscripts 入口（quoid/userscripts）
  summaryboyk.user.js             构建产物（内嵌 Readability）
  src/header.js                   元数据（@name @version @grant）
  src/main.js                     主体（Readability 提取、面板、GM 请求、导出）
  vendor/Readability.js           Mozilla Readability（Apache-2.0）
  build.sh                        拼接生成 summaryboyk.user.js
```

旧 Swift 实现已移除：项目已完全切换为 Go 核心 + Safari Userscripts。

The old Swift implementation has been removed: the project is fully on the Go core + Safari Userscripts.

## 快速开始 / Quick Start

```sh
cd go
go build -o summaryboyk ./cmd/summaryboyk
./summaryboyk check --provider deepseek        # 验证密钥与端点（GET /models，不消耗额度）
./summaryboyk serve --provider deepseek        # 前台启动本地服务 127.0.0.1:8787
./summaryboyk install --provider deepseek      # 或安装为 LaunchAgent 常驻服务（推荐）
```

### 交互式向导 / Interactive Setup（`setup`）

中文：
`summaryboyk setup` 在终端中依次：选提供方（DeepSeek 预选 / OpenAI 兼容）→ 输入 API key（掩码不回显，留空回车可保留已有 key）→
用 `GET /models` 验证（不消耗额度；失败可重试）→ 写入 `~/.config/summaryboyk/config.json`（目录 0700、文件 0600）→
询问是否安装为 LaunchAgent 常驻服务。共 3 次回车即可完成首次配置；`Ctrl+C` 可随时取消。
选项：`--provider` 跳过选提供方、`--no-verify` 跳过验证、`--no-install` 不问安装、`--host` / `--port`。
非交互终端（管道、脚本）会直接报错退出，请改用环境变量或配置文件。

English:
`summaryboyk setup` walks through, in the terminal: pick a provider (DeepSeek preselected / OpenAI-compatible) →
enter the API key (masked, no echo; press Enter to keep an existing key) → verify with `GET /models` (free; retry on failure) →
write `~/.config/summaryboyk/config.json` (dir 0700, file 0600) → ask whether to install the LaunchAgent.
Three Enter presses finish a first-time setup; `Ctrl+C` cancels at any point.
Options: `--provider` skips provider selection, `--no-verify` skips verification, `--no-install` skips the install question,
`--host` / `--port`. In a non-TTY (pipes, scripts) it exits with an error; use env vars or a config file instead.

### 常驻服务 / Background Service（`install` / `uninstall` / `status`）

中文：
`install` 把当前二进制复制到 `~/Library/Application Support/summaryboyk/bin/summaryboyk`，
写 `~/Library/LaunchAgents/com.summaryboyk.server.plist`（`RunAtLoad` + `KeepAlive`），
用 `launchctl bootstrap gui/<uid>` 载入并探测 `/health`。开机自启、崩溃自动拉起、不需要终端窗口，不需要 sudo。

English:
`install` copies the running binary to `~/Library/Application Support/summaryboyk/bin/summaryboyk`,
writes `~/Library/LaunchAgents/com.summaryboyk.server.plist` (`RunAtLoad` + `KeepAlive`),
loads it with `launchctl bootstrap gui/<uid>`, then probes `/health`. It starts at login, restarts on crash,
needs no terminal window and no sudo.

- 密钥引导：LaunchAgent 不继承 shell 环境变量。`install` 检测到密钥只在当前环境里时会写入 `~/.config/summaryboyk/config.json`（目录 0700、文件 0600）；
  都读不到且在交互终端下会进入与 `setup` 相同的 huh 向导（不显明文），否则报错退出。密钥来自 codewhale auth 或配置文件时不会动它。
  / Key bootstrapping: a LaunchAgent does not inherit shell environment variables. If the key exists only in the current
  environment, `install` writes it to `~/.config/summaryboyk/config.json` (dir 0700, file 0600). If it cannot be found
  and stdin is a terminal, `install` runs the same huh wizard as `setup` (key never shown in plaintext); otherwise it exits
  with an error. Keys coming from codewhale auth or the config file are left untouched.
- 端口被占（例如旧的 `serve` 正在跑）时 `install` 报错退出，先停掉占用进程。
  / If the port is occupied (e.g. an old `serve` is still running), `install` fails and asks you to stop it first.
- 启动后 5 秒内 `/health` 不可达会 `bootout` 并打印 `~/Library/Logs/summaryboyk/serve.err.log` 末尾，避免 KeepAlive 陷入重启循环。
  / If `/health` does not answer within 5 s, `install` calls `bootout` and prints the tail of
  `~/Library/Logs/summaryboyk/serve.err.log`, so KeepAlive does not spin in a restart loop.
- `summaryboyk status` 打印二进制/plist/launchd/health 四项状态；`summaryboyk uninstall` 卸载并保留日志，`--purge-logs` 一并删除。
  / `summaryboyk status` prints binary/plist/launchd/health state; `summaryboyk uninstall` removes the job and binary but
  keeps logs; add `--purge-logs` to delete them too.
- 改端口需同步改 `userscripts/src/main.js` 的 `SERVICE` 并重建脚本（默认 8787）。
  / Changing the port also requires updating `SERVICE` in `userscripts/src/main.js` and rebuilding the script (default 8787).

Safari 端：安装 [Userscripts](https://apps.apple.com/app/userscripts/id1463298887)（App Store），
把 `userscripts/summaryboyk.user.js` 复制进 Userscripts 的脚本目录，打开一次 Userscripts 弹窗刷新列表。

Safari side: install [Userscripts](https://apps.apple.com/app/userscripts/id1463298887) (App Store),
copy `userscripts/summaryboyk.user.js` into Userscripts' script directory, and open the Userscripts popup once to reload.

页面效果：右侧边缘中下部出现可拖动的「总结本页」按钮（拖动后位置会记住，避开页面自带按钮）；选中文字出现「总结选区」气泡；快捷键 Alt+Shift+S 有选区总结选区、否则总结整页；右上角面板展示标题、概述、要点、分节与本次消耗；「保存 Markdown」写入 `~/Downloads/SummaryBOYK/<标题>.md`。

On the page: a draggable "总结本页" (Summarize this page) button sits at the lower-right edge (drag to move it; the position is remembered per browser so it can dodge built-in page buttons); selecting text shows a "总结选区" (Summarize selection) bubble; Alt+Shift+S summarizes the selection, or the whole page when nothing is selected; the top-right panel shows title, abstract, key points, sections and the cost of the call; "保存 Markdown" (Save Markdown) writes `~/Downloads/SummaryBOYK/<title>.md`.

## 总结引擎 / Summarization Engine

所有引擎实现 `LLMProvider`，替换只需换 provider。**默认 provider 是 `deepseek`**（`DeepSeek API` 优先，见全局偏好）：

All engines implement `LLMProvider`; switching one is just a matter of picking another provider.
**The default provider is `deepseek`** (DeepSeek API preferred):

- `deepseek`：DeepSeek 官方端点（`https://api.deepseek.com`，默认模型 `deepseek-flash`）
  / official DeepSeek endpoint (`https://api.deepseek.com`, default model `deepseek-flash`)
- `openai`：任何 OpenAI 兼容端点（OpenAI、Kimi、Ollama 等），默认 `https://api.openai.com/v1` + `gpt-4o-mini`
  / any OpenAI-compatible endpoint (OpenAI, Kimi, Ollama, ...), default `https://api.openai.com/v1` + `gpt-4o-mini`
- `mock`：确定性测试桩，不联网
  / deterministic offline stub for tests

### 切换其他厂商 / Switching Providers

中文：要换到别的 token 商（如 OpenAI、Kimi、Ollama 或任何 OpenAI 兼容端点），无需改代码，
用三种方式之一覆盖默认值：

1. 命令行：`summaryboyk summarize --provider openai ...`（或 `serve` / `install` / `setup` 的 `--provider`）
2. 环境变量：`SUMMARYBOYK_PROVIDER=openai`（配合 `SUMMARYBOYK_BASE_URL` 与 `SUMMARYBOYK_MODEL` 指向自建/代理端点）
3. 配置文件：在 `~/.config/summaryboyk/config.json` 里改 `"provider"`（可选 `"baseURL"` `"model"` `"apiKey"`）

`setup` 向导里也会让你选 DeepSeek（预设）/ OpenAI 兼容。
新接入一家 OpenAI 兼容厂商：在 `go/internal/config/config.go` 的 `presets` 里加一条预设，
并在 `PresetFor` / `IsKnownProvider` 里登记即可（协议层 `OpenAICompatible` 无需改动）。

English: to switch to another token vendor (OpenAI, Kimi, Ollama, or any OpenAI-compatible endpoint), no code change
is needed — override the default in one of three ways:

1. CLI flag: `summaryboyk summarize --provider openai ...` (also `serve` / `install` / `setup`)
2. Env vars: `SUMMARYBOYK_PROVIDER=openai` (with `SUMMARYBOYK_BASE_URL` and `SUMMARYBOYK_MODEL` for custom endpoints)
3. Config file: change `"provider"` in `~/.config/summaryboyk/config.json` (optionally `"baseURL"` `"model"` `"apiKey"`)

The `setup` wizard also offers DeepSeek (preselected) / OpenAI-compatible.
To add a new OpenAI-compatible vendor, add a preset under `presets` in `go/internal/config/config.go` and register it in
`PresetFor` / `IsKnownProvider` (the `OpenAICompatible` client needs no change).

### 密钥与配置 / Keys and Configuration

密钥解析优先级（`deepseek` 与 `openai` 相同） / Key resolution order (same for `deepseek` and `openai`):

1. 环境变量 `SUMMARYBOYK_API_KEY` / env var `SUMMARYBOYK_API_KEY`
2. provider 惯用环境变量（`deepseek` 认 `DEEPSEEK_API_KEY`，`openai` 认 `OPENAI_API_KEY`）
   / provider-idiomatic env var (`DEEPSEEK_API_KEY` for `deepseek`, `OPENAI_API_KEY` for `openai`)
3. 配置文件 `~/.config/summaryboyk/config.json`（可用 `SUMMARYBOYK_CONFIG` 改路径）
   / config file `~/.config/summaryboyk/config.json` (path overridable via `SUMMARYBOYK_CONFIG`)
4. `codewhale auth` 凭据库（`codewhale auth print-api-key --provider deepseek`；`SUMMARYBOYK_NO_CODEWHALE_AUTH=1` 可关闭此回退）
   / `codewhale auth` key store (`codewhale auth print-api-key --provider deepseek`; disable with `SUMMARYBOYK_NO_CODEWHALE_AUTH=1`)

端点与模型：`SUMMARYBOYK_BASE_URL` / `SUMMARYBOYK_MODEL` > 配置文件 > provider 预设默认值。
provider 选择：`--provider` > `SUMMARYBOYK_PROVIDER` > 配置文件里的 `provider` > **`deepseek`**（默认）。

Endpoint/model: `SUMMARYBOYK_BASE_URL` / `SUMMARYBOYK_MODEL` > config file > provider preset defaults.
Provider: `--provider` > `SUMMARYBOYK_PROVIDER` > `provider` in config file > **`deepseek`** (default).

配置文件示例（权限建议 600） / Config file example (chmod 600 recommended):

```json
{"provider": "deepseek", "model": "deepseek-flash"}
```

### 总结方法 / Summarization Approach

参考开源做法：

Prior art borrowed from open-source projects:

- **Chain-of-Density**（Salesforce，arXiv:2309.04269）：固定篇幅预算下不断融入遗漏实体。
  长文走两轮：初稿 → 「找 missingEntities → 等字数融入 + 删空话」提纯（解析失败自动回退初稿）。
  / fixed-length budget, iteratively folding in missing entities. Long texts run two rounds: draft →
  "find missingEntities → fold them in at equal length + cut filler" (parse failure falls back to the draft).
- **ChatPaper**：分维度结构化要点（abstract / keyPoints / sections 分工）。
  / structured key points by dimension (abstract / keyPoints / sections).
- **直接陈述视角**：提示词禁止「作者/本文/文章/The author/This article」等主语与「认为/指出/介绍」等转述动词，
  后处理再做一层元话语前缀剥离兜底。
  / direct-statement voice: prompts ban third-person framing ("作者/本文/The author/This article")
  and reporting verbs; a post-processing pass strips leftover meta-discourse prefixes.
- **外文先总结再翻译**：检测原文语言；非中文且目标语言为 `zh-Hans` 时，先按原文语言总结（保住实体与术语），
  再单独调用一次翻译成中文；翻译失败保留原语言结果。
  / summarize-then-translate for foreign text: detect the source language; when non-Chinese and target is
  `zh-Hans`, summarize in the source language first (preserving entities and terms), then translate to
  Chinese in a separate call; on translation failure the original-language result is kept.

关键约束 / Key constraints:

- 篇幅预算按原文长度给出区间（短文 20%–60%，长文 8%–20%、上限 1800 字）；
  / length budget is a range based on source length (short text 20%–60%, long text 8%–20%, capped at 1800 chars);
- 短文本阈值 600 字符，短文只出 abstract + 最多 3 条 keyPoints，不出 sections；
  / short-text threshold is 600 characters: short texts emit abstract + at most 3 keyPoints, no sections;
- DeepSeek 默认关闭思考模式（`thinking: disabled`）：官方默认开启且 effort=high，推理 token 按输出计费且挤占正文。
  / DeepSeek thinking mode is off by default (`thinking: disabled`): the official default is on with effort=high,
  and reasoning tokens bill as output and crowd out the answer.

### 费用估算 / Cost Estimation

按 DeepSeek 官方价目（元 / 百万 tokens，摘自 https://api-docs.deepseek.com/zh-cn/quick_start/pricing）：

DeepSeek official pricing (CNY per million tokens, from https://api-docs.deepseek.com/zh-cn/quick_start/pricing):

- `deepseek-flash`：缓存命中 0.02（空闲）/0.04（高峰），未命中 1/2，输出 4/8
  / cache hit 0.02 (off-peak) / 0.04 (peak), cache miss 1/2, output 4/8
- `deepseek-v4-pro`：缓存命中 0.15/0.30，未命中 4.5/9.0，输出 13.5/27.0
  / cache hit 0.15/0.30, cache miss 4.5/9.0, output 13.5/27.0
- 高峰时段：北京时间工作日 9:00–12:00、14:00–18:00；其余（含周末）空闲价。未处理法定节假日。
  / Peak hours: Beijing time weekdays 9:00–12:00 and 14:00–18:00; everything else (incl. weekends) is off-peak.
  Public holidays are not handled.

## 用法 / Usage

### CLI

```sh
./summaryboyk summarize --provider deepseek --text "要总结的文本"
./summaryboyk summarize --provider deepseek --url https://example.com/post --format markdown
./summaryboyk summarize --provider deepseek --file article.txt --out out.md --format markdown
./summaryboyk serve --provider deepseek                 # 本地 HTTP 服务（默认 127.0.0.1:8787）
./summaryboyk batch --provider deepseek links.txt       # 批量：默认 TUI
./summaryboyk batch --provider deepseek --no-tui links.txt --out all.md
```

`summarize` 选项 / options：`--provider` `--style condensed|outline` `--language` `--text`
`--file`（`.html/.htm` 自动按 HTML 提取；视频/音频自动转录 / auto-extracted as HTML, video/audio auto-transcribed）`--html` `--url` `--base-url`
`--format json|markdown` `--out` `--chunk-size`。

### 视频与音频 / Video & Audio

中文：视频输入只处理音频流：`ffmpeg` 抽 16 kHz 单声道 wav → `whisper-cli`（whisper.cpp）转录 → 带 `[mm:ss]` 时间戳的文本 → 复用文本总结管线。
输出 `Summary.transcript` 包含完整分段（`segments[].start/end/text`）与检测到的 `language`；`provenance.hadTranscript = true`。
音频全程在本机处理，不上传云端；不分析画面（关键帧尚未实现）。

依赖与安装引导（缺失时错误信息会直接给出）：

```sh
brew install ffmpeg whisper-cpp          # ffmpeg 抽音频，whisper-cli 转录
# 下载模型（约 574MB，校验 shasum -a 256 = 394221709cd5ad1f40c46e6031ca61bce88931e6e088c188294c6d5a55ffa7e2）：
curl -L -o "$HOME/Library/Application Support/summaryboyk/models/ggml-large-v3-turbo-q5_0.bin" \
  https://huggingface.co/ggerganov/whisper.cpp/resolve/main/ggml-large-v3-turbo-q5_0.bin
```

- 模型路径：`SUMMARYBOYK_WHISPER_MODEL` > 默认 `~/Library/Application Support/summaryboyk/models/ggml-large-v3-turbo-q5_0.bin`
- 语言：`whisper-cli -l auto` 自动检测；`--language zh-Hans` 仍控制摘要输出语言
- `options.includeTimestamps`（默认 true）：转录文本按 30 秒窗口分段加 `[mm:ss]`，提示词要求要点引用时间戳，后处理把开头的 `[mm:ss]` 拆为 `keyPoints[].timestamp`（秒）
- CLI：`summaryboyk summarize --provider deepseek --file video.mp4 --format markdown`
- HTTP：`POST /summarize {"kind":"video","path":"/abs/path/video.mp4"}`

English: video input processes the audio stream only: `ffmpeg` extracts 16 kHz mono wav → `whisper-cli` (whisper.cpp)
transcribes → text with `[mm:ss]` timestamps → the existing text summarization pipeline.
`Summary.transcript` carries the full segments (`segments[].start/end/text`) and detected `language`; `provenance.hadTranscript = true`.
Audio never leaves the machine; visuals/keyframes are not analyzed yet.

- Model resolution: `SUMMARYBOYK_WHISPER_MODEL` > default `~/Library/Application Support/summaryboyk/models/ggml-large-v3-turbo-q5_0.bin`
- Language: `whisper-cli -l auto`; `--language zh-Hans` still controls the summary output language
- `options.includeTimestamps` (default true): transcript is grouped into 30 s blocks prefixed with `[mm:ss]`; the prompt asks points to cite
timestamps, and post-processing splits the leading `[mm:ss]` into `keyPoints[].timestamp` (seconds)
- CLI: `summaryboyk summarize --provider deepseek --file video.mp4 --format markdown`
- HTTP: `POST /summarize {"kind":"video","path":"/abs/path/video.mp4"}`

`batch` 选项 / options：`--concurrency N`（默认 2 / default 2）
`--export-dir DIR`（默认 `~/Downloads/SummaryBOYK` / default `~/Downloads/SummaryBOYK`）
`--out FILE`（`--no-tui` 合并 md / merged md with `--no-tui`）`--no-tui`/`--plain` `[FILE|-]`
（省略或 `-` 时读 stdin / stdin when omitted or `-`）。输入是混合文本，自动抽取去重 http(s) 链接，裸域名补全 `https://`。
/ Input is mixed text; http(s) links are extracted and deduplicated, bare domains get `https://` prepended.

TUI 按键 / TUI keys：`↑/↓` 或 `j/k` 选择 / select · `Enter`/`Tab` 查看全文 / full text ·
`a` 导出单篇 md / export one · `b` 导出合并 md / export merged · `q` 退出 / quit。

### HTTP

```sh
curl -X POST http://127.0.0.1:8787/summarize \
  -H 'Content-Type: application/json' \
  -d '{"kind":"text","content":"...","options":{"style":"condensed","language":"zh-Hans"}}'

curl -X POST http://127.0.0.1:8787/export \
  -H 'Content-Type: application/json' \
  -d '{"markdown":"# 标题\n\n正文","filename":"标题"}'
```

- `GET /health` → `{"status":"ok"}`
- `POST /summarize`：`kind` 支持 `text` / `html` / `video`（`screenshot` 返回 422）；`video` 需带 `path`；可选 `title`；`options` 缺失字段回退默认值；旧字段 `keepImages` 被忽略
  / `kind` supports `text` / `html` / `video` (`screenshot` returns 422); `video` requires `path`; optional `title`; missing `options` fall back to defaults; legacy `keepImages` is ignored
- `POST /export`：把 Markdown 写入 `~/Downloads/SummaryBOYK`，返回 `{"path": ...}`
  / writes Markdown into `~/Downloads/SummaryBOYK` and returns `{"path": ...}`
- `OPTIONS *`：204 + CORS 头；**只对 `safari-web-extension://` 来源回显 `Allow-Origin`**（附 `Vary: Origin`），其他 `Origin` 一律 403
  / 204 + CORS headers; **`Allow-Origin` is echoed only for `safari-web-extension://` origins** (with `Vary: Origin`); any other `Origin` gets 403
- 安全：带非扩展 `Origin` 的请求直接 403；`POST /summarize`、`POST /export` 必须 `Content-Type: application/json`（否则 415），防止普通网页用简单请求消耗本机额度
  / security: requests with a non-extension `Origin` get 403; `POST /summarize` and `POST /export` require `Content-Type: application/json` (else 415), preventing plain web pages from burning local quota via simple requests
- 默认只绑定 `127.0.0.1`；请求体上限 10 MiB；带访问日志（方法、路径、状态、耗时、Origin）。
  / binds `127.0.0.1` only by default; 10 MiB request body cap; access log (method, path, status, duration, Origin).

### 输出 / Output

`Summary` JSON：`title`, `abstract`, `keyPoints`, `sections`, `images`（恒为空数组，不解析图片 / always an empty array, images are not parsed）, `transcript`, `provenance`, `usage`。
`usage` 含 / contains `calls`, `promptTokens`, `completionTokens`, `cacheHitTokens`, `cacheMissTokens`, `totalTokens`, `costCNY`, `pricingNote`。

## 安全 / Security

中文（BYOK：用的是你自己的密钥，以下说明你可以自行核验）

- **无内置密钥、无遥测**：程序不携带任何密钥，不向第三方上报数据；除你配置的 LLM 端点与本地回环外没有其他网络请求。
- **密钥只从本机读取**，优先级：环境变量 → `~/.config/summaryboyk/config.json` → `codewhale auth` 凭据库。
  含密钥的配置文件由 `setup` / `install` 建为目录 0700、文件 0600；日志不记录正文与密钥，终端展示只给掩码。
- **权限边界**：0600 只挡同机其他系统用户；同一 macOS 账号下的进程（包括你自己的终端、脚本、agent）仍可读。
  要降低泄露损失，建议用 DeepSeek 后台的子账号 / 限额 key，并定期轮换 —— 这比加密存储更有效。
- **本地服务只绑 `127.0.0.1`**；只放行 `safari-web-extension://` 来源的 CORS（其他 `Origin` 一律 403）；
  `POST /summarize`、`POST /export` 必须 `Content-Type: application/json`（否则 415），防止普通网页靠简单请求消耗你的额度。
- 不要用 `--api-key` 命令行参数（会留在 shell 历史），改用 `summaryboyk setup` 的掩码输入。
- 页面正文会发送给你配置的 LLM 提供商（默认 DeepSeek）；对敏感页面请自行判断是否总结。

English (BYOK: your own key; everything below is verifiable in this repo)

- **No built-in keys, no telemetry.** The program ships no credentials and reports nothing; beyond your configured
  LLM endpoint and local loopback there are no other network requests.
- **Keys are read locally only**, in order: env vars → `~/.config/summaryboyk/config.json` → `codewhale auth` store.
  The key file written by `setup` / `install` is 0700 dir / 0600 file; logs never include body text or keys; terminal display is masked.
- **Permission boundary:** 0600 stops other system users, not processes running as your macOS account (your shell,
  scripts, agents). To limit damage, use a scoped / rate-limited DeepSeek key and rotate it — stronger than any local obfuscation.
- **The local service binds `127.0.0.1` only**, echoes CORS `Allow-Origin` only for `safari-web-extension://`
  (other `Origin`s get 403), and requires `Content-Type: application/json` on `POST /summarize` and `POST /export`
  (else 415) so plain web pages cannot burn your quota via simple requests.
- Avoid `--api-key` on the command line (it lands in shell history); use the masked prompt in `summaryboyk setup`.
- Page text is sent to the LLM provider you configured (DeepSeek by default); skip sensitive pages.

## 已验证 / Verified

- `go vet ./...`、`gofmt -l .`、`go build` 通过；`go test ./... -count=1` **103 项全部通过**
  （summary 23、httpapi 16、config 10、transcribe 10、llm 8、service 7、setup 7、tui 6、extract 5、batch 4、markdown 4、pricing 2、lang 1）
  / all 103 tests pass across 13 packages
- 真实 DeepSeek（deepseek-flash，思考关闭） / real DeepSeek (deepseek-flash, thinking disabled):
  - 维基「人工智能」4500 字 → 1697 字（37.7%），6 条 keyPoints、3 节，2 次调用、9437 tokens、¥0.01127
    / Wikipedia "人工智能" 4500 chars → 1697 chars (37.7%), 6 keyPoints, 3 sections, 2 calls, 9437 tokens, ¥0.01127
  - 维基「冷战」6000 字 → 1505 字（25.1%），2 次调用、13497 tokens、¥0.01422
    / Wikipedia "冷战" 6000 chars → 1505 chars (25.1%), 2 calls, 13497 tokens, ¥0.01422
  - 短文本 299 字 → 135 字（45.2%），2 条 keyPoints、0 sections，1 次调用
    / short text 299 chars → 135 chars (45.2%), 2 keyPoints, 0 sections, 1 call
  - 外文转中文：英文原文 + `language: zh-Hans` → 中文摘要与要点，2 次调用（总结 + 翻译）
    / foreign→Chinese: English source + `language: zh-Hans` → Chinese abstract and key points, 2 calls (summarize + translate)
  - 视角修正：输入「作者认为…本文介绍了…」→ 输出直接陈述
    / voice fix: input "作者认为…本文介绍了…" → output in direct-statement voice
- HTTP：`/health`、`/summarize`（真实 DeepSeek）、`/export`、非法 JSON 422、`OPTIONS` 预检 204 + CORS
  / HTTP: `/health`, `/summarize` (real DeepSeek), `/export`, invalid JSON 422, `OPTIONS` preflight 204 + CORS
- batch：mock provider 2 完成 1 失败；`--out` 合并 Markdown；TUI 在伪终端中实测导出单篇与合并 md、正常退出
  / batch: mock provider 2 done 1 failed; `--out` merges Markdown; TUI verified in a pty exporting single and merged md and quitting cleanly
- Safari Userscript：已手动启用并真实跑通知乎页面整页总结（SSR 提取 + `POST /summarize` + 面板 + `POST /export` 写入 `~/Downloads/SummaryBOYK/信息时代豪华车品牌：以谦卑致豪华.md`）
  / Safari Userscript: enabled manually and verified end-to-end on a real Zhihu page (SSR extraction + `POST /summarize` + panel + `POST /export` writing `~/Downloads/SummaryBOYK/信息时代豪华车品牌：以谦卑致豪华.md`)
- 常驻服务（本机实测）：`install` → launchd 拉起、`status` 四项正常、真实 DeepSeek 调用成功（1 次调用 814 tokens）；`kill -9` 后 launchd 自动重启新 PID；`uninstall` 清理干净且保留日志；重复 `install` 幂等且保留配置
  / background service (verified locally): `install` → launched by launchd, `status` reports all four checks, real DeepSeek call succeeds (1 call, 814 tokens); after `kill -9` launchd restarts it with a new PID; `uninstall` cleans up while keeping logs; repeat `install` is idempotent and keeps config
- `setup` 向导（pty 实测）：提供方选择 → 掩码输入（屏幕显示 `***`，明文不出现）→ 配置写入 0600、provider/key 正确 → 校验失败 401 时提示重试确认
  / `setup` wizard (pty-tested): provider selection → masked input (`***` on screen, plaintext never shown) → config saved 0600 with correct provider/key → failed 401 verification triggers a retry prompt

## 未实现 / 后续 / Not Implemented / Roadmap

- 截图 OCR：Go 侧未实现（Swift 版曾用 Vision；如需可引入 tesseract 或可选 Swift helper，macOS 上推荐 Vision）
  / screenshot OCR: not implemented on the Go side (the Swift version used Vision; recommend Vision on macOS)
- 视频画面信息：当前只转录音频流，不看关键帧；关键帧 + 时间戳合并待设计
  / video visuals: only the audio stream is transcribed today; keyframes + timestamp merging yet to be designed
- 费用为估算：按 API 返回的 usage 与价目表计算；节假日未识别；不包含其他计费项
  / costs are estimates from API-reported usage and the price table; public holidays not handled; other billing items not included
- 提示词后处理只能拦截字面包含的重复，措辞不同的语义复述仍需提示词约束
  / prompt post-processing only catches literal containment duplicates; differently worded semantic repeats still rely on the prompt
- 短文本阈值固定 600 字符（`summary.BriefCharacterLimit`）
  / short-text threshold is fixed at 600 characters (`summary.BriefCharacterLimit`)
- userscript 脚本目录受 macOS TCC 保护，终端无法直接写入；请手动复制到 Userscripts 的脚本目录
  / the Userscripts script directory is macOS TCC-protected and cannot be written from the terminal; copy the script manually
