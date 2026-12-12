# 语泡开发说明

给想读代码、自己构建或参与开发的人。用法见根目录 [README](../README.md)，设计取舍和实测记录见 [design.md](design.md)。下文的路径都相对仓库根目录。

功能概览（macOS / Windows）：句子停下来后请求模型，白色胶囊气泡里流式显示译文和纠错（最多 3 条），Tab 一键采用或点胶囊只改一处；划词翻译、手动检查（⌃⌥R）、语泡输入框（⌃⌥W）、在线更新。

## 代码结构

所有 Go 代码都在根目录的 `main` 包里，按平台用文件名后缀（`_darwin` / `_windows`）区分。


| 文件 | 作用 |
|---|---|
| `main.go` | 入口：主线程跑事件循环（Cocoa / Win32）；快捷键分发、采用、短暂提示 |
| `watch.go` | 主循环：采样焦点输入框（200 / 800ms 自适应）、取句、触发请求、画气泡 |
| `menu.go` | 菜单回调：载入配置、切换模型 / 目标语、透明度、在当前 App 启用 |
| `ax_darwin.*` | 辅助功能 API 读焦点输入框（文本、光标、矩形、输入法、密码框） |
| `bubble_darwin.*` | 原生气泡（不抢焦点的 NSPanel）和菜单栏图标 |
| `hotkey.go` / `hotkey_keys.go` / `hotkey_windows.go` | 快捷键写法解析（"ctrl+alt+e" → 键码），键码表分平台 |
| `ui.go` / `platform_darwin.go` | 各平台共用的界面常量；平台差异的小函数（撤销键、打开文本文件） |
| `*_windows.go` | Windows 版原生层（纯 Go 调 Win32 / COM，不用 cgo）：`ui_windows.go` 托盘菜单、快捷键、消息循环；`bubble_windows.go` GDI 气泡；`uia_windows.go` / `ax_windows.go` UI Automation 读输入框、选中替换、剪贴板 |
| `selection.go` | 划词翻译：鼠标松开后读选区、按钮 / 自动翻译、⌃⌥T |
| `inspector_darwin.m` / `inspector_dev.go` | 开发版元素检查器（⌃⌥I），只在 `-tags dev` 时编译 |
| `compose.go` / `compose_darwin.*` / `compose_windows.go` | 语泡输入框（⌃⌥W）：草稿、填回逻辑共用；macOS 是不激活本 App 的面板，Windows 是带 Edit 控件的小窗口 |
| `logo_darwin.m` / `scripts/mkicon.m` | logo（D6 白胶囊 · 绿点）矢量绘制：菜单栏模板图、App 图标（build.sh 缺图标时自动生成） |
| `check.go` | 手动检查 ⌃⌥R：读得到的框立刻检查；读不到的 App 用键盘取、用粘贴换 |
| `settings_server.go` / `settings_page.html` | 设置页：本机 127.0.0.1 + 随机口令的小网页（菜单「设置…」），读写 config.json、查模型列表、测试连接；供应商预设只放各家自己的平台 |
| `usage.go` | token 用量记账、菜单摘要、`--usage` |
| `models.go` | 模型菜单的可选模型：配置的 `models`，或问供应商的 `/models` |
| `update.go` / `update_darwin.go` | 在线更新：读 `latest.json`、下载校验、核对签名、替换重启 |
| `build/darwin/配置说明.html` | 给用户的配置说明，打进 App 和 dmg |
| `scripts/release.sh` / `publish.sh` | 打包公证 / 发布到公开仓库 |
| `adopt.go` | 采用：整句 / 单条纠错的替换范围和补空格 |
| `lang.go` | 支持的语言、按文字判断"整句都是母语" |
| `text.go` | UTF-16 偏移换算、取句、拼音组字判断、纠错定位 |
| `trigger.go` | 防抖触发：停 600ms / 句末 150ms / 组字中 1500ms |
| `place.go` | 气泡定位与多屏裁剪 |
| `config.go` / `keychain_darwin.go` | 配置文件、App 白名单、从钥匙串读 Key |
| `llm.go` / `coach.go` | OpenAI 兼容流式客户端、提示词、逐行解析、回退与缓存、`--check` |

偏移一律是 UTF-16 码元，与 AX 一致。

## Windows 版

和 Mac 共用全部 Go 逻辑（取句、触发、请求、缓存、采用、配置、菜单回调），原生层换成 Win32：

