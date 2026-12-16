# CPA Dock

给 CLIProxyAPI 配一个本地控制台。用同一套页面管理 Windows、macOS 和 Android 上独立运行的内核，保留官方管理面板的账号登录和 SIWC 流程。

**[下载 v0.1.0](https://github.com/liqiming-whu/CPA-Dock/releases/tag/v0.1.0)**　·　[全部版本](https://github.com/liqiming-whu/CPA-Dock/releases)　·　[验证范围](docs/VERIFICATION.md)　·　[源码构建](docs/BUILD.md)

首版随包提供 **CLIProxyAPI 8.1.28** 和 **管理面板 1.29.8**。解压或安装后首次启动无需再下载内核。调用上游模型和登录账号仍然需要网络。CPA Dock 是社区制作的独立启动器，与上游项目没有隶属关系。

![桌面控制台](docs/desktop.png)

## 选包

| 设备 | 下载 | 怎么打开 |
| --- | --- | --- |
| Windows，Intel 或 AMD | [Windows x64](https://github.com/liqiming-whu/CPA-Dock/releases/download/v0.1.0/CPA-Dock-Windows-amd64.exe) | 双击，等默认浏览器打开控制页 |
| Windows on Arm | [Windows ARM64](https://github.com/liqiming-whu/CPA-Dock/releases/download/v0.1.0/CPA-Dock-Windows-arm64.exe) | 双击运行 |
| Mac，M 系列芯片 | [Apple 芯片](https://github.com/liqiming-whu/CPA-Dock/releases/download/v0.1.0/CPA-Dock-macOS-arm64.zip) | 解压后打开 CPA Dock.app |
| Mac，Intel 芯片 | [Intel 芯片](https://github.com/liqiming-whu/CPA-Dock/releases/download/v0.1.0/CPA-Dock-macOS-amd64.zip) | 解压后打开 CPA Dock.app |
| Android 8.0 及以上，ARM64 | [Android APK](https://github.com/liqiming-whu/CPA-Dock/releases/download/v0.1.0/CPA-Dock-Android-arm64.apk) | 在自己的手机上侧载，打开应用 |

下载后可用 [SHA256SUMS.txt](https://github.com/liqiming-whu/CPA-Dock/releases/download/v0.1.0/SHA256SUMS.txt) 核对文件。Windows x64 已做运行和更新测试。其余平台的验证内容与尚待实机确认的部分见[验证记录](docs/VERIFICATION.md)。

桌面使用独立原生程序配合浏览器，无需另装 Go、Node、Python 或 Docker。未做 Windows 代码签名或苹果开发者签名、公证。系统可能提示未识别的开发者。

Android 正式包使用独立的固定发布证书，包名为 `top.venuslee.cpadock`，首版 0.1.0 的 versionCode 为 2。已装旧调试版（versionCode 1）的设备需先备份应用数据，再卸载旧版并安装正式版。两者证书不同，不能直接覆盖。今后正式更新保留包名和证书，递增 versionCode。公开指纹在 [android-certificate.sha256](packaging/android-certificate.sha256)。

## 第一次使用

1. 打开程序，等控制台显示「运行中」。代理第一次使用 `18317` 端口，遇到占用会往后找。复制界面显示的 API 地址，勿把浏览器地址栏里的控制台地址当作 API 地址。
2. 在「本机访问」复制初始管理密码，点击「打开管理面板」登录。若自行更改过密码，使用新密码。
3. 在官方面板选择 OAuth 登录或配置自己的上游服务。首次启动没有预置账号。应用不会导入原 CPA、EasyCLIProxyAPI 或 Codex 的登录信息。
4. 如需 SIWC，先添加符合条件的本地文件型 Codex OAuth 账号。点击控制台「绑定 SIWC」，在官方面板的「OAuth 登录 → 其他登录方式」选择「绑定 SIWC」。若首次登录跳转到首页，登录后再点一次「绑定 SIWC」。
5. 为客户端填写复制的 API 地址和 API 密钥。API 地址形如 `http://127.0.0.1:18317/v1`。复制 API 密钥时取配置中第一项。初始管理密码仅用来管理本实例。

SIWC 的可用账号和请求路由由上游内核决定。原生 Codex 客户端请求由当前内核走普通 Codex 凭证。相关说明见 [上游绑定文档](https://github.com/router-for-me/CLIProxyAPI/blob/v8.1.28/docs/management-api-v8.md) 和 [请求选择逻辑](https://github.com/router-for-me/CLIProxyAPI/blob/v8.1.28/sdk/cliproxy/auth/types.go#L1116-L1126)。

## 从页面更新内核

点「检查更新」。发现稳定版后，「更新内核」和「更新面板」分别可用。确认后下载、核对官方 SHA-256、检查平台并试启动。下载期间原服务继续运行，切换版本会中断请求，请先等已有任务结束。

- 启动器优先查 GitHub Releases API，限流时尝试从官方发布页读取同一资产的摘要。无可靠摘要时保留现有版本。离线可继续使用已安装版本。
- 新版本须通过 `/healthz` 检查，启用面板时还会校验实际返回的页面内容。通过后才提交新版本记录。失败时尝试恢复配置和旧版本，试运行意外中断时下次启动检查试运行记录。
- 「回退上个版本」切换到上一次成功的内核与面板组合。分别更新两项时只记录最后一次切换。手动回退沿用现有配置，不能逆转上游已经完成的账号或数据迁移。重要更新前请自行妥善备份。
- 「恢复内置版本」从程序包重新校验并安装随附的两个组件。仅切换版本，不清空账号。原本停止的实例会短暂试运行，结束后恢复停止状态。
- 启动器本身和安卓运行环境的升级需要换新应用包。

## 端口与退出

控制台与代理均仅监听本机。要换端口，先点「停止内核」，修改端口并保存，再启动。使用控制台改端口，避免在官方页直接切换监听地址、TLS 或端口。若已用其他应用占用同一端口，CPA Dock 不会关闭对方的进程。

桌面关闭浏览器标签页后代理继续运行。Windows 再次双击可重新打开控制台。Mac 已运行时可以使用压缩包内的 `Open Console.command` 再次打开。要结束服务，点右上角「退出」。

Android 控制页在应用内，官方面板在系统浏览器中打开。允许通知后，通知栏可随时回到控制台或退出。安卓系统的后台管理可能影响长时间运行。某些厂商 ROM 限制 PRoot 或进程跟踪。当前版本不提供局域网访问和任意插件文件导入，不会注入第三方脚本。

## 数据与隐私

| 平台 | 默认目录 |
| --- | --- |
| Windows | `%LOCALAPPDATA%\CPA-Dock\instance` |
| macOS | `~/Library/Application Support/CPA-Dock/instance` |
| Android | 应用私有存储的 `files/cpadock/instance` |

这里保存配置、OAuth 文件、内核和管理面板。数据独立于安装包。控制页的「数据目录」可查看路径。`initial.key` 保存初始管理密码明文，`config.yaml` 包含客户端 API 密钥，`oauth` 目录可能含账号令牌。请把整个数据目录当作私密资料，包括临时的 `trial.json` 和 `session.url`。不要提交到仓库。请勿分享启动链接。

## 开发

查看 [构建和测试](docs/BUILD.md)、[验证范围](docs/VERIFICATION.md) 和 [组件来源](THIRD_PARTY.md)。开发时参考了 [Android fork](https://github.com/liqiming-whu/CLIProxyAPI-Android) 的运行结构和 Antigravity-Chinese-Localization 的本地控制台交互。自行构建 Android 请使用 `python scripts/build.py android --debug`，正式发布私钥不随仓库分发。
