<p align="center"><img src="assets/logo.svg" width="112" alt="语泡 LingoBubble"></p>

<h1 align="center">语泡 LingoBubble</h1>

<p align="center"><a href="README.md">English</a> · 简体中文</p>

[![CI](https://github.com/nobu121/lingobubble/actions/workflows/ci.yml/badge.svg)](https://github.com/nobu121/lingobubble/actions/workflows/ci.yml)

在你正在打字的输入框旁边浮一个小气泡，边写边把你写的句子译成目标语、指出语法和用词问题。按 Tab 采用，不想改就继续写，它不会擅自动你的字。

适合用外语写消息、邮件、文档，又想顺手学一点的人。支持中、英、日、韩、法、德、西互转（设一个母语和若干目标语）：

- **写母语**：气泡给出目标语译文，Tab 整句替换。
- **写目标语**：逐条指出错误（原文 → 建议 + 母语写的原因），点一条只改那一处。
- **混着写**：把夹在里面的母语词换成目标语。
- **划词翻译**、**立刻检查一段话**（⌃⌥R）。

实时气泡要靠系统的辅助功能接口读到输入框：TextEdit 等原生 App、Word、Chrome / Edge 里的输入框、多数 Electron App、飞书都可以。有些 App 完全不公开输入框，比如微信、终端，这时按 ⌃⌥W 打开语泡自己的输入面板，在里面写，检查方式一样，写完按 Enter 填回原来的输入框。

macOS 13+（Apple 芯片和 Intel）和 Windows 10+（64 位）。常驻内存约 20MB，不用 WebView。

<p align="center"><img src="docs/images/demo.gif" width="590" alt="英文里夹中文，语泡给出 in real time 的纠错，按 Tab 采用"></p>

## 下载安装

到 [Releases](https://github.com/nobu121/lingobubble/releases) 下载：

- **Mac**：下载 dmg，把语泡拖进「应用程序」。第一次运行按提示在「系统设置 → 隐私与安全性 → 辅助功能」里勾选语泡（读写输入框要用这个权限）。
- **Windows**：下载 `LingoBubble-Setup-x.y.z.exe` 安装（不需要管理员权限），或用免安装的 zip。

正式版会从 GitHub Releases 自动检查更新，可以在设置里关掉。

## 配置模型

语泡本身不带模型，用你自己的 API Key，接任何 OpenAI 兼容接口：阿里云百炼、DeepSeek、Kimi、智谱、火山方舟、腾讯混元等，也可以用本机的 Ollama。

点菜单栏（Windows 是托盘）图标 →「设置…」，选一个供应商、填 Key、点「测试连接」就行。详细说明在菜单「配置 → 配置说明」里，也可以直接看 [build/darwin/配置说明.html](build/darwin/配置说明.html)。

## 怎么用

默认**只在你启用过的 App 里工作**。切到要用的 App，按 `⌃⌥E`（Windows 是 `Ctrl+Alt+E`）启用，然后照常打字，停顿一下气泡就会出来。

| 操作 | 默认快捷键 |
|---|---|
| 采用整句 / 忽略 | `Tab` / `Esc`（只在气泡有结果时生效，平时照常给当前 App） |
| 只改某一处 | 点那条纠错 |
| 在当前 App 启用 / 停用 | `⌃⌥E` |
| 切换目标语 | `⌃⌥L` |
| 立刻检查（不等停顿，或检查选中的一段） | `⌃⌥R` |
| 语泡输入框（读不到输入框的 App，如微信） | `⌃⌥W` |
| 翻译选中的文字 | `⌃⌥T` |

快捷键都能在设置里改。

## 隐私

- 语泡通过系统的辅助功能接口（macOS AX / Windows UI Automation）读焦点输入框，**不监听键盘**。
- 只有你启用过的 App 里的句子会发给**你自己配置的**模型服务，不经过我们的服务器。密码框和系统安全输入状态下完全不读。
- API Key 存在本机配置文件（权限 600）或 macOS 钥匙串，日志里不打印。
- 语泡唯一主动访问的地址是检查更新时读的 `latest.json`，可以关掉。

## 从源码构建

需要 Go（版本见 `go.mod`）。Mac 版用 cgo，还要 Xcode 命令行工具。

```bash
go test ./...
./build.sh run          # Mac：打包成 bin/LingoBubble.app 并启动
./build-windows.sh      # 在 Mac 上交叉编译 Windows 版到 bin/windows/
```

代码结构、调试方法和发布流程见 [docs/development.md](docs/development.md)，设计取舍和各 App 的兼容情况见 [docs/design.md](docs/design.md)。

## 许可证

[MIT](LICENSE) © 厦门云磁数字科技有限公司