- 托盘图标（绿 = 正常、橙 = 有提示、灰 = 暂停），左键或右键弹菜单；快捷键显示成 `Ctrl+Alt+E`，`⌘` 对应 Win 键。
- 用 UI Automation 读焦点输入框：文本模式（Word、浏览器输入框、新版记事本）读全文和选区，只有值模式的控件读值，
  经典 Edit 控件用 `EM_GETSEL`；光标矩形读不到时用系统光标位置。程序标识是小写 exe 名（`enabled_apps` 里存 `wechat.exe` 这样）。
- 采用：选中那一段（经典 Edit 用 `EM_SETSEL`，其他用文本范围 `Select`）后粘贴，可以 Ctrl+Z 撤销。
- 配置在 `%APPDATA%\LingoBubble\config.json`，日志在 `%LOCALAPPDATA%\LingoBubble\LingoBubble.log`（每次启动清空，菜单「配置 → 打开日志」）。
- 语泡输入框（Ctrl+Alt+W）：Windows 上输入框要占前台才能打字，打开时记下原来的前台窗口和输入框，Enter 时把前台还回去再粘贴。
- 实测（2026-12）：记事本、Word、Edge / Chrome（textarea、input、contenteditable）、飞书能实时检查和替换；微信 4.x 整个界面是自绘的，
  UI Automation 和 MSAA 都读不到输入框，用 Ctrl+Alt+R 或语泡输入框。
- 还没有：划词后自动弹按钮（Ctrl+Alt+T 翻译选中文字可以用）、自动安装更新（「检查更新…」只打开下载页）、钥匙串。
- 调试：下面的 `run`、`scripts/win.sh`、`scripts/win-ps.sh` 通过 SSH 操作一台 Windows 测试机（用环境变量 `WIN_HOST` 指定 ssh 主机，默认 `win`；测试机要开 OpenSSH 服务端、默认 shell 是 PowerShell）。`scripts/win.sh '动作;; shot'` 在测试机桌面上点击 / 打字 / 截图；`scripts/win-ps.sh x.ps1` 在桌面会话里跑 PowerShell（查 UI Automation 树）。

```bash
./build-windows.sh          # 在 Mac 上交叉编译到 bin/windows/LingoBubble.exe
./build-windows.sh run      # 再拷到测试机（$WIN_HOST）并在桌面会话里启动
GOOS=windows go vet .       # 检查 Windows 代码
./scripts/release-windows.sh   # 正式包：签名的安装包 + 免安装 zip（bin/windows/release/）
```

Windows 正式包在 Mac 上打：`scripts/winres` 生成 exe 的图标、版本信息和清单（只用标准库），NSIS（`brew install makensis`）
做安装包（`build/windows/installer.nsi`：装到 `%LOCALAPPDATA%\Programs\LingoBubble`，不要管理员权限，开始菜单、可选开机启动、卸载时保留配置），
exe、安装包、卸载程序用 jsign 经 PKCS#11 调代码签名证书签名（云端证书的库路径用 `PKCS11_LIB` 指定，见脚本开头）。没有证书时只用 `./build-windows.sh` 出未签名的 exe 即可。

## 运行（Mac）

```bash
# 在仓库根目录；需要 Go（版本见 go.mod）和 Xcode 命令行工具（cgo 要用 clang）
go test ./...

# 开发：直接跑，权限算在终端头上（终端需在「辅助功能」里勾选）
go run .

# 打包成 .app 并启动
./build.sh run
```

菜单栏会出现一个气泡图标。

| 操作 | 默认快捷键 | 说明 |
|---|---|---|
| 采用整句 | `Tab` | 只在气泡有可采用结果时生效，平时 Tab 照常给当前 App；点主胶囊也行 |
| 只改某一处 | 点那条纠错胶囊 | |
| 忽略这次结果 | `Esc` | 同上，只在有结果时生效；这句不改就不再弹 |
| 在当前 App 启用 / 停用 | `⌃⌥E` | **只有启用过的 App 才会把句子发给模型**，默认只启用 TextEdit |
| 切换目标语 | `⌃⌥L` | 在配置的 `targets` 之间轮换 |
| 切换模型 | 菜单栏图标 → 模型 ▸ 供应商 ▸ 模型 | 每个 profile 是一个供应商；可选模型来自 profile 的 `models`，没配就问供应商的 `/models` |
| 透明度 / 恢复位置 / 暂停 / 配置 / 退出 | 菜单栏图标 | 透明度也可写配置 `opacity`（0.3–1） |

