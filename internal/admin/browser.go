package admin

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Mag1cFall/Gemini-Web2API/internal/auth"
	"github.com/Mag1cFall/Gemini-Web2API/internal/chromeauth"
	"github.com/Mag1cFall/Gemini-Web2API/internal/logging"
	"github.com/gin-gonic/gin"
	_ "modernc.org/sqlite"
)

// 浏览器登录（Camoufox + Xvfb + noVNC）的固定路径与显示号。
// 镜像内的 entrypoint 负责常驻启动 Xvfb / x11vnc / websockify，
// 这里只管理 Camoufox 进程本身，按需启停。
const (
	browserBinary  = "/opt/camoufox/camoufox"
	browserRootDir = "/data/browser"
	browserDisplay = ":99"
	browserVNCURL  = "/vnc.html?autoconnect=1&resize=scale"
	browserDefault = "https://gemini.google.com/"
)

// browserSession 记录当前正在运行的 Camoufox 进程
type browserSession struct {
	mu      sync.Mutex
	cmd     *exec.Cmd
	profile string
	account string
	started time.Time
}

var browserState = &browserSession{}

// fileExists 判断路径是否存在
func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// browserStatus 返回浏览器可用性与运行状态
func (h *handler) browserStatus(c *gin.Context) {
	browserState.mu.Lock()
	defer browserState.mu.Unlock()
	running := browserState.cmd != nil && browserState.cmd.Process != nil
	resp := gin.H{
		"available": fileExists(browserBinary),
		"running":   running,
		"vnc_url":   browserVNCURL,
		"binary":    browserBinary,
	}
	if running {
		resp["pid"] = browserState.cmd.Process.Pid
		resp["account"] = browserState.account
		resp["profile"] = browserState.profile
		resp["started_at"] = browserState.started.Format(time.RFC3339)
		resp["elapsed"] = time.Since(browserState.started).Round(time.Second).String()
	}
	c.JSON(http.StatusOK, resp)
}

