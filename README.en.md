# Tensura server panel

[简体中文](README.md)

On the host Mac, double-click `启动面板.command` to open http://127.0.0.1:8765. The service listens on loopback and uses the Python 3 standard library. The Chengdu (Tencent Cloud) and Zaozhuang (SakuraFrp) game addresses each have a Copy button for use in Minecraft. Each route is checked on opening the panel and every minute thereafter. Use its speed-test button to refresh individually. The panel verifies the server name and reports the Minecraft Ping/Pong round-trip time from the Mac through the public relay, with a timestamp.

Server controls start the current world while the game is offline, stop it cleanly, or restart it with its existing settings. The panel stays available when the game is stopped. Segmented controls select log scrolling and keepInventory. Use Save rules to apply the latter.

Search or filter the latest 400 log lines, send Minecraft console commands, and grant or revoke operator privileges. The panel polls about every 1.5 seconds. Command output appears in the game log. In offline mode, someone using an operator's name can receive that operator's privileges.

The world card shows the current folder, view distance and simulation distance. The rule form displays the live default game mode, difficulty and keepInventory. Save rules applies the selection online and confirms the live values and world save. Enter distances from 3 to 32 and choose Save and restart to reload the current world. Players disconnect briefly during the restart. Confirming a new world stops the game and disconnects players. The panel starts a timestamped world using the existing server settings, enables keepInventory, waits for its first save, then moves the previous world to the Mac Trash. Progress and errors appear in the card.

Start the game with the macOS launcher in the adjacent `[1.21.1]新生异土服务端` directory. It uses the `tno-mc` screen session. Closing the browser leaves both services running. Stop just the panel with `screen -S tno-panel -X quit`.

The shortcuts query players, tick performance, difficulty, inventory retention, game time, world age and the allowlist. Select a preset to prepare a world save, time or weather change, game rule, announcement or player mode command. Player presets also support position and level queries and allowlist edits. Enter a name or choose an online player. Edit it and press Send to run it.

Run `python3 -m unittest -q` for tests or `python3 panel.py` to start the panel in the foreground.

The player list shows the game server's KeepAlive latency and identifies each relay from its active loopback connection. New logins can show a pending latency, and unmatched routes show as unknown. To redeploy the collector, copy `player_network.js` into the game's `kubejs/server_scripts/panel_player_network.js` and run `kubejs reload server-scripts` in the console. KubeJS updates `local/panel-player-network.json` and `local/panel-world-rules.json` about every five seconds. After 15 seconds without a fresh sample the panel falls back to the server list.
