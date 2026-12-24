<div align="center">

<img src="web/favicon.png" width="88" alt="面板图标">

# Minecraft 服务端面板

在 Mac 上新建、运行和管理 Minecraft 服务端的本地网页面板。

中文 | [English](README_en.md) | [更新公告](NOTICE.md)

[![版本](https://img.shields.io/github/v/release/git-yafaya/minecraft-server-panel?color=2F7A4F)](https://github.com/git-yafaya/minecraft-server-panel/releases)
[![许可证](https://img.shields.io/badge/license-MIT-2F7A4F)](LICENSE)
[![平台](https://img.shields.io/badge/platform-macOS%20%7C%20Windows%20%7C%20Linux-1B1E1C)](#运行环境)

<img src="docs/images/overview.png" width="860" alt="概览页：运行中的服务端、性能指标和在线玩家">

</div>

自己开服通常要找服务端文件、装对版本的 Java、写启动脚本，再守着终端看日志。这个面板把这些步骤放进浏览器：点几下就能建好一台服务端，开服、备份、看日志和排查卡顿都在同一个面板完成。

## 功能

- **新建服务端**：选择 Paper、Fabric、NeoForge 或原版及所需的游戏版本，同意 Minecraft EULA 后创建。面板从官方来源下载服务端，并优先使用本机兼容的 Java。
- **接入已有服务端**：选择服务端根目录，核对面板识别的启动入口、类型和版本。接入后可在侧栏切换服务端。
- **开服与守护**：在页头开服、停服和重启。服务端崩溃后自动重新开服，连续崩溃时保持停服并给出报告。
- **控制台**：实时查看日志，按级别筛选或搜索关键词。发送指令后，可用上下方向键调出本页最近发送的指令。
- **诊断**：查看流畅度（TPS）、每刻耗时和内存曲线，回看卡顿记录。崩溃报告会列出可能原因和处理建议。
- **玩家**：查看在线玩家、进出记录和掉线原因，管理白名单、OP 和封禁，封禁可设到期时间。
- **备份**：运行中或停服时均可备份存档。选择备份并确认恢复后，面板会先备份当前存档。自动备份可设定保留份数。
- **定时任务**：按时间开服、停服、重启、备份或执行指令。除开服外，其余任务可等到空服再执行。
- **模组与插件**：通过 Modrinth 检查兼容更新。停服后可上传、启用、禁用、移除或更新模组和插件。
- **世界**：编辑游戏规则、`server.properties` 和启动内存，也可开启新档并指定种子。

<img src="docs/images/new-server.png" width="49%" alt="新建服务端向导"> <img src="docs/images/console.png" width="49%" alt="控制台">

## 运行环境

- 搭载 Apple Silicon、运行 macOS 13.0 或更高版本的 Mac。
- 面板优先使用本机兼容的 Java，缺少时可下载。创建需要 Java 8 的旧版服务端前，请先安装 ARM64 Java 8。
- Windows 10 或更高版本（64 位）可使用 Windows 版。Linux 版支持 x64 和 ARM64，需要 glibc 2.34 或更高版本（如 Ubuntu 22.04、Debian 12 及以上）。这两个版本未经实机验证，不支持新建服务端。

## 快速开始

1. 在 [Releases](https://github.com/git-yafaya/minecraft-server-panel/releases) 下载 `MC-Server-Panel-macOS-arm64.zip` 并解压。
2. 双击「启动面板.command」，浏览器会打开面板。首次打开时，若 macOS 提示无法验证开发者，请在「系统设置 → 隐私与安全性」中点「仍要打开」，再按提示确认。
3. 新建：点「新建服务端」，按向导完成后，在弹窗中点「开服」。
4. 接入：点「接入已有目录」，选择服务端根目录并点「确认接入」，再在页头点「开服」。

关闭浏览器不会停止服务端。要退出面板，双击「退出面板.command」。

Windows：下载 `MC-Server-Panel-Windows-amd64.zip`，解压后双击「start-panel.cmd」。

Linux：按处理器下载 `MC-Server-Panel-Linux-amd64.zip` 或 `MC-Server-Panel-Linux-arm64.zip`，解压后在终端运行 `./MC-Server-Panel/start-panel.sh`。在云服务器上使用时，通过 SSH 端口转发访问面板。

Windows 和 Linux 的详细用法见包内的「使用说明.md」。

### 从源码运行

需要 Go 1.25 或更高版本，以及 Xcode 命令行工具。网页随程序一起编译，无需 Node.js。在仓库根目录执行：

```bash
CGO_ENABLED=1 go build -o .build/mc-panel ./backend
./.build/mc-panel -open
```

面板地址为 `http://127.0.0.1:8765`，只接受本机访问。

## 配置

| 项目 | 说明 |
| --- | --- |
| `-port` | 从源码运行时的面板端口，默认 `8765`。 |
| `MC_PANEL_PORT` | 用启动器（如「启动面板.command」）启动时的面板端口，默认 `8765`。 |
| `MC_PANEL_HOME` | 面板数据目录。macOS 默认 `~/Library/Application Support/MC Server Panel`，Windows 默认 `%LOCALAPPDATA%\MC Server Panel`，Linux 默认 `~/.config/mc-panel`。 |

服务端目录下的 `.mc-panel/` 保存接入资料，默认也存放该服务端的备份。定时任务、历史记录和 Java 选择保存在面板数据目录。

## 更多说明

- [使用手册](docs/使用手册.md)：各页面的完整说明。
- [服务端适配](docs/服务端适配.md)：各平台支持的功能和数据来源。

## 许可证

[MIT](LICENSE)
