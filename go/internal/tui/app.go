package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"summaryboyk/internal/batch"
)

var (
	styleTitle    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("39"))
	styleDim      = lipgloss.NewStyle().Foreground(lipgloss.Color("244"))
	styleSelected = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("212"))
	styleOk       = lipgloss.NewStyle().Foreground(lipgloss.Color("42"))
	styleErr      = lipgloss.NewStyle().Foreground(lipgloss.Color("203"))
	styleWarn     = lipgloss.NewStyle().Foreground(lipgloss.Color("214"))
	styleStatus   = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
	styleBar      = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
)

// eventMsg 把 batch.Event 包装成 bubbletea 消息。
type eventMsg struct {
	event batch.Event
}

// exportMsg 是导出操作的结果提示。
type exportMsg struct {
	path string
	err  error
}

// Model 是批量总结 TUI 的状态。
type Model struct {
	runner *batch.Runner
	ctx    context.Context
	jobs   []batch.Job
	cursor int
	export string // 默认导出目录
	notice string

	viewing  bool // true 时显示选中任务的全文
	viewport viewport.Model

	width  int
	height int
	events <-chan batch.Event
}

// NewModel 构造 TUI 模型。events 由 runner.Run 提供。
func NewModel(ctx context.Context, runner *batch.Runner, urls []string, events <-chan batch.Event, exportDir string) *Model {
	jobs := make([]batch.Job, len(urls))
	for i, u := range urls {
		jobs[i] = batch.Job{URL: u, Status: batch.StatusPending}
	}
	if exportDir == "" {
		exportDir = ExportDir()
	}
	return &Model{
		runner:   runner,
		ctx:      ctx,
		jobs:     jobs,
		export:   exportDir,
		viewport: viewport.New(60, 20),
		events:   events,
		width:    80,
		height:   24,
	}
}

// Init 启动事件监听。
func (m *Model) Init() tea.Cmd {
	return m.waitForEvent()
}

func (m *Model) waitForEvent() tea.Cmd {
	if m.events == nil {
		return nil
	}
	return func() tea.Msg {
		ev, ok := <-m.events
		if !ok {
			return nil
		}
		return eventMsg{event: ev}
	}
}

// Update 处理消息与按键。
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.resizeViewport()
		return m, nil

	case eventMsg:
		ev := msg.event
		if ev.Index >= 0 && ev.Index < len(m.jobs) {
			m.jobs[ev.Index] = ev.Job
			if ev.Index == m.cursor {
				m.refreshViewport()
			}
		}
		return m, m.waitForEvent()

	case exportMsg:
		if msg.err != nil {
			m.setNotice("导出失败：" + msg.err.Error())
		} else {
			m.setNotice("已导出：" + msg.path)
		}
		return m, nil

	case tea.KeyMsg:
		switch msg.String() {
		case "q", "ctrl+c":
			return m, tea.Quit
		case "esc":
			if m.viewing {
				m.viewing = false
				m.resizeViewport()
				return m, nil
			}
			return m, tea.Quit
		case "up", "k":
			if m.cursor > 0 {
				m.cursor--
				m.refreshViewport()
			}
		case "down", "j":
			if m.cursor < len(m.jobs)-1 {
				m.cursor++
				m.refreshViewport()
			}
		case "enter", "tab":
			m.viewing = !m.viewing
			m.resizeViewport()
			m.refreshViewport()
		case "a":
			index := m.cursor
			if index < 0 || index >= len(m.jobs) || m.jobs[index].Summary == nil {
				m.setNotice("当前任务尚未完成，无法导出")
				return m, nil
			}
			dir := m.export
			job := m.jobs[index]
			return m, func() tea.Msg {
				path, err := ExportOne(job, index, dir)
				return exportMsg{path: path, err: err}
			}
		case "b":
			dir := m.export
			return m, exportAllCmd(m.jobs, dir)
		}
	}
	return m, nil
}

func (m *Model) setNotice(text string) {
	m.notice = text
}

func (m *Model) resizeViewport() {
	width := m.width - 4
	if width < 20 {
		width = 20
	}
	height := m.height - listLineCount(m) - 8
	if height < 5 {
		height = 5
	}
	m.viewport.Width = width
	m.viewport.Height = height
}

// listLineCount 是任务列表占用的行数（最多 10 行）。
func listLineCount(m *Model) int {
	if len(m.jobs) < 10 {
		return len(m.jobs)
	}
	return 10
}

// listStart 返回当前滚动窗口的起始索引。
func listStart(m *Model) int {
	if len(m.jobs) <= 10 {
		return 0
	}
	start := m.cursor - 5
	if start < 0 {
		return 0
	}
	if start+10 > len(m.jobs) {
		return len(m.jobs) - 10
	}
	return start
}

