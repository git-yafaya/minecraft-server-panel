# Minecraft Server Panel user manual

[Back to README](../README_en.md) · [中文手册](使用手册.md)

## Create, connect and switch servers

On first launch, click **新建服务端** (Create server). Choose a Paper, Fabric, NeoForge or vanilla release, then enter the name, parent folder, memory and game port. The first suggested location is the Minecraft 服务端 folder in your home directory. The panel creates it when needed and remembers the last parent folder you chose. The new directory takes the server name. Read and accept the Minecraft EULA, create the server and click **开服** (Start).

![First step of the wizard, with four server types to choose from](images/new-server.png)

Under **设置 → 启动与运行 → Java** (Settings → Startup → Java), check the runtime version and source. Keep automatic selection or pick a detected runtime. A missing Temurin JRE can be downloaded and shared between servers. Releases that need Java 8 require a compatible local Java 8 runtime. Fabric creation downloads Loader, libraries and any required mappings from Fabric's official Maven repository and verifies each file with SHA-256. [Game versions, Java requirements and compatibility matrix (Chinese)](服务端适配.md)

For an existing server, choose **接入已有目录** (Add existing directory). Select its normal working directory, check the launch entry, name and modpack details, then click **确认接入** (Confirm). Enter a relative path for a startup script in a subdirectory. The panel suggests a name from the server announcement or name, reads supported modpack manifests and identifies the platform from launch files, arguments, configuration and startup logs. The browser tab and switcher use the confirmed name.

Start, stop or restart a server from the header. If the game already runs in another console, save and stop it there before starting it from the panel. If a stop takes more than thirty seconds, **强制结束** (Force stop) appears in the header. It loses progress since the last save and can damage chunks being written, so use it only when the server is stuck. Use the switcher at the top of the sidebar to return to a recent server or add another. The previous game and its active tasks keep running. Reopening the panel restores the last confirmed server for that panel port. Closing the browser leaves the panel running. Double-click **退出面板.command** in the release folder to quit it.

Java, Bedrock and custom foreground programs that run on the host can expose process status, logs, a console and resident memory. A custom proxy can specify its type (`edition`), executable and arguments (`command` array), and shutdown command (`stopCommand`) in the server's `.mc-panel/launch.json`. Open **设置 → 基本信息 → 这台服务端支持哪些功能** (Settings → Basic information → Supported features) to check which features are available. Use the server's own backup tools for Bedrock worlds.

## Overview and console

Overview shows status, the current world, players, join addresses and recent logs. The cards refresh about every five seconds and plot up to fifteen minutes of the current run. **内存占用** (Memory) is the game's resident memory, including heap and native memory. **流畅度** (Smoothness) is the number of ticks per second (TPS), 20 at best. It and **每刻耗时** (Time per tick) use fresh KubeJS readings first, then try spark, platform commands and the vanilla tick query as available. Hover for the source or estimate. A dash marks a missing value.

![Server log and command input in the console](images/console.png)

