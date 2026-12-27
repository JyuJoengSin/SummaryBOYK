// Package service 管理 SummaryBOYK 本地服务的 macOS 用户级常驻进程（LaunchAgent）。
//
// 安装动作分三步：把当前二进制复制到 ~/Library/Application Support/summaryboyk/bin/，
// 在 ~/Library/LaunchAgents/ 写 plist，再用 launchctl bootstrap 载入 gui/<uid> 域。
// 全程不需要 sudo，只影响当前登录用户。
package service

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Label 是 LaunchAgent 的固定标签，也是 launchctl 里的服务名。
const Label = "com.summaryboyk.server"

// defaultPATH 写入 plist 的 PATH：launchd 默认 PATH 不含 Homebrew，
// 而 config 包会回退调用 /opt/homebrew/bin/codewhale 读取密钥。
const defaultPATH = "/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin"

// Spec 描述一次安装的参数。Host 为空取 127.0.0.1，Port 为 0 取 8787。
type Spec struct {
	Home     string
	Provider string
	Host     string
	Port     int
}

func (s Spec) normalized() Spec {
	if s.Host == "" {
		s.Host = "127.0.0.1"
	}
	if s.Port == 0 {
		s.Port = 8787
	}
	return s
}

// InstallRoot 返回安装根目录：~/Library/Application Support/summaryboyk。
func InstallRoot(home string) string {
	return filepath.Join(home, "Library", "Application Support", "summaryboyk")
}

// BinaryPath 返回安装后的二进制路径。
func BinaryPath(home string) string {
	return filepath.Join(InstallRoot(home), "bin", "summaryboyk")
}

// PlistPath 返回 LaunchAgent plist 路径。
func PlistPath(home string) string {
	return filepath.Join(home, "Library", "LaunchAgents", Label+".plist")
}

// LogDir 返回日志目录：~/Library/Logs/summaryboyk。
func LogDir(home string) string {
	return filepath.Join(home, "Library", "Logs", "summaryboyk")
}

// StdoutLogPath 返回服务标准输出日志路径。
func StdoutLogPath(home string) string {
	return filepath.Join(LogDir(home), "serve.log")
}

// StderrLogPath 返回服务标准错误日志路径。
func StderrLogPath(home string) string {
	return filepath.Join(LogDir(home), "serve.err.log")
}

func xmlEscape(s string) string {
	var buf bytes.Buffer
	_ = xml.EscapeText(&buf, []byte(s))
	return buf.String()
}

// RenderPlist 生成 LaunchAgent plist 内容（XML，UTF-8）。
func RenderPlist(spec Spec) []byte {
	spec = spec.normalized()
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n")
	b.WriteString(`<plist version="1.0">` + "\n<dict>\n")

	fmt.Fprintf(&b, "\t<key>Label</key>\n\t<string>%s</string>\n", xmlEscape(Label))

	b.WriteString("\t<key>ProgramArguments</key>\n\t<array>\n")
	args := []string{BinaryPath(spec.Home), "serve", "--host", spec.Host, "--port", strconv.Itoa(spec.Port)}
	if spec.Provider != "" {
		args = append(args, "--provider", spec.Provider)
	}
	for _, a := range args {
		fmt.Fprintf(&b, "\t\t<string>%s</string>\n", xmlEscape(a))
	}
	b.WriteString("\t</array>\n")

	fmt.Fprintf(&b, "\t<key>WorkingDirectory</key>\n\t<string>%s</string>\n", xmlEscape(spec.Home))
	b.WriteString("\t<key>RunAtLoad</key>\n\t<true/>\n")
	b.WriteString("\t<key>KeepAlive</key>\n\t<true/>\n")
	fmt.Fprintf(&b, "\t<key>StandardOutPath</key>\n\t<string>%s</string>\n", xmlEscape(StdoutLogPath(spec.Home)))
	fmt.Fprintf(&b, "\t<key>StandardErrorPath</key>\n\t<string>%s</string>\n", xmlEscape(StderrLogPath(spec.Home)))
	b.WriteString("\t<key>EnvironmentVariables</key>\n\t<dict>\n\t\t<key>PATH</key>\n")
	fmt.Fprintf(&b, "\t\t<string>%s</string>\n", xmlEscape(defaultPATH))
	b.WriteString("\t</dict>\n")

	b.WriteString("</dict>\n</plist>\n")
	return []byte(b.String())
}

