<p align="center"><img src="assets/logo.svg" width="112" alt="LingoBubble"></p>

<h1 align="center">LingoBubble 语泡</h1>

<p align="center">English · <a href="README.zh-CN.md">简体中文</a></p>

[![CI](https://github.com/nobu121/lingobubble/actions/workflows/ci.yml/badge.svg)](https://github.com/nobu121/lingobubble/actions/workflows/ci.yml)

A small bubble that floats next to the text field you're typing in. As you write, it translates your sentence into the language you're learning and points out grammar and word-choice mistakes. Press Tab to accept a suggestion, or just keep typing. It never changes your text on its own.

It's for people who write messages, emails and documents in a foreign language and want to pick up a little along the way. You set one native language and one or more target languages; Chinese, English, Japanese, Korean, French, German and Spanish are supported in any direction.

- **Write in your native language**: the bubble shows the translation. Tab replaces the whole sentence.
- **Write in the target language**: each mistake is listed (original → suggestion, with a short reason in your native language). Click one to fix just that spot.
- **Mix both**: native-language words in the middle of a sentence are swapped for target-language ones.
- **Also**: translate selected text, and check a paragraph on demand (⌃⌥R).

The live bubble works in apps whose text fields the system accessibility APIs can read: native apps such as TextEdit, Word, text fields in Chrome / Edge, many Electron apps, Feishu (Lark). Some apps don't expose their text field at all, for example WeChat and terminals. There, press ⌃⌥W to write in LingoBubble's own input panel with the same live checking, then press Enter to paste the result back.

Runs on macOS 13+ (Apple silicon and Intel) and Windows 10+ (64-bit). About 20 MB of memory, no WebView.

> **Note:** the app's interface (menus, settings, setup guide) is currently in Chinese only. Translations and corrections work in all seven languages.

<p align="center"><img src="docs/images/demo.gif" width="590" alt="Mixing Chinese into an English sentence: LingoBubble suggests &quot;in real time&quot; and Tab accepts it"></p>

## Install

Download from [Releases](https://github.com/nobu121/lingobubble/releases):

- **macOS**: open the dmg and drag LingoBubble into Applications. On first launch, allow it under System Settings → Privacy & Security → Accessibility (needed to read and write text fields).
- **Windows**: run `LingoBubble-Setup-x.y.z.exe` (no admin rights needed), or use the portable zip.

Release builds check GitHub Releases for updates. You can turn this off in Settings.

## Set up a model

LingoBubble doesn't ship with a model. Bring your own API key for any OpenAI-compatible endpoint: DeepSeek, Alibaba Cloud Model Studio (Qwen), Kimi, Zhipu GLM, Volcengine Ark, Tencent Hunyuan and others, or a local model through Ollama.

Click the menu bar icon (the tray icon on Windows) → 设置… (Settings), pick a provider, paste your key and click 测试连接 (Test connection). A detailed guide is in the menu under 配置 → 配置说明, or see [build/darwin/配置说明.html](build/darwin/配置说明.html) (in Chinese).

## Usage

By default LingoBubble **only works in apps you've turned it on for**. Switch to an app, press `⌃⌥E` (`Ctrl+Alt+E` on Windows) to enable it there, and type as usual. The bubble appears when you pause.

| Action | Default shortcut |
|---|---|
| Accept the whole sentence / dismiss | `Tab` / `Esc` (only while the bubble has a result; otherwise the keys go to the app as usual) |
| Fix just one mistake | Click that correction |
| Enable / disable in the current app | `⌃⌥E` |
| Switch target language | `⌃⌥L` |
| Check now (without waiting, or check the selected text) | `⌃⌥R` |
| LingoBubble input box (for apps like WeChat whose text field can't be read) | `⌃⌥W` |
| Translate selected text | `⌃⌥T` |

`⌃⌥` is Control + Option on macOS. All shortcuts can be changed in Settings.

## Privacy

- LingoBubble reads the focused text field through the system accessibility APIs (macOS AX, Windows UI Automation). It **does not log keystrokes**.
- Only sentences from apps you've enabled are sent, and only to **the model service you configured**. Nothing goes through our servers. Password fields and secure input mode are never read.
- API keys stay on your machine, in the config file (permissions 600) or the macOS Keychain, and are never written to logs.
- The only address LingoBubble contacts on its own is `latest.json` for update checks, which you can turn off.

## Build from source

You need Go (version in `go.mod`). The macOS build uses cgo, so you also need the Xcode Command Line Tools.

```bash
go test ./...
./build.sh run          # macOS: build bin/LingoBubble.app and launch it
./build-windows.sh      # cross-compile the Windows build to bin/windows/ (from a Mac)
```

The developer docs are in Chinese: [docs/development.md](docs/development.md) covers code layout, debugging and the release process; [docs/design.md](docs/design.md) covers design decisions and app compatibility.

## License

[MIT](LICENSE) © 厦门云磁数字科技有限公司 (Xiamen Yunci Digital Technology Co., Ltd.)
