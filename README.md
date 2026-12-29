# SummaryBOYK

面向网页文本、文章、图片与音视频的压缩式总结工具：核心是一个 macOS 原生的 Go 程序，
通过 **CLI**、**本地 HTTP 服务** 和 **Safari Userscript** 三种入口暴露，可单独使用，也可作为更大 Workflow 的一环。

- 文本 / HTML / URL：Readability 提取后分块总结
- 图片：macOS 系统 Vision 框架 OCR，本机处理
- 视频 / 音频：ffmpeg 抽取音轨 + whisper.cpp 转录
- LLM 默认 DeepSeek，BYOK；密钥只从本机读取

[English README](README.en.md)

## 结构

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
  internal/ocr                     图片 OCR：macOS 系统 Vision 框架（cgo，本机处理，无外部二进制）
  internal/transcribe              视频/音频转录：ffmpeg 抽音频 + whisper-cli（whisper.cpp）
  internal/features                可选功能（ocr / video-audio）的依赖探测与安装引导
  internal/service                 macOS LaunchAgent 常驻服务：install / uninstall / status
  internal/setup                   huh 交互式配置向导（provider / API key / 验证 / 功能选择 / 安装）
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

## 平台声明（macOS 原生）

**本项目面向 macOS 原生（Apple 平台）。** 核心是单个 Go 二进制，在 macOS 上优先使用 Apple 专属软硬件能力：

