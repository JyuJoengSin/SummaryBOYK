// Package extract 用 Mozilla Readability 的 Go 移植（codeberg.org/readeck/go-readability/v2）
// 从 HTML 或 URL 中提取正文与元数据。
package extract

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	readability "codeberg.org/readeck/go-readability/v2"
	"golang.org/x/net/html/charset"
)

// MaxHTMLBytes 限制单页读取大小（5 MiB），防止异常大页面拖垮进程。
const MaxHTMLBytes = 5 << 20

// Result 是正文提取结果。
type Result struct {
	Title    string
	Byline   string
	SiteName string
	Language string
	Excerpt  string
	SiteURL  string
	Text     string
}

// FromHTML 从 HTML 字符串提取正文。baseURL 可为 nil（相对链接不解析）。
// 先移除显著的页面噪声块（script/style/nav/aside/footer/form 等）再交给 Readability，
// 这样短页面、导航感很强的页面不会把导航文字掉进正文。
// Readability 失败或正文为空时回退到简单的标签剥离，保证短页面也有内容可总结。
func FromHTML(pageHTML string, baseURL *url.URL) (Result, error) {
	cleaned := preclean(pageHTML)
	parser := readability.NewParser()
	article, err := parser.Parse(strings.NewReader(cleaned), baseURL)
	if err == nil && article.Node != nil {
		text := strings.TrimSpace(articleText(article))
		if text != "" {
			return Result{
				Title:    strings.TrimSpace(article.Title()),
				Byline:   strings.TrimSpace(article.Byline()),
				SiteName: strings.TrimSpace(article.SiteName()),
				Language: strings.TrimSpace(article.Language()),
				Excerpt:  strings.TrimSpace(article.Excerpt()),
				SiteURL:  baseURLString(baseURL),
				Text:     text,
			}, nil
		}
	}

	// 回退：短页面或 Readability 判定不可读时，剥掉脚本/样式/导航后取文字。
	fallback := fallbackText(cleaned)
	if fallback == "" {
		if err != nil {
			return Result{}, fmt.Errorf("readability failed and fallback empty: %w", err)
		}
		return Result{}, fmt.Errorf("no readable content found")
	}
	return Result{
		Title:   fallbackTitle(cleaned),
		SiteURL: baseURLString(baseURL),
		Text:    fallback,
	}, nil
}

// preclean 移除页面级噪声块；保留 header（文章级 header 可能含标题与署名）。
func preclean(pageHTML string) string {
	s := pageHTML
	for _, tag := range []string{"script", "style", "noscript", "svg", "iframe", "template", "form", "nav", "aside", "footer"} {
		s = removeBlocks(s, tag)
	}
	return s
}

