package updater

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"webmail/internal/applog"
	"webmail/internal/version"
)

// RemoteVersion matches the version.json asset published to GitHub Releases.
type RemoteVersion struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	BuildTime string `json:"buildTime"`
	Notes     string `json:"notes"`
}

// CurrentInfo describes the currently running binary.
type CurrentInfo struct {
	Version    string `json:"version"`
	Commit     string `json:"commit"`
	BuildTime  string `json:"buildTime"`
	GOOS       string `json:"goos"`
	GOARCH     string `json:"goarch"`
	InDocker   bool   `json:"inDocker"`
	TargetPath string `json:"targetPath"`
	Repo       string `json:"repo"`
	Supported  bool   `json:"supported"`
}

// CheckResult compares current running binary against remote latest release.
type CheckResult struct {
	Current         CurrentInfo   `json:"current"`
	Latest          RemoteVersion `json:"latest"`
	UpdateAvailable bool          `json:"updateAvailable"`
	AssetName       string        `json:"assetName"`
}

// Manager coordinates version checks and verified self-updates.
type Manager struct {
	DataDir      string
	OnBeforeExec func()

	mu       sync.Mutex
	updating bool
}

func NewManager(dataDir string, onBeforeExec func()) *Manager {
	return &Manager{
		DataDir:      dataDir,
		OnBeforeExec: onBeforeExec,
	}
}

func (m *Manager) InDocker() bool {
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return true
	}
	if _, err := os.Stat("/app/webmail"); err == nil && m.DataDir == "/data" {
		return true
	}
	return false
}

// TargetBinaryPath returns where the updated binary should be installed.
// Inside Docker, it writes into the persistent volume (<DataDir>/bin/webmail) so updates survive restarts.
// Outside Docker, it replaces the currently running executable directly.
func (m *Manager) TargetBinaryPath() string {
	if m.InDocker() {
		return filepath.Join(m.DataDir, "bin", "webmail")
	}
	exe, err := os.Executable()
	if err != nil {
		return filepath.Join(m.DataDir, "bin", "webmail")
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		return resolved
	}
	return exe
}

func (m *Manager) AssetName() string {
	name := fmt.Sprintf("webmail-%s-%s", runtime.GOOS, runtime.GOARCH)
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return name
}

func (m *Manager) Current() CurrentInfo {
	supported := runtime.GOOS == "linux" && (runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64")
	return CurrentInfo{
		Version:    version.Version,
		Commit:     version.Commit,
		BuildTime:  version.BuildTime,
		GOOS:       runtime.GOOS,
		GOARCH:     runtime.GOARCH,
		InDocker:   m.InDocker(),
		TargetPath: m.TargetBinaryPath(),
		Repo:       version.Repo,
		Supported:  supported,
	}
}

func buildReleaseAssetURL(mirror, fileName string) string {
	raw := fmt.Sprintf("https://github.com/%s/releases/download/latest/%s", version.Repo, fileName)
	mirror = strings.TrimSpace(mirror)
	if mirror == "" {
		return raw
	}
	if !strings.HasSuffix(mirror, "/") {
		mirror += "/"
	}
	return mirror + raw
}

// CheckUpdate downloads version.json from the rolling "latest" GitHub Release and compares with current build.
func (m *Manager) CheckUpdate(ctx context.Context, mirror string) (*CheckResult, error) {
	url := buildReleaseAssetURL(mirror, "version.json")
	applog.Info("system", "检查 WebMail 更新", "url="+url)

	reqCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "WebMail-Updater/1.0")
	req.Header.Set("Cache-Control", "no-cache")

	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		applog.Error("system", "检查更新失败", err.Error())
		return nil, fmt.Errorf("无法获取最新版本信息: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		applog.Error("system", fmt.Sprintf("检查更新返回 HTTP %d", resp.StatusCode), string(body))
		return nil, fmt.Errorf("获取最新版本失败 (HTTP %d)，请确认 GitHub Release 已发布或检查镜像加速地址", resp.StatusCode)
	}

	var remote RemoteVersion
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&remote); err != nil {
		return nil, fmt.Errorf("解析版本信息失败: %w", err)
	}

	cur := m.Current()
	hasUpdate := false
	if remote.Commit != "" && cur.Commit != remote.Commit {
		hasUpdate = true
	} else if remote.Version != "" && cur.Version != remote.Version {
		hasUpdate = true
	}

	return &CheckResult{
		Current:         cur,
		Latest:          remote,
		UpdateAvailable: hasUpdate,
		AssetName:       m.AssetName(),
	}, nil
}

