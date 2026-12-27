package batch

import (
	"context"
	"strings"
	"testing"
	"time"

	"summaryboyk/internal/llm"
	"summaryboyk/internal/summary"
)

func TestExtractURLs(t *testing.T) {
	text := `收藏的文章：
https://example.com/a 这个不错
看这里 https://example.com/b?x=1，还有 https://example.com/a
example.com/c/path
# https://example.com/ignored-comment
https://example.com/d).
`
	got := ExtractURLs(text)
	want := []string{
		"https://example.com/a",
		"https://example.com/b?x=1",
		"https://example.com/c/path",
		"https://example.com/d",
	}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("index %d: got %q, want %q", i, got[i], want[i])
		}
	}
}

func TestExtractURLsEmpty(t *testing.T) {
	if got := ExtractURLs("没有链接的文本。"); len(got) != 0 {
		t.Fatalf("expected none, got %v", got)
	}
}

func TestAggregate(t *testing.T) {
	cost := 0.01
	jobs := []Job{
		{Status: StatusDone, Summary: &summary.Summary{Usage: &summary.UsageSummary{TotalTokens: 100, CostCNY: &cost, Calls: 2}}},
		{Status: StatusFailed},
		{Status: StatusPending},
	}
	totals := Aggregate(jobs)
	if totals.Total != 3 || totals.Done != 1 || totals.Failed != 1 || totals.Pending != 1 {
		t.Fatalf("unexpected totals: %+v", totals)
	}
	if totals.Tokens != 100 || !totals.HasCost || totals.CostCNY != 0.01 || totals.Calls != 2 {
		t.Fatalf("unexpected usage totals: %+v", totals)
	}
}

func TestRunnerWithMockProvider(t *testing.T) {
	// 用两个本地 httptest 服务模拟网页；mock provider 不联网。
	page := `<html><head><title>测试页</title></head><body><article><p>` +
		strings.Repeat("这是一段正文内容，包含足够多的信息用于测试批量总结。", 8) +
		`</p></article></body></html>`
	srv := newPageServer(t, page)

	runner := NewRunner(summary.New(llm.MockProvider{}), summary.DefaultOptions(), 2)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	events := runner.Run(ctx, []string{srv + "/1", srv + "/2", "http://127.0.0.1:1/unreachable"})

	jobs := make([]Job, 3)
	var order []Status
	for ev := range events {
		jobs[ev.Index] = ev.Job
		if strings.HasSuffix(ev.Job.URL, "/1") {
			order = append(order, ev.Job.Status)
		}
	}

	if jobs[0].Status != StatusDone || jobs[0].Summary == nil {
		t.Fatalf("job 0 not done: %+v", jobs[0])
	}
	if jobs[1].Status != StatusDone || jobs[1].Summary == nil {
		t.Fatalf("job 1 not done: %+v", jobs[1])
	}
	if jobs[2].Status != StatusFailed || jobs[2].Err == "" {
		t.Fatalf("job 2 should fail: %+v", jobs[2])
	}
	// 顺序应为 Fetching → Summarizing → Done
	if len(order) != 3 || order[0] != StatusFetching || order[1] != StatusSummarizing || order[2] != StatusDone {
		t.Fatalf("unexpected job 0 status order: %v", order)
	}
	if jobs[0].Duration() <= 0 {
		t.Fatalf("expected positive duration, got %v", jobs[0].Duration())
	}
}