菜单栏图标的圆点是当前 App 的状态灯：绿 = 已启用、实时检查中；橙 = 已启用但读不到输入框（用 ⌃⌥W / ⌃⌥R）；镂空 = 没启用。
只有在一句话里打过字才会检查它；点击、移动光标不会发请求（检查过的句子照样显示缓存）。
没有输入框可贴的提示从菜单栏图标下方出来。
手动编辑配置文件后，语泡改配置前会先重新读，不会覆盖你改的内容。
| 移动气泡 | 拖胶囊 | 按 App 记住相对输入框的位置 |
| 立刻检查 | `⌃⌥R` | 选中了输入框外的文字：检查选中的这段（点击复制改好的版本）。读得到的输入框：不等停顿检查当前句（没启用的 App 也行）。读不到的 App（微信、终端）：⌘A ⌘C 取整个输入框（≤600 字，取完取消全选、恢复剪贴板），弹出结果，Tab 用 ⌘A + 粘贴替换整段 |
| 语泡输入框 | `⌃⌥W` | 在语泡自己的输入框里写，检查和平时一样（停顿自动检查、Tab 采用），Enter 填回原输入框（不替你发送），⇧Enter 换行，⌘A/C/X/V/Z 可用。Esc、点别处、再按 ⌃⌥W 都会关掉，草稿按 App 存盘，下次接着写。不带入原输入框里已有的文字，填回时只在光标处粘贴，不碰原有内容（不模拟 ⌘A）。拖顶栏移动（按 App 记住位置），拖底边调高度。读不到输入框的 App 主要用它 |
| 划词翻译 | 选中文字 / `⌃⌥T` | 设置页「划词翻译」三档：关闭（默认）/ 选中后显示翻译按钮 / 外语直接翻译。⌃⌥T 任何时候都翻译当前选中的内容。点结果复制译文 |
| 用量 | 菜单顶部两行 / `--usage` | 今天、本月的请求次数和 token；配了单价显示花费 |

快捷键都能在配置的 `hotkeys` 里改，写法如 `"ctrl+alt+e"`、`"cmd+shift+space"`、`"alt+return"`、`"f6"`，空串表示不用。改完点菜单「重新载入配置」。
常驻的两个默认用 ⌃⌥ 组合：带 ⌘ 的组合大多被各 App 占了。

等模型返回时主胶囊显示三个跳动的点；气泡只在有话说时出现（翻译中、有结果、请求失败、刚切换设置），淡入淡出；面板透明部分点击穿透。

## 模型配置

配置文件：`~/Library/Application Support/LingoBubble/config.json`，第一次运行时自动生成。**默认不带任何模型供应商**，菜单会提示「还没有配置模型」，点它打开配置说明和配置文件。给用户看的配置说明是 `build/darwin/配置说明.html`，随 App 打包（菜单「配置 → 配置说明」），dmg 里也放一份。加了一个供应商之后大致是这样：

```json
{
  "native": "zh",
  "target": "en",
  "targets": ["en", "ja"],
  "opacity": 0.95,
  "selection": "off",
  "hotkeys": { "toggle_app": "ctrl+alt+e", "cycle_target": "ctrl+alt+l", "adopt": "tab", "dismiss": "esc", "translate": "ctrl+alt+t", "check": "ctrl+alt+r", "compose": "ctrl+alt+w" },
  "active": "DeepSeek",
  "fallback": "",
  "profiles": {
    "DeepSeek": {
      "base_url": "https://api.deepseek.com",
      "model": "deepseek-v4-flash",
      "api_key": "",
      "timeout_ms": 8000,
      "extra": { "thinking": { "type": "disabled" } }
    }
  },
  "enabled_apps": ["com.apple.TextEdit"]
}
```

- `native` 母语（纠错原因用它写），`target` 当前目标语，`targets` 是 ⌃⌥L 轮换的列表。可用：`zh en ja ko fr de es`。
- 划词翻译 `selection`：`off` / `button`（选中后出小按钮，点了才译）/ `auto`（选中的是外语、不像网址或代码时直接译）。只认鼠标选中（拖选、双击），在输入框里选字不弹；读不到选中内容的 App 不自动弹，用 ⌃⌥T（会用 ⌘C 取，取完恢复剪贴板）。
- 用量记在配置目录的 `usage.json`，`go run . --usage [天数]` 打印明细。想看花费就在 profile 里加 `"price": {"input": 1, "output": 2, "cached": 0.1, "currency": "¥"}`（每百万 token）。
- 任何 OpenAI 兼容接口都行，加一个 profile、改 `active` 即可；`fallback` 是当前模型失败时的备用。
- `extra` 原样并进请求体。会推理的模型要在这里关掉推理（各家写法不同，设置页的预设里都填好了），不然正文要等好几秒，甚至被推理吃光 token 返回空。
- API Key 推荐直接填进 profile 的 `"api_key"`（填了就不会去读钥匙串，也就不会弹钥匙串授权框）。配置文件权限保持 600（程序读取时发现权限过宽会自动收紧），日志里不会打印 Key。
- 不想明文存放就把 `api_key` 留空，改存钥匙串。查找顺序：环境变量 `LB_API_KEY` → `api_key` → 钥匙串（账户名 = profile 名）→ `key_file`。

