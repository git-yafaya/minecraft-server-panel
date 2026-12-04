// 服务端的 keepalive 延迟与当前连接一起采样，重连后使用新的端口。
const PanelGameRules = Java.loadClass('net.minecraft.world.level.GameRules')
const PanelLevelResource = Java.loadClass('net.minecraft.world.level.storage.LevelResource')
const PanelResourceLocation = Java.loadClass('net.minecraft.resources.ResourceLocation')
const panelWorldSettings = PanelResourceLocation.fromNamespaceAndPath('mc_panel', 'settings')

function panelExplosionProtection(server) {
  return server.getCommandStorage().get(panelWorldSettings).getBoolean('protectExplosionBlocks')
}

LevelEvents.afterExplosion(event => {
  if (panelExplosionProtection(event.getServer())) event.removeAllAffectedBlocks()
})

let panelTicks = 0
let panelSampleStart = null
ServerEvents.tick(event => {
  const now = Date.now()
  if (panelSampleStart === null || now < panelSampleStart) {
    panelSampleStart = now
    panelTicks = 0
    return
  }
  ++panelTicks
  const elapsed = now - panelSampleStart
  if (elapsed < 5000) return
  const tps = panelTicks * 1000 / elapsed
  panelSampleStart = now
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
    keepInventory: level.getGameRules().getBoolean(PanelGameRules.RULE_KEEPINVENTORY),
    protectExplosionBlocks: panelExplosionProtection(server),
    doFireTick: level.getGameRules().getBoolean(PanelGameRules.RULE_DOFIRETICK),
    mobGriefing: level.getGameRules().getBoolean(PanelGameRules.RULE_MOBGRIEFING),
    tps: tps,
    mspt: server.getAverageTickTimeNanos() / 1000000
  })
})
