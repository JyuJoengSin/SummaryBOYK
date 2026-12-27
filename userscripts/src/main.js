// ---------------------------------------------------------------------------
// SummaryBOYK userscript 主体（由 build.sh 与 metadata、Readability.js 拼接）
// ---------------------------------------------------------------------------

(function () {
  "use strict";

  const SERVICE = "http://127.0.0.1:8787";
  const ROOT_ID = "summaryboyk-root";
  const TARGET_LANGUAGE = "zh-Hans";
  const FAB_POS_KEY = "summaryboyk.fab.pos.v1"; // GM 存储：按钮位置（视口宽高的 0..1 比例）

  // ---------------------------------------------------------------------------
  // 工具函数
  // ---------------------------------------------------------------------------

  function escapeHtml(s) {
    return String(s == null ? "" : s)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;");
  }

  function formatUsage(usage) {
    if (!usage) return "";
    const parts = [];
    if (usage.totalTokens) parts.push(Number(usage.totalTokens).toLocaleString() + " tokens");
    if (typeof usage.costCNY === "number") {
      const c = usage.costCNY;
      const shown = c >= 0.01 ? c.toFixed(4) : c.toFixed(6).replace(/0+$/, "").replace(/\.$/, "");
      parts.push("≈ ¥" + shown);
    }
    if (usage.pricingNote) parts.push(usage.pricingNote);
    if (usage.calls > 1) parts.push(usage.calls + " 次调用");
    return parts.join(" · ");
  }

  function renderMarkdown(summary, sourceUrl) {
    const lines = [];
    const title = (summary.title || "总结").trim();
    lines.push("# " + title, "");
    if (summary.abstract) lines.push(String(summary.abstract).trim(), "");
    const points = summary.keyPoints || [];
    for (const p of points) lines.push("- " + p.text);
    if (points.length) lines.push("");
    for (const sec of summary.sections || []) {
      if (sec.heading) lines.push("## " + sec.heading, "");
      for (const p of sec.points || []) lines.push("- " + p.text);
      lines.push("");
    }
    lines.push("---", "");
    if (sourceUrl) lines.push("来源：" + sourceUrl + "  ");
    const prov = summary.provenance || {};
    lines.push("模型：" + [prov.provider, prov.model].filter(Boolean).join(" · ") + "  ");
    const usageLine = formatUsage(summary.usage);
    if (usageLine) lines.push("消耗：" + usageLine);
    return lines.join("\n").replace(/\n{3,}/g, "\n\n").trim() + "\n";
  }

  // ---------------------------------------------------------------------------
  // 与本地 Go 服务通信（GM.xmlHttpRequest 不受页面 CSP / 混合内容限制）
  // ---------------------------------------------------------------------------

  async function postJSON(path, body) {
    let resp;
    try {
      resp = await GM.xmlHttpRequest({
        method: "POST",
        url: SERVICE + path,
        headers: { "Content-Type": "application/json" },
        data: JSON.stringify(body),
        timeout: 300000,
      });
    } catch (err) {
      throw new Error("无法连接本地服务（127.0.0.1:8787），请先运行 summaryboyk serve");
    }
    let data = null;
    try {
      data = JSON.parse(resp.responseText);
    } catch (e) {
      data = null;
    }
    if (resp.status < 200 || resp.status >= 300) {
      throw new Error((data && data.error) || "本地服务返回 HTTP " + resp.status);
    }
    return data;
  }

  // ---------------------------------------------------------------------------
  // 正文提取
  // ---------------------------------------------------------------------------

  function extractArticle() {
    try {
      const clone = document.cloneNode(true);
      // Readability 定义在脚本顶部（内嵌，见 build.sh 拼接顺序）。
      const reader = new Readability(clone, { charThreshold: 200 });
      const article = reader.parse();
      if (article && article.textContent && article.textContent.trim().length > 50) {
        return {
          title: (article.title || document.title || "").trim(),
          text: normalizeText(article.textContent),
        };
      }
    } catch (e) {
      // 回退到 innerText
    }
    return {
      title: (document.title || "").trim(),
      text: normalizeText(document.body ? document.body.innerText : ""),
    };
  }

  function normalizeText(text) {
    return String(text || "")
      .replace(/\u00a0/g, " ")
      .replace(/[ \t]+/g, " ")
      .replace(/\n\s*\n\s*\n+/g, "\n\n")
      .trim();
  }

  // ---------------------------------------------------------------------------
  // UI（Shadow DOM，避免页面样式干扰）
  // ---------------------------------------------------------------------------

  const STYLES = `
    .sb-card {
      width: 380px; max-height: 80vh; overflow-y: auto;
      background: #fff; color: #1a1a1a;
      border: 1px solid #d0d0d0; border-radius: 10px;
      box-shadow: 0 8px 28px rgba(0,0,0,.18);
      font: 13px/1.55 -apple-system, BlinkMacSystemFont, "PingFang SC", sans-serif;
      padding: 14px 16px;
    }
    .head { display: flex; justify-content: space-between; align-items: center; gap: 8px; margin-bottom: 8px; }
    .title { font-weight: 600; font-size: 14px; flex: 1; }
    .btn { border: 1px solid #c8c8c8; background: #fff; border-radius: 6px; padding: 3px 8px; cursor: pointer; font-size: 12px; color: #333; }
    .btn:hover { background: #f2f2f2; }
    .close { border: none; background: none; font-size: 18px; cursor: pointer; color: #888; line-height: 1; }
    .abstract { margin: 0 0 10px; }
    .point { margin: 4px 0; }
    .heading { margin-top: 10px; font-weight: 600; }
    .foot { margin-top: 10px; font-size: 11px; color: #999; }
    .foot .cost { margin-top: 2px; color: #777; }
    .notice { margin-top: 8px; font-size: 12px; color: #1a7f37; word-break: break-all; }
    .error { color: #b00020; }
    .loading { color: #555; }
  `;

  let rootHost = null;
  let shadow = null;
  let panelEl = null;
  let noticeEl = null;
  let lastSummary = null;
  let lastSourceUrl = location.href;
  let busy = false;

  function ensureRoot() {
    if (rootHost && document.documentElement.contains(rootHost)) return rootHost;
    rootHost = document.createElement("div");
    rootHost.id = ROOT_ID;
    rootHost.style.cssText = "position:fixed;top:16px;right:16px;z-index:2147483647;";
    shadow = rootHost.attachShadow({ mode: "open" });
    shadow.innerHTML = `<style>${STYLES}</style><div class="sb-card" data-role="panel"></div>`;
    panelEl = shadow.querySelector('[data-role="panel"]');
    panelEl.addEventListener("click", onPanelClick);
    document.documentElement.appendChild(rootHost);
    return rootHost;
  }

  function onPanelClick(e) {
    const t = e.target;
    if (!t || !t.classList) return;
    if (t.classList.contains("close")) {
      rootHost.remove();
      rootHost = null;
      return;
    }
    if (t.classList.contains("save")) {
      saveMarkdown();
    }
  }

  function showLoading(text) {
    ensureRoot();
    panelEl.innerHTML = `<div class="head"><span class="title">SummaryBOYK</span><button class="close" title="关闭">×</button></div><div class="loading">${escapeHtml(text || "正在总结…")}</div>`;
  }

  function showError(message) {
    ensureRoot();
    panelEl.innerHTML = `<div class="head"><span class="title">SummaryBOYK</span><button class="close" title="关闭">×</button></div><div class="error">${escapeHtml(message)}</div>`;
  }

  function renderSummary(summary, sourceUrl) {
    lastSummary = summary;
    lastSourceUrl = sourceUrl || location.href;
    ensureRoot();
    const parts = [];
    parts.push(`<div class="head"><span class="title">${escapeHtml(summary.title || "总结")}</span><button class="btn save">保存 Markdown</button><button class="close" title="关闭">×</button></div>`);
    parts.push(`<div class="abstract">${escapeHtml(summary.abstract || "")}</div>`);
    for (const p of summary.keyPoints || []) {
      parts.push(`<div class="point">${escapeHtml(p.text)}</div>`);
    }
    for (const sec of summary.sections || []) {
      if (sec.heading) parts.push(`<div class="heading">${escapeHtml(sec.heading)}</div>`);
      for (const p of sec.points || []) {
        parts.push(`<div class="point">${escapeHtml(p.text)}</div>`);
      }
    }
    const prov = summary.provenance || {};
    const modelLine = [prov.provider, prov.model].filter(Boolean).map(escapeHtml).join(" · ");
    const costLine = escapeHtml(formatUsage(summary.usage));
    parts.push(`<div class="foot"><div>${modelLine}</div>${costLine ? `<div class="cost">${costLine}</div>` : ""}</div>`);
    parts.push(`<div class="notice" data-role="notice"></div>`);
    panelEl.innerHTML = parts.join("");
    noticeEl = shadow.querySelector('[data-role="notice"]');
  }

  async function saveMarkdown() {
    if (!lastSummary) return;
    const md = renderMarkdown(lastSummary, lastSourceUrl);
    const title = lastSummary.title || "总结";
    if (noticeEl) {
      noticeEl.className = "notice";
      noticeEl.textContent = "正在保存…";
    }
    try {
      const res = await postJSON("/export", { markdown: md, filename: title });
      if (noticeEl) noticeEl.textContent = "已保存：" + res.path;
    } catch (err) {
      // 回退：复制到剪贴板
      try {
        await GM.setClipboard(md, "text/plain");
        if (noticeEl) noticeEl.textContent = "已复制到剪贴板（写入下载目录失败：" + err.message + "）";
      } catch (e2) {
        if (noticeEl) {
          noticeEl.className = "notice error";
          noticeEl.textContent = "保存失败：" + err.message;
        }
      }
    }
  }

  // ---------------------------------------------------------------------------
  // 总结流程
  // ---------------------------------------------------------------------------

  async function summarizeSelection() {
    const text = (window.getSelection() ? window.getSelection().toString() : "").trim();
    if (!text) {
      showError("没有选中的文本。");
      return;
    }
    await runSummarize({ content: text, title: "", sourceUrl: location.href });
  }

  async function summarizePage() {
    if (busy) return;
    busy = true;
    showLoading("正在提取正文并总结…");
    try {
      const article = extractArticle();
      if (!article.text) {
        showError("页面没有可总结的文本。");
        return;
      }
      await runSummarize({ content: article.text, title: article.title, sourceUrl: location.href });
    } catch (err) {
      showError(err.message || String(err));
    } finally {
      busy = false;
    }
  }

  async function runSummarize(payload) {
    busy = true;
    showLoading("正在总结…");
    try {
      const summary = await postJSON("/summarize", {
        kind: "text",
        content: payload.content,
        title: payload.title || undefined,
        options: { style: "condensed", language: TARGET_LANGUAGE },
      });
      renderSummary(summary, payload.sourceUrl);
    } catch (err) {
      showError(err.message || String(err));
    } finally {
      busy = false;
    }
  }

  // ---------------------------------------------------------------------------
  // 交互入口：选中文字 → 气泡按钮；可拖动「总结本页」按钮 / Alt+Shift+S → 总结
  // ---------------------------------------------------------------------------

  let pill = null;
  let pillTimer = null;

  function ensurePill() {
    if (pill && document.documentElement.contains(pill)) return pill;
    pill = document.createElement("button");
    pill.className = "summaryboyk-pill";
    pill.textContent = "总结选区";
    pill.style.display = "none";
    pill.addEventListener("mousedown", (e) => {
      e.preventDefault(); // 保持选区不被清除
    });
    pill.addEventListener("click", () => {
      hidePill();
      summarizeSelection();
    });
    document.documentElement.appendChild(pill);
    return pill;
  }

  function showPill(x, y) {
    ensurePill();
    const left = Math.min(Math.max(8, x), window.innerWidth - 110);
    const top = Math.min(Math.max(8, y), window.innerHeight - 44);
    pill.style.left = left + "px";
    pill.style.top = top + "px";
    pill.style.display = "block";
  }

  function hidePill() {
    if (pill) pill.style.display = "none";
  }

  function injectPillStyles() {
    // 气泡按钮和页面按钮在 shadow DOM 外，需要单独的样式表。
    if (document.getElementById("summaryboyk-style")) return;
    const style = document.createElement("style");
    style.id = "summaryboyk-style";
    style.textContent = `
      .summaryboyk-pill {
        position: fixed; z-index: 2147483647; cursor: pointer;
        background: #1c4a85; color: #fff; border: none; border-radius: 999px;
        padding: 6px 12px; font: 13px/1.4 -apple-system, "PingFang SC", sans-serif;
        box-shadow: 0 4px 14px rgba(0,0,0,.25);
      }
      .summaryboyk-pill:hover { background: #163b6b; }
      .summaryboyk-fab {
        position: fixed; z-index: 2147483646; cursor: grab;
        background: #1c4a85; color: #fff; border: none; border-radius: 999px;
        padding: 8px 14px; font: 12px/1.3 -apple-system, "PingFang SC", sans-serif;
        box-shadow: 0 4px 14px rgba(0,0,0,.25); opacity: .85;
        touch-action: none; user-select: none; -webkit-user-select: none;
      }
      .summaryboyk-fab:hover { opacity: 1; }
      .summaryboyk-fab.dragging { cursor: grabbing; opacity: 1; }
    `;
    (document.head || document.documentElement).appendChild(style);
  }

  function setupListeners() {
    injectPillStyles();

    document.addEventListener("mouseup", (e) => {
      const target = e.target;
      if (target && (target.closest && (target.closest("#" + ROOT_ID) || (pill && target === pill)))) return;
      clearTimeout(pillTimer);
      pillTimer = setTimeout(() => {
        const sel = window.getSelection();
        const text = sel ? sel.toString().trim() : "";
        if (text.length > 0) {
          let rect;
          try {
            rect = sel.getRangeAt(0).getBoundingClientRect();
          } catch (err) {
            rect = null;
          }
          const x = rect ? rect.left : e.clientX;
          const y = rect ? Math.min(rect.bottom + 8, window.innerHeight - 50) : e.clientY;
          ensurePill();
          pill.className = "summaryboyk-pill";
          showPill(x, y);
        } else {
          hidePill();
        }
      }, 150);
    });

    // 点击空白处收起气泡
    document.addEventListener("mousedown", (e) => {
      if (pill && e.target !== pill) hidePill();
    });

    // 悬浮按钮「总结本页」：可拖动，位置存 GM；点击（未拖动）才触发总结。
    // 默认放在右侧边缘、垂直约 62% 处，避开右下角常见的页面按钮（如知乎）。
    if (!document.getElementById("summaryboyk-fab")) {
      const btn = document.createElement("button");
      btn.id = "summaryboyk-fab";
      btn.className = "summaryboyk-fab";
      btn.type = "button";
      btn.textContent = "总结本页";
      btn.title = "点击总结整页；按住拖动可改位置（Alt+Shift+S 快捷键）";
      document.documentElement.appendChild(btn);
      setupFab(btn);
    }

    // 快捷键：Alt+Shift+S 有选区则总结选区，否则总结整页。
    // macOS 上 Alt 会改变 key 字符，所以用 e.code === "KeyS" 判断。
    document.addEventListener(
      "keydown",
      (e) => {
        if (!e.altKey || !e.shiftKey || e.metaKey || e.ctrlKey) return;
        if (e.code !== "KeyS" && String(e.key).toLowerCase() !== "s") return;
        e.preventDefault();
        e.stopPropagation();
        if (busy) return;
        const sel = window.getSelection();
        const text = sel ? sel.toString().trim() : "";
        if (text) summarizeSelection();
        else summarizePage();
      },
      true
    );
  }

  // ---------------------------------------------------------------------------
  // 可拖动悬浮按钮
  // ---------------------------------------------------------------------------

  let fabPos = null; // 记忆的位置（比例）；null 表示默认位置

  function clampPos(left, top, w, h) {
    const maxL = Math.max(4, window.innerWidth - w - 4);
    const maxT = Math.max(4, window.innerHeight - h - 4);
    return {
      left: Math.min(Math.max(4, left), maxL),
      top: Math.min(Math.max(4, top), maxT),
    };
  }

  function placeFab(btn) {
    const w = btn.offsetWidth || 80;
    const h = btn.offsetHeight || 32;
    let left, top;
    if (fabPos && typeof fabPos.x === "number" && typeof fabPos.y === "number") {
      left = fabPos.x * Math.max(0, window.innerWidth - w);
      top = fabPos.y * Math.max(0, window.innerHeight - h);
    } else {
      left = window.innerWidth - w - 18;
      top = window.innerHeight * 0.62;
    }
    const p = clampPos(left, top, w, h);
    btn.style.left = p.left + "px";
    btn.style.top = p.top + "px";
  }

  async function saveFabPos(btn) {
    const w = btn.offsetWidth || 80;
    const h = btn.offsetHeight || 32;
    const vw = Math.max(1, window.innerWidth - w);
    const vh = Math.max(1, window.innerHeight - h);
    const rect = btn.getBoundingClientRect();
    fabPos = {
      x: Math.min(1, Math.max(0, rect.left / vw)),
      y: Math.min(1, Math.max(0, rect.top / vh)),
    };
    try {
      if (typeof GM.setValue === "function") await GM.setValue(FAB_POS_KEY, fabPos);
    } catch (e) {
      // 持久化失败不影响本次拖动
    }
  }

  function setupFab(btn) {
    // 先按记忆位置摆放（异步读取 GM 存储）。
    try {
      if (typeof GM.getValue === "function") {
        GM.getValue(FAB_POS_KEY, null)
          .then((v) => {
            if (v && typeof v.x === "number" && typeof v.y === "number") {
              fabPos = v;
              placeFab(btn);
            }
          })
          .catch(() => {});
      }
    } catch (e) {
      // ignore
    }
    placeFab(btn);

    let dragging = false;
    let moved = false;
    let startX = 0;
    let startY = 0;
    let originLeft = 0;
    let originTop = 0;

    btn.addEventListener("pointerdown", (e) => {
      if (e.button !== 0) return;
      dragging = true;
      moved = false;
      startX = e.clientX;
      startY = e.clientY;
      const rect = btn.getBoundingClientRect();
      originLeft = rect.left;
      originTop = rect.top;
      try {
        btn.setPointerCapture(e.pointerId);
      } catch (err) {
        // ignore
      }
      btn.classList.add("dragging");
      e.preventDefault();
    });

    btn.addEventListener("pointermove", (e) => {
      if (!dragging) return;
      const dx = e.clientX - startX;
      const dy = e.clientY - startY;
      if (!moved && Math.hypot(dx, dy) < 5) return; // 小于阈值视为点击抖动
      moved = true;
      const p = clampPos(originLeft + dx, originTop + dy, btn.offsetWidth || 80, btn.offsetHeight || 32);
      btn.style.left = p.left + "px";
      btn.style.top = p.top + "px";
    });

    const finish = (e, cancelled) => {
      if (!dragging) return;
      dragging = false;
      btn.classList.remove("dragging");
      try {
        if (e && e.pointerId != null) btn.releasePointerCapture(e.pointerId);
      } catch (err) {
        // ignore
      }
      if (cancelled) return;
      if (moved) {
        saveFabPos(btn);
      } else {
        if (!busy) summarizePage();
      }
    };
    btn.addEventListener("pointerup", (e) => finish(e, false));
    btn.addEventListener("pointercancel", (e) => finish(e, true));
    // 键盘可达性：聚焦后按 Enter / Space 会派发 detail === 0 的 click；
    // 鼠标/触控的 click（detail >= 1）已由 pointerup 处理，这里不重复触发。
    btn.addEventListener("click", (e) => {
      if (e.detail === 0 && !busy) summarizePage();
    });

    window.addEventListener("resize", () => placeFab(btn));
  }

  setupListeners();
})();