```bash
# 可选：存 Key 到钥匙串（-w 不带值会提示粘贴，不进 shell 历史）
security add-generic-password -s cn.iyunci.lingobubble -a DeepSeek -w

# 测试配置：几句样例的首字延迟、总耗时、译文和纠错
go run . --check            # 测 active 和 fallback
go run . --check DeepSeek   # 测指定 profile
```

关于授权：辅助功能权限认签名，签名不变就不用重复授权。先运行一次 `scripts/setup-signing.sh`，它会建一个专用于开发签名的钥匙串（空密码）和自签名证书「LingoBubble Dev」，之后 `build.sh` 都用它签名，SSH 下也能用。没有它就退回临时签名，每次构建后都要重新授权。

Bundle ID 发布后不再改：辅助功能授权和钥匙串条目都按它记，改了用户要重新授权。开发版用 `<Bundle ID>.dev`，和正式版的授权互不影响。

## 排查某个 App 读不对

**元素检查器（开发版，`⌃⌥I`）**：按一下进入检查模式，鼠标下的控件用红框标出，旁边面板实时显示角色、标识、标题、值、位置、选区、是否聚焦 / 可写，以及从窗口到它的路径。再按一下，把这个控件的详情、往下的子树、语泡视角下的焦点输入框追加写进 `~/Library/Logs/LingoBubble-inspect.txt`（也复制到剪贴板）并退出。菜单「调试」里可以打开记录。`build.sh` 默认是开发版（`-tags dev`）；`RELEASE=1 ./build.sh` 打正式版，检查器的代码不编译进去，菜单里也没有「调试」。直接 `go run .` 也是正式版行为，要检查器用 `go run -tags dev .`。

**日志诊断**：在配置目录建一个 `debug` 文件（`touch ~/Library/Application\ Support/LingoBubble/debug`），日志里会记下每次读到的输入框（角色、光标、原值、是否判成占位）、划词每一步的结果，以及读不到焦点元素的 App 的无障碍树。查完删掉这个文件（它会记下你打的字）。

已知情况：
- 飞书：富文本编辑器，光标永远报 0、正文后挂零宽空格、占位提示是编辑区里的真实文字——已按这些特征处理。
- 微信 4.2.1：窗口只公开左上角三个按钮，读不到输入框。启用时会提醒：用 ⌃⌥W 在语泡输入框里写，或 ⌃⌥R 检查已写好的整段。
- 终端类自绘 App：读不到选区，划词用 ⌃⌥T。

## 发布与公证（维护者）

这一节和下一节是官方版本的发布流程，需要 Apple Developer ID 证书和仓库的写权限。自己打包请先看下面「自己打包要改的地方」。

`scripts/release.sh` 一条命令：通用二进制（Apple 芯片 + Intel）→ Developer ID 签名（加固运行时 + 时间戳）→ 公证 → staple → 打 dmg → dmg 也签名、公证、staple → 验证。产物在 `bin/release/LingoBubble-<版本>.dmg`。正式版不带元素检查器，最低 macOS 13（Go 1.27 的要求）。

一次性准备：

1. **Developer ID Application 证书**（需要付费的 Apple Developer Program）：Xcode → 设置 → 账户 → 选中账号 → 管理证书 → 左下角「+」→ Developer ID Application。
2. **公证凭据**：在 appleid.apple.com 生成一个「App 专用密码」，然后

   ```bash
   xcrun notarytool store-credentials lingo-notary \
     --apple-id 你的AppleID --team-id TEAMID --password App专用密码
   ```

发布：

```bash
VERSION=0.1.0 ./scripts/release.sh          # 完整流程
SKIP_NOTARIZE=1 ./scripts/release.sh        # 只签名打包、不上传，先试签名
```

注意：
- 产物：`bin/release/` 下的 dmg（给人下载）、zip（在线更新用，staple 过的 App 压缩）、`latest.json`（版本、更新说明、zip 地址、SHA-256）。更新说明用 `NOTES="…"` 或 `NOTES_FILE=…` 传。
- 在自己的终端里跑最省事（能用登录钥匙串里的证书）。SSH 里签名拿不到登录钥匙串的私钥，要先把 Developer ID 证书（含私钥）导出成 .p12，再导入 `~/Library/Keychains/lingobubble-dev.keychain-db`，跑脚本时加 `SIGN_KEYCHAIN=~/Library/Keychains/lingobubble-dev.keychain-db`。
- 换成 Developer ID 签名后，辅助功能要重新授权一次；之后的正式版更新都沿用这个签名，不用再授权。
- 后台设置鼠标指针用到的私有接口不影响公证，只是不能上架 Mac App Store。

