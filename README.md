<div align="center">

<img src="web/favicon.png" width="72" height="72" alt="">

# Minecraft 服务端面板

在 Mac 上新建、运行和维护 Minecraft 服务端。

中文 | [English](README_en.md) | [更新公告](NOTICE.md)

[![最新版本](https://img.shields.io/github/v/release/git-yafaya/minecraft-server-panel)](https://github.com/git-yafaya/minecraft-server-panel/releases)
[![许可证](https://img.shields.io/badge/license-MIT-blue)](LICENSE)
![平台](https://img.shields.io/badge/platform-macOS-lightgrey)

</div>

![生存服概览：运行状态、在线玩家和最近十五分钟的性能趋势](docs/images/overview.png)

面板在开服的 Mac 上运行。用浏览器就能照看多台服务端，查日志、找卡顿原因，也能在玩家下线后安排备份。

## 主要功能

- 新建 Paper、Fabric、NeoForge 或原版服务端，按游戏版本匹配 Java。
- 一键开服、停服或重启。服务端崩溃后可自动重启，也可取消倒计时。
- 在控制台筛选日志、发送指令，在诊断页对照卡顿时的性能曲线和日志。
- 查看在线玩家，管理白名单、管理员（OP）和封禁名单。
- 备份或恢复存档，按计划备份、重启或执行指令。
- 管理模组和插件，检查兼容更新，复制联机地址给玩家。

## 运行条件

分发包面向 Apple Silicon Mac，最低系统版本为 macOS 13.0。新建服务端和下载 Java 需要联网。使用分发包无需安装 Go；从源码运行需要启用 CGO 的 Go 1.25 或更高版本，以及 Xcode 命令行工具。

## 快速开始

**下载运行。** 在 [GitHub Releases](https://github.com/git-yafaya/minecraft-server-panel/releases) 下载 `MC-Server-Panel-macOS-arm64.zip`，完整解压，双击「启动面板.command」。启动器会打开本机面板。

**从源码运行。** 在仓库根目录执行以下命令，启动器会构建面板并打开网页。

```sh
./启动面板.command
```

## 第一次开服

1. 点「新建服务端」，选择类型和版本，填写服名、位置、内存和端口，阅读并同意 Minecraft EULA 后创建。
2. 已有服务端可点「接入已有目录」。选择平时开服的根目录，核对启动入口和服名，点「确认接入」。
3. 在页头点「开服」。从侧栏进入「控制台」查看启动日志，或进入「备份」保存当前存档。

面板默认端口为 `8765`。启动器通过 `MC_PANEL_PORT` 更改面板端口，通过 `MC_PANEL_HOME` 指定面板数据目录。游戏端口在建服时单独设置。

各页面的操作、数据位置和适配范围见[使用手册](docs/使用手册.md)。也可直接查看[建服向导](docs/images/new-server.png)、[控制台](docs/images/console.png)和[备份记录](docs/images/backups.png)的截图。

## 许可证

本项目采用 [MIT 许可证](LICENSE)。