The console refreshes about every 1.5 seconds and keeps the latest 400 lines. Scroll up to pause, or click **回到最新** (Back to latest) to follow again. Filter by level or keyword and hover to see the original line. The **⋯** menu above the log exports the matching raw lines as a UTF-8 log. **显示面板自己的查询** (Show the panel's own queries) in the same menu includes the panel's metric-query replies in the display and export. Replies to commands you send yourself are always visible.

Enter one command and press Return or click **发送** (Send). Read the reply in the log. The up and down arrows recall commands from this page. Open **指令面板** (Command panel) beside the input: **一键查询** (Quick queries) sends immediately, while **填入模板** (Fill in a template) prepares an editable command for time, weather, game rules, saves, announcements or players. Click the star beside the input to save the current command, then select it under **收藏** (Favorites) to fill the input again. Favorites and the query-reply preference are local to the browser. Command drafts and unsaved world settings survive sidebar navigation.

## Performance, lag and crashes

- **诊断 → 性能** (Diagnostics → Performance) records smoothness (TPS), time per tick and memory every fifteen seconds for 24 hours. Select fifteen minutes, one hour or one day. Move the pointer over the chart or use the left and right arrow keys to inspect a sample. Reference lines mark 20, 18 and 15 TPS and 50 ms. Missing samples leave gaps.
- **卡顿** (Lag) on the same page lists the latest lag warnings in the selected window. Select one for readings two minutes before and after the warning. The log initially shows five lines on each side and can be expanded. The panel searches current and dated compressed logs. Each warning has a direct link for its 24-hour retention period.
- On servers with profiling support, click **分析 10 秒** (Analyze 10 seconds) in **什么在占用服务端** (What is using the server). The result separates work from waiting and shows mean work time, the longest tick cycle and the most expensive sections. Summaries are retained for 24 hours. A warning detail shows captures that overlapped its delay. The game writes the original ZIP to `debug/profiling/`.
- **诊断 → 崩溃** (Crash reports) lists the latest fifty game, JVM and managed-process exit reports. Open one for likely causes, advice, related mods and supporting evidence. The folder button selects the report in Finder. The initial stack shows twelve frames. Expand the raw text to search, copy or download it. Reports over 5 MiB display and export the first and last 1 MiB.
- **崩溃后自动重启** (Restart after a crash) is on by default. Change it for each server under **设置 → 启动与运行** (Settings → Startup). After an abnormal exit, cancel the ten-second countdown in the header or let the panel restart the server. If it crashes again after three automatic starts within a rolling ten-minute window, it stays offline. Overview links to the report. A normal stop ends the restart sequence.

## Players and lists

- **玩家 → 名单** (Players → List) filters by online, allowlist, operators, banned players and banned IPs. Online players show their current join route and server-reported KeepAlive round-trip latency, refreshed about every five seconds. A new login may be awaiting a reading. A dash marks a missing latency reading, and the route is shown when it can be matched.
- Click a player to compare the last fifteen or sixty minutes of the current connection with server TPS and see its route. Samples update every fifteen seconds. Inspecting an older reading pauses the view. Click **跟随最新** to resume. The trace ends at disconnect and a new login starts a separate session. **快捷查询** (Quick queries) reads position, dimension, health, food and level. **更多指令……** (More commands) puts an editable command in the console.
- **玩家 → 动态** (Players → Activity) lists joins, leaves and disconnects from the last 24 hours. Expand a disconnect for its cause, the original reason, last confirmed route, latency over the five minutes before it and concurrent TPS. A lag marker links to the server readings and log at that moment. Floating kicks link to the relevant game rule.
- In a player's details, set allowlist and operator (OP) status, or kick or ban the player. For someone who has never joined, or for an IP address, click **添加玩家** (Add player). **谁能进服** (Who can join) switches between everyone and allowlisted players only. While the game runs, the panel sends commands and verifies the results. While stopped, it edits the game's JSON files. Bans can be permanent or last 1, 7 or 30 days or until a time you enter. The panel lifts timed bans made while the game runs, so it must be open when they expire.
- With the permissions bridge connected, open the details of a player who has joined before, click **编辑……** (Edit) beside **指令权限** (Command permissions) and grant command roots. Search by description or alias. Each grant includes subcommands and supplements ordinary player permissions. Confirming the first change for an OP replaces their full operator privileges. Clear the selection and save to revoke custom grants. Grant full OP with **管理员（OP）** in the same window. On offline-mode servers, someone using the same name may inherit that player's privileges.

## Worlds, mods and plugins

- **服务端** (Server) and **性能** (Performance) on the **世界** (World) page edit common settings, including view and simulation distances (3–32). Other existing keys are under **全部属性** (All properties). Saving preserves comments and key order and keeps a copy in `.mc-panel/server.properties.bak`. Restart to apply changes. While the server is stopped, **保存** (Save) writes the settings without starting it. Bedrock exposes keys already present in its file.
- Enter **最大内存** (Maximum memory) and **初始内存** (Initial memory) in GiB. Paper, Fabric and vanilla read `-Xms` and `-Xmx` from the actual launch script. NeoForge uses `user_jvm_args.txt`. A sibling `.mc-panel/` folder holds a `.bak` of the original file. Other arguments and execute permissions are preserved. If startup fails and the process exits after **保存并重启** (Save and restart), the panel restores the original settings. It names the file to inspect if it cannot read a custom entry.
- **游戏规则** (Game rules) shows the live default game mode, difficulty and inventory retention where supported. Saving checks the live and persisted values. **不踢出悬空的玩家** (Do not kick hovering players) updates `allow-flight`. Survival flight abilities still come from gameplay. Compatible bridges can also change fire spread, mob griefing and explosion block protection. The latter defaults to off. When enabled, standard NeoForge explosions preserve blocks while entity damage follows the game rules.
- **开启新档……** (Start a new world) accepts an optional seed. Leave it blank for a random one, then enter the current world name to confirm. A running server is stopped first. The panel creates a timestamped world with the existing server settings, enables inventory retention and leaves the server running. After the first successful save, it moves the old world and its dimensions to the Trash or `.mc-panel/retired-worlds/`. Make a backup first if you want to keep the old world.
- **模组**, **插件** or **模组与插件** (Mods / Plugins) lets you search JARs, inspect metadata, versions and SHA-1 hashes, and check Modrinth for updates compatible with the game and loader. Stop the game to upload, enable, disable, remove or update a file. Updates verify SHA-512 before replacement. Removed or replaced files go to the Trash or the server archive directory. Remind players to update client-required mods too.

## Backups and scheduled tasks

![Backup records with timestamps, dimensions, archive sizes and Restore buttons](images/backups.png)

In **备份** (Backups), click **立即备份** for an immediate backup. Online backups pause autosave and flush the world to disk first, which can cause a brief hitch. Autosave resumes as soon as the copy is done. The panel copies files that changed during the copy once more and verifies the ZIP before listing it. If the disk is too full, it says so before stopping the server. A split Paper world keeps its overworld, Nether and End directories together. Click **恢复** (Restore) on a record and confirm. The panel validates the archive, makes a backup of the current world and switches the directories together. An online restore stops and restarts the game. An offline restore leaves it stopped. Once automatic backups exist, choose how many to keep under **自动备份保留** (Keep automatic backups) above the list. The default keeps all of them. Each later automatic backup then removes the oldest ones. Manual backups and pre-restore backups are never removed.

Click **等空服时备份** (Back up when empty) to back up once everyone has been offline for sixty seconds. A stopped server counts as empty, and the wait lasts up to one day. A join resets the timer, and you can cancel before it runs. To restart when empty, create a restart task under **定时任务** (Scheduled tasks) with **等空服时执行** (Run when empty), then choose **立即执行** (Run now) from its **⋯** menu. If the server is still starting, the panel waits for it to finish before checking. Closing the browser keeps the wait active. Exiting the panel cancels it.

**定时任务 → 新建任务** (Scheduled tasks → New task) schedules a start, stop, restart, backup or sequence of commands. Choose daily, weekly, every few hours or once. Enter local times in 24-hour format and preview the next runs in the host's time zone. Every task except starting can wait for an empty server, with a limit on how long to wait. Stops and restarts that run on time can be announced in the game first. Overview links to the next enabled task. The panel records runs missed while it was closed.

## Join addresses and optional bridges

Click **编辑** (Edit) in **概览 → 联机入口** (Overview → Join addresses) to add or remove addresses and edit names, labels, notes and joining instructions. A new server starts with an empty list. Edit it even when the game is stopped. Domains, IPv4 and IPv6 are supported. Omitting the port uses 25565 for Java or 19132 for Bedrock. Save to make an address available for copying. Concurrent edits prompt you to reload. Compatible Java servers check the advertised name and probe round-trip latency once a minute.

While editing an address, use **关联隧道** (Linked tunnel) to link one of the current user's self-hosted or Sakura frpc processes. The address then shows whether the tunnel is connected, checked every ten seconds, and the panel uses it to identify players' routes. Historical samples keep the route name recorded at the time. Configure the tunnel itself in its client.

On the mods page, click **导出网页** (Export page) under **进服自检页** (Join check) to export a standalone join-check HTML file for a modded server. Send it to players. They can open their client's `logs/latest.log` or `mods/` locally to compare against the server's last successful startup. The offline report shows version differences, mods found on only one side and failed handshake channels. Logs can include bundled mods. Directory checks read top-level JARs. Export a fresh file after a modpack update and server start.

The release includes the named deployment files under **可选桥接**. When working from source, copy the matching script from `bridges/` to the game's `kubejs/server_scripts/`, use the deployment name below and restart the game. When redeploying the player and rules script, you can also use KubeJS's server-script reload feature.

| Feature | Source → deployment name | Requirements and behavior |
| --- | --- | --- |
| Players and rules | `player_network.js` → `panel_player_network.js` | KubeJS writes `local/panel-player-network.json` and `local/panel-world-rules.json`. After fifteen seconds without a fresh snapshot, the roster falls back to the server's own readings. |
| Command grants | `rank_bridge.js` → `panel_rank_bridge.js` | Use FTB Ranks 2101.1.5 with NeoForge 1.21.1. A fresh install can use `{}` in `defaultconfigs/ftbranks/ranks.snbt`. Keep existing configurations. Place FTB Ranks in the server’s `mods/` folder. After restart, grant commands under **指令权限** in a player’s details. Grants are stored by player UUID in each world. |
| Chunk pregeneration | `chunky_bridge.js` → `panel_chunky.js` | Requires Chunky and KubeJS. Tested with Chunky 1.4.23. In **世界 → 地图预生成**, choose overworld X, Z and a radius for a circle. Work begins after sixty empty seconds, pauses and saves progress when players join, and yields to backups. Cancelling preserves generated chunks. Manual jobs remain independent. Progress records live under `local/panel-chunky-*.json`. |

[FTB Ranks download](https://www.curseforge.com/minecraft/mc-mods/ftb-ranks-forge/files/8878560) · [FTB Ranks configuration](https://docs.feed-the-beast.com/mod-docs/1.21.1/mods/suite/Ranks/Configuration/) · [Chunky pregeneration guide](https://github.com/pop4959/Chunky/wiki/Pregeneration)

## Storage and developer checks

The panel listens on loopback. For remote access, forward its port over SSH. The launcher's default panel port is `8765`. Set `MC_PANEL_PORT` to change it. The default panel data directory is `~/Library/Application Support/MC Server Panel/`. Override it with `MC_PANEL_HOME`. Each server keeps its confirmed profile in `.mc-panel/profile.json`. History, join routes and schedules live under `history/` in the panel data directory. A new server's default backup folder is its own `.mc-panel/存档恢复点/`. Upgrades copy legacy history from the game folder and keep the original. Existing external databases and backup paths carry over.

After stopping a server, click **移除** (Remove) under **设置 → 危险操作 → 从面板移除** (Settings → Danger zone → Remove from panel) and enter its name to clear its panel records. The game files, worlds and backups stay on disk. Adding that directory again requires confirmation. The folder button beside the server path opens the directory in Finder.

The repository keeps the Go backend and its tests in `backend/`, embedded web assets in `web/`, launchers in `release/` and packaging scripts in `scripts/`. To build the macOS release ZIP from the repository root with the source-build toolchain:

```sh
bash scripts/package-macos.sh .build/release
```

The Go and Node.js suites cover the backend, UI copy and design rules, bridges and distribution. These commands skip real-browser interactions. The package test runs the launcher on an isolated port and checks registration and history in temporary directories. Set `MC_PANEL_TEST_ARCHIVE` to test an existing ZIP. [Compatibility matrix](服务端适配.md) · [Verification notes (Chinese)](审查与验收.md)

```sh
go vet ./...
go test -race ./...
MC_PANEL_SKIP_BROWSER_TESTS=1 node --test tests/test_*.cjs
```