// InstallResult 汇报一次成功安装的关键路径与 PID。
type InstallResult struct {
	BinaryPath string
	PlistPath  string
	StdoutLog  string
	StderrLog  string
	Target     string
	PID        int
}

// Status 汇报常驻服务的当前状态。
type Status struct {
	BinaryInstalled bool
	PlistPresent    bool
	Loaded          bool
	PID             int
	Healthy         bool
	HealthErr       string
	Target          string
}

// Manager 执行安装、卸载与状态查询。
// 字段可注入以便测试：Run 为 nil 时调用真实 launchctl，Probe 为 nil 时做真实 HTTP 探测，
// HealthTimeout / PortWait 为 0 时分别取 5s / 3s。
type Manager struct {
	Home          string
	UID           int
	Run           func(name string, args ...string) (string, error)
	Probe         func(host string, port int) error
	HealthTimeout time.Duration
	PortWait      time.Duration
}

func (m *Manager) healthTimeout() time.Duration {
	if m.HealthTimeout > 0 {
		return m.HealthTimeout
	}
	return 5 * time.Second
}

func (m *Manager) portWait() time.Duration {
	if m.PortWait > 0 {
		return m.PortWait
	}
	return 3 * time.Second
}

// NewManager 为当前用户构造 Manager。
func NewManager(home string) *Manager {
	return &Manager{Home: home, UID: os.Getuid()}
}

func (m *Manager) domain() string {
	uid := m.UID
	if uid == 0 {
		uid = os.Getuid()
	}
	return "gui/" + strconv.Itoa(uid)
}

func (m *Manager) target() string {
	return m.domain() + "/" + Label
}

