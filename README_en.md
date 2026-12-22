<div align="center">

<img src="web/favicon.png" width="88" alt="Panel icon">

# Minecraft Server Panel

A local web panel for creating, running and managing Minecraft servers on a Mac.

[中文](README.md) | English | [Changelog (Chinese)](NOTICE.md)

[![Version](https://img.shields.io/github/v/release/git-yafaya/minecraft-server-panel?color=2F7A4F)](https://github.com/git-yafaya/minecraft-server-panel/releases)
[![License](https://img.shields.io/badge/license-MIT-2F7A4F)](LICENSE)
[![Platform](https://img.shields.io/badge/platform-macOS%20%7C%20Windows%20%7C%20Linux-1B1E1C)](#requirements)

<img src="docs/images/overview.png" width="860" alt="Overview page: a running server with performance metrics and online players">

</div>

Running your own server usually means finding the right server files, installing a matching Java version, writing a start script and watching a terminal. This panel moves all of that into the browser: create a server in a few clicks, then start it, back it up, read logs and track down lag in one panel.

The panel interface is in Simplified Chinese.

## Features

- **Create a server**: Choose Paper, Fabric, NeoForge, or Vanilla and select a game version. Accept the Minecraft EULA to create the server. The panel downloads the server files from official sources and uses a compatible local Java runtime when available.
- **Add an existing server**: Select the server's root folder and confirm the start file, type and version the panel detects. Switch between servers from the sidebar.
- **Start and supervise**: Start, stop and restart from the page header. Crashed servers restart automatically; after repeated crashes the panel keeps the server stopped and links to the crash report.
- **Console**: View live logs, filter by level or search for keywords. After sending a command, press the up and down arrow keys to recall recent commands on the page.
- **Diagnostics**: Track smoothness (TPS), time per tick and memory charts, review lag history, and read crash reports with likely causes and suggested fixes.
- **Players**: Check online players, join and leave history and disconnect reasons. Manage the whitelist, OPs and bans, including bans that expire.
- **Backups**: Back up the world while the server is running or stopped. Select a backup and confirm the restore. The panel backs up the current world before replacing it. You can limit how many automatic backups to keep.
- **Scheduled tasks**: Start, stop, restart, back up or run commands on a schedule. Every task except starting can wait until no players are online.
- **Mods and plugins**: Check Modrinth for compatible updates. Stop the server to upload, enable, disable, remove or update mods and plugins.
- **World**: Edit game rules, `server.properties` and startup memory, or start a new world with an optional seed.

<img src="docs/images/new-server.png" width="49%" alt="New server wizard"> <img src="docs/images/console.png" width="49%" alt="Console">

## Requirements

- A Mac with Apple Silicon running macOS 13.0 or later.
- The panel uses a compatible local Java runtime when available and can download one if needed. To create an older server that requires Java 8, install an ARM64 Java 8 runtime first.
- Windows 10 or later (64-bit) can use the Windows package. The Linux packages support x64 and ARM64 and require glibc 2.34 or later (for example Ubuntu 22.04 or Debian 12 and newer). Neither has been tested on real hardware, and neither supports creating servers.

## Quick start

1. Download `MC-Server-Panel-macOS-arm64.zip` from [Releases](https://github.com/git-yafaya/minecraft-server-panel/releases) and unzip it.
2. Double-click `启动面板.command` (Start Panel). The panel opens in your browser. If macOS says it cannot verify the developer on first launch, open System Settings → Privacy & Security, click Open Anyway, and confirm.
3. To create a server, click **新建服务端** (New Server). Complete the wizard, then click **开服** (Start) in the confirmation window.
4. To add an existing server, click **接入已有目录** (Add Existing Folder). Select the server's root folder, click **确认接入** (Confirm), then click **开服** (Start) in the page header.

Closing the browser does not stop the server. To quit the panel, double-click `退出面板.command` (Quit Panel).

On Windows, download `MC-Server-Panel-Windows-amd64.zip`, unzip it and double-click `start-panel.cmd`.

On Linux, download `MC-Server-Panel-Linux-amd64.zip` or `MC-Server-Panel-Linux-arm64.zip` for your processor, unzip it and run `./MC-Server-Panel/start-panel.sh` in a terminal. On a cloud server, reach the panel through SSH port forwarding.

For Windows and Linux details, see `使用说明.md` in the package.

### Run from source

Requires Go 1.25 or later and the Xcode Command Line Tools. The web interface is compiled into the binary, so Node.js is not needed. From the repository root:

```bash
CGO_ENABLED=1 go build -o .build/mc-panel ./backend
./.build/mc-panel -open
```

The panel runs at `http://127.0.0.1:8765` and only accepts connections from the same Mac.

## Configuration

| Item | Description |
| --- | --- |
| `-port` | Panel port when running from source. Default: `8765`. |
| `MC_PANEL_PORT` | Panel port when starting with a launcher such as `启动面板.command`. Default: `8765`. |
| `MC_PANEL_HOME` | Panel data folder. Defaults: `~/Library/Application Support/MC Server Panel` on macOS, `%LOCALAPPDATA%\MC Server Panel` on Windows and `~/.config/mc-panel` on Linux. |

Each server's `.mc-panel/` folder holds its profile and, by default, its world backups. The panel data folder stores scheduled tasks, history and per-server Java selections.

## More

- [User manual](docs/manual_en.md): every page in detail.
- [Server compatibility](docs/服务端适配.md) (Chinese): supported features and data sources per platform.

## License

[MIT](LICENSE)
