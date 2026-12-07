<div align="center">

<img src="web/favicon.png" width="72" height="72" alt="">

# Minecraft Server Panel

Create, run and maintain Minecraft servers on your Mac.

[中文](README.md) | English | [Changelog](NOTICE.md)

[![Latest release](https://img.shields.io/github/v/release/git-yafaya/minecraft-server-panel)](https://github.com/git-yafaya/minecraft-server-panel/releases)
[![License](https://img.shields.io/badge/license-MIT-blue)](LICENSE)
![Platform](https://img.shields.io/badge/platform-macOS-lightgrey)

</div>

![A running survival server with its players and 15-minute performance trends](docs/images/overview.png)

The panel runs on the Mac that hosts your games. Use a browser to manage multiple servers, inspect logs during a lag spike or schedule a backup for when everyone has logged off. The interface is in Chinese.

## Features

- Create a Paper, Fabric, NeoForge or vanilla server and match Java to the game version.
- Start, stop or restart a server. After a crash, let the panel restart it or cancel the countdown.
- Filter logs and send commands in the console. Compare lag warnings with performance samples and logs.
- See who is online and manage the allowlist, operators (OPs) and bans.
- Back up and restore worlds. Schedule backups, restarts or commands.
- Manage mods and plugins, check for compatible updates and copy a join address for players.

## Requirements

The release binary targets macOS 13.0 or later on Apple Silicon. Creating a server or downloading Java requires an internet connection. The ZIP includes the panel binary. Building from source requires Go 1.25 or later with CGO enabled and the Xcode Command Line Tools.

## Quick start

**Download.** Get `MC-Server-Panel-macOS-arm64.zip` from [GitHub Releases](https://github.com/git-yafaya/minecraft-server-panel/releases), extract the entire archive and double-click **启动面板.command**. The launcher opens the local panel in your browser.

**Build from source.** Run the following command from the repository root. The launcher builds the panel and opens it in your browser.

```sh
./启动面板.command
```

## Start your first server

1. Click **新建服务端** (Create server). Choose the type and version, enter the name, location, memory and port, then read and accept the Minecraft EULA to create the server.
2. For an existing server, choose **接入已有目录** (Add existing directory). Select the folder you normally start the server from, check its launch entry and name, then click **确认接入** (Confirm).
3. Click **开服** (Start) in the header. Open **控制台** (Console) in the sidebar to follow startup, or **备份** (Backups) to save the current world.

The panel listens on port `8765` by default. Set `MC_PANEL_PORT` for the launcher to use another panel port, or `MC_PANEL_HOME` to change the panel data directory. Choose the game port separately during server creation.

See the [user manual](docs/manual_en.md) for page-by-page instructions, storage locations and server compatibility. Screenshots show the [server wizard](docs/images/new-server.png), [console](docs/images/console.png) and [backup records](docs/images/backups.png).

## License

Released under the [MIT License](LICENSE).
