# Android 运行组件

运行组件取自 [Elas0415/CLIProxyAPI-Android v2.4](https://github.com/Elas0415/CLIProxyAPI-Android/releases/tag/v2.4)，原始包的 SHA-256 是 `7ecf4f5b3593f8f9a8e4a2390bba9744663a0cec92b1032712ace83370dc6e01`。提取清单、文件位置与重新打包步骤见 `scripts/build.py` 的 `android_runtime`。CPA Dock 单独构建启动器、界面、Java 服务和配置文件。

## 组件来源

- [Termux PRoot 5.1.107.92](https://github.com/termux/proot/tree/v5.1.107.92) 及配套加载器。PRoot 版权和 GPL 条款见 `licenses/proot.txt` 及 `licenses/GPL-2.0.txt`。
- [Termux 构建配方](https://github.com/termux/termux-packages/tree/08b49b3ce0) 对应的 [talloc 2.4.3](https://www.samba.org/ftp/talloc/talloc-2.4.3.tar.gz) 和 [libandroid-shmem 0.7](https://github.com/termux/libandroid-shmem/tree/v0.7)。许可文本随包提供。预编译库没有标注完整构建修订号，两项版本按 PRoot 版本对应的配方匹配，尚未验证可逐字节重建。
- [Ubuntu glibc 2.35-0ubuntu3.8](https://snapshot.ubuntu.com/ubuntu/20240601T000000Z/pool/main/g/glibc/glibc_2.35-0ubuntu3.8.dsc) 的动态链接器、libc 及配套库。源码附上上游归档、签名和 Ubuntu 补丁。许可见 `licenses/glibc-copyright.txt` 和 `licenses/LGPL-2.1.txt`。
- [GCC 运行库](https://gcc.gnu.org/git/?p=gcc.git;a=tree;f=libgcc) 及 [CA 证书](https://www.mozilla.org/en-US/about/governance/policies/security-group/certs/)。运行库例外及相关许可文本见 `licenses`。

## 获取源文件

从 [v0.1.0 发布页](https://github.com/liqiming-whu/CPA-Dock/releases/tag/v0.1.0) 下载 CPA-Dock-Android-runtime-sources.zip。里面有 PRoot、talloc、libandroid-shmem、glibc 的源文件及 Termux 构建配方。核对发行页的 SHA256SUMS.txt。自行构建方式见 docs/BUILD.md。

可在自行构建的 Gradle APK 中替换相应的 ARM64 原生程序及动态库，通过调试签名在自有设备上测试。
