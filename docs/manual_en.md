# Minecraft Server Panel user manual

[Back to README](../README_en.md) · [中文手册](使用手册.md)

## Create, connect and switch servers

On first launch, click **新建服务端** (Create server). Choose a Paper, Fabric, NeoForge or vanilla release, then enter the name, parent folder, memory and game port. The first suggested location is the Minecraft 服务端 folder in your home directory. The panel creates it when needed and remembers the last parent folder you chose. The new directory takes the server name. Read and accept the Minecraft EULA, create the server and click **开服** (Start).

![First step of the wizard, with four server types to choose from](images/new-server.png)

Under **设置 → 服务端资料 → Java** (Settings → Server details → Java), check the runtime version and source. Keep automatic selection or pick a detected runtime. A missing Temurin JRE can be downloaded and shared between servers. Releases that need Java 8 require a compatible local Java 8 runtime. Fabric creation downloads Loader, libraries and any required mappings from Fabric's official Maven repository and verifies each file with SHA-256. [Game versions, Java requirements and compatibility matrix (Chinese)](服务端适配.md)

For an existing server, choose **接入已有目录** (Add existing directory). Select its normal working directory, check the launch entry, name and modpack details, then click **确认接入** (Confirm). Enter a relative path for a startup script in a subdirectory. The panel suggests a name from the server announcement or name, reads supported modpack manifests and identifies the platform from launch files, arguments, configuration and startup logs. The browser tab and switcher use the confirmed name.

Start, stop or restart a server from the header. If the game already runs in another console, save and stop it there before starting it from the panel. If a stop takes more than thirty seconds, **强制结束** (Force stop) appears in the header. It loses progress since the last save and can damage chunks being written, so use it only when the server is stuck. Use the switcher at the top of the sidebar to return to a recent server or add another. The previous game and its active tasks keep running. Reopening the panel restores the last confirmed server for that panel port. Closing the browser leaves the panel running. Double-click **退出面板.command** in the release folder to quit it.

Java, Bedrock and custom foreground programs that run on the host can expose process status, logs, a console and resident memory. A custom proxy can specify its type (`edition`), executable and arguments (`command` array), and shutdown command (`stopCommand`) in the server's `.mc-panel/launch.json`. Open **设置 → 服务端资料 → 功能支持** to check which features are available. Use the server's own backup tools for Bedrock worlds.

## Overview and console

Overview shows status, the current world, players, join addresses and recent logs. The cards refresh about every five seconds and plot up to fifteen minutes of the current run. RSS includes the game's resident heap and native memory. TPS and mean tick time use fresh KubeJS readings first, then try spark, platform commands and the vanilla tick query as available. Hover for the source or estimate. A dash marks a missing value.

![Server log and command input in the console](images/console.png)

The console refreshes about every 1.5 seconds and keeps the latest 400 lines. Scroll up to pause, or click **回到底部** to follow again. Filter by level or keyword and hover to see the original line. Export saves the matching raw lines as a UTF-8 log. **显示面板查询结果** includes the panel's metric-query replies in the display and export. Replies to commands you send yourself are always visible.

Enter one command and press Return or click **发送** (Send). Read the reply in the log. The up and down arrows recall commands from this page. Query shortcuts send immediately. **指令栏 → 填入指令** prepares an editable command for time, weather, game rules, saves, announcements or players. **指令栏 → 指令收藏 → 收藏当前输入** saves a draft as a favorite. Select it to fill the input again. Favorites and the query-reply preference are local to the browser. Command drafts and unsaved world settings survive sidebar navigation.

## Performance, lag and crashes

- **诊断 → 性能** (Diagnostics → Performance) records TPS, mean tick time and RSS every fifteen seconds for 24 hours. Select fifteen minutes, one hour or one day. Inspect a sample on the chart or with the time slider. Reference lines mark 20 and 18 TPS and 50 ms. Missing samples leave gaps.
- **诊断 → 卡顿** (Lag) lists the latest twenty lag warnings in the selected window. Select one for readings two minutes before and after the warning. The log initially shows five lines on each side, expandable to thirty. The panel searches current and dated compressed logs. Each warning has a direct link for its 24-hour retention period.
- On servers with profiling support, click **采样 10 秒** in **卡顿诊断** to capture the next ten seconds. The result separates tick work from waiting and shows mean work time, the longest tick cycle and the most expensive sections. Summaries are retained for 24 hours. Up to twelve are available in the selected window. A warning detail shows captures that overlapped its delay. The game writes the original ZIP to `debug/profiling/`.
- **诊断 → 崩溃** (Crash reports) lists the latest fifty game, JVM and managed-process exit reports. Open one for likely causes, advice, related mods and supporting evidence. The folder button selects the report in Finder. The initial stack shows twelve frames. Expand the raw text to search, copy or download it. Reports over 5 MiB display and export the first and last 1 MiB.
- **崩溃后自动重启** (Restart after a crash) is on by default under each server's settings. After an abnormal exit, cancel the ten-second countdown in the header or let the panel restart the server. If it crashes again after three automatic starts within a rolling ten-minute window, it stays offline. Overview links to the report. A normal stop ends the restart sequence.