// ApplyUpdate downloads the matching binary + checksums.txt, verifies SHA-256 and --version execution,
// atomically installs the binary, and returns a trigger function that restarts the process in-place.
func (m *Manager) ApplyUpdate(ctx context.Context, mirror string) (*RemoteVersion, func(), error) {
	m.mu.Lock()
	if m.updating {
		m.mu.Unlock()
		return nil, nil, errors.New("已有更新任务正在进行中，请稍候")
	}
	m.updating = true
	m.mu.Unlock()

	cleanupUpdating := func() {
		m.mu.Lock()
		m.updating = false
		m.mu.Unlock()
	}

	cur := m.Current()
	if !cur.Supported {
		cleanupUpdating()
		return nil, nil, fmt.Errorf("当前平台 %s/%s 暂不支持一键自更新（仅支持 linux/amd64 与 linux/arm64）", cur.GOOS, cur.GOARCH)
	}

	checkRes, err := m.CheckUpdate(ctx, mirror)
	if err != nil {
		cleanupUpdating()
		return nil, nil, err
	}

	assetName := m.AssetName()
	expectedSHA, err := fetchExpectedSHA256(ctx, mirror, assetName)
	if err != nil {
		cleanupUpdating()
		applog.Error("system", "获取校验文件 checksums.txt 失败", err.Error())
		return nil, nil, err
	}

	targetPath := m.TargetBinaryPath()
	targetDir := filepath.Dir(targetPath)
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		cleanupUpdating()
		return nil, nil, fmt.Errorf("创建目标目录 %s 失败: %w", targetDir, err)
	}

	tmpPath := filepath.Join(targetDir, fmt.Sprintf(".webmail-update-%d.tmp", time.Now().UnixNano()))
	binURL := buildReleaseAssetURL(mirror, assetName)
	applog.Info("system", "开始下载新版二进制: "+assetName, "url="+binURL)

	actualSHA, written, err := downloadAndHash(ctx, binURL, tmpPath)
	if err != nil {
		_ = os.Remove(tmpPath)
		cleanupUpdating()
		applog.Error("system", "下载新版二进制失败", err.Error())
		return nil, nil, fmt.Errorf("下载更新包失败: %w", err)
	}

	if !strings.EqualFold(actualSHA, expectedSHA) {
		_ = os.Remove(tmpPath)
		cleanupUpdating()
		applog.Error("system", "SHA-256 校验失败", fmt.Sprintf("expected=%s actual=%s", expectedSHA, actualSHA))
		return nil, nil, fmt.Errorf("SHA-256 校验不匹配（期望 %s，实际 %s），已取消更新", expectedSHA[:12], actualSHA[:12])
	}

	if err := os.Chmod(tmpPath, 0o755); err != nil {
		_ = os.Remove(tmpPath)
		cleanupUpdating()
		return nil, nil, fmt.Errorf("设置可执行权限失败: %w", err)
	}

	// Smoke-test the downloaded binary with --version before swapping
	verifyCtx, cancelVerify := context.WithTimeout(context.Background(), 5*time.Second)
	out, err := exec.CommandContext(verifyCtx, tmpPath, "--version").CombinedOutput()
	cancelVerify()
	if err != nil {
		_ = os.Remove(tmpPath)
		cleanupUpdating()
		applog.Error("system", "新版二进制自检失败", fmt.Sprintf("err=%v output=%s", err, string(out)))
		return nil, nil, fmt.Errorf("新版二进制自检失败: %w", err)
	}

	if err := os.Rename(tmpPath, targetPath); err != nil {
		_ = os.Remove(tmpPath)
		cleanupUpdating()
		return nil, nil, fmt.Errorf("替换可执行文件失败: %w", err)
	}

	applog.Info("system", fmt.Sprintf("更新包校验通过并已就绪 (%d bytes)，准备原地重启 -> %s", written, checkRes.Latest.Version), "path="+targetPath)

	restartFn := func() {
		defer cleanupUpdating()
		time.Sleep(600 * time.Millisecond)
		if m.OnBeforeExec != nil {
			m.OnBeforeExec()
		}
		if err := execSelf(targetPath); err != nil {
			applog.Error("system", "原地重启失败，将退出等待容器/守护进程拉起", err.Error())
			os.Exit(0)
		}
	}

	return &checkRes.Latest, restartFn, nil
}

func fetchExpectedSHA256(ctx context.Context, mirror, assetName string) (string, error) {
	url := buildReleaseAssetURL(mirror, "checksums.txt")
	reqCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "WebMail-Updater/1.0")
	resp, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
	if err != nil {
		return "", fmt.Errorf("下载 checksums.txt 失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("下载 checksums.txt 失败 (HTTP %d)", resp.StatusCode)
	}

	sc := bufio.NewScanner(io.LimitReader(resp.Body, 64*1024))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) >= 2 {
			fn := strings.TrimPrefix(fields[1], "*")
			if fn == assetName {
				return strings.ToLower(fields[0]), nil
			}
		}
	}
	return "", fmt.Errorf("checksums.txt 中未找到 %s 的校验值", assetName)
}

func downloadAndHash(ctx context.Context, url, dstPath string) (string, int64, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, url, nil)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("User-Agent", "WebMail-Updater/1.0")
	resp, err := (&http.Client{Timeout: 5 * time.Minute}).Do(req)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", 0, fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	f, err := os.OpenFile(dstPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()

	hasher := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, hasher), io.LimitReader(resp.Body, 128<<20))
	if err != nil {
		return "", 0, err
	}
	if err := f.Sync(); err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(hasher.Sum(nil)), n, nil
}
