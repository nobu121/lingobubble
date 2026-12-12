//go:build darwin

package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

// 更新的状态和菜单项：「检查更新…」→「正在检查更新…」→「正在下载更新…」→ 重启。
// 查到新版就直接装：手动检查马上装；后台检查等用户空闲再装（见 waitIdle）。
// 自动安装失败时菜单留下「更新到 x.y.z…」，点了重试。
var upd struct {
	mu         sync.Mutex
	busy       bool        // 正在检查或安装
	avail      *UpdateInfo // 查到、还没装上的新版
	waiting    bool        // 后台查到新版，正在等空闲
	installing bool
}

// idleFor：自动更新前要求空闲这么久（没改字）；气泡、语泡输入框、划词会话都不在。
const idleFor = 10 * time.Second

func isIdle() bool {
	if bubbleVisible.Load() || composeIsOpen() || selActive() {
		return false
	}
	t := lastEditAt.Load()
	return t == 0 || time.Since(time.Unix(0, t)) > idleFor
}

// updatedMarker：更新后重启前写下新版本号，新版本启动时提示一句再删掉。
func updatedMarker() string { return filepath.Join(filepath.Dir(configPath()), "updated") }

func startUpdates() {
	refreshUpdateItem()
	if b, err := os.ReadFile(updatedMarker()); err == nil {
		os.Remove(updatedMarker())
		go func() {
			time.Sleep(time.Second) // 等菜单栏图标就位，提示从它下方出来
			showToastFor("语泡已更新到 "+strings.TrimSpace(string(b)), 3*time.Second)
		}()
	}
	if isDevBuild() || appVersion == "dev" {
		return // 开发版不自动检查；菜单里手动检查只提示、不安装
	}
	go func() {
		time.Sleep(updateFirstDelay)
		for {
			if !settings.Get().NoUpdateCheck {
				checkUpdate(false)
			}
			time.Sleep(updateEvery)
		}
	}()
}

// onUpdateClicked：有新版就安装，没有就手动检查一次。
func onUpdateClicked() {
	upd.mu.Lock()
	avail, busy := upd.avail, upd.busy
	upd.mu.Unlock()
	if busy {
		return
	}
	if avail != nil {
		go installUpdate(*avail, true)
		return
	}
	go checkUpdate(true)
}

// checkUpdate：查到新版就装。manual（点了菜单）马上装，查不到也提示一下；后台检查等空闲再装。
func checkUpdate(manual bool) {
	upd.mu.Lock()
	if upd.busy {
		upd.mu.Unlock()
		return
	}
	upd.busy = true
	upd.mu.Unlock()
	refreshUpdateItem()

	info, err := fetchUpdateInfo(context.Background(), updateURL(settings.Get()))

	upd.mu.Lock()
	upd.busy = false
	switch {
	case err != nil:
		log.Println("[lingo] 检查更新：", err)
	case newerVersion(info.Version, appVersion) && macOSAtLeast(info.MinMacOS):
		log.Printf("[lingo] 检查更新：有新版本 %s（当前 %s）", info.Version, appVersion)
		upd.avail = &info
	default:
		upd.avail = nil
	}
	avail := upd.avail
	startWait := avail != nil && !manual && !upd.waiting
	if startWait {
		upd.waiting = true
	}
	upd.mu.Unlock()
	refreshUpdateItem()

	switch {
	case avail != nil && (isDevBuild() || appVersion == "dev"):
		if manual {
			showToastFor(fmt.Sprintf("有新版本 %s（开发版不自动安装）", avail.Version), 3*time.Second)
		}
	case avail != nil && manual:
		installUpdate(*avail, true)
	case startWait:
		go waitIdleThenInstall(*avail)
	case err != nil && manual:
		showToastFor("检查更新失败："+err.Error(), 3*time.Second)
	case manual && newerVersion(info.Version, appVersion):
		showToastFor(fmt.Sprintf("新版本 %s 需要 macOS %s", info.Version, info.MinMacOS), 3*time.Second)
	case manual:
		showToastFor("已经是最新版本 "+appVersion, 2*time.Second)
	}
}

// waitIdleThenInstall：后台查到的新版等用户停手（气泡收起、没在打字）再装，免得用着用着重启。
func waitIdleThenInstall(info UpdateInfo) {
	defer func() {
		upd.mu.Lock()
		upd.waiting = false
		upd.mu.Unlock()
	}()
	for !isIdle() {
		time.Sleep(5 * time.Second)
	}
	log.Printf("[lingo] 空闲了，自动更新到 %s", info.Version)
	installUpdate(info, false)
}

func refreshUpdateItem() {
	upd.mu.Lock()
	defer upd.mu.Unlock()
	tip := "当前版本 " + appVersion
	switch {
	case upd.installing:
		setUpdateItem("正在下载更新…", false, tip)
	case upd.busy:
		setUpdateItem("正在检查更新…", false, tip)
	case upd.avail != nil:
		if n := strings.TrimSpace(upd.avail.Notes); n != "" {
			tip += "\n\n" + upd.avail.Version + "：\n" + n
		}
		setUpdateItem("更新到 "+upd.avail.Version+"…", true, tip) // 自动安装失败时留着，点了重试
	default:
		setUpdateItem("检查更新…", true, tip)
	}
}