## Players and lists

- The online roster can show the current join route and server-reported KeepAlive round-trip latency, refreshed about every five seconds. A new login may be awaiting a reading. A dash marks a missing latency reading, and the route is shown when it can be matched. The row menu filters that player's logs or prepares a command to query health, food level, dimension or position. Up to ten join or leave events come from the last 400 lines.
- Click a latency reading to compare the last fifteen or sixty minutes of the current connection with server TPS and see its route. Samples update every fifteen seconds. Inspecting an older reading pauses the view. Click **跟随最新** to resume. The trace ends at disconnect and a new login starts a separate session.
- **掉线原因** (Disconnect reasons) keeps 24 hours of records and shows the total and the latest thirty. Open one for the original reason, last confirmed route, latency over the five minutes before disconnect and concurrent TPS. A lag marker links to the server readings and log at that moment. Floating kicks link to the relevant game rule.
- **玩家 → 名单** (Players → Lists) manages the Java allowlist, operators (OPs), player bans and IP bans. While the game runs, the panel sends commands and verifies the results. While stopped, it edits the game's JSON files. Bans can last 1, 7 or 30 days or until a time you enter. The panel lifts timed bans made while the game runs, so it must be open when they expire.
- With the permissions bridge connected, use **玩家 → 指令权限** to select a known player and grant command roots. Search by description or alias. Each grant includes subcommands and supplements ordinary player permissions. Confirming the first change for an OP replaces their full operator privileges. Clear the selection and save to revoke custom grants. Grant full OP in Lists. On offline-mode servers, someone using the same name may inherit that player's privileges.

## Worlds, mods and plugins

- **世界 → 服务端属性** (World → Server properties) edits common settings and other existing keys, including view and simulation distances (3–32). Saving preserves comments and key order and keeps a copy in `.mc-panel/server.properties.bak`. Restart to apply changes. Bedrock exposes keys already present in its file.
- **启动内存** (Startup memory) accepts GiB or MiB. Paper, Fabric and vanilla read `-Xms` and `-Xmx` from the actual launch script. NeoForge uses `user_jvm_args.txt`. A sibling `.mc-panel/` folder holds a `.bak` of the original file. Other arguments and execute permissions are preserved. Save memory before the first start, or save and start or restart an existing world. If startup fails and the process exits, the panel restores the original settings. It names the file to inspect if it cannot read a custom entry.
- **游戏规则** (Game rules) shows the live default game mode, difficulty and inventory retention where supported. Saving checks the live and persisted values. **允许持续悬空** permits sustained hovering and updates `allow-flight`. Survival flight abilities still come from gameplay. Compatible bridges can also change fire spread, mob griefing and explosion block protection. The latter defaults to off. When enabled, standard NeoForge explosions preserve blocks while entity damage follows the game rules.
- **开启新档……** (Start a new world) asks you to enter the current world name. The panel stops the game, creates a timestamped world with the existing server settings and enables inventory retention. After the first successful save, it moves the old world and its dimensions to the Trash or `.mc-panel/retired-worlds/`.
- **模组**, **插件** or **模组与插件** (Mods / Plugins) lets you search JARs, inspect metadata, versions and SHA-1 hashes, and check Modrinth for updates compatible with the game and loader. Stop the game to upload, enable, disable, remove or update a file. Updates verify SHA-512 before replacement. Removed or replaced files go to the Trash or the server archive directory. Remind players to update client-required mods too.

## Backups and schedules

![Backup records with timestamps, dimensions, archive sizes and Restore buttons](images/backups.png)

In **备份** (Backups), click **立即备份** for an immediate backup. Online backups pause autosave and flush the world to disk first, which can cause a brief hitch. Autosave resumes as soon as the copy is done. The panel copies files that changed during the copy once more and verifies the ZIP before listing it. If the disk is too full, it says so before stopping the server. A split Paper world keeps its overworld, Nether and End directories together. Click **恢复** (Restore) on a record and confirm. The panel validates the archive, makes a backup of the current world and switches the directories together. An online restore stops and restarts the game. An offline restore leaves it stopped. Once automatic backups exist, choose how many to keep under **自动备份保留** (Keep automatic backups) above the list. The default keeps all of them. Each later automatic backup then removes the oldest ones. Manual backups and pre-restore backups are never removed.