- **系统常驻服务**：LaunchAgent（`install` / `uninstall` / `status`，`launchctl` + plist，见 `internal/service`）。
- **图片 OCR**：macOS 系统 **Vision 框架**（`VNRecognizeTextRequest`，经 cgo 直连，零外部二进制、零模型下载，见 `internal/ocr`）。
- **浏览器入口**：Safari Userscripts（[quoid/userscripts](https://github.com/quoid/userscripts)），入口保持最简（总结本页 / 总结选区 / 保存 Markdown）；OCR、视频转录等复杂任务在终端完成。
- **视频/音频转录**：`ffmpeg` + `whisper-cli`（whisper.cpp）+ GGML 模型；本身跨平台，但 `setup` 的安装引导默认调用 `brew`。

**其他系统（Linux / Windows）**：Go 代码可以交叉编译（`CGO_ENABLED=0` 时 `internal/ocr` 编译为桩实现，返回 `ErrUnsupported`），
但以下 macOS 专属能力**不内置替代实现**，请按下表自行适配或交给 coding agent：

| 能力 | macOS（本项目内置） | 其他系统开源替代 |
| --- | --- | --- |
| 图片 OCR | 系统 Vision 框架（`internal/ocr`） | [Tesseract OCR](https://github.com/tesseract-ocr/tesseract)（`brew install tesseract` / `apt install tesseract-ocr`）、[PaddleOCR](https://github.com/PaddlePaddle/PaddleOCR)、[RapidOCR](https://github.com/RapidAI/RapidOCR)；也可调用 [mac-ocr](https://github.com/privatenumber/mac-ocr) 这类 Vision CLI（仅 macOS） |
| 常驻服务 | LaunchAgent（`internal/service`） | Linux：systemd user unit；Windows：任务计划程序或 [NSSM](https://nssm.cc/)；或直接前台运行 `summaryboyk serve` 交给进程管理器 |
| 浏览器入口 | Safari Userscripts | [Tampermonkey](https://www.tampermonkey.net/) / [Violentmonkey](https://violentmonkey.github.io/) 加载 `userscripts/summaryboyk.user.js`（需检查 GM 跨域行为与端口） |
| 视频转录依赖 | `brew install ffmpeg whisper-cpp` | `apt` / `dnf` / `winget` / `scoop` 安装 ffmpeg 与 whisper.cpp；模型下载 `transcribe.EnsureModel` 跨平台可用 |

**给 agent 的说明**：如果要在非 macOS 上运行本项目，请让 agent 读取本节，安装对应的开源依赖并在 `internal/ocr`（或新增 `ocr_<os>.go`）、
`internal/service` 等平台适配层做替换；不要等待上游内置回退实现。macOS 上则以本项目内置实现为准。

## 快速开始

```sh
cd go
go build -o summaryboyk ./cmd/summaryboyk
./summaryboyk check --provider deepseek        # 验证密钥与端点（GET /models，不消耗额度）
./summaryboyk serve --provider deepseek        # 前台启动本地服务 127.0.0.1:8787
./summaryboyk install --provider deepseek      # 或安装为 LaunchAgent 常驻服务（推荐）
```

### 交互式向导（`setup`）

`summaryboyk setup` 在终端中依次：选提供方（DeepSeek 预选 / OpenAI 兼容）→ 输入 API key（掩码不回显，留空回车可保留已有 key）→
用 `GET /models` 验证（不消耗额度；失败可重试）→ 多选可选功能（**OCR 图片识别** / **视频提取音频（转录）**，选项旁显示依赖状态，
缺失时询问是否现在安装：`brew install ffmpeg whisper-cpp` 并下载校验约 574MB 的 whisper 模型）→
写入 `~/.config/summaryboyk/config.json`（目录 0700、文件 0600，含 `features` 数组）→
询问是否安装为 LaunchAgent 常驻服务。`Ctrl+C` 可随时取消。
选项：`--provider` 跳过选提供方、`--features ocr,video-audio` 跳过功能多选（逗号分隔，可为空串表示不启用）、
`--no-verify` 跳过验证、`--no-install` 不问安装、`--host` / `--port`。
非交互终端（管道、脚本）会直接报错退出，请改用环境变量或配置文件。

### 常驻服务（`install` / `uninstall` / `status`）

`install` 把当前二进制复制到 `~/Library/Application Support/summaryboyk/bin/summaryboyk`，
写 `~/Library/LaunchAgents/com.summaryboyk.server.plist`（`RunAtLoad` + `KeepAlive`），
用 `launchctl bootstrap gui/<uid>` 载入并探测 `/health`。开机自启、崩溃自动拉起、不需要终端窗口，不需要 sudo。

- 密钥引导：LaunchAgent 不继承 shell 环境变量。`install` 检测到密钥只在当前环境里时会写入 `~/.config/summaryboyk/config.json`（目录 0700、文件 0600）；
  都读不到且在交互终端下会进入与 `setup` 相同的 huh 向导（不显明文），否则报错退出。密钥来自 codewhale auth 或配置文件时不会动它。
- 端口被占（例如旧的 `serve` 正在跑）时 `install` 报错退出，先停掉占用进程。
- 启动后 5 秒内 `/health` 不可达会 `bootout` 并打印 `~/Library/Logs/summaryboyk/serve.err.log` 末尾，避免 KeepAlive 陷入重启循环。
- `summaryboyk status` 打印二进制/plist/launchd/health 四项状态；`summaryboyk uninstall` 卸载并保留日志，`--purge-logs` 一并删除。
- 改端口需同步改 `userscripts/src/main.js` 的 `SERVICE` 并重建脚本（默认 8787）。

Safari 端：安装 [Userscripts](https://apps.apple.com/app/userscripts/id1463298887)（App Store），
把 `userscripts/summaryboyk.user.js` 复制进 Userscripts 的脚本目录，打开一次 Userscripts 弹窗刷新列表。

页面效果：右侧边缘中下部出现可拖动的「总结本页」按钮（拖动后位置会记住，避开页面自带按钮）；选中文字出现「总结选区」气泡；快捷键 Alt+Shift+S 有选区总结选区、否则总结整页；右上角面板展示标题、概述、要点、分节与本次消耗；「保存 Markdown」写入 `~/Downloads/SummaryBOYK/<标题>.md`。

## 总结引擎

所有引擎实现 `LLMProvider`，替换只需换 provider。**默认 provider 是 `deepseek`**（`DeepSeek API` 优先）：

- `deepseek`：DeepSeek 官方端点（`https://api.deepseek.com`，默认模型 `deepseek-flash`）
- `openai`：任何 OpenAI 兼容端点（OpenAI、Kimi、Ollama 等），默认 `https://api.openai.com/v1` + `gpt-4o-mini`
- `mock`：确定性测试桩，不联网

### 切换其他厂商

要换到别的 token 商（如 OpenAI、Kimi、Ollama 或任何 OpenAI 兼容端点），无需改代码，用三种方式之一覆盖默认值：

1. 命令行：`summaryboyk summarize --provider openai ...`（或 `serve` / `install` / `setup` 的 `--provider`）
2. 环境变量：`SUMMARYBOYK_PROVIDER=openai`（配合 `SUMMARYBOYK_BASE_URL` 与 `SUMMARYBOYK_MODEL` 指向自建/代理端点）
3. 配置文件：在 `~/.config/summaryboyk/config.json` 里改 `"provider"`（可选 `"baseURL"` `"model"` `"apiKey"`）

`setup` 向导里也会让你选 DeepSeek（预设）/ OpenAI 兼容。
新接入一家 OpenAI 兼容厂商：在 `go/internal/config/config.go` 的 `presets` 里加一条预设，
并在 `PresetFor` / `IsKnownProvider` 里登记即可（协议层 `OpenAICompatible` 无需改动）。

### 密钥与配置

密钥解析优先级（`deepseek` 与 `openai` 相同）：

1. 环境变量 `SUMMARYBOYK_API_KEY`
2. provider 惯用环境变量（`deepseek` 认 `DEEPSEEK_API_KEY`，`openai` 认 `OPENAI_API_KEY`）
3. 配置文件 `~/.config/summaryboyk/config.json`（可用 `SUMMARYBOYK_CONFIG` 改路径）
4. `codewhale auth` 凭据库（`codewhale auth print-api-key --provider deepseek`；`SUMMARYBOYK_NO_CODEWHALE_AUTH=1` 可关闭此回退）

端点与模型：`SUMMARYBOYK_BASE_URL` / `SUMMARYBOYK_MODEL` > 配置文件 > provider 预设默认值。
provider 选择：`--provider` > `SUMMARYBOYK_PROVIDER` > 配置文件里的 `provider` > **`deepseek`**（默认）。

配置文件示例（权限建议 600）：

```json
{"provider": "deepseek", "model": "deepseek-flash"}
```

### 总结方法

参考开源做法：

- **Chain-of-Density**（Salesforce，arXiv:2309.04269）：固定篇幅预算下不断融入遗漏实体。
  长文走两轮：初稿 → 「找 missingEntities → 等字数融入 + 删空话」提纯（解析失败自动回退初稿）。
- **ChatPaper**：分维度结构化要点（abstract / keyPoints / sections 分工）。
- **直接陈述视角**：提示词禁止「作者/本文/文章/The author/This article」等主语与「认为/指出/介绍」等转述动词，
  后处理再做一层元话语前缀剥离兜底。
- **外文先总结再翻译**：检测原文语言；非中文且目标语言为 `zh-Hans` 时，先按原文语言总结（保住实体与术语），
  再单独调用一次翻译成中文；翻译失败保留原语言结果。

关键约束：

- 篇幅预算按原文长度给出区间（短文 20%–60%，长文 8%–20%、上限 1800 字）；
- 短文本阈值 600 字符，短文只出 abstract + 最多 3 条 keyPoints，不出 sections；
- DeepSeek 默认关闭思考模式（`thinking: disabled`）：官方默认开启且 effort=high，推理 token 按输出计费且挤占正文。

### 费用估算

按 DeepSeek 官方价目（元 / 百万 tokens，摘自 https://api-docs.deepseek.com/zh-cn/quick_start/pricing）：

- `deepseek-flash`：缓存命中 0.02（空闲）/0.04（高峰），未命中 1/2，输出 4/8
- `deepseek-v4-pro`：缓存命中 0.15/0.30，未命中 4.5/9.0，输出 13.5/27.0
- 高峰时段：北京时间工作日 9:00–12:00、14:00–18:00；其余（含周末）空闲价。未处理法定节假日。

## 用法

### CLI

```sh
./summaryboyk summarize --provider deepseek --text "要总结的文本"
./summaryboyk summarize --provider deepseek --url https://example.com/post --format markdown
./summaryboyk summarize --provider deepseek --file article.txt --out out.md --format markdown
./summaryboyk serve --provider deepseek                 # 本地 HTTP 服务（默认 127.0.0.1:8787）
./summaryboyk batch --provider deepseek links.txt       # 批量：默认 TUI
./summaryboyk batch --provider deepseek --no-tui links.txt --out all.md
```

`summarize` 选项：`--provider` `--style condensed|outline` `--language` `--text`
`--file`（`.html/.htm` 自动按 HTML 提取；图片自动 OCR；视频/音频自动转录）
`--ocr-languages` `--ocr-fast` `--html` `--url` `--base-url`
`--format json|markdown` `--out` `--chunk-size`。

### 图片 OCR

图片输入（PNG / JPEG / HEIC / TIFF / BMP / WebP / GIF）在本机用 macOS 系统 **Vision 框架**（`VNRecognizeTextRequest`）识别文字，
通过 cgo 直接调用，无需安装外部二进制、无需下载模型、不上传云端。识别结果进入文本总结管线。
输出 `Summary.ocr` 包含 `text`、逐行 `lines[].text/confidence` 与实际 `languages`；`provenance.hadOCR = true`。
提示词附加 OCR 规则：合并 OCR 断行、修正明显形近字、忽略界面噪声、不臆造不确定字词。

- 识别语言：默认 `zh-Hans,zh-Hant,en-US`（不依赖自动语言检测：混合排版下自动检测容易误判）；
  `--ocr-languages zh-Hans,en-US` 或环境变量 `SUMMARYBOYK_OCR_LANGUAGES` 覆盖
- CLI：`summaryboyk summarize --provider deepseek --file screenshot.png --format markdown`
- HTTP：`POST /summarize {"kind":"screenshot","path":"/abs/path/shot.png"}` 或 `{"kind":"screenshot","content":"<base64 图片>"}`
  （`content` 兼容 `data:image/png;base64,...` 前缀；`options.ocrLanguages` / `options.ocrFast` 可选）
- 仅支持 macOS 且需 cgo 构建；非 macOS 或 `CGO_ENABLED=0` 时返回 `ErrUnsupported`

### 视频与音频

视频输入只处理音频流：`ffmpeg` 抽 16 kHz 单声道 wav → `whisper-cli`（whisper.cpp）转录 → 带 `[mm:ss]` 时间戳的文本 → 复用文本总结管线。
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
- 模型下载：`transcribe.EnsureModel` 下载时先写 `.part` 临时文件，SHA-256 校验通过后再原子重命名（不做断点续传）；`SUMMARYBOYK_WHISPER_MODEL_URL` 可覆盖下载地址；
  `setup` 向导选中「视频提取音频」时自动调用
- 语言：`whisper-cli -l auto` 自动检测；`--language zh-Hans` 仍控制摘要输出语言
- `options.includeTimestamps`（默认 true）：转录文本按 30 秒窗口分段加 `[mm:ss]`，提示词要求要点引用时间戳，后处理把开头的 `[mm:ss]` 拆为 `keyPoints[].timestamp`（秒）
- CLI：`summaryboyk summarize --provider deepseek --file video.mp4 --format markdown`
- HTTP：`POST /summarize {"kind":"video","path":"/abs/path/video.mp4"}`

`batch` 选项：`--concurrency N`（默认 2）
`--export-dir DIR`（默认 `~/Downloads/SummaryBOYK`）
`--out FILE`（`--no-tui` 合并 md）`--no-tui`/`--plain` `[FILE|-]`
（省略或 `-` 时读 stdin）。输入是混合文本，自动抽取去重 http(s) 链接，裸域名补全 `https://`。

TUI 按键：`↑/↓` 或 `j/k` 选择 · `Enter`/`Tab` 查看全文 ·
`a` 导出单篇 md · `b` 导出合并 md · `q` 退出。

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
- `POST /summarize`：`kind` 支持 `text` / `html` / `video` / `screenshot`；`video` 需带 `path`；`screenshot` 需带 `path` 或 `content`（base64 图片）；
  `options.ocrLanguages` / `options.ocrFast` 控制 OCR；可选 `title`；`options` 缺失字段回退默认值；旧字段 `keepImages` 被忽略
- `POST /export`：把 Markdown 写入 `~/Downloads/SummaryBOYK`，返回 `{"path": ...}`
- `OPTIONS *`：204 + CORS 头；**只对 `safari-web-extension://` 来源回显 `Allow-Origin`**（附 `Vary: Origin`），其他 `Origin` 一律 403
- 安全：带非扩展 `Origin` 的请求直接 403；`POST /summarize`、`POST /export` 必须 `Content-Type: application/json`（否则 415），防止普通网页用简单请求消耗本机额度
- 默认只绑定 `127.0.0.1`；请求体上限 10 MiB；带访问日志（方法、路径、状态、耗时、Origin）。

### 输出

`Summary` JSON：`title`, `abstract`, `keyPoints`, `sections`, `images`（恒为空数组，不解析图片）, `transcript`, `ocr`, `provenance`, `usage`。
`usage` 含 `calls`, `promptTokens`, `completionTokens`, `cacheHitTokens`, `cacheMissTokens`, `totalTokens`, `costCNY`, `pricingNote`。

## 安全

（BYOK：用的是你自己的密钥，以下说明你可以自行核验）

- **无内置密钥、无遥测**：程序不携带任何密钥，不向第三方上报数据；除你配置的 LLM 端点与本地回环外没有其他网络请求。
- **密钥只从本机读取**，优先级：环境变量 → `~/.config/summaryboyk/config.json` → `codewhale auth` 凭据库。
  含密钥的配置文件由 `setup` / `install` 建为目录 0700、文件 0600；日志不记录正文与密钥，终端展示只给掩码。
- **权限边界**：0600 只挡同机其他系统用户；同一 macOS 账号下的进程（包括你自己的终端、脚本、agent）仍可读。
  要降低泄露损失，建议用 DeepSeek 后台的子账号 / 限额 key，并定期轮换 —— 这比加密存储更有效。
- **本地服务只绑 `127.0.0.1`**；只放行 `safari-web-extension://` 来源的 CORS（其他 `Origin` 一律 403）；
  `POST /summarize`、`POST /export` 必须 `Content-Type: application/json`（否则 415），防止普通网页靠简单请求消耗你的额度。
- 不要用 `--api-key` 命令行参数（会留在 shell 历史），改用 `summaryboyk setup` 的掩码输入。
- 页面正文会发送给你配置的 LLM 提供商（默认 DeepSeek）；对敏感页面请自行判断是否总结。

## 已验证

- `go vet ./...`、`gofmt -l .`、`go build` 通过；`go test ./... -count=1` **129 项全部通过**
  （summary 25、httpapi 19、transcribe 15、setup 11、config 10、llm 8、service 7、ocr 6、features 6、tui 6、extract 5、batch 4、markdown 4、pricing 2、lang 1）
- OCR（本机实测）：系统 Vision 识别中英混合截图（约 0.3 秒/图），CLI `--file` 与 HTTP `POST /summarize {"kind":"screenshot"}` 均返回 `ocr.text`、`hadOCR=true`
- 真实 DeepSeek（deepseek-flash，思考关闭）：
  - 维基「人工智能」4500 字 → 1697 字（37.7%），6 条 keyPoints、3 节，2 次调用、9437 tokens、¥0.01127
  - 维基「冷战」6000 字 → 1505 字（25.1%），2 次调用、13497 tokens、¥0.01422
  - 短文本 299 字 → 135 字（45.2%），2 条 keyPoints、0 sections，1 次调用
  - 外文转中文：英文原文 + `language: zh-Hans` → 中文摘要与要点，2 次调用（总结 + 翻译）
  - 视角修正：输入「作者认为…本文介绍了…」→ 输出直接陈述
- HTTP：`/health`、`/summarize`（真实 DeepSeek）、`/export`、非法 JSON 422、`OPTIONS` 预检 204 + CORS
- batch：mock provider 2 完成 1 失败；`--out` 合并 Markdown；TUI 在伪终端中实测导出单篇与合并 md、正常退出
- Safari Userscript：已手动启用并真实跑通知乎页面整页总结（SSR 提取 + `POST /summarize` + 面板 + `POST /export` 写入 `~/Downloads/SummaryBOYK/信息时代豪华车品牌：以谦卑致豪华.md`）
- 常驻服务（本机实测）：`install` → launchd 拉起、`status` 四项正常、真实 DeepSeek 调用成功（1 次调用 814 tokens）；`kill -9` 后 launchd 自动重启新 PID；`uninstall` 清理干净且保留日志；重复 `install` 幂等且保留配置
- `setup` 向导（pty 实测）：提供方选择 → 掩码输入（屏幕显示 `***`，明文不出现）→ 功能多选（OCR / 视频提取音频，显示依赖状态）→ 配置写入 0600、provider/key/features 正确 → 校验失败 401 时提示重试确认

## 未实现 / 后续

- OCR 仅支持 macOS（系统 Vision 框架，cgo 构建）；非 macOS 返回 `ErrUnsupported`，暂无 tesseract 等跨平台回退
- 视频画面信息：当前只转录音频流，不看关键帧；关键帧 + 时间戳合并待设计
- 费用为估算：按 API 返回的 usage 与价目表计算；节假日未识别；不包含其他计费项
- 提示词后处理只能拦截字面包含的重复，措辞不同的语义复述仍需提示词约束
- 短文本阈值固定 600 字符（`summary.BriefCharacterLimit`）
- userscript 脚本目录受 macOS TCC 保护，终端无法直接写入；请手动复制到 Userscripts 的脚本目录
