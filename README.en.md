# MC Server Manager

[简体中文](README.md)

Extract the ZIP for the game host. On macOS double-click **启动面板.command**, on Windows double-click **start-panel.cmd**, or on Linux run `./start-panel.sh`. Choose **新建服务端** to create a server or **接入已有目录** to connect an existing directory. For an existing server, select its root directory. Check the launch entry, server name and optional modpack name and version, then click **确认接入**. Start the game from the page header. For a headless host, run `ssh -N -L 8765:127.0.0.1:8765 user@server` from your computer and open [the local panel](http://127.0.0.1:8765).

On an Apple Silicon Mac, **添加服务端 → 新建服务端** offers Paper, Fabric, NeoForge and Vanilla releases. Choose a version, parent folder, memory limit and port. The wizard defaults to `~/Minecraft 服务端` and remembers the last chosen location. It creates the parent folder when needed and names the server folder after the server. Read and accept the Minecraft EULA to start creation, then click **开服**.

A new Fabric server downloads Loader, its libraries and any required mappings from Fabric’s official Maven repository and verifies each JAR with SHA-256. Releases that require Java 8 are selectable when a compatible Java 8 runtime is detected. [Server compatibility](docs/服务端适配.md)

Under **设置 → 服务端资料 → Java**, check the runtime version and source, keep automatic selection by Minecraft version, or select a detected runtime. Missing macOS ARM64 Temurin JREs can be downloaded into the panel data directory and shared between servers.

Reopening the panel restores the last confirmed server for that panel port. Use the **server switcher** in the sidebar to return to a recent server or add another directory. The previous server's game and active jobs continue when you switch.

Automatic crash restart is enabled per server under **Settings → Server details**. After an abnormal managed process exit, the header shows a 10-second countdown with a cancel button. If three automatic starts within ten minutes end in another crash, the server stays offline and Overview links to its report. A normal stop ends the restart sequence.

Java servers, Bedrock executables and custom foreground programs can be managed on their native hosts. Logs, process status, memory, stdin commands and graceful shutdown are available for managed processes. If the launch file is in a subdirectory, enter its path relative to the game directory. Advanced launch commands and proxy shutdown commands can still be set in `.mc-panel/launch.json`.

```json
{"edition":"custom","command":["java","-Xmx512M","-jar","velocity.jar"],"stopCommand":"shutdown"}
```

New servers keep their history and routes under `history/` in the panel data directory and backups in their own `.mc-panel/存档恢复点/`. To run a second independent panel, use another port, for example `./mc-panel -manage -port 8766`. Leave the panel terminal running on Linux and Windows. Closing the browser does not stop the game. Settings shows the extensions available to that server. World backups support identifiable Java worlds, including Paper’s separate dimension folders. Use the server’s own tools for Bedrock worlds. Restore ZIPs manually while offline on Windows. The following sections cover compatible servers and optional mod integrations.

The header and browser tab use the server name confirmed during setup. The panel suggests a name from the `motd` or `server-name` in `server.properties` and reads the modpack name and version from supported pack manifests. The panel identifies the platform from the selected launch entry, argument files, platform configuration and startup logs. Route probes check the locally advertised name. The join check uses the name and version details available at export.

- **Overview metrics.** TPS and average tick time use fresh KubeJS readings first, then Spark, native platform commands and vanilla `tick query` where available. Hover over a metric for its source. [Platform and data-source matrix (Chinese)](docs/服务端适配.md)
- **Mods and plugins.** Search installed JARs, inspect metadata and SHA-1 hashes, and check Modrinth for versions matching the game and loader. While stopped, upload, toggle, remove or update files. Updates verify SHA-512 before replacing the old JAR.
- **世界 → 服务端属性 (World → Server properties).** Edit common settings and other existing keys. Saving preserves comments and key order, keeps the previous file in `.mc-panel/server.properties.bak`, and offers a restart to apply changes. Bedrock exposes only keys present in its file.
- **Players → Lists.** Manage the Java whitelist, operators, player bans and IP bans. The panel verifies changes made by live commands and edits the game JSON files while stopped.


**计划 → 新建任务 (Schedules)** runs power actions, backups or a sequence of console commands daily, weekly, at hourly intervals or once. Enter times in 24-hour format and preview the next three occurrences in the panel host’s local time. The overview links to the next enabled task. Tasks can wait for an empty server or announce a shutdown or restart. Occurrences missed while the panel was closed are recorded.

**诊断 → 崩溃 (Crash reports)** lists the latest 50 game, JVM and managed-process exit reports. Open a report to see advice and evidence for each matching cause and locate related mods. The stack shows the first 12 frames. Expand the raw report to search, copy or download it. For reports over 5 MiB, the panel displays, copies and downloads an excerpt containing the first and last 1 MiB.

**计划 → 空服维护 (Schedules → Empty-server maintenance)** queues one restart after 60 seconds with zero players. A join resets the countdown. The game checks for players again in the command that stops it. The plan can be cancelled while waiting and survives closing the browser. Exiting the panel process or switching game processes cancels the pending plan.

**诊断 → 卡顿 → 卡顿诊断** starts Minecraft's built-in 10-second `perf start` capture. Its report shows average tick work, next-tick waiting time, maximum tick cycle length (including waits), and the most expensive leaf sections of the tick workload. The panel retains summaries for 24 hours and shows up to 12 in the chosen time window. A historical lag warning shows only captures that overlapped its delay. Minecraft keeps the original ZIP under `debug/profiling/`.

Under **备份 → 备份记录**, back up the world while online or offline. Online backups use `save-all flush`, which can cause a short hitch. The panel copies the whole world on the same disk, retries if it changes during the copy, and verifies the ZIP before listing it. Fresh bindings use `.mc-panel/存档恢复点/` inside the game folder. For a split Paper world, one ZIP keeps the overworld, Nether and End in their original top-level folders. Each backup lists its dimensions and restores them together. Choose Restore on a backup and confirm. The panel validates the archive and creates a pre-restore backup before switching. Online restores stop and reopen the game. Offline restores leave it stopped.

**安排空服备份** schedules one verified backup after 60 continuously empty seconds. The game thread checks the player list again before saving. A new login restarts the wait. Closing the browser keeps the plan active. Stopping the panel or switching game processes cancels a pending plan. A queued backup takes priority over a queued empty restart. Use the immediate backup when the game is offline.

**世界 → 区块预生成** generates a circle in the overworld using center X, center Z and a radius in blocks. The game waits for 60 empty seconds, pauses on login and drains in-flight chunks. It yields to panel backups and resumes from its checkpoint. Cancelling keeps generated chunks. Existing manual Chunky tasks remain under their owner's control.

For this NeoForge integration, install server-side Chunky and KubeJS and copy `bridges/chunky_bridge.js` to `kubejs/server_scripts/panel_chunky.js` before starting the game normally. Tested with Chunky 1.4.23. The panel disables pregeneration when Chunky is missing. Queued backups work independently. Job records and replies live under `local/panel-chunky-*.json`. [Chunky documentation](https://github.com/pop4959/Chunky/wiki/Pregeneration)


Under **设置 → 联机入口**, export the standalone join-check HTML and send the file to players. They can open it offline and choose their client’s `logs/latest.log` or `mods` folder. The page compares game, loader, and mod versions against the server's last successful startup, with separate lists for handshake failures and mods detected in only one list. Logs include bundled mods. Folder checks read top-level JAR metadata. Export a fresh file after starting an updated pack.

Under **设置 → 联机入口 → 编辑入口**, add, edit or remove join addresses and edit the heading, panel note, labels and joining instructions. Changes apply as soon as you save and persist in the panel SQLite database. Concurrent edits prompt you to load the latest settings. New servers start with an empty route list. Domains, IPv4 and IPv6 addresses are supported, with port 25565 for Java and 19132 for Bedrock by default. Each entry supports copying the join address. For compatible Java servers, the panel checks the advertised name and measures latency at startup, once a minute and on demand. The offline join-check export includes the entry names, labels, addresses and joining instructions at export time.

**设置 → 隧道** checks the local self-hosted and Sakura frpc processes every ten seconds, with manual refresh. Each row shows the tunnel name and connection state. Hover over it for PIDs and the external TCP connection count. Associate one entry per client to identify player connections. Live readings use the current name and historical samples keep the name at the time of capture. Configure the actual tunnel in its client.

Use the sidebar for the console, players, world, mods or plugins, backups, schedules, diagnostics and settings. The overview groups recent logs with addresses and the online roster. Switching views preserves command drafts and unsaved settings.

**诊断 → 性能 (performance history)** samples TPS, mean tick time and Java resident memory every 15 seconds while the panel process runs, even with the browser closed. Samples are kept for 24 hours in the bound server's `performance.sqlite3`. Choose 15 minutes, one hour or one day. Click the chart or use the time slider to inspect an individual sample. The axis spans the recorded times and missing readings produce gaps. The **卡顿** tab shows up to 20 of the latest Minecraft `Can't keep up!` warnings in the selected window, with seconds and ticks behind.

**诊断 → 卡顿 (warning details)** open when you select a warning row. The chart covers two minutes on each side and marks the warning time. The log shows up to five lines on each side, expandable to thirty. It reads the current log or its dated gzip archive and reports missing readings. Each warning has a direct link during the 24-hour retention period.

**Command favorites** are stored in the current browser. Type a command, open 指令栏 → 指令收藏 and choose 收藏当前输入. Click a saved command to fill the console draft, then press 发送 to execute. 移除 deletes a favorite.

**Disconnect reasons.** Open 玩家 → 掉线原因. The panel keeps server-reported disconnects locally for 24 hours and shows the total and latest 30 records. Expand an event for its original reason, the last confirmed entry name for that connection, and the player's KeepAlive latency alongside server TPS for the five minutes before disconnect. Click a chart or move the shared slider to compare readings by timestamp. The background sampler records available readings every 15 seconds, leaves gaps for missing data, and separates reconnects. Floating kicks link to the flight setting.

**Online player history.** Click a latency reading in the player list to compare the current connection's last 15 or 60 minutes with server TPS and see its relay. The view updates every 15 seconds. Inspecting a chart pauses the display until you click 跟随最新. A disconnect fixes the end of the window at that event until the next session. Both live history and disconnect details mark server lag warnings and link to their performance samples and original logs.

**Modded flight.** Enable 允许持续悬空 in world rules and save to allow sustained hovering online. Survival flight abilities still come from gameplay. The current world retains the choice, and `allow-flight` in `server.properties` sets the startup default. A flight-only change saves world metadata and checks both the live flag and the persisted setting.

Server controls start the current world while the game is offline, stop it cleanly, or restart it with its existing settings. Custom programs receive their configured stop command. The panel stays available when the game is stopped. Switches control log following and keepInventory. Use Save to apply the latter.

The performance readout samples Java process resident memory (RSS), ticks per second and mean tick processing time about every five seconds. Unavailable readings show a dash. Under World → Startup memory, edit the initial and maximum heap in GiB or MiB. The panel updates `-Xms` and `-Xmx` in the selected Paper, Fabric or vanilla startup script, or in `user_jvm_args.txt` for NeoForge. It keeps other content and execute permissions, and saves the previous file as `.mc-panel/<filename>.bak` beside the source. Saving restarts an existing world or starts it when offline. If startup fails and the process exits, the original settings are restored. Before the first start, saving only updates the heap settings. The page names the file to check when it cannot read a custom launch command.

The environmental controls show the world's existing fire tick and mob griefing rules. Global explosion block protection starts off. When enabled, it clears block damage from standard NeoForge explosions while preserving entity damage. Save applies the choices live and persists them with the world. [KubeJS explosion event implementation](https://github.com/KubeJS-Mods/KubeJS/blob/2101/src/main/java/dev/latvian/mods/kubejs/level/ExplosionKubeEvent.java)

Scroll up to pause the latest 400 log lines. Scroll to the bottom or click 回到底部 to resume. Search highlights matches, and 清除筛选 clears both filters. The console, recent logs on the overview, and log exports hide replies to panel metric queries by default. Enable 显示面板查询结果 (Show panel query results) in the console toolbar to see rows labeled 面板查询 and include them in exports. The browser remembers this choice. Replies to the same commands sent manually appear as ordinary log lines. Export downloads the raw rows matching the current filters as a UTF-8 `.log` file. Open the player row menu to find related log lines or prepare a console command for that player, including health, food level, dimension, and position. Press Send in the console to execute the draft. The player history tab shows up to ten recent join or leave announcements in the same 400-line buffer. The panel polls about every 1.5 seconds. Command output appears in the game log. In offline mode, someone using an operator's name can receive that operator's privileges.

The world page shows the current folder, view distance and simulation distance. Rule and startup forms retain edits across panel tabs and offer a discard button. The rule form displays the live default game mode, difficulty and keepInventory. Save applies the selection online and confirms the live values and world save. Edit view and simulation distances (3–32) under Server properties, then save and restart. Players disconnect briefly during the restart. To create a new world, enter the current folder name in the confirmation dialog. Confirming stops the game and disconnects players. The panel starts a timestamped world using the existing server settings, enables keepInventory, waits for its first save, then moves the previous world to the Mac Trash or the server’s `.mc-panel/retired-worlds/` folder. Progress and errors appear alongside the server controls.

The shortcuts query players, tick performance, difficulty, inventory retention, game time, world age and the allowlist. Select a preset to prepare a world save, time or weather change, game rule, announcement or player mode command. Player presets also support position and level queries and allowlist edits. Enter a name or choose an online player. Edit it and press Send to run it.

## Source layout

| Directory | Contents |
| --- | --- |
| `backend/` | Go service, executable entry point and Go package tests |
| `web/` | Embedded pages, styles, scripts and icons |
| `bridges/` | Optional KubeJS scripts that run on the game server |
| `tests/` | Node.js tests for the frontend, bridges and release ZIP |
| `scripts/` | Release build scripts |
| `release/` | Launchers and instructions shipped in the ZIP |
| `docs/` | Project review and verification notes |
| `.build/`, `dist/` | Local development binaries and release ZIP output |

Once the server has stopped, open **Settings → Server details → 从面板移除**, then enter its name to clear its panel records. Game files, worlds and backups stay on disk. Adding the directory again starts a fresh registration. On macOS, the folder button next to the server path opens its directory in Finder. The folder button in crash report details selects the report file.

Each server stores its confirmed setup in `.mc-panel/profile.json`. The panel keeps the list of recent servers in the user's configuration directory. Set `MC_PANEL_HOME` to choose another location for that list. After an upgrade, confirm the suggested game directory once. New history databases live under `history/` in the panel data directory. When opening a registered server with a history database inside its game directory, the panel copies the database and keeps the original file. External database and backup paths continue to work.

## Build and test

Build from source with Go 1.25 or newer and a C compiler (Xcode Command Line Tools, GCC/Clang on Linux, or MinGW-w64 GCC on Windows). Run `go build -o .build/mc-panel ./backend` and `./.build/mc-panel -manage -open`. On Windows use `go build -o .build/mc-panel.exe ./backend`. Run `bash scripts/package.sh` in Bash to build the native release ZIP with the embedded frontend and optional bridges. Pass an output directory to override the default `dist/`. The macOS packaging command `bash scripts/package-macos.sh` is also supported. Use Git Bash on Windows for packaging and tests.

Run `go test -race ./...`, `go vet ./...` and `node --test tests/test_*.cjs` for development checks. The Node suite checks design rules across `web/`, builds a ZIP from the current sources in a temporary directory and runs its launcher on an isolated port. It checks history storage with an explicit `MC_PANEL_HOME` and with the platform default in a temporary user profile. Set `MC_PANEL_TEST_ARCHIVE` to a ZIP path to test an existing build. Set `MC_PANEL_SKIP_BROWSER_TESTS=1` to skip tests that launch a real browser.

The player list shows the game server's KeepAlive latency and identifies each relay from its active loopback connection. New logins can show a pending latency, and unmatched routes show as unknown. To redeploy the collector, copy `bridges/player_network.js` into the game's `kubejs/server_scripts/panel_player_network.js` and run `kubejs reload server-scripts` in the console. KubeJS updates `local/panel-player-network.json` and `local/panel-world-rules.json` about every five seconds. After 15 seconds without a fresh sample the panel falls back to the server list.

**Per-player command grants.** Open 编辑指令权限 next to a player, select command roots, then save. Aliases share their canonical command (e.g. `/tp` and `/teleport`). Grants include the root’s subcommands and supplement ordinary player commands. Confirming the first save for an OP replaces their native OP. Clearing an existing selection revokes that player’s panel grants. A previously seen player can also receive selected commands directly via 按指令授权. Grant full operator access under Players → Lists → 管理员（OP）.

Install [FTB Ranks 2101.1.5 for NeoForge 1.21.1](https://www.curseforge.com/minecraft/mc-mods/ftb-ranks-forge/files/8878560) under the game’s `mods/` and copy `bridges/rank_bridge.js` to `kubejs/server_scripts/panel_rank_bridge.js`. For a fresh installation an empty `{}` in `defaultconfigs/ftbranks/ranks.snbt` gives new worlds a neutral template. Keep existing rank files on established installations. Restart the game normally once to load the mod. The panel reads the live command catalog and saves grants by UUID in the current world. Subsequent permission edits take effect online. New worlds have their own assignments. [FTB Ranks configuration](https://docs.feed-the-beast.com/mod-docs/1.21.1/mods/suite/Ranks/Configuration/)
