// Package tui 提供批量总结的终端界面（bubbletea）。
package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"summaryboyk/internal/batch"
	"summaryboyk/internal/markdown"
)

var unsafeFileChars = regexp.MustCompile(`[\\/:*?"<>|\s]+`)

// Slug 把标题转成安全的文件名片段：去非法字符，限制长度。
func Slug(title string) string {
	s := strings.TrimSpace(title)
	s = unsafeFileChars.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-.")
	runes := []rune(s)
	if len(runes) > 60 {
		s = string(runes[:60])
	}
	if s == "" {
		s = "summary"
	}
	return s
}

// ExportDir 返回默认导出目录：~/Downloads/SummaryBOYK。
func ExportDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "SummaryBOYK"
	}
	return filepath.Join(home, "Downloads", "SummaryBOYK")
}

// ExportOne 把单个任务写成 Markdown 文件，返回写入路径。
// fileName 形如 "<slug>-<index>.md"；目录不存在时自动创建。
func ExportOne(job batch.Job, index int, dir string) (string, error) {
	if job.Summary == nil {
		return "", fmt.Errorf("task not finished")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	title := job.Title
	if title == "" && job.Summary.Title != nil {
		title = *job.Summary.Title
	}
	if title == "" {
		title = fmt.Sprintf("task-%d", index+1)
	}
	name := fmt.Sprintf("%02d-%s.md", index+1, Slug(title))
	path := filepath.Join(dir, name)
	content := markdown.Render(*job.Summary, markdown.Options{
		SourceURL:     job.URL,
		IncludeFooter: true,
	})
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return "", err
	}
	return path, nil
}

// ExportAll 把所有已完成任务合并成一个 Markdown 文件，返回写入路径。
// 文件名形如 "summaryboyk-20261227-103045.md"。
func ExportAll(jobs []batch.Job, dir string, now time.Time) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	var b strings.Builder
	done := 0
	for i, job := range jobs {
		if job.Summary == nil {
			continue
		}
		if done > 0 {
			b.WriteString("\n\n---\n\n")
		}
		if i > 0 && done == 0 {
			// 第一篇也保持干净，不写分隔线。
		}
		b.WriteString(strings.TrimRight(
			markdown.Render(*job.Summary, markdown.Options{SourceURL: job.URL, IncludeFooter: true}),
			"\n",
		))
		done++
	}
	if done == 0 {
		return "", fmt.Errorf("no completed task to export")
	}
	name := fmt.Sprintf("summaryboyk-%s.md", now.Format("20060102-150405"))
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(b.String()+"\n"), 0o644); err != nil {
		return "", err
	}
	return path, nil
}
