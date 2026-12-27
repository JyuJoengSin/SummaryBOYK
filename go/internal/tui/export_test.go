package tui

import (
	"os"
	"strings"
	"testing"
	"time"

	"summaryboyk/internal/batch"
	"summaryboyk/internal/summary"
)

func TestSlug(t *testing.T) {
	cases := map[string]string{
		"人工智能与知识工作的未来":          "人工智能与知识工作的未来",
		"a/b:c*d?e\":f":         "a-b-c-d-e-f",
		"  前后空格  ":              "前后空格",
		"":                      "summary",
		strings.Repeat("长", 80): strings.Repeat("长", 60),
	}
	for in, want := range cases {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
}

func sampleJob(status batch.Status, title string) batch.Job {
	cost := 0.005
	note := "deepseek-flash（空闲时段）"
	t := title
	return batch.Job{
		URL:    "https://example.com/post",
		Title:  title,
		Status: status,
		Summary: &summary.Summary{
			Title:      &t,
			Abstract:   "概述内容。",
			KeyPoints:  []summary.KeyPoint{{Text: "要点一"}},
			Usage:      &summary.UsageSummary{TotalTokens: 500, CostCNY: &cost, PricingNote: &note, Calls: 1},
			Provenance: summary.Provenance{Provider: "deepseek", Model: "deepseek-flash"},
		},
	}
}

func TestExportOne(t *testing.T) {
	dir := t.TempDir()
	path, err := ExportOne(sampleJob(batch.StatusDone, "测试文章"), 0, dir)
	if err != nil {
		t.Fatalf("ExportOne: %v", err)
	}
	if !strings.HasSuffix(path, "01-测试文章.md") {
		t.Fatalf("unexpected path: %s", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	content := string(data)
	for _, want := range []string{"# 测试文章", "概述内容。", "- 要点一", "来源：https://example.com/post", "500 tokens"} {
		if !strings.Contains(content, want) {
			t.Errorf("missing %q in:\n%s", want, content)
		}
	}
}

func TestExportOneUnfinished(t *testing.T) {
	dir := t.TempDir()
	job := batch.Job{URL: "https://example.com", Status: batch.StatusPending}
	if _, err := ExportOne(job, 0, dir); err == nil {
		t.Fatal("expected error for unfinished job")
	}
}

func TestExportAll(t *testing.T) {
	dir := t.TempDir()
	jobs := []batch.Job{
		sampleJob(batch.StatusDone, "第一篇"),
		{URL: "https://example.com/fail", Status: batch.StatusFailed, Err: "boom"},
		sampleJob(batch.StatusDone, "第二篇"),
	}
	now := time.Date(2026, 12, 27, 10, 30, 45, 0, time.UTC)
	path, err := ExportAll(jobs, dir, now)
	if err != nil {
		t.Fatalf("ExportAll: %v", err)
	}
	if !strings.HasSuffix(path, "summaryboyk-20261227-103045.md") {
		t.Fatalf("unexpected path: %s", path)
	}
	data, _ := os.ReadFile(path)
	content := string(data)
	if strings.Count(content, "# ") != 2 {
		t.Errorf("expected two titles, got:\n%s", content)
	}
	if !strings.Contains(content, "\n\n---\n\n") {
		t.Errorf("expected separator between documents")
	}
	if strings.Contains(content, "boom") {
		t.Errorf("failed job should not be exported")
	}
}

func TestExportAllNothingDone(t *testing.T) {
	dir := t.TempDir()
	jobs := []batch.Job{{URL: "https://example.com", Status: batch.StatusPending}}
	if _, err := ExportAll(jobs, dir, time.Now()); err == nil {
		t.Fatal("expected error when no job is done")
	}
}

func TestExportDir(t *testing.T) {
	got := ExportDir()
	if !strings.HasSuffix(got, "Downloads/SummaryBOYK") {
		t.Fatalf("ExportDir = %q", got)
	}
}
