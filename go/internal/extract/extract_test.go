package extract

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestFromHTMLReadabilityPath(t *testing.T) {
	body := strings.Repeat("这是一段用于测试的正文内容，包含具体的信息和事实，长度足以让 Readability 判定为可读文章。", 12)
	page := `<!doctype html><html lang="zh-CN"><head><title>测试文章标题</title></head>
<body>
  <nav>首页 关于 联系</nav>
  <article>
    <h1>测试文章标题</h1>
    <p>` + body + `</p>
    <p>第二段正文，补充更多细节。</p>
  </article>
  <footer>版权所有</footer>
  <script>var x = 1;</script>
</body></html>`
	base, _ := url.Parse("https://example.com/post/1")
	res, err := FromHTML(page, base)
	if err != nil {
		t.Fatalf("FromHTML: %v", err)
	}
	if res.Title != "测试文章标题" {
		t.Fatalf("title = %q", res.Title)
	}
	if !strings.Contains(res.Text, "这是一段用于测试的正文内容") {
		t.Fatalf("missing body text: %.100s", res.Text)
	}
	if strings.Contains(res.Text, "版权所有") || strings.Contains(res.Text, "var x") {
		t.Fatalf("noise leaked into text: %.200s", res.Text)
	}
	if res.SiteURL != "https://example.com/post/1" {
		t.Fatalf("siteURL = %q", res.SiteURL)
	}
}

func TestFromHTMLFallbackForShortPage(t *testing.T) {
	page := `<html><head><title>短页</title></head><body><nav>导航</nav><p>只有一小段文字。</p><script>bad()</script></body></html>`
	res, err := FromHTML(page, nil)
	if err != nil {
		t.Fatalf("FromHTML: %v", err)
	}
	if res.Title != "短页" {
		t.Fatalf("title = %q", res.Title)
	}
	if !strings.Contains(res.Text, "只有一小段文字") {
		t.Fatalf("text = %q", res.Text)
	}
	if strings.Contains(res.Text, "导航") {
		t.Fatalf("nav leaked: %q", res.Text)
	}
}

func TestFromHTMLEmpty(t *testing.T) {
	if _, err := FromHTML("<html><body><script>x</script></body></html>", nil); err == nil {
		t.Fatal("expected error for empty page")
	}
}

func TestFetch(t *testing.T) {
	body := strings.Repeat("This is an article body sentence with enough words to pass the readability threshold easily. ", 12)
	page := `<html><head><title>Fetch Test</title></head><body><article><p>` + body + `</p></article></body></html>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(page))
	}))
	defer srv.Close()

	res, err := Fetch(context.Background(), srv.URL+"/article", 0)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if res.Title != "Fetch Test" {
		t.Fatalf("title = %q", res.Title)
	}
	if !strings.Contains(res.Text, "article body sentence") {
		t.Fatalf("text = %q", res.Text)
	}
}

func TestFetchRejectsBadInputs(t *testing.T) {
	if _, err := Fetch(context.Background(), "not a url", 0); err == nil {
		t.Fatal("expected error for invalid URL")
	}
	if _, err := Fetch(context.Background(), "ftp://example.com/x", 0); err == nil {
		t.Fatal("expected error for unsupported scheme")
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/404":
			w.WriteHeader(http.StatusNotFound)
		case "/json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"a":1}`))
		}
	}))
	defer srv.Close()
	if _, err := Fetch(context.Background(), srv.URL+"/404", 0); err == nil {
		t.Fatal("expected error for HTTP 404")
	}
	if _, err := Fetch(context.Background(), srv.URL+"/json", 0); err == nil {
		t.Fatal("expected error for non-HTML content")
	}
}