func (m *Model) refreshViewport() {
	if m.cursor < 0 || m.cursor >= len(m.jobs) {
		return
	}
	job := m.jobs[m.cursor]
	var b strings.Builder
	b.WriteString(styleTitle.Render(titleOrURL(job)) + "\n")
	b.WriteString(styleDim.Render(job.URL) + "\n\n")
	switch {
	case job.Status == batch.StatusDone && job.Summary != nil:
		if job.Summary.Title != nil && *job.Summary.Title != "" {
			b.WriteString(styleTitle.Render(*job.Summary.Title) + "\n\n")
		}
		b.WriteString(job.Summary.Abstract + "\n")
		for _, p := range job.Summary.KeyPoints {
			b.WriteString("\n- " + p.Text)
		}
		for _, sec := range job.Summary.Sections {
			if sec.Heading != "" {
				b.WriteString("\n\n## " + sec.Heading)
			}
			for _, p := range sec.Points {
				b.WriteString("\n- " + p.Text)
			}
		}
		if job.Summary.Usage != nil {
			u := job.Summary.Usage
			b.WriteString("\n\n" + styleDim.Render(formatUsage(u.TotalTokens, u.CostCNY, u.PricingNote, u.Calls)))
		}
	case job.Status == batch.StatusFailed:
		b.WriteString(styleErr.Render("失败：" + job.Err))
	default:
		b.WriteString(styleDim.Render("状态：" + job.Status.String()))
		if job.Err != "" {
			b.WriteString("\n" + styleErr.Render(job.Err))
		}
	}
	m.viewport.SetContent(b.String())
}

func titleOrURL(job batch.Job) string {
	if job.Title != "" {
		return job.Title
	}
	u := job.URL
	runes := []rune(u)
	if len(runes) > 48 {
		return string(runes[:48]) + "…"
	}
	return u
}

func formatUsage(tokens int, cost *float64, note *string, calls int) string {
	parts := []string{fmt.Sprintf("%d tokens", tokens)}
	if cost != nil {
		c := *cost
		if c >= 0.01 {
			parts = append(parts, fmt.Sprintf("≈ ¥%.4f", c))
		} else {
			parts = append(parts, fmt.Sprintf("≈ ¥%.6f", c))
		}
	}
	if note != nil && *note != "" {
		parts = append(parts, *note)
	}
	if calls > 1 {
		parts = append(parts, fmt.Sprintf("%d 次调用", calls))
	}
	return strings.Join(parts, " · ")
}

// View 渲染界面。
func (m *Model) View() string {
	if m.width <= 0 {
		m.width = 80
	}
	if m.height <= 0 {
		m.height = 24
	}
	var b strings.Builder

	// 标题栏
	b.WriteString(styleTitle.Render("SummaryBOYK 批量总结") + "  " + styleDim.Render(fmt.Sprintf("%d 个链接", len(m.jobs))) + "\n")
	b.WriteString(styleBar.Render(strings.Repeat("─", max(10, m.width-2))) + "\n")

	// 任务列表（最多显示 10 行，跟着光标滚动）
	start := listStart(m)
	end := start + listLineCount(m)
	if end > len(m.jobs) {
		end = len(m.jobs)
	}
	for i := start; i < end; i++ {
		job := m.jobs[i]
		marker := "  "
		if i == m.cursor {
			marker = "▶ "
		}
		plain := fmt.Sprintf("%s%s %s", marker, statusLabel(job), titleOrURL(job))
		plain = truncatePlain(plain, max(10, m.width-4))
		if i == m.cursor {
			b.WriteString(styleSelected.Render(plain) + "\n")
		} else {
			b.WriteString(plain + "\n")
		}
	}

	// 详情/全文
	if m.viewing {
		b.WriteString("\n" + styleDim.Render(strings.Repeat("─", max(10, m.viewport.Width))) + "\n")
		b.WriteString(m.viewport.View() + "\n")
	}

	// 底部状态栏
	b.WriteString(styleBar.Render(strings.Repeat("─", max(10, m.width-2))) + "\n")
	totals := batch.Aggregate(m.jobs)
	summaryLine := fmt.Sprintf("完成 %d / %d  失败 %d  等待 %d  ·  %d tokens",
		totals.Done, totals.Total, totals.Failed, totals.Pending, totals.Tokens)
	if totals.HasCost {
		summaryLine += fmt.Sprintf("  ≈ ¥%.4f", totals.CostCNY)
	}
	b.WriteString(styleStatus.Render(summaryLine) + "\n")
	if m.notice != "" {
		b.WriteString(styleWarn.Render(m.notice) + "\n")
	}
	b.WriteString(styleDim.Render("↑/↓ 选择 · Enter 查看全文 · a 导出单篇 md · b 导出合并 md · q 退出") + "\n")
	return b.String()
}

func statusLabel(job batch.Job) string {
	switch job.Status {
	case batch.StatusDone:
		return styleOk.Render("✔")
	case batch.StatusFailed:
		return styleErr.Render("✘")
	case batch.StatusFetching, batch.StatusSummarizing:
		return styleWarn.Render("…")
	default:
		return styleDim.Render("·")
	}
}

// truncatePlain 按显示宽度截断纯文本（不含 ANSI 转义）。
func truncatePlain(s string, width int) string {
	return ansi.Truncate(s, width, "…")
}

func exportAllCmd(jobs []batch.Job, dir string) tea.Cmd {
	return func() tea.Msg {
		path, err := ExportAll(jobs, dir, time.Now())
		return exportMsg{path: path, err: err}
	}
}
