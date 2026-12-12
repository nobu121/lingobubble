package main

import (
	"context"
	"fmt"
	"log"
	"time"
)

// Windows 版的更新：只检查、不自动安装。点「检查更新…」查到新版就打开下载页。

func startUpdates() { setUpdateItem("检查更新…", true, "当前版本 "+appVersion) }

func onUpdateClicked() {
	setUpdateItem("正在检查更新…", false, "")
	go func() {
		defer setUpdateItem("检查更新…", true, "当前版本 "+appVersion)
		info, err := fetchUpdateInfo(context.Background(), updateURL(settings.Get()))
		switch {
		case err != nil:
			log.Println("[lingo] 检查更新：", err)
			showToastFor("检查更新失败："+err.Error(), 3*time.Second)
		case newerVersion(info.Version, appVersion):
			showToastFor(fmt.Sprintf("有新版本 %s，已打开下载页", info.Version), 3*time.Second)
			page := info.Page
			if !allowedUpdateURL(page) {
				page = releasesPage
			}
			shellOpen(page)
		default:
			showToastFor("已经是最新版本 "+appVersion, 2*time.Second)
		}
	}()
}