**安排空服备份** (Back up when empty) and **计划 → 空服维护** (Empty-server maintenance) queue a single online backup or a save and restart. After sixty continuously empty seconds the game thread checks the player count again. A join resets the wait. Cancel before execution if needed. A queued backup takes priority over a queued restart. Closing the browser keeps the wait active. Exiting the panel or changing game processes cancels it.

**计划 → 新建任务** (Schedules → New task) schedules a start, stop, restart, backup or sequence of commands. Choose daily, weekly, hourly intervals or a one-time occurrence. Enter local times in 24-hour format and preview the next three runs in the host's time zone. Depending on the action, tasks can wait for an empty server or announce a stop or restart. Overview links to the next enabled task. The panel records runs missed while it was closed.

## Join addresses and optional bridges

Open **设置 → 联机入口 → 编辑入口** to add or remove addresses and edit names, labels, notes and joining instructions. A new server starts with an empty list. Edit it even when the game is stopped. Domains, IPv4 and IPv6 are supported. Omitting the port uses 25565 for Java or 19132 for Bedrock. Save to make an address available for copying. Concurrent edits prompt you to reload. Compatible Java servers check the advertised name and probe round-trip latency once a minute.

**设置 → 隧道** (Tunnels) checks the current user's self-hosted and Sakura frpc processes every ten seconds. Refresh manually or hover for process IDs and outbound TCP connection counts. When a client has several addresses, choose one for identifying players' routes. Historical samples keep the route name recorded at the time. Configure the tunnel itself in its client.

Use **导出进服自检页** to export a standalone join-check HTML file for a modded server. Send it to players. They can open their client's `logs/latest.log` or `mods/` locally to compare against the server's last successful startup. The offline report shows version differences, mods found on only one side and failed handshake channels. Logs can include bundled mods. Directory checks read top-level JARs. Export a fresh file after a modpack update and server start.

The release includes the named deployment files under **可选桥接**. When working from source, copy the matching script from `bridges/` to the game's `kubejs/server_scripts/`, use the deployment name below and restart the game. When redeploying the player and rules script, you can also use KubeJS's server-script reload feature.

| Feature | Source → deployment name | Requirements and behavior |
| --- | --- | --- |
| Players and rules | `player_network.js` → `panel_player_network.js` | KubeJS writes `local/panel-player-network.json` and `local/panel-world-rules.json`. After fifteen seconds without a fresh snapshot, the roster falls back to the server's own readings. |
| Command grants | `rank_bridge.js` → `panel_rank_bridge.js` | Use FTB Ranks 2101.1.5 with NeoForge 1.21.1. A fresh install can use `{}` in `defaultconfigs/ftbranks/ranks.snbt`. Keep existing configurations. Place FTB Ranks in the server’s `mods/` folder. After restart, check for **FTB Ranks 已连接** on the permissions card. Grants are stored by player UUID in each world. |
| Chunk pregeneration | `chunky_bridge.js` → `panel_chunky.js` | Requires Chunky and KubeJS. Tested with Chunky 1.4.23. In **世界 → 区块预生成**, choose overworld X, Z and a radius for a circle. Work begins after sixty empty seconds, pauses and saves progress when players join, and yields to backups. Cancelling preserves generated chunks. Manual jobs remain independent. Progress records live under `local/panel-chunky-*.json`. |

[FTB Ranks download](https://www.curseforge.com/minecraft/mc-mods/ftb-ranks-forge/files/8878560) · [FTB Ranks configuration](https://docs.feed-the-beast.com/mod-docs/1.21.1/mods/suite/Ranks/Configuration/) · [Chunky pregeneration guide](https://github.com/pop4959/Chunky/wiki/Pregeneration)

## Storage and developer checks

The panel listens on loopback. For remote access, forward its port over SSH. The launcher's default panel port is `8765`. Set `MC_PANEL_PORT` to change it. The default panel data directory is `~/Library/Application Support/MC Server Panel/`. Override it with `MC_PANEL_HOME`. Each server keeps its confirmed profile in `.mc-panel/profile.json`. History, join routes and schedules live under `history/` in the panel data directory. A new server's default backup folder is its own `.mc-panel/存档恢复点/`. Upgrades copy legacy history from the game folder and keep the original. Existing external databases and backup paths carry over.

After stopping a server, open **设置 → 服务端资料 → 从面板移除** and enter its name to clear its panel records. The game files, worlds and backups stay on disk. Adding that directory again requires confirmation. The folder button beside the server path opens the directory in Finder.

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