// Fetch 下载 URL 并按 Readability 提取正文。自动按响应声明的编码解码为 UTF-8。
func Fetch(ctx context.Context, rawURL string, timeout time.Duration) (Result, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return Result{}, fmt.Errorf("invalid URL: %q", rawURL)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return Result{}, fmt.Errorf("unsupported URL scheme: %s", parsed.Scheme)
	}
	if timeout <= 0 {
		timeout = 30 * time.Second
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return Result{}, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Safari/605.1.15")
	req.Header.Set("Accept", "text/html,application/xhtml+xml")

	client := &http.Client{Timeout: timeout}
	resp, err := client.Do(req)
	if err != nil {
		return Result{}, fmt.Errorf("fetch failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Result{}, fmt.Errorf("fetch failed: HTTP %d", resp.StatusCode)
	}
	contentType := resp.Header.Get("Content-Type")
	if contentType != "" && !strings.Contains(strings.ToLower(contentType), "text/html") && !strings.Contains(strings.ToLower(contentType), "application/xhtml") {
		return Result{}, fmt.Errorf("URL is not an HTML document (Content-Type: %s)", contentType)
	}

	limited := io.LimitReader(resp.Body, MaxHTMLBytes)
	utf8Reader, err := charset.NewReader(limited, contentType)
	if err != nil {
		return Result{}, fmt.Errorf("cannot detect charset: %w", err)
	}
	data, err := io.ReadAll(utf8Reader)
	if err != nil {
		return Result{}, fmt.Errorf("read body failed: %w", err)
	}

	result, err := FromHTML(string(data), parsed)
	if err != nil {
		return Result{}, err
	}
	if result.Title == "" {
		result.Title = fallbackTitle(string(data))
	}
	return result, nil
}

func articleText(article readability.Article) string {
	var b strings.Builder
	if err := article.RenderText(&b); err != nil {
		return ""
	}
	lines := strings.Split(b.String(), "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

func baseURLString(u *url.URL) string {
	if u == nil {
		return ""
	}
	return u.String()
}

// fallbackText 是极简的标签剥离：去掉 head 与噪声块，块级标签换行，其余标签去空。
func fallbackText(pageHTML string) string {
	s := pageHTML
	s = removeBlocks(s, "head")
	for _, tag := range []string{"script", "style", "noscript", "svg", "nav", "header", "footer", "aside", "form", "iframe", "template"} {
		s = removeBlocks(s, tag)
	}
	for _, tag := range []string{"p", "div", "section", "article", "li", "h1", "h2", "h3", "h4", "h5", "h6", "blockquote", "pre", "br", "tr"} {
		s = replaceTagWithNewline(s, tag)
	}
	s = stripTags(s)
	s = htmlUnescape(s)

	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.Join(strings.Fields(line), " ")
		if line != "" {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}

func fallbackTitle(pageHTML string) string {
	lower := strings.ToLower(pageHTML)
	start := strings.Index(lower, "<title")
	if start < 0 {
		return ""
	}
	openEnd := strings.IndexByte(pageHTML[start:], '>')
	if openEnd < 0 {
		return ""
	}
	rest := pageHTML[start+openEnd+1:]
	end := strings.Index(strings.ToLower(rest), "</title>")
	if end < 0 {
		return ""
	}
	return strings.TrimSpace(htmlUnescape(rest[:end]))
}

func removeBlocks(s, tag string) string {
	lower := strings.ToLower(s)
	var b strings.Builder
	i := 0
	for {
		open := strings.Index(lower[i:], "<"+tag)
		if open < 0 {
			b.WriteString(s[i:])
			break
		}
		open += i
		// 确认标签名边界，避免 <nav 匹配 <navigation 之类。
		after := open + 1 + len(tag)
		if after < len(lower) {
			c := lower[after]
			if c != '>' && c != ' ' && c != '\t' && c != '\n' && c != '\r' && c != '/' {
				b.WriteString(s[i : open+1])
				i = open + 1
				continue
			}
		}
		closeTag := "</" + tag
		close := strings.Index(lower[after:], closeTag)
		if close < 0 {
			// 没有闭合标签：一直删到结尾。
			b.WriteString(s[i:open])
			break
		}
		close += after
		gt := strings.IndexByte(s[close:], '>')
		if gt < 0 {
			b.WriteString(s[i:open])
			break
		}
		b.WriteString(s[i:open])
		b.WriteByte(' ')
		i = close + gt + 1
	}
	return b.String()
}

func replaceTagWithNewline(s, tag string) string {
	lower := strings.ToLower(s)
	var b strings.Builder
	i := 0
	for {
		open := strings.Index(lower[i:], "</"+tag)
		if open < 0 {
			b.WriteString(s[i:])
			break
		}
		open += i
		after := open + 2 + len(tag)
		if after < len(lower) {
			c := lower[after]
			if c != '>' && c != ' ' && c != '\t' && c != '\n' && c != '\r' {
				b.WriteString(s[i : open+1])
				i = open + 1
				continue
			}
		}
		gt := strings.IndexByte(s[open:], '>')
		if gt < 0 {
			b.WriteString(s[i:])
			break
		}
		b.WriteString(s[i:open])
		b.WriteByte('\n')
		i = open + gt + 1
	}
	return b.String()
}

func stripTags(s string) string {
	var b strings.Builder
	inTag := false
	for _, r := range s {
		switch {
		case r == '<':
			inTag = true
		case r == '>':
			inTag = false
		case !inTag:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func htmlUnescape(s string) string {
	replacer := strings.NewReplacer(
		"&nbsp;", " ", "&amp;", "&", "&lt;", "<", "&gt;", ">",
		"&quot;", "\"", "&#39;", "'", "&apos;", "'", "&mdash;", "—", "&ndash;", "–", "&hellip;", "…",
	)
	return replacer.Replace(s)
}