func (m *Manager) run(name string, args ...string) (string, error) {
	if m.Run != nil {
		return m.Run(name, args...)
	}
	cmd := exec.Command(name, args...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (m *Manager) probe(host string, port int) error {
	if m.Probe != nil {
		return m.Probe(host, port)
	}
	return defaultProbe(host, port)
}

func probeHost(host string) string {
	if host == "" || host == "0.0.0.0" || host == "::" || host == "[::]" {
		return "127.0.0.1"
	}
	return host
}

// defaultProbe 请求 /health 并确认返回 {"status":"ok"}。
// 显式禁用 HTTP 代理，避免本机探测被环境变量 http_proxy 带走。
func defaultProbe(host string, port int) error {
	client := &http.Client{
		Timeout:   1500 * time.Millisecond,
		Transport: &http.Transport{Proxy: nil},
	}
	url := "http://" + net.JoinHostPort(probeHost(host), strconv.Itoa(port)) + "/health"
	resp, err := client.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health status %d", resp.StatusCode)
	}
	if !strings.Contains(string(body), `"status":"ok"`) {
		return fmt.Errorf("unexpected health body: %s", strings.TrimSpace(string(body)))
	}
	return nil
}

func (m *Manager) waitHealthy(host string, port int, total time.Duration) error {
	deadline := time.Now().Add(total)
	var lastErr error
	for {
		if err := m.probe(host, port); err == nil {
			return nil
		} else {
			lastErr = err
		}
		if time.Now().After(deadline) {
			return lastErr
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// Install 复制二进制、写 plist、加载并启动 LaunchAgent，然后确认 /health 可达。
// 启动失败时自动 bootout，避免 KeepAlive 陷入崩溃重启循环；plist 与二进制保留以便排查。
func (m *Manager) Install(srcBinary string, spec Spec) (InstallResult, error) {
	spec = spec.normalized()
	res := InstallResult{
		BinaryPath: BinaryPath(spec.Home),
		PlistPath:  PlistPath(spec.Home),
		StdoutLog:  StdoutLogPath(spec.Home),
		StderrLog:  StderrLogPath(spec.Home),
		Target:     m.target(),
	}

	if err := copyExecutable(srcBinary, res.BinaryPath); err != nil {
		return res, fmt.Errorf("install binary: %w", err)
	}
	if err := os.MkdirAll(LogDir(spec.Home), 0o755); err != nil {
		return res, fmt.Errorf("create log dir: %w", err)
	}
	if err := writeFileAtomic(res.PlistPath, RenderPlist(spec), 0o644); err != nil {
		return res, fmt.Errorf("write plist: %w", err)
	}

	// 先卸掉同名旧任务（可能不存在，忽略错误）。
	_, _ = m.run("launchctl", "bootout", res.Target)

	if err := waitPortFree(spec.Host, spec.Port, m.portWait()); err != nil {
		return res, fmt.Errorf("%w; stop the process occupying it first", err)
	}

	// bootout 之后立刻 bootstrap 偶尔会撞上旧任务尚未完全退出，失败时重试一次。
	out, err := m.run("launchctl", "bootstrap", m.domain(), res.PlistPath)
	if err != nil {
		time.Sleep(250 * time.Millisecond)
		out, err = m.run("launchctl", "bootstrap", m.domain(), res.PlistPath)
		if err != nil {
			return res, fmt.Errorf("launchctl bootstrap: %w: %s", err, strings.TrimSpace(out))
		}
	}

	if err := m.waitHealthy(spec.Host, spec.Port, m.healthTimeout()); err != nil {
		_, _ = m.run("launchctl", "bootout", res.Target)
		return res, formatStartupFailure(err, res.StderrLog)
	}

	if out, err := m.run("launchctl", "print", res.Target); err == nil {
		res.PID = parsePID(out)
	}
	return res, nil
}

func formatStartupFailure(err error, stderrLog string) error {
	msg := fmt.Errorf("service did not become healthy: %w", err)
	if tail := tailLines(stderrLog, 10); tail != "" {
		msg = fmt.Errorf("%w\n--- %s ---\n%s", msg, stderrLog, tail)
	}
	return msg
}

// Uninstall 停止并删除 LaunchAgent 与安装的二进制。purge 为 true 时同时删除日志目录。
func (m *Manager) Uninstall(purge bool) error {
	_, _ = m.run("launchctl", "bootout", m.target())
	plist := PlistPath(m.Home)
	if err := os.Remove(plist); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove plist: %w", err)
	}
	if err := os.RemoveAll(InstallRoot(m.Home)); err != nil {
		return fmt.Errorf("remove install dir: %w", err)
	}
	if purge {
		if err := os.RemoveAll(LogDir(m.Home)); err != nil {
			return fmt.Errorf("remove log dir: %w", err)
		}
	}
	return nil
}

// Status 汇总安装文件、launchd 加载状态与 /health 探测结果。
func (m *Manager) Status(host string, port int) Status {
	st := Status{Target: m.target()}
	if _, err := os.Stat(BinaryPath(m.Home)); err == nil {
		st.BinaryInstalled = true
	}
	if _, err := os.Stat(PlistPath(m.Home)); err == nil {
		st.PlistPresent = true
	}
	if out, err := m.run("launchctl", "print", m.target()); err == nil {
		st.Loaded = true
		st.PID = parsePID(out)
	}
	if err := m.probe(host, port); err == nil {
		st.Healthy = true
	} else {
		st.HealthErr = err.Error()
	}
	return st
}

var pidRe = regexp.MustCompile(`(?m)^\s*pid = (\d+)`)

func parsePID(launchctlPrint string) int {
	m := pidRe.FindStringSubmatch(launchctlPrint)
	if len(m) < 2 {
		return 0
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return 0
	}
	return n
}

// checkPortFree 尝试监听目标地址；失败说明端口已被占用（包括被旧 serve 占用）。
func checkPortFree(host string, port int) error {
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("port %d is already in use on %s", port, host)
	}
	_ = ln.Close()
	return nil
}

// waitPortFree 轮询等待端口释放：bootout 旧任务后进程退出可能有短暂延迟。
func waitPortFree(host string, port int, total time.Duration) error {
	deadline := time.Now().Add(total)
	for {
		err := checkPortFree(host, port)
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return err
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func copyExecutable(src, dst string) error {
	if sameFile(src, dst) {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func sameFile(a, b string) bool {
	ia, errA := os.Stat(a)
	ib, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(ia, ib)
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, perm); err != nil {
		return err
	}
	if err := os.Chmod(tmp, perm); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func tailLines(path string, n int) string {
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 {
		return ""
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
