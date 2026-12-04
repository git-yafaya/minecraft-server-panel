// 服务端的 keepalive 延迟与当前连接一起采样，重连后使用新的端口。
const PanelGameRules = Java.loadClass('net.minecraft.world.level.GameRules')
const PanelLevelResource = Java.loadClass('net.minecraft.world.level.storage.LevelResource')
let panelTicks = 0
ServerEvents.tick(event => {
  if (++panelTicks < 100) return
  panelTicks = 0
  const players = []
  event.server.getPlayerList().getPlayers().forEach(player => {
    const listener = player.connection
    const peer = listener.getConnection().getRemoteAddress()
    const latency = listener.latency()
    players.push({
      name: String(player.getGameProfile().getName()),
      ms: latency > 0 ? latency : null,
      port: peer.getAddress().isLoopbackAddress() ? peer.getPort() : null
    })
  })
  JsonIO.write('local/panel-player-network.json', players)
  const server = event.server
  const level = server.overworld()
  JsonIO.write('local/panel-world-rules.json', {
    world: String(server.getWorldPath(PanelLevelResource.ROOT).normalize().getFileName()),
    mode: String(server.getDefaultGameType().getName()),
    difficulty: String(level.getDifficulty().getKey()),
    keepInventory: level.getGameRules().getBoolean(PanelGameRules.RULE_KEEPINVENTORY)
  })
})