// installUpdate：manual（用户点的）失败时打开发布页；自动安装失败只提示，不弹网页。
// 下载 → 核对 SHA-256 → 解压 → 核对签名（发布者的 Developer ID + Bundle ID）和版本号
// → 和当前 App 对调 → 重启。任何一步失败都不动当前 App，提示后打开发布页让用户手动下载。
func installUpdate(info UpdateInfo, manual bool) {
	upd.mu.Lock()
	if upd.busy {
		upd.mu.Unlock()
		return
	}
	upd.busy, upd.installing = true, true
	upd.mu.Unlock()
	refreshUpdateItem()

	err := doInstall(info)

	upd.mu.Lock()
	upd.busy, upd.installing = false, false
	upd.mu.Unlock()
	refreshUpdateItem()
	if err != nil && !manual {
		log.Println("[lingo] 自动更新失败：", err)
		showToastFor("语泡自动更新失败："+err.Error()+"，可以在菜单里重试", 4*time.Second)
		return
	}
	if err != nil {
		log.Println("[lingo] 更新失败：", err)
		showToastFor("更新失败："+err.Error()+"，已打开下载页", 4*time.Second)
		page := info.Page
		if page == "" {
			page = releasesPage
		}
		_ = exec.Command("/usr/bin/open", page).Start()
	}
}

func doInstall(info UpdateInfo) error {
	if isDevBuild() || appVersion == "dev" {
		return fmt.Errorf("开发版不自动安装")
	}
	app, err := currentAppPath()
	if err != nil {
		return err
	}
	// 解压目录和 App 放在同一个文件夹里，对调用 rename，不会跨磁盘
	stage, err := os.MkdirTemp(filepath.Dir(app), ".LingoBubble-update-")
	if err != nil {
		return fmt.Errorf("没有权限写入 %s", filepath.Dir(app))
	}
	keep := false
	defer func() {
		if !keep {
			os.RemoveAll(stage)
		}
	}()

	showToastFor("正在更新语泡到 "+info.Version+"…", 3*time.Second)
	zip := filepath.Join(stage, "update.zip")
	if err := downloadUpdate(context.Background(), info, zip); err != nil {
		return err
	}
	unpacked := filepath.Join(stage, "new")
	if out, err := exec.Command("/usr/bin/ditto", "-x", "-k", zip, unpacked).CombinedOutput(); err != nil {
		return fmt.Errorf("解压失败：%s", strings.TrimSpace(string(out)))
	}
	apps, _ := filepath.Glob(filepath.Join(unpacked, "*.app"))
	if len(apps) != 1 {
		return fmt.Errorf("更新包里没有 App")
	}
	newApp := apps[0]
	if err := verifyUpdateApp(newApp, info.Version); err != nil {
		return err
	}

	// 对调：当前 App 先挪进临时目录，新 App 放到原位置；放不进去就挪回来
	old := filepath.Join(stage, "old.app")
	if err := os.Rename(app, old); err != nil {
		return fmt.Errorf("替换失败：%w", err)
	}
	if err := os.Rename(newApp, app); err != nil {
		_ = os.Rename(old, app)
		return fmt.Errorf("替换失败：%w", err)
	}
	log.Printf("[lingo] 已更新到 %s，重启", info.Version)
	_ = os.WriteFile(updatedMarker(), []byte(info.Version), 0o600)

	// 等本进程退出后打开新版本，再删掉临时目录（旧版本在里面）
	keep = true
	cmd := exec.Command("/bin/sh", "-c", `sleep 1; /usr/bin/open "$1"; rm -rf "$2"`, "sh", app, stage)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("重启失败：%w", err)
	}
	os.Exit(0)
	return nil
}

// verifyUpdateApp：签名必须有效，且是 Apple 签发给发布者团队的证书、Bundle ID 一致；版本号要真的更新
// （防止拿旧的签名包做降级）。
func verifyUpdateApp(app, want string) error {
	req := fmt.Sprintf(`=anchor apple generic and identifier "%s" and certificate leaf[subject.OU] = "%s"`,
		bundleID, updateTeamID)
	if out, err := exec.Command("/usr/bin/codesign", "--verify", "--deep", "--strict", "-R", req, app).CombinedOutput(); err != nil {
		log.Printf("[lingo] 更新包签名不对：%s", strings.TrimSpace(string(out)))
		return fmt.Errorf("更新包签名不对")
	}
	out, err := exec.Command("/usr/bin/plutil", "-extract", "CFBundleShortVersionString", "raw", "-o", "-",
		filepath.Join(app, "Contents", "Info.plist")).Output()
	if err != nil {
		return fmt.Errorf("读不到更新包的版本号")
	}
	got := strings.TrimSpace(string(out))
	if got != strings.TrimPrefix(want, "v") || !newerVersion(got, appVersion) {
		return fmt.Errorf("更新包版本不对（%s）", got)
	}
	return nil
}

const bundleID = "cn.iyunci.lingobubble"

// currentAppPath：可执行文件在 X.app/Contents/MacOS/ 下，往上三级就是 App。
func currentAppPath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return "", err
	}
	app := filepath.Dir(filepath.Dir(filepath.Dir(exe)))
	if !strings.HasSuffix(app, ".app") {
		return "", fmt.Errorf("不是从 App 启动的")
	}
	if strings.HasPrefix(app, "/Volumes/") && strings.Contains(app, "LingoBubble") && isReadOnly(app) {
		return "", fmt.Errorf("请先把语泡拖进「应用程序」再更新")
	}
	return app, nil
}

func isReadOnly(path string) bool {
	var st syscall.Statfs_t
	if syscall.Statfs(path, &st) != nil {
		return false
	}
	return st.Flags&0x1 != 0 // MNT_RDONLY：直接从 dmg 里运行
}

// macOSAtLeast：min 为空或系统版本不低于它。
func macOSAtLeast(min string) bool {
	if min == "" {
		return true
	}
	out, err := exec.Command("/usr/bin/sw_vers", "-productVersion").Output()
	if err != nil {
		return true
	}
	return !newerVersion(min, strings.TrimSpace(string(out)))
}
