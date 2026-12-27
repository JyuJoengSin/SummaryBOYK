# SummaryBOYK Userscript（Safari · Userscripts）

通过 [Userscripts](https://apps.apple.com/app/userscripts/id1463298887)（quoid/userscripts，开源、App Store 签名）在 Safari 中使用。
不需要 Apple 开发者证书，也不需要每次重启 Safari 后重新打开「开发 → 允许未签名扩展」。

## 文件

- `summaryboyk.user.js`：构建产物（可直接安装的完整脚本，内嵌 Readability）。
- `src/header.js`：userscript 元数据（`@name` `@version` `@grant` 等）。
- `src/main.js`：脚本主体（正文提取、面板 UI、GM 请求、Markdown 导出）。
- `vendor/Readability.js`：Mozilla Readability（Apache-2.0）原文件。
- `build.sh`：把 header + Readability + main 拼成 `summaryboyk.user.js`。

修改源码后重新构建：

```sh
./userscripts/build.sh
```

脚本通过 `GM.xmlHttpRequest` 调用本地 Go 服务 `http://127.0.0.1:8787`；页面内 Shadow DOM 面板展示标题、概述、要点、分节与本次消耗；「保存 Markdown」按钮调用服务的 `POST /export` 写入 `~/Downloads/SummaryBOYK/`，失败时回退为复制到剪贴板。

## 安装

1. 安装 Userscripts（App Store），在 Safari → 设置 → 扩展 中启用。
2. 把 `summaryboyk.user.js` 放进 Userscripts 的脚本目录（在 Userscripts 应用里可以看到实际目录位置；终端受 TCC 保护无法直接写入）。
3. 打开 Userscripts 弹窗一次，让扩展重新加载脚本列表。
4. 确保本地服务在运行：`summaryboyk serve --provider deepseek`（默认 `127.0.0.1:8787`）。

> 注意：`summaryboyk.user.js` 是构建产物也是安装用的文件，移动它到 Userscripts 目录时请**复制**而不是剪切，或在移动后再跑一次 `./userscripts/build.sh` 重新生成。

## 用法

- 选中文字 → 出现「总结选区」气泡 → 点击后总结选区。
- 右侧边缘的「总结本页」按钮 → Readability 提取正文后总结整页。按钮可按住拖动到任意位置，松手后位置存入 GM 存储记下（跨页面/重启 Safari 有效）；点击（未拖动）才触发总结。
- 快捷键 `Alt+Shift+S`：有选区则总结选区，否则总结整页。
- 面板右上角「保存 Markdown」→ 写入 `~/Downloads/SummaryBOYK/<标题>.md`。
- 外文页面：先按原文语言总结，再翻译成中文呈现（`options.language = "zh-Hans"`）。
- 摘要为直接陈述视角，不出现「作者认为 / 本文介绍」等第三方转述。

## 说明

- 脚本通过 `GM.xmlHttpRequest` 访问 `http://127.0.0.1:8787`，不受页面 CSP 与 HTTPS 混合内容限制。
- Userscripts 没有 WebExtension 的 `contextMenus` / `downloads` API；右键菜单由页面内气泡按钮替代，下载由本地服务 `/export` 写入。
- 服务未启动时面板会提示「无法连接本地服务（127.0.0.1:8787）」。