## 在线更新

安装包和更新包都发在本仓库的 GitHub Releases，`latest.json` 作为附件放在每个 Release 里：

- App 启动 1 分钟后、之后每 24 小时读一次最新正式 Release 的 `releases/latest/download/latest.json`（配置 `update_url` 可改，`no_update_check: true` 关掉自动检查）。
- 查到新版就直接更新：点菜单「检查更新…」时马上下载安装；后台检查到的等用户空闲（气泡收起、语泡输入框和划词都不在、10 秒没改字）再装，重启后提示「已更新到 x.y.z」。自动安装失败只提示、菜单留下「更新到 x.y.z…」（悬停显示更新说明）可重试；手动更新失败会打开发布页。
- 安装：下载 zip → 核对 SHA-256 → 解压到 App 旁边的临时目录 → `codesign` 核对「Apple 签发 + Bundle ID + 发布者的团队 ID」→ 核对版本号确实更新（防降级）→ 和当前 App 对调 → 重启。任何一步失败都不动当前 App，打开发布页让用户手动下载。签名不变，辅助功能授权保留。
- 开发版（`-tags dev` 或 `go run`）不自动检查、不安装。
- **镜像**：有的网络连 GitHub 很慢（实测 `latest.json` 要十几秒、更新包十几 KB/s）。发版时给 `release.sh` 传 `MIRROR_BASE`，`latest.json` 里就多一个 `mirrors` 列表，App 先从镜像下、失败再从 GitHub 下；不管从哪下都照样核对 SHA-256 和签名，镜像出问题也装不进坏包。上传到镜像由 `publish.sh` 调用仓库外的 `MIRROR_SCRIPT <版本号>` 完成（自己负责上传和校验），它成功了才把 GitHub Release 转成正式版。超时：读 `latest.json` 1 分钟，每个镜像 5 分钟，GitHub 30 分钟。

发布一个新版本，在 main 分支、工作区干净时一条命令：

```bash
NOTES="更新说明" ./scripts/ship.sh 0.3.0     # SKIP_WINDOWS=1 只发 Mac 版
```

`ship.sh` 先检查所有前提（分支、tag、证书、`gh` 登录、Windows 签名工具），提示在 SimplySign 用手机令牌登录后就不用再管：
测试 → 改 Info.plist 版本号 → `release-windows.sh` → `release.sh`（公证要等几分钟）→ 提交、打 tag、推送 → `publish.sh`。
提交之前失败会把版本号改回去；推送之后失败（比如上传中断），修好后重跑 `./scripts/publish.sh 0.3.0`，它会沿用已有的 Release 补传附件。

也可以分步跑：`VERSION=… ./scripts/release.sh` → 打 tag 推送 → `./scripts/publish.sh …`（建预发布 Release、传附件、匿名下载校验，最后才转正式版，用户这时才收到）。
`publish.sh` 用 GitHub CLI（`brew install gh`，`gh auth login`）。

签名证书和公证凭据只在维护者的 Mac 上，不放进 GitHub Actions。CI（`.github/workflows/ci.yml`）只做检查：
每个 PR 和推到 main 的提交跑 gofmt、vet、测试，在 macOS 上编 Mac 版、交叉编译 Windows 版，在 Windows 上再跑一遍测试。

## 自己打包要改的地方

直接 `./build.sh` 构建的开发版、`go run .` 都不检查更新，不用改任何东西。要以自己的名义分发正式版时，改这几处，免得和官方版本混在一起：

| 内容 | 位置 |
|---|---|
| Bundle ID（辅助功能授权、钥匙串条目都按它记） | `build/darwin/Info.plist`、`build.sh`、`update_darwin.go` 的 `bundleID`、`config.go` 的 `keychainService` |
| 在线更新地址、只认的签名团队 ID | `update.go` 的 `releasesRepo`、`updateTeamID`；用户也可以在配置里用 `update_url` 改、`no_update_check` 关 |
| 发布仓库 | `scripts/release.sh` 的 `RELEASES_REPO`、`scripts/publish.sh` 的 `REPO` |
| Windows 版本信息里的发布者、签名证书 | `scripts/release-windows.sh`、`build/windows/installer.nsi` |

官方更新包只认维护者团队的 Developer ID 签名，别人打的包不会被官方版本当成更新安装，反过来也一样。