// browserStart 启动 Camoufox（有头，渲染在 Xvfb 上）
func (h *handler) browserStart(c *gin.Context) {
	var req struct {
		Account string `json:"account"`
		URL     string `json:"url"`
	}
	_ = c.ShouldBindJSON(&req)

	browserState.mu.Lock()
	defer browserState.mu.Unlock()

	if browserState.cmd != nil && browserState.cmd.Process != nil {
		c.JSON(http.StatusOK, gin.H{"running": true, "message": "浏览器已在运行，请直接打开 VNC 窗口"})
		return
	}
	if !fileExists(browserBinary) {
		writeError(c, http.StatusServiceUnavailable, "browser_missing",
			"容器内未找到 Camoufox："+browserBinary+"（请确认已将 Camoufox 挂载到 /opt/camoufox）")
		return
	}

	account := strings.TrimSpace(req.Account)
	if account == "" {
		account = "browser-" + time.Now().Format("20060102-150405")
	}
	profile := filepath.Join(browserRootDir, chromeauth.AccountID(account))
	if err := os.MkdirAll(profile, 0o700); err != nil {
		writeError(c, http.StatusInternalServerError, "profile_failed", err.Error())
		return
	}
	if err := os.MkdirAll(browserRootDir, 0o700); err != nil {
		writeError(c, http.StatusInternalServerError, "profile_failed", err.Error())
		return
	}

	proxy := ""
	if h.Settings != nil {
		proxy = h.Settings.Snapshot().ProxyURL
	}
	if err := writeBrowserPrefs(profile, proxy); err != nil {
		writeError(c, http.StatusInternalServerError, "prefs_failed", err.Error())
		return
	}

	target := strings.TrimSpace(req.URL)
	if target == "" {
		target = browserDefault
	}

	logPath := filepath.Join(browserRootDir, "camoufox.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		logFile = nil
	}

	cmd := exec.Command(browserBinary,
		"--profile", profile,
		"--no-remote",
		"--remote-debugging-port=9222",
		target,
	)
	cmd.Env = append(os.Environ(),
		"DISPLAY="+browserDisplay,
		"HOME="+browserRootDir,
		"LIBGL_ALWAYS_SOFTWARE=1",
		"__GLX_VENDOR_LIBRARY_NAME=mesa",
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if logFile != nil {
		cmd.Stdout = logFile
		cmd.Stderr = logFile
	}

	if err := cmd.Start(); err != nil {
		writeError(c, http.StatusInternalServerError, "browser_start_failed", err.Error())
		return
	}

	browserState.cmd = cmd
	browserState.profile = profile
	browserState.account = account
	browserState.started = time.Now()
	logging.Info(logging.SourceService, "浏览器登录已启动", "账号", account, "PID", cmd.Process.Pid, "profile", profile)

	c.JSON(http.StatusOK, gin.H{
		"running":  true,
		"account":  account,
		"pid":      cmd.Process.Pid,
		"vnc_url":  browserVNCURL,
		"message":  "浏览器已启动，请在 VNC 窗口中完成 Google 登录，然后点「导入 Cookie」",
	})
}

// browserStop 结束 Camoufox 进程组
func (h *handler) browserStop(c *gin.Context) {
	browserState.mu.Lock()
	defer browserState.mu.Unlock()
	if browserState.cmd == nil || browserState.cmd.Process == nil {
		c.JSON(http.StatusOK, gin.H{"running": false, "message": "浏览器未在运行"})
		return
	}
	pid := browserState.cmd.Process.Pid
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	for i := 0; i < 20; i++ {
		time.Sleep(200 * time.Millisecond)
		if err := syscall.Kill(-pid, 0); err != nil {
			break
		}
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	_ = browserState.cmd.Wait()
	browserState.cmd = nil
	logging.Info(logging.SourceService, "浏览器登录已停止", "PID", pid)
	c.JSON(http.StatusOK, gin.H{"running": false})
}

// browserImport 从 Camoufox profile 读取 Cookie 并导入为账号。
// 先停止浏览器，确保 Firefox 把内存中的 Cookie 落盘到 cookies.sqlite。
func (h *handler) browserImport(c *gin.Context) {
	var req struct {
		Account string `json:"account"`
		Keep    bool   `json:"keep"`
	}
	_ = c.ShouldBindJSON(&req)

	browserState.mu.Lock()
	cmd := browserState.cmd
	profile := browserState.profile
	account := browserState.account
	browserState.mu.Unlock()

	if strings.TrimSpace(req.Account) != "" {
		account = strings.TrimSpace(req.Account)
	}
	if profile == "" {
		writeError(c, http.StatusBadRequest, "no_profile", "尚未启动过浏览器，请先点「启动浏览器」")
		return
	}

	// 关闭浏览器，确保 Cookie 落盘
	if cmd != nil && cmd.Process != nil {
		pid := cmd.Process.Pid
		_ = syscall.Kill(-pid, syscall.SIGTERM)
		for i := 0; i < 25; i++ {
			time.Sleep(200 * time.Millisecond)
			if err := syscall.Kill(-pid, 0); err != nil {
				break
			}
		}
		_ = syscall.Kill(-pid, syscall.SIGKILL)
		_ = cmd.Wait()
		browserState.mu.Lock()
		browserState.cmd = nil
		browserState.mu.Unlock()
	}

	state, err := readFirefoxCookies(profile, account)
	if err != nil {
		writeError(c, http.StatusBadRequest, "cookie_read_failed", err.Error())
		return
	}
	if len(state.Cookies) == 0 {
		writeError(c, http.StatusBadRequest, "no_cookies", "profile 里没有找到 Google Cookie，请确认已在 VNC 窗口完成登录")
		return
	}

	data, err := json.Marshal(state)
	if err != nil {
		writeError(c, http.StatusInternalServerError, "marshal_failed", err.Error())
		return
	}
	accountID, err := h.Accounts.ImportState(data)
	if err != nil {
		writeError(c, http.StatusInternalServerError, "import_failed", err.Error())
		return
	}

	logging.Info(logging.SourceService, "浏览器登录 Cookie 已导入", "账号", accountID, "cookie 数", len(state.Cookies))
	c.JSON(http.StatusOK, gin.H{
		"account":       accountID,
		"cookies":       len(state.Cookies),
		"profile":       profile,
		"message":       "Cookie 已导入并激活账号",
		"browser_stopped": true,
	})
}

// writeBrowserPrefs 把代理设置写进 Camoufox profile 的 user.js，
// Firefox 不读取 HTTP_PROXY 之类的环境变量，只有 prefs 生效。
func writeBrowserPrefs(profile, proxyURL string) error {
	var sb strings.Builder
	sb.WriteString("// 由 Gemini-Web2API 浏览器登录生成\n")
	proxyURL = strings.TrimSpace(proxyURL)
	if proxyURL == "" {
		sb.WriteString(`user_pref("network.proxy.type", 0);` + "\n")
	} else {
		scheme := ""
		hostport := proxyURL
		if i := strings.Index(proxyURL, "://"); i >= 0 {
			scheme = strings.ToLower(proxyURL[:i])
			hostport = proxyURL[i+3:]
		}
		host := hostport
		port := ""
		if i := strings.LastIndex(hostport, ":"); i >= 0 {
			host = hostport[:i]
			port = hostport[i+1:]
		}
		if port == "" {
			port = "0"
		}
		switch scheme {
		case "socks5", "socks5h", "socks", "socks4", "socks4a":
			sb.WriteString(`user_pref("network.proxy.type", 1);` + "\n")
			sb.WriteString(fmt.Sprintf(`user_pref("network.proxy.socks", "%s");`+"\n", host))
			sb.WriteString(fmt.Sprintf(`user_pref("network.proxy.socks_port", %s);`+"\n", port))
			sb.WriteString(`user_pref("network.proxy.socks_version", 5);` + "\n")
			sb.WriteString(`user_pref("network.proxy.socks_remote_dns", true);` + "\n")
		default:
			sb.WriteString(`user_pref("network.proxy.type", 1);` + "\n")
			sb.WriteString(fmt.Sprintf(`user_pref("network.proxy.http", "%s");`+"\n", host))
			sb.WriteString(fmt.Sprintf(`user_pref("network.proxy.http_port", %s);`+"\n", port))
			sb.WriteString(fmt.Sprintf(`user_pref("network.proxy.ssl", "%s");`+"\n", host))
			sb.WriteString(fmt.Sprintf(`user_pref("network.proxy.ssl_port", %s);`+"\n", port))
			sb.WriteString(`user_pref("network.proxy.share_proxy_settings", true);` + "\n")
		}
		sb.WriteString(`user_pref("network.proxy.no_proxies_on", "localhost,127.0.0.1");` + "\n")
	}
	// 关闭会干扰自动化的首选项
	sb.WriteString(`user_pref("browser.shell.checkDefaultBrowser", false);` + "\n")
	sb.WriteString(`user_pref("browser.startup.homepage_override.mstone", "ignore");` + "\n")
	sb.WriteString(`user_pref("datareporting.policy.dataSubmissionEnabled", false);` + "\n")
	return os.WriteFile(filepath.Join(profile, "user.js"), []byte(sb.String()), 0o600)
}

// readFirefoxCookies 把 Camoufox profile 的 cookies.sqlite 转成 Playwright storage-state
func readFirefoxCookies(profile, account string) (auth.StorageState, error) {
	state := auth.StorageState{Origins: []json.RawMessage{}}
	dbPath := filepath.Join(profile, "cookies.sqlite")
	if !fileExists(dbPath) {
		return state, fmt.Errorf("未找到 %s，请确认浏览器已打开过 Google 页面", dbPath)
	}

	// immutable=1 避免 SQLite 尝试写 WAL（profile 目录可能只读或浏览器刚退出）
	dsn := "file:" + dbPath + "?mode=ro&immutable=1"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return state, fmt.Errorf("打开 cookies.sqlite 失败: %w", err)
	}
	defer db.Close()

	rows, err := db.Query(`SELECT name, value, host, path, expiry, isSecure, isHttpOnly, sameSite FROM moz_cookies`)
	if err != nil {
		return state, fmt.Errorf("查询 Cookie 失败: %w", err)
	}
	defer rows.Close()

	cookies := make([]auth.StateCookie, 0, 64)
	for rows.Next() {
		var (
			name, value, host, path string
			expiry                  int64
			secure, httpOnly        bool
			sameSite                int
		)
		if err := rows.Scan(&name, &value, &host, &path, &expiry, &secure, &httpOnly, &sameSite); err != nil {
			continue
		}
		if !strings.Contains(host, "google") {
			continue
		}
		cookies = append(cookies, auth.StateCookie{
			Name:     name,
			Value:    value,
			Domain:   host,
			Path:     path,
			Expires:  float64(expiry),
			Secure:   secure,
			HTTPOnly: httpOnly,
			SameSite: sameSiteName(sameSite),
		})
	}
	if err := rows.Err(); err != nil {
		return state, fmt.Errorf("读取 Cookie 失败: %w", err)
	}

	state.Cookies = cookies
	state.Metadata = auth.Metadata{
		ID:       account,
		Source:   auth.ImportSource{Browser: "camoufox", Profile: filepath.Base(profile)},
		Language: "zh-CN,zh;q=0.9,en;q=0.8",
		Chrome:   151,
	}
	return state, nil
}

// sameSiteName 把 Firefox 的 sameSite 整数（0=None 1=Lax 2=Strict）映射为 Playwright 的取值
func sameSiteName(v int) string {
	switch v {
	case 1:
		return "Lax"
	case 2:
		return "Strict"
	default:
		return "None"
	}
}
