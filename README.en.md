# Tensura server panel

[简体中文](README.md)

On the host Mac, double-click `启动面板.command` to open http://127.0.0.1:8765. The service listens on loopback and uses the Python 3 standard library. The Chengdu (Tencent Cloud) and Zaozhuang (SakuraFrp) game addresses each have a Copy button for use in Minecraft. Each route is checked on opening the panel and every minute thereafter. Use its speed-test button to refresh individually. The panel verifies the server name and reports the Minecraft Ping/Pong round-trip time from the Mac through the public relay, with a timestamp.

Use the top navigation to switch between the console, performance history, players and permissions, and world settings. The console groups logs with relay addresses and the online roster. Switching views preserves command drafts and unsaved settings.

**Performance history** samples TPS, mean tick time and Java resident memory every 15 seconds while the panel process runs, even with the browser closed. Samples are kept for 24 hours in `performance.sqlite3` next to the panel. Choose 15 minutes, one hour or one day. Click the chart or use the time slider to inspect an individual sample. The axis spans the recorded times and missing readings produce gaps. The table shows up to 20 of the latest Minecraft `Can't keep up!` warnings in the selected window, with seconds and ticks behind.

**Warning details** open when you select a warning row. The chart covers two minutes on each side and marks the warning time. The log shows up to five lines on each side, expandable to thirty. It reads the current log or its dated gzip archive and reports missing readings. Each warning has a direct link during the 24-hour retention period.

**Command favorites** are stored in the current browser. Type a command, open 指令收藏 and choose 收藏当前输入. Click a saved command to fill the console draft, then press 发送 to execute. 移除 deletes a favorite.

**Disconnect reasons.** Under 玩家与权限, open 掉线原因 in player activity. The panel reads server-reported disconnects from current and rotated game logs, keeps them locally for 24 hours, and shows the total and latest 30 records. Expand a record to see its original reason. Floating kicks link to the flight setting.

**Modded flight.** Enable 模组飞行兼容 in world rules and save to allow sustained hovering online. Survival flight abilities still come from gameplay. The current world retains the choice, and `allow-flight` in `server.properties` sets the startup default. A flight-only change saves world metadata and checks both the live flag and the persisted setting.

Server controls start the current world while the game is offline, stop it cleanly, or restart it with its existing settings. The panel stays available when the game is stopped. Segmented controls select log scrolling and keepInventory. Use Save rules to apply the latter.

The performance readout samples Java process resident memory (RSS), actual server ticks per second and mean tick processing time about every five seconds. Unavailable readings show a dash. Edit the initial and maximum Java heap in GiB under startup settings, then save and restart the same world, or save and start it when offline. The panel updates the standalone `-Xms` and `-Xmx` lines in `user_jvm_args.txt` (M/G units) alongside the configured distances. Other JVM arguments are preserved.

The environmental controls show the world's existing fire tick and mob griefing rules. Global explosion block protection starts off. When enabled, it clears block damage from standard NeoForge explosions while preserving entity damage. Save rules applies the choices live and persists them with the world. [KubeJS explosion event implementation](https://github.com/KubeJS-Mods/KubeJS/blob/2101/src/main/java/dev/latvian/mods/kubejs/level/ExplosionKubeEvent.java)

Search or filter the latest 400 log lines. Export logs downloads the rows matching both the search and severity filters as a UTF-8 `.log` file. Click a player name to find related log lines or prepare a console command for that player, including health, food level, dimension, and position. Press Send in the console to execute the draft. The players and permissions view shows the latest ten join or leave announcements in the same 400-line buffer. The panel polls about every 1.5 seconds. Command output appears in the game log. In offline mode, someone using an operator's name can receive that operator's privileges.

The world card shows the current folder, view distance and simulation distance. The rule form displays the live default game mode, difficulty and keepInventory. Save rules applies the selection online and confirms the live values and world save. Enter distances from 3 to 32 and choose Save and restart to reload the current world. Players disconnect briefly during the restart. Confirming a new world stops the game and disconnects players. The panel starts a timestamped world using the existing server settings, enables keepInventory, waits for its first save, then moves the previous world to the Mac Trash. Progress and errors appear alongside the server controls.

Start the game with the macOS launcher in the adjacent `[1.21.1]新生异土服务端` directory. It uses the `tno-mc` screen session. Closing the browser leaves both services running. Stop just the panel with `screen -S tno-panel -X quit`.

The shortcuts query players, tick performance, difficulty, inventory retention, game time, world age and the allowlist. Select a preset to prepare a world save, time or weather change, game rule, announcement or player mode command. Player presets also support position and level queries and allowlist edits. Enter a name or choose an online player. Edit it and press Send to run it.

Run `python3 -m unittest -q` and `node --test test_*.cjs` for tests or `python3 panel.py` to start the panel in the foreground.

The player list shows the game server's KeepAlive latency and identifies each relay from its active loopback connection. New logins can show a pending latency, and unmatched routes show as unknown. To redeploy the collector, copy `player_network.js` into the game's `kubejs/server_scripts/panel_player_network.js` and run `kubejs reload server-scripts` in the console. KubeJS updates `local/panel-player-network.json` and `local/panel-world-rules.json` about every five seconds. After 15 seconds without a fresh sample the panel falls back to the server list.

**Per-player command grants.** Open 指令权限 next to a player, select command roots, then save. Aliases share their canonical command (e.g. `/tp` and `/teleport`). Grants include the root’s subcommands and supplement ordinary player commands. Confirming the first save for an OP replaces their native OP. Clearing an existing selection revokes that player’s panel grants. A previously seen player can also receive selected commands directly via 按指令授权. 授予 OP grants full operator access.

Install [FTB Ranks 2101.1.5 for NeoForge 1.21.1](https://www.curseforge.com/minecraft/mc-mods/ftb-ranks-forge/files/8878560) under the game’s `mods/` and copy `rank_bridge.js` to `kubejs/server_scripts/panel_rank_bridge.js`. For a fresh installation an empty `{}` in `defaultconfigs/ftbranks/ranks.snbt` gives new worlds a neutral template. Keep existing rank files on established installations. Restart the game normally once to load the mod. The panel reads the live command catalog and saves grants by UUID in the current world. Subsequent permission edits take effect online. New worlds have their own assignments. [FTB Ranks configuration](https://docs.feed-the-beast.com/mod-docs/1.21.1/mods/suite/Ranks/Configuration/)
