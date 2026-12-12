package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// 在线更新：定时读 GitHub 最新 Release 里的 latest.json，有新版就下载 zip，
// 核对 SHA-256 和发布者的 Developer ID 签名，都对得上才替换 App 并重启。
// latest.json 可以带镜像地址（mirrors）：先从镜像下，失败再从 GitHub 下。
// 镜像只是换个地方取同一个文件，SHA-256 和签名照样核对，所以镜像不可信也装不进坏包。

// appVersion 由构建脚本用 -ldflags "-X main.appVersion=…" 写入（取自 Info.plist / VERSION）；
// go run 时是 dev，不检查更新。
var appVersion = "dev"

const (
	releasesRepo     = "https://github.com/nobu121/lingobubble"
	defaultUpdateURL = releasesRepo + "/releases/latest/download/latest.json" // 最新正式 Release 的附件
	releasesPage     = releasesRepo + "/releases"
	updateTeamID     = "8639VLTT9H" // 只认这个团队签名的更新包
	updateEvery      = 24 * time.Hour
	updateFirstDelay = time.Minute // 启动后等一会儿再查，不和启动抢网络
	maxUpdateSize    = 100 << 20
	// 有的网络连 GitHub 很慢（实测几百字节的 latest.json 要十几秒、更新包十几 KB/s），超时放宽
	updateInfoTimeout = time.Minute
	mirrorTimeout     = 5 * time.Minute  // 镜像应该快；慢就换下一个
	downloadTimeout   = 30 * time.Minute // 最后的 GitHub 地址
)

// UpdateInfo 是 latest.json 的内容（scripts/release.sh 发布时生成）。
type UpdateInfo struct {
	Version  string   `json:"version"`
	Notes    string   `json:"notes,omitempty"`
	URL      string   `json:"url"`               // 更新用的 zip（App 公证并 staple 后压缩）
	Mirrors  []string `json:"mirrors,omitempty"` // 同一个 zip 的镜像地址，按顺序先试，都失败再用 url
	SHA256   string   `json:"sha256"`            // zip 的 SHA-256
	Size     int64    `json:"size"`
	MinMacOS string   `json:"min_macos,omitempty"`
	Page     string   `json:"page,omitempty"` // 发布页（手动下载 dmg）
}

func updateURL(cfg Config) string {
	if u := strings.TrimSpace(cfg.UpdateURL); u != "" {
		return u
	}
	return defaultUpdateURL
}

// fetchUpdateInfo 读版本文件；只接受 https（本机测试允许 http://127.0.0.1）。
func fetchUpdateInfo(ctx context.Context, url string) (UpdateInfo, error) {
	var info UpdateInfo
	if !allowedUpdateURL(url) {
		return info, fmt.Errorf("更新地址必须是 https：%s", url)
	}
	ctx, cancel := context.WithTimeout(ctx, updateInfoTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return info, err
	}
	req.Header.Set("Cache-Control", "no-cache")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return info, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return info, fmt.Errorf("读取版本信息失败：HTTP %d", resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&info); err != nil {
		return info, fmt.Errorf("版本信息格式不对：%w", err)
	}
	if parseVersion(info.Version) == nil || !allowedUpdateURL(info.URL) || len(info.SHA256) != 64 {
		return info, fmt.Errorf("版本信息不完整")
	}
	mirrors := info.Mirrors[:0]
	for _, m := range info.Mirrors {
		if allowedUpdateURL(m) {
			mirrors = append(mirrors, m)
		}
	}
	info.Mirrors = mirrors
	return info, nil
}

func allowedUpdateURL(u string) bool {
	return strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://127.0.0.1")
}

// parseVersion 把 "v1.2.3" / "1.2" 拆成数字；不是版本号返回 nil。
func parseVersion(v string) []int {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if v == "" {
		return nil
	}
	var out []int
	for _, p := range strings.Split(v, ".") {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return nil
		}
		out = append(out, n)
	}
	return out
}

// newerVersion：latest 比 current 新时为真；任何一个不是版本号（比如 dev）都算不新。
func newerVersion(latest, current string) bool {
	a, b := parseVersion(latest), parseVersion(current)
	if a == nil || b == nil {
		return false
	}
	for i := 0; i < max(len(a), len(b)); i++ {
		x, y := 0, 0
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y {
			return x > y
		}
	}
	return false
}

// downloadUpdate 下载 zip 到 dst：先试镜像，再试 url；每个来源都核对大小和 SHA-256。
func downloadUpdate(ctx context.Context, info UpdateInfo, dst string) error {
	var errs []string
	for _, m := range info.Mirrors {
		err := downloadFrom(ctx, m, info, dst, mirrorTimeout)
		if err == nil {
			return nil
		}
		log.Printf("[lingo] 从镜像下载更新失败（%s）：%v", m, err)
		errs = append(errs, err.Error())
	}
	if err := downloadFrom(ctx, info.URL, info, dst, downloadTimeout); err != nil {
		if len(errs) > 0 {
			return fmt.Errorf("%w（镜像也失败：%s）", err, strings.Join(errs, "；"))
		}
		return err
	}
	return nil
}

// downloadFrom 从一个地址下载 zip 到 dst，边下边算 SHA-256，对不上就删掉报错。
func downloadFrom(ctx context.Context, url string, info UpdateInfo, dst string, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("下载失败：HTTP %d", resp.StatusCode)
	}
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, maxUpdateSize+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > maxUpdateSize {
		err = fmt.Errorf("更新包太大")
	}
	if err == nil && info.Size > 0 && n != info.Size {
		err = fmt.Errorf("更新包大小不对（%d / %d）", n, info.Size)
	}
	if err == nil && !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), info.SHA256) {
		err = fmt.Errorf("更新包校验失败（SHA-256 对不上）")
	}
	if err != nil {
		os.Remove(dst)
	}
	return err
}
