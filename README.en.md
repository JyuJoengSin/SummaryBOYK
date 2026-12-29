# SummaryBOYK

A compression-style summarizer for web pages, articles, images, video and audio: the core is a macOS-native Go program
exposed through three entry points — **CLI**, **local HTTP service**, and **Safari Userscript** —
usable standalone or as one step in a larger workflow.

- Text / HTML / URL: Readability extraction, then chunked summarization
- Images: OCR via the macOS system Vision framework, local-only
- Video / audio: ffmpeg audio extraction + whisper.cpp transcription
- Default LLM is DeepSeek, BYOK; keys are read from local sources only

[中文 README](README.md)

## Structure

```
go/                               Go core (module summaryboyk, Go 1.24)
  cmd/summaryboyk/main.go          CLI: check / summarize / serve / batch / install / uninstall / status / setup
  internal/config                  config resolution (env vars → config file → codewhale auth)
  internal/llm                     LLMProvider abstraction, OpenAI-compatible provider, MockProvider
  internal/pricing                 DeepSeek official price estimation (peak/off-peak)
  internal/extract                 Readability text extraction + URL fetching
  internal/lang                    language detection (summarize foreign text, then translate)
  internal/summary                 prompts, chunking, two-round refinement, post-dedup, JSON parsing, voice fix
  internal/markdown                Summary → Markdown rendering
  internal/httpapi                 GET /health, POST /summarize, POST /export (CORS)
  internal/ocr                     image OCR: macOS system Vision framework (cgo, local, no external binary)
  internal/transcribe              video/audio transcription: ffmpeg audio extraction + whisper-cli (whisper.cpp)
  internal/features                optional features (ocr / video-audio): dependency checks and install hints
  internal/service                 macOS LaunchAgent background service: install / uninstall / status
  internal/setup                   huh interactive setup wizard (provider / API key / verify / features / install)
  internal/batch                   batch scheduling: link extraction, concurrent fetch + summarize, aggregation
  internal/tui                     bubbletea TUI (list, full text, export, cost)
userscripts/                      Safari Userscripts entry (quoid/userscripts)
  summaryboyk.user.js              build artifact (Readability embedded)
  src/header.js                    metadata (@name @version @grant)
  src/main.js                      main body (Readability extraction, panel, GM requests, export)
  vendor/Readability.js           Mozilla Readability (Apache-2.0)
  build.sh                         concatenates into summaryboyk.user.js
```

The old Swift implementation has been removed: the project is fully on the Go core + Safari Userscripts.

## Platform Notes (macOS-native)

**This project is built for macOS (Apple platform) first.** The core is a single Go binary; on macOS it uses Apple-only capabilities where they fit best:

- **Background service**: LaunchAgent (`install` / `uninstall` / `status`, `launchctl` + plist, see `internal/service`).
- **Image OCR**: macOS system **Vision framework** (`VNRecognizeTextRequest` via cgo — no external binary, no model download, see `internal/ocr`).
- **Browser entry**: Safari Userscripts ([quoid/userscripts](https://github.com/quoid/userscripts)); the userscript stays minimal (summarize page / selection / save Markdown); OCR, video transcription and other heavy tasks live in the terminal.
- **Video/audio transcription**: `ffmpeg` + `whisper-cli` (whisper.cpp) + a GGML model — portable, but `setup`'s install hints call `brew` by default.

**Other systems (Linux / Windows)**: the Go code cross-compiles (`CGO_ENABLED=0` compiles `internal/ocr` as a stub returning `ErrUnsupported`),
but the macOS-only pieces below have **no built-in fallback** — adapt them yourself or let a coding agent do it:

| Capability | macOS (built in) | Open-source alternative elsewhere |
| --- | --- | --- |
| Image OCR | System Vision framework (`internal/ocr`) | [Tesseract OCR](https://github.com/tesseract-ocr/tesseract), [PaddleOCR](https://github.com/PaddlePaddle/PaddleOCR), [RapidOCR](https://github.com/RapidAI/RapidOCR); or call a Vision CLI like [mac-ocr](https://github.com/privatenumber/mac-ocr) (macOS only) |
| Background service | LaunchAgent (`internal/service`) | Linux: systemd user unit; Windows: Task Scheduler or [NSSM](https://nssm.cc/); or run `summaryboyk serve` under a process manager |
| Browser entry | Safari Userscripts | [Tampermonkey](https://www.tampermonkey.net/) / [Violentmonkey](https://violentmonkey.github.io/) loading `userscripts/summaryboyk.user.js` (check GM cross-origin behavior and port) |
| Transcription deps | `brew install ffmpeg whisper-cpp` | `apt` / `dnf` / `winget` / `scoop` for ffmpeg and whisper.cpp; `transcribe.EnsureModel` model download works cross-platform |

**Note for agents**: to run this on non-macOS, have the coding agent read this section, install the open-source dependencies above, and replace the platform
adapter layer (`internal/ocr`, or a new `ocr_<os>.go`; `internal/service`, etc.). Do not wait for upstream fallbacks; on macOS use the built-in implementations.

## Quick Start

```sh
cd go
go build -o summaryboyk ./cmd/summaryboyk
./summaryboyk check --provider deepseek        # verify key and endpoint (GET /models, no generation cost)
./summaryboyk serve --provider deepseek        # start the local service on 127.0.0.1:8787
./summaryboyk install --provider deepseek      # or install as a LaunchAgent (recommended)
```

### Interactive Setup (`setup`)

`summaryboyk setup` walks through, in the terminal: pick a provider (DeepSeek preselected / OpenAI-compatible) →
enter the API key (masked, no echo; press Enter to keep an existing key) → verify with `GET /models` (free; retry on failure) →
multi-select optional features (**OCR image recognition** / **video audio extraction (transcription)**; each option shows its
dependency status, and missing dependencies offer to install now: `brew install ffmpeg whisper-cpp` plus a verified ~574MB
whisper model download) → write `~/.config/summaryboyk/config.json` (dir 0700, file 0600, with a `features` array) →
ask whether to install the LaunchAgent. `Ctrl+C` cancels at any point.
Options: `--provider` skips provider selection, `--features ocr,video-audio` skips feature selection (comma-separated, empty
string disables all), `--no-verify` skips verification, `--no-install` skips the install question, `--host` / `--port`.
In a non-TTY (pipes, scripts) it exits with an error; use env vars or a config file instead.

### Background Service (`install` / `uninstall` / `status`)

`install` copies the running binary to `~/Library/Application Support/summaryboyk/bin/summaryboyk`,
writes `~/Library/LaunchAgents/com.summaryboyk.server.plist` (`RunAtLoad` + `KeepAlive`),
loads it with `launchctl bootstrap gui/<uid>`, then probes `/health`. It starts at login, restarts on crash,
needs no terminal window and no sudo.

- Key bootstrapping: a LaunchAgent does not inherit shell environment variables. If the key exists only in the current
  environment, `install` writes it to `~/.config/summaryboyk/config.json` (dir 0700, file 0600). If it cannot be found
  and stdin is a terminal, `install` runs the same huh wizard as `setup` (key never shown in plaintext); otherwise it exits
  with an error. Keys coming from codewhale auth or the config file are left untouched.
- If the port is occupied (e.g. an old `serve` is still running), `install` fails and asks you to stop it first.
- If `/health` does not answer within 5 s, `install` calls `bootout` and prints the tail of
  `~/Library/Logs/summaryboyk/serve.err.log`, so KeepAlive does not spin in a restart loop.
- `summaryboyk status` prints binary/plist/launchd/health state; `summaryboyk uninstall` removes the job and binary but
  keeps logs; add `--purge-logs` to delete them too.
- Changing the port also requires updating `SERVICE` in `userscripts/src/main.js` and rebuilding the script (default 8787).

Safari side: install [Userscripts](https://apps.apple.com/app/userscripts/id1463298887) (App Store),
copy `userscripts/summaryboyk.user.js` into Userscripts' script directory, and open the Userscripts popup once to reload.

On the page: a draggable "总结本页" (Summarize this page) button sits at the lower-right edge (drag to move it; the position is remembered per browser so it can dodge built-in page buttons); selecting text shows a "总结选区" (Summarize selection) bubble; Alt+Shift+S summarizes the selection, or the whole page when nothing is selected; the top-right panel shows title, abstract, key points, sections and the cost of the call; "保存 Markdown" (Save Markdown) writes `~/Downloads/SummaryBOYK/<title>.md`.

## Summarization Engine

All engines implement `LLMProvider`; switching one is just a matter of picking another provider.
**The default provider is `deepseek`** (DeepSeek API preferred):

- `deepseek`: official DeepSeek endpoint (`https://api.deepseek.com`, default model `deepseek-flash`)
- `openai`: any OpenAI-compatible endpoint (OpenAI, Kimi, Ollama, ...), default `https://api.openai.com/v1` + `gpt-4o-mini`
- `mock`: deterministic offline stub for tests

### Switching Providers

To switch to another token vendor (OpenAI, Kimi, Ollama, or any OpenAI-compatible endpoint), no code change
is needed — override the default in one of three ways:

1. CLI flag: `summaryboyk summarize --provider openai ...` (also `serve` / `install` / `setup`)
2. Env vars: `SUMMARYBOYK_PROVIDER=openai` (with `SUMMARYBOYK_BASE_URL` and `SUMMARYBOYK_MODEL` for custom endpoints)
3. Config file: change `"provider"` in `~/.config/summaryboyk/config.json` (optionally `"baseURL"` `"model"` `"apiKey"`)

The `setup` wizard also offers DeepSeek (preselected) / OpenAI-compatible.
To add a new OpenAI-compatible vendor, add a preset under `presets` in `go/internal/config/config.go` and register it in
`PresetFor` / `IsKnownProvider` (the `OpenAICompatible` client needs no change).

### Keys and Configuration

Key resolution order (same for `deepseek` and `openai`):

1. env var `SUMMARYBOYK_API_KEY`
2. provider-idiomatic env var (`DEEPSEEK_API_KEY` for `deepseek`, `OPENAI_API_KEY` for `openai`)
3. config file `~/.config/summaryboyk/config.json` (path overridable via `SUMMARYBOYK_CONFIG`)
4. `codewhale auth` key store (`codewhale auth print-api-key --provider deepseek`; disable with `SUMMARYBOYK_NO_CODEWHALE_AUTH=1`)

Endpoint/model: `SUMMARYBOYK_BASE_URL` / `SUMMARYBOYK_MODEL` > config file > provider preset defaults.
Provider: `--provider` > `SUMMARYBOYK_PROVIDER` > `provider` in config file > **`deepseek`** (default).

Config file example (chmod 600 recommended):

```json
{"provider": "deepseek", "model": "deepseek-flash"}
```

### Summarization Approach

Prior art borrowed from open-source projects:

- **Chain-of-Density** (Salesforce, arXiv:2309.04269): fixed-length budget, iteratively folding in missing entities.
  Long texts run two rounds: draft → "find missingEntities → fold them in at equal length + cut filler" (parse failure falls back to the draft).
- **ChatPaper**: structured key points by dimension (abstract / keyPoints / sections).
- **Direct-statement voice**: prompts ban third-person framing ("作者/本文/The author/This article")
  and reporting verbs; a post-processing pass strips leftover meta-discourse prefixes.
- **Summarize-then-translate for foreign text**: detect the source language; when non-Chinese and target is
  `zh-Hans`, summarize in the source language first (preserving entities and terms), then translate to
  Chinese in a separate call; on translation failure the original-language result is kept.

Key constraints:

- length budget is a range based on source length (short text 20%–60%, long text 8%–20%, capped at 1800 chars);
- short-text threshold is 600 characters: short texts emit abstract + at most 3 keyPoints, no sections;
- DeepSeek thinking mode is off by default (`thinking: disabled`): the official default is on with effort=high,
  and reasoning tokens bill as output and crowd out the answer.

### Cost Estimation

DeepSeek official pricing (CNY per million tokens, from https://api-docs.deepseek.com/zh-cn/quick_start/pricing):

- `deepseek-flash`: cache hit 0.02 (off-peak) / 0.04 (peak), cache miss 1/2, output 4/8
- `deepseek-v4-pro`: cache hit 0.15/0.30, cache miss 4.5/9.0, output 13.5/27.0
- Peak hours: Beijing time weekdays 9:00–12:00 and 14:00–18:00; everything else (incl. weekends) is off-peak.
  Public holidays are not handled.

## Usage

### CLI

```sh
./summaryboyk summarize --provider deepseek --text "text to summarize"
./summaryboyk summarize --provider deepseek --url https://example.com/post --format markdown
./summaryboyk summarize --provider deepseek --file article.txt --out out.md --format markdown
./summaryboyk serve --provider deepseek                 # local HTTP service (default 127.0.0.1:8787)
./summaryboyk batch --provider deepseek links.txt       # batch: TUI by default
./summaryboyk batch --provider deepseek --no-tui links.txt --out all.md
```

`summarize` options: `--provider` `--style condensed|outline` `--language` `--text`
`--file` (`.html/.htm` auto-extracted as HTML; images auto-OCR'd; video/audio auto-transcribed)
`--ocr-languages` `--ocr-fast` `--html` `--url` `--base-url`
`--format json|markdown` `--out` `--chunk-size`.

### Image OCR

Image input (PNG / JPEG / HEIC / TIFF / BMP / WebP / GIF) is recognized locally with Apple's **Vision framework**
(`VNRecognizeTextRequest`) via cgo — no external binary, no model download, nothing uploaded. The recognized text feeds the
existing text summarization pipeline. `Summary.ocr` carries `text`, per-line `lines[].text/confidence` and the actual `languages`;
`provenance.hadOCR = true`. The prompt adds an OCR rule: merge OCR line breaks, fix obvious look-alike character errors, ignore UI
noise, and never invent uncertain words.

- Languages: default `zh-Hans,zh-Hant,en-US` (no auto language detection: it misreads mixed layouts);
  override with `--ocr-languages zh-Hans,en-US` or `SUMMARYBOYK_OCR_LANGUAGES`
- CLI: `summaryboyk summarize --provider deepseek --file screenshot.png --format markdown`
- HTTP: `POST /summarize {"kind":"screenshot","path":"/abs/path/shot.png"}` or `{"kind":"screenshot","content":"<base64>"}`
  (`content` accepts a `data:image/png;base64,...` prefix; `options.ocrLanguages` / `options.ocrFast` optional)
- macOS + cgo only; non-macOS or `CGO_ENABLED=0` builds return `ErrUnsupported`

### Video & Audio

Video input processes the audio stream only: `ffmpeg` extracts 16 kHz mono wav → `whisper-cli` (whisper.cpp)
transcribes → text with `[mm:ss]` timestamps → the existing text summarization pipeline.
`Summary.transcript` carries the full segments (`segments[].start/end/text`) and detected `language`; `provenance.hadTranscript = true`.
Audio never leaves the machine; visuals/keyframes are not analyzed yet.

Dependencies and install hints (missing pieces report the commands in the error):

```sh
brew install ffmpeg whisper-cpp          # ffmpeg extracts audio, whisper-cli transcribes
# download the model (~574MB, verify shasum -a 256 = 394221709cd5ad1f40c46e6031ca61bce88931e6e088c188294c6d5a55ffa7e2):
curl -L -o "$HOME/Library/Application Support/summaryboyk/models/ggml-large-v3-turbo-q5_0.bin" \
  https://huggingface.co/ggerganov/whisper.cpp/resolve/main/ggml-large-v3-turbo-q5_0.bin
```

- Model resolution: `SUMMARYBOYK_WHISPER_MODEL` > default `~/Library/Application Support/summaryboyk/models/ggml-large-v3-turbo-q5_0.bin`
- Model download: `transcribe.EnsureModel` writes a `.part` temp file, verifies SHA-256, then renames atomically (no resume);
  `SUMMARYBOYK_WHISPER_MODEL_URL` overrides the URL; `setup` calls it when the video-audio feature is selected
- Language: `whisper-cli -l auto`; `--language zh-Hans` still controls the summary output language
- `options.includeTimestamps` (default true): transcript is grouped into 30 s blocks prefixed with `[mm:ss]`; the prompt asks points to cite
  timestamps, and post-processing splits the leading `[mm:ss]` into `keyPoints[].timestamp` (seconds)
- CLI: `summaryboyk summarize --provider deepseek --file video.mp4 --format markdown`
- HTTP: `POST /summarize {"kind":"video","path":"/abs/path/video.mp4"}`

`batch` options: `--concurrency N` (default 2)
`--export-dir DIR` (default `~/Downloads/SummaryBOYK`)
`--out FILE` (merged md with `--no-tui`) `--no-tui`/`--plain` `[FILE|-]`
(stdin when omitted or `-`). Input is mixed text; http(s) links are extracted and deduplicated, bare domains get `https://` prepended.

TUI keys: `↑/↓` or `j/k` select · `Enter`/`Tab` full text ·
`a` export one md · `b` export merged md · `q` quit.

### HTTP

```sh
curl -X POST http://127.0.0.1:8787/summarize \
  -H 'Content-Type: application/json' \
  -d '{"kind":"text","content":"...","options":{"style":"condensed","language":"zh-Hans"}}'

curl -X POST http://127.0.0.1:8787/export \
  -H 'Content-Type: application/json' \
  -d '{"markdown":"# Title\n\nBody","filename":"Title"}'
```

- `GET /health` → `{"status":"ok"}`
- `POST /summarize`: `kind` supports `text` / `html` / `video` / `screenshot`; `video` requires `path`; `screenshot` requires `path` or `content` (base64 image);
  `options.ocrLanguages` / `options.ocrFast` control OCR; optional `title`; missing `options` fall back to defaults; legacy `keepImages` is ignored
- `POST /export`: writes Markdown into `~/Downloads/SummaryBOYK` and returns `{"path": ...}`
- `OPTIONS *`: 204 + CORS headers; **`Allow-Origin` is echoed only for `safari-web-extension://` origins** (with `Vary: Origin`); any other `Origin` gets 403
- security: requests with a non-extension `Origin` get 403; `POST /summarize` and `POST /export` require `Content-Type: application/json` (else 415), preventing plain web pages from burning local quota via simple requests
- binds `127.0.0.1` only by default; 10 MiB request body cap; access log (method, path, status, duration, Origin)

### Output

`Summary` JSON: `title`, `abstract`, `keyPoints`, `sections`, `images` (always an empty array, images are not parsed), `transcript`, `ocr`, `provenance`, `usage`.
`usage` contains `calls`, `promptTokens`, `completionTokens`, `cacheHitTokens`, `cacheMissTokens`, `totalTokens`, `costCNY`, `pricingNote`.

## Security

(BYOK: your own key; everything below is verifiable in this repo)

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

## Verified

- `go vet ./...`, `gofmt -l .`, `go build` pass; `go test ./... -count=1` **all 129 tests pass**
  (summary 25, httpapi 19, transcribe 15, setup 11, config 10, llm 8, service 7, ocr 6, features 6, tui 6, extract 5, batch 4, markdown 4, pricing 2, lang 1)
- OCR (verified locally): system Vision recognizes mixed Chinese/English screenshots (~0.3 s/image); both CLI `--file` and HTTP `POST /summarize {"kind":"screenshot"}` return `ocr.text` with `hadOCR=true`
- Real DeepSeek (deepseek-flash, thinking disabled):
  - Wikipedia "人工智能" 4500 chars → 1697 chars (37.7%), 6 keyPoints, 3 sections, 2 calls, 9437 tokens, ¥0.01127
  - Wikipedia "冷战" 6000 chars → 1505 chars (25.1%), 2 calls, 13497 tokens, ¥0.01422
  - Short text 299 chars → 135 chars (45.2%), 2 keyPoints, 0 sections, 1 call
  - Foreign→Chinese: English source + `language: zh-Hans` → Chinese abstract and key points, 2 calls (summarize + translate)
  - Voice fix: input "作者认为…本文介绍了…" → output in direct-statement voice
- HTTP: `/health`, `/summarize` (real DeepSeek), `/export`, invalid JSON 422, `OPTIONS` preflight 204 + CORS
- batch: mock provider 2 done 1 failed; `--out` merges Markdown; TUI verified in a pty exporting single and merged md and quitting cleanly
- Safari Userscript: enabled manually and verified end-to-end on a real Zhihu page (SSR extraction + `POST /summarize` + panel + `POST /export` writing `~/Downloads/SummaryBOYK/信息时代豪华车品牌：以谦卑致豪华.md`)
- Background service (verified locally): `install` → launched by launchd, `status` reports all four checks, real DeepSeek call succeeds (1 call, 814 tokens); after `kill -9` launchd restarts it with a new PID; `uninstall` cleans up while keeping logs; repeat `install` is idempotent and keeps config
- `setup` wizard (pty-tested): provider selection → masked input (`***` on screen, plaintext never shown) → feature multi-select (OCR / video-audio with dependency status) → config saved 0600 with correct provider/key/features → failed 401 verification triggers a retry prompt

## Not Implemented / Roadmap

- OCR is macOS-only (system Vision framework, cgo build); non-macOS returns `ErrUnsupported`, no cross-platform fallback yet
- Video visuals: only the audio stream is transcribed today; keyframes + timestamp merging yet to be designed
- Costs are estimates from API-reported usage and the price table; public holidays not handled; other billing items not included
- Prompt post-processing only catches literal containment duplicates; differently worded semantic repeats still rely on the prompt
- Short-text threshold is fixed at 600 characters (`summary.BriefCharacterLimit`)
- The Userscripts script directory is macOS TCC-protected and cannot be written from the terminal; copy the script manually
