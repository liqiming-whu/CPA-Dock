# 构建 CPA Dock

## 快速构建

在仓库根目录运行。桌面需要 Go 1.24 或更高版本、Python 3.10 或更高版本。Android 另需 JDK 17 或 21，Android SDK Platform 35 和 Build Tools 35.0.0。设置好 ANDROID_HOME。仓库中的 Gradle Wrapper 使用 8.11.1，Android Gradle Plugin 为 8.7.3。

~~~powershell
go mod download
go mod verify
go test ./...
go vet ./...
python scripts/build.py all --debug
~~~

按需单独构建一个平台。架构参数还可以用 arm64 或 amd64。Go 在 ARM64 上的命名是 arm64，CLIProxyAPI 发行包用 aarch64。

~~~powershell
python scripts/build.py windows --arch amd64
python scripts/build.py macos --arch arm64
python scripts/build.py android --debug --offline
~~~

`--offline` 只对 Gradle 生效，需提前备好相应缓存。内核、面板和 Android 依赖的 URL 与校验值在 `packaging/release-lock.json`。脚本验证 `build/cache` 中的缓存，缺失时才下载。Windows 打包会在 `build/tools` 下准备固定版本的 rsrc。Android 用的是 Java 标准组件，启动器以 Android ARM64 可执行文件随 APK 交付。

平台构建会重写 `build/payload`。同一份工程一次运行一个打包任务，以免给 Mac 包装入 Windows 内核。普通 `go build` 不包含官方发布包，用户应使用上面的打包脚本。Mac 归档保留可执行位。

## Android 正式签名

本项目的 `scripts/build.py android` 和 `all` 默认为正式构建。在固定的 Windows 发布账户下，脚本读取 `%LOCALAPPDATA%\CPA-Dock\signing` 中的加密密钥库、本机 DPAPI 文件和指纹，签名前独立核对项目里的 `packaging/android-certificate.sha256`。Gradle 只生成未签名的 Release，随后脚本执行 zipalign、apksigner 签名与验证。请使用 dist 中的正式成品。

~~~powershell
python -B -X utf8 scripts/sign_android.py --check
python -B -X utf8 scripts/build.py android
python -B -X utf8 scripts/sign_android.py --verify dist/CPA-Dock-Android-arm64.apk
~~~

固定签名 APK 的包名为 `top.venuslee.cpadock`，0.2.0 使用 versionCode 3。后续升级应递增 versionCode，并同步更新 Gradle 和打包脚本中的默认版本。切换电脑时，在可信目录按私有备份中的说明恢复原证书与私钥。脚本不会生成替代密钥。

无发布密钥的开发者可执行 `python scripts/build.py android --debug`。输出文件名带 -debug，包名额外带 .debug，不会占用发布版的包名。请勿将密钥、口令、恢复材料或签名目录打入源码包。

## 代码入口

- `main.go` 服务入口、单实例、回环限制和控制页会话。浏览器启动链接中的临时会话随后从地址栏移除。连接服务的能力限于当前用户，试用时也请把会话目录当作私密目录。
- `process.go` 和 `host_*.go` 启停内核、监听检查、进程组和 Windows 作业对象。控制台只管理自己创建的实例。
- `config.go` 初始化 v8 配置与随机密钥。`service.go` 负责串行任务、版本切换以及试运行中断后恢复。
- `updates.go` 访问官方发布信息。`files.go` 验证摘要并按架构提取单个内核，按内容摘要分开储存。`bundle.go` 仅在带 shipped 标签的打包构建中生效。
- `web` 目录是三端共享控制页，使用浏览器自带功能。`android/app` 的原生前台服务负责准备 ARM64 运行环境，使用 WebView 显示本地控制台。授权相关内容通过系统浏览器进入官方管理页。
- `scripts/icons.mjs` 仅在修改灯塔图标后需要，使用 Chromium 渲染图标，写出 ICO 与 ICNS。成品图标已附。

## 复验

版本管理页可在浏览器里独立测试，测试实例均位于 `build` 下，使用随机密钥和独立端口。不要在测试实例登录真实账号。使用 Node.js 22 或更高版本，带 UI 的测试需 Node 可解析 playwright 并能找到 Chrome，必要时设置 NODE_PATH 和 CHROME_PATH。测试不会发起外部 OAuth 登录。

~~~powershell
python tests/check_packages.py
node scripts/smoke.mjs dist/CPA-Dock-Windows-amd64.exe --ui --check
python tests/older_package.py
node tests/upgrade_ui.mjs build/dock-old.exe
~~~

`older_package.py` 构建只用于测试的 Windows x64 旧版，内核 8.1.27，面板 1.29.7。升级测试会通过公网查询测试当时的最新稳定版本。测试需要网络连接，无法访问 GitHub 时可先单独运行 `go test ./...` 和未带 `--check` 的 smoke。

### 插件与安卓后台

使用正式包测试过渡时，把 v0.1.0 的 Windows x64 原版放在 dist 之外。测试脚本先检查原包摘要，然后在临时目录里运行两版。安卓测试依赖 JUnit 和 Robolectric，首次需要网络拉取依赖及系统镜像。正式 APK 不包含测试依赖。

~~~powershell
python tests/upgrade_dock.py "build/previous/CPA-Dock-Windows-amd64.exe"
android\gradlew.bat -p android :app:testDebugUnitTest :app:lintRelease
~~~

`tests/plugin_probe.c` 是不收集任何数据的测试插件。以下示例使用 Android NDK 自带的 LLVM 为两个平台编译测试用库，只放在 build 目录。额外的 `--store` 选项会通过测试实例联网读取插件商店。

~~~powershell
$llvm = Join-Path $env:ANDROID_HOME 'ndk\27.2.12479018\toolchains\llvm\prebuilt\windows-x86_64\bin'
& "$llvm\clang.exe" --target=x86_64-windows-msvc -ffreestanding -c tests/plugin_probe.c -o build/probe.obj
& "$llvm\ld.lld.exe" -flavor link /dll /noentry /nodefaultlib /machine:X64 /out:build/dock-probe.dll build/probe.obj
& "$llvm\clang.exe" --target=aarch64-unknown-linux-gnu -ffreestanding -fPIC -fno-stack-protector -c tests/plugin_probe.c -o build/probe.o
& "$llvm\ld.lld.exe" -shared -o build/dock-probe.so build/probe.o
node scripts/smoke.mjs dist/CPA-Dock-Windows-amd64.exe --ui --check --probe --store
~~~

在 Linux x86_64 上安装 qemu-user 后，执行 `python3 tests/arm_core.py` 测试正式 APK 中的 glibc 和对应 ARM64 内核。若同时安装 PRoot，可再执行下列测试。内核会派生 ARM64 进程做插件预检，PRoot 会将它也交给 QEMU。这里的 PRoot 是测试主机的程序，安卓系统和设备上的 PRoot 仍需实测。

~~~sh
PROOT="$(command -v proot)" QEMU_AARCH64="$(command -v qemu-aarch64)" python3 tests/arm_core.py --probe
~~~

## 桌面命令行

`--data <目录>` 指定全新的独立配置目录，`--port <端口>` 仅在首次生成配置时使用。`--no-open` 不启动浏览器，主要供测试使用。`--version` 输出启动器版本和架构。不要将 data 指向其他 CPA 的现有数据目录。
