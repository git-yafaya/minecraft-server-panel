// 服务端的 keepalive 延迟与当前连接一起采样，重连后使用新的端口。
const PanelGameRules = Java.loadClass('net.minecraft.world.level.GameRules')
const PanelLevelResource = Java.loadClass('net.minecraft.world.level.storage.LevelResource')
const PanelResourceLocation = Java.loadClass('net.minecraft.resources.ResourceLocation')
const PanelNbtIo = Java.loadClass('net.minecraft.nbt.NbtIo')
const PanelNbtLimit = Java.loadClass('net.minecraft.nbt.NbtAccounter')
const panelWorldSettings = PanelResourceLocation.fromNamespaceAndPath('mc_panel', 'settings')

function panelExplosionProtection(server) {
  return server.getCommandStorage().get(panelWorldSettings).getBoolean('protectExplosionBlocks')
}

LevelEvents.afterExplosion(event => {
  if (panelExplosionProtection(event.getServer())) event.removeAllAffectedBlocks()
})

let panelFlightRequest = null
let panelSavedFlight = null
function panelReadSavedFlight(server) {
  const file = String(server.getWorldPath(PanelLevelResource.ROOT).normalize()) + '/data/command_storage_mc_panel.dat'
  const entry = PanelNbtIo.readCompressed(file, PanelNbtLimit.create(1048576))
    .getCompound('data').getCompound('contents').getCompound('settings')
  return entry.contains('allowFlight', 1) ? entry.getBoolean('allowFlight') : null
}

function panelApplyFlight(server) {
  const settings = server.getCommandStorage().get(panelWorldSettings)
  // 旧世界没有覆盖值时，沿用服务端启动时读取的 allow-flight。
  if (!settings.contains('allowFlight', 1)) {
    panelFlightRequest = null
    panelSavedFlight = server.isFlightAllowed()
    return
  }
  const allowed = settings.getBoolean('allowFlight')
  if (server.isFlightAllowed() !== allowed) server.setFlightAllowed(allowed)
  const changed = panelFlightRequest !== allowed
  if (!changed && panelSavedFlight === allowed) return
  panelFlightRequest = allowed
  // NeoForge 异步写入世界附属数据。只在设置变化后回读这一份 NBT，避免强制刷新区块。
  try {
    panelSavedFlight = panelReadSavedFlight(server)
  } catch (error) {
    panelSavedFlight = null
  }
  if (changed && panelSavedFlight !== allowed) server.overworld().getDataStorage().save()
}

let panelTicks = 0
let panelSampleStart = null
ServerEvents.tick(event => {
  const now = Date.now()
  if (panelSampleStart === null || now < panelSampleStart) {
    panelApplyFlight(event.server)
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
  panelApplyFlight(server)
  const level = server.overworld()
  JsonIO.write('local/panel-world-rules.json', {
    world: String(server.getWorldPath(PanelLevelResource.ROOT).normalize().getFileName()),
    mode: String(server.getDefaultGameType().getName()),
    difficulty: String(level.getDifficulty().getKey()),
    keepInventory: level.getGameRules().getBoolean(PanelGameRules.RULE_KEEPINVENTORY),
    allowFlight: server.isFlightAllowed(),
    savedAllowFlight: panelSavedFlight,
    protectExplosionBlocks: panelExplosionProtection(server),
    doFireTick: level.getGameRules().getBoolean(PanelGameRules.RULE_DOFIRETICK),
    mobGriefing: level.getGameRules().getBoolean(PanelGameRules.RULE_MOBGRIEFING),
    tps: tps,
    mspt: server.getAverageTickTimeNanos() / 1000000
  })
})
