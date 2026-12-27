// Package batch 批量处理一组链接：抓取网页 → Readability 提取正文 → 总结，
// 通过事件通道汇报每个任务的状态变化，供 TUI 或纯文本模式消费。
package batch

import (
	"context"
	"regexp"
	"strings"
	"sync"
	"time"

	"summaryboyk/internal/extract"
	"summaryboyk/internal/summary"
)

// Status 是单个任务的状态。
type Status int

const (
	StatusPending Status = iota
	StatusFetching
	StatusSummarizing
	StatusDone
	StatusFailed
)

// String 返回状态的中文标签。
func (s Status) String() string {
	switch s {
	case StatusPending:
		return "等待"
	case StatusFetching:
		return "抓取"
	case StatusSummarizing:
		return "总结"
	case StatusDone:
		return "完成"
	case StatusFailed:
		return "失败"
	default:
		return "未知"
	}
}

// Job 是单个链接的任务状态。
type Job struct {
	URL        string
	Title      string
	Status     Status
	Err        string
	Summary    *summary.Summary
	StartedAt  time.Time
	FinishedAt time.Time
}

// Duration 返回任务耗时；未完成时为 0。
func (j Job) Duration() time.Duration {
	if j.StartedAt.IsZero() || j.FinishedAt.IsZero() {
		return 0
	}
	return j.FinishedAt.Sub(j.StartedAt)
}

// Event 是任务状态变化通知。
type Event struct {
	Index int
	Job   Job
}

// Totals 汇总所有任务的结果。
type Totals struct {
	Total   int
	Done    int
	Failed  int
	Pending int
	Tokens  int
	CostCNY float64
	HasCost bool
	Calls   int
}

// Runner 并发执行批量任务。零值不可用，请用 NewRunner 构造。
type Runner struct {
	Summarizer   *summary.Summarizer
	Options      summary.Options
	Concurrency  int
	FetchTimeout time.Duration
}

// NewRunner 构造 Runner。concurrency <= 0 时默认为 2，fetchTimeout <= 0 时默认为 30s。
func NewRunner(s *summary.Summarizer, opts summary.Options, concurrency int) *Runner {
	if concurrency <= 0 {
		concurrency = 2
	}
	return &Runner{
		Summarizer:   s,
		Options:      opts,
		Concurrency:  concurrency,
		FetchTimeout: 30 * time.Second,
	}
}

// Run 并发处理 urls，返回事件通道；所有任务结束后通道关闭。
// 首个事件会把每个任务以 StatusPending 的形式发出，随后是状态变化。
func (r *Runner) Run(ctx context.Context, urls []string) <-chan Event {
	events := make(chan Event, len(urls)*4+8)
	jobs := make([]*Job, len(urls))
	for i, u := range urls {
		jobs[i] = &Job{URL: u, Status: StatusPending}
	}

	go func() {
		defer close(events)
		sem := make(chan struct{}, r.Concurrency)
		var wg sync.WaitGroup
		for i, u := range urls {
			wg.Add(1)
			go func(index int, rawURL string) {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-ctx.Done():
					job := jobs[index]
					job.Status = StatusFailed
					job.Err = ctx.Err().Error()
					job.FinishedAt = time.Now()
					events <- Event{Index: index, Job: *job}
					return
				}
				r.runOne(ctx, index, rawURL, jobs[index], events)
			}(i, u)
		}
		wg.Wait()
	}()
	return events
}

func (r *Runner) runOne(ctx context.Context, index int, rawURL string, job *Job, events chan<- Event) {
	job.StartedAt = time.Now()

	job.Status = StatusFetching
	events <- Event{Index: index, Job: *job}

	extracted, err := extract.Fetch(ctx, rawURL, r.FetchTimeout)
	if err != nil {
		job.Status = StatusFailed
		job.Err = err.Error()
		job.FinishedAt = time.Now()
		events <- Event{Index: index, Job: *job}
		return
	}

	job.Status = StatusSummarizing
	if extracted.Title != "" {
		job.Title = extracted.Title
	}
	events <- Event{Index: index, Job: *job}

	input := summary.Input{Kind: "html", Text: extracted.Text}
	if extracted.Title != "" {
		t := extracted.Title
		input.Title = &t
	}
	result, err := r.Summarizer.Summarize(ctx, input, r.Options)
	if err != nil {
		job.Status = StatusFailed
		job.Err = err.Error()
		job.FinishedAt = time.Now()
		events <- Event{Index: index, Job: *job}
		return
	}

	job.Status = StatusDone
	job.Summary = &result
	if job.Title == "" && result.Title != nil {
		job.Title = *result.Title
	}
	job.FinishedAt = time.Now()
	events <- Event{Index: index, Job: *job}
}

// Aggregate 汇总任务状态。
func Aggregate(jobs []Job) Totals {
	var t Totals
	t.Total = len(jobs)
	for _, j := range jobs {
		switch j.Status {
		case StatusDone:
			t.Done++
		case StatusFailed:
			t.Failed++
		default:
			t.Pending++
		}
		if j.Summary != nil && j.Summary.Usage != nil {
			u := j.Summary.Usage
			t.Tokens += u.TotalTokens
			t.Calls += u.Calls
			if u.CostCNY != nil {
				t.CostCNY += *u.CostCNY
				t.HasCost = true
			}
		}
	}
	return t
}

var urlPattern = regexp.MustCompile(`https?://[^\s<>"'）】\]，。；、]+`)
var bareDomainPattern = regexp.MustCompile(`^[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+(/\S*)?$`)

// ExtractURLs 从混合文本中抽取 http(s) 链接并去重（保持出现顺序）。
// 单独成行且形如 example.com/path 的裸域名会补全为 https://。
func ExtractURLs(text string) []string {
	seen := make(map[string]bool)
	var out []string
	add := func(u string) {
		u = strings.TrimRight(strings.TrimSpace(u), ".,;:!?)]}>\"'")
		if u == "" || seen[u] {
			return
		}
		seen[u] = true
		out = append(out, u)
	}

	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		// 整行是裸域名（如 example.com/path）时补全 scheme。
		if !strings.HasPrefix(trimmed, "http://") && !strings.HasPrefix(trimmed, "https://") && bareDomainPattern.MatchString(trimmed) {
			add("https://" + trimmed)
			continue
		}
		for _, m := range urlPattern.FindAllString(trimmed, -1) {
			add(m)
		}
	}
	return out
}
