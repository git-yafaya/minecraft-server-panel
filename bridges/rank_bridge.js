// requires: ftbranks
const PanelRankAPI = Java.loadClass('dev.ftb.mods.ftbranks.api.FTBRanksAPI')
const PanelRankImpl = Java.loadClass('dev.ftb.mods.ftbranks.impl.FTBRanksAPIImpl')
const PanelRankNodes = Java.loadClass('dev.ftb.mods.ftbranks.impl.FTBRanksCommandManager')
const PanelRankValue = Java.loadClass('dev.ftb.mods.ftbranks.api.PermissionValue')
const PanelRankSnbt = Java.loadClass('dev.ftb.mods.ftblibrary.snbt.SNBT')
const PanelRankUUID = Java.loadClass('java.util.UUID')
const PanelRankProfile = Java.loadClass('com.mojang.authlib.GameProfile')
const PanelRankLevel = Java.loadClass('net.minecraft.world.level.storage.LevelResource')
const panelRankSession = String(PanelRankUUID.randomUUID())
const panelRankOwner = 'mc_panel.owner_name'
let panelRankTick = 0
let panelRankLast = ''
let panelRankNodeManager, panelRankCommands

function panelRankCatalog(server) {
  const manager = PanelRankNodes.INSTANCE
  if (manager === panelRankNodeManager && panelRankCommands) return panelRankCommands
  const catalog = Object.create(null)
  server.getCommands().getDispatcher().getRoot().getChildren().forEach(node => {
    const alias = String(node.getName())
    const predicate = manager.commandMap.get('command.' + alias)
    if (!predicate) return
    const match = /^command\.([^.\s/]+)$/.exec(String(predicate.getNodeName()))
    if (!match) return
    const root = match[1]
    if (!Object.prototype.hasOwnProperty.call(catalog, root)) catalog[root] = []
    if (root !== alias) catalog[root].push(alias)
  })
  panelRankCommands = catalog
  panelRankNodeManager = manager
  return panelRankCommands
}

function panelRankGrants(rank) {
  const commands = []
  if (rank) rank.getPermissions().forEach(key => {
    const match = /^command\.([^.\s/]+)$/.exec(String(key))
    if (match && rank.getPermission(key).asBooleanOrFalse()) commands.push(match[1])
  })
  return commands.sort()
}

function panelRankWrite(rank, commands) {
  panelRankGrants(rank).forEach(cmd => {
    if (!commands.includes(cmd)) rank.setPermission('command.' + cmd, null)
  })
  commands.forEach(cmd => rank.setPermission('command.' + cmd, PanelRankValue.parse('true')))
}

function panelRankSnapshot(server, world) {
  const manager = PanelRankAPI.manager()
  const members = []
  manager.getAllRanks().forEach(rank => {
    const id = String(rank.getId())
    if (!/^panel_[a-f0-9]{32}$/.test(id)) return
    const name = String(rank.getPermission(panelRankOwner).asString().orElse(''))
    if (!name) return
    const uuid = id.slice(6).replace(/^(........)(....)(....)(....)(............)$/, '$1-$2-$3-$4-$5')
    const profile = new PanelRankProfile(PanelRankUUID.fromString(uuid), name)
    if (manager.getAddedRanks(profile).contains(rank)) members.push({uuid: uuid, name: name, commands: panelRankGrants(rank)})
  })
  JsonIO.write('local/panel-ranks.json', {session: panelRankSession, world: world, catalog: panelRankCatalog(server), members: members})
}

function panelRankFlush(server, world, rank, uuid, commands, assigned) {
  PanelRankImpl.worldSaved(server.overworld())
  const dir = world + '/serverconfig/ftbranks/'
  const definitions = PanelRankSnbt.read(dir + 'ranks.snbt')
  const players = PanelRankSnbt.read(dir + 'players.snbt')
  const id = String(rank.getId())
  if (!definitions || !players || !definitions.contains(id)) throw Error('无法确认 FTB Ranks 已写入存档')
  const saved = definitions.getCompound(id)
  const savedCommands = []
  saved.getAllKeys().forEach(key => {
    const match = /^command\.([^.\s/]+)$/.exec(String(key))
    if (match && saved.getBoolean(key)) savedCommands.push(match[1])
  })
  if (JSON.stringify(savedCommands.sort()) !== JSON.stringify(commands) ||
      players.getCompound(uuid).getCompound('ranks').contains(id) !== assigned) throw Error('存盘校验失败')
}

function panelRankApply(server, world, request) {
  const manager = PanelRankAPI.manager(), list = server.getPlayerList()
  const uuid = String(request.get('uuid')), name = String(request.get('name'))
  const profile = new PanelRankProfile(PanelRankUUID.fromString(uuid), name)
  const id = 'panel_' + uuid.replace(/-/g, '')
  let rank = manager.getRank(id).orElse(null)
  if (rank && (!rank.getCondition().isDefaultCondition() || rank.getPermission(panelRankOwner).asString().isEmpty()))
    throw Error('同名 FTB 身份组已被其他配置使用')
  const assigned = !!rank && manager.getAddedRanks(profile).contains(rank)
  const previous = panelRankGrants(rank)
  const op = list.getOps().get(profile)
  const expected = JSON.parse(String(request.get('previous')))
  if ((op ? Number(op.getLevel()) : null) !== expected[0] ||
      JSON.stringify(assigned ? previous : null) !== JSON.stringify(expected[1])) throw Error('该玩家的权限刚刚发生变化，请重新打开')
  const commands = []
  const catalog = panelRankCatalog(server)
  request.get('commands').forEach(cmd => {
    cmd = String(cmd)
    if (!Object.prototype.hasOwnProperty.call(catalog, cmd)) throw Error('指令列表已变化，请刷新')
    commands.push(cmd)
  })
  commands.sort()
  if (!rank && !commands.length) throw Error('请选择至少一条指令')
  if (!rank) {
    rank = manager.createRank(id, 1, false)
    rank.setPermission(panelRankOwner, PanelRankValue.parse('"' + name + '"'))
  }
  try {
    panelRankWrite(rank, commands)
    if (commands.length) rank.add(profile)
    else rank.remove(profile)
    // 先确认持久化，再交还原生 OP，写盘失败时保留原权限。
    panelRankFlush(server, world, rank, uuid, commands, commands.length > 0)
  } catch (err) {
    panelRankWrite(rank, previous)
    if (assigned) rank.add(profile)
    else rank.remove(profile)
    PanelRankImpl.worldSaved(server.overworld())
    throw err
  }
  if (op) list.deop(profile)
  const player = list.getPlayer(profile.getId())
  if (player) server.getCommands().sendCommands(player)
}

ServerEvents.tick(event => {
  if (++panelRankTick % 20 !== 0) return
  const server = event.server
  const world = String(server.getWorldPath(PanelRankLevel.ROOT).normalize().getFileName())
  const req = JsonIO.read('local/panel-rank-request.json')
  const ticket = req && String(req.get('ticket'))
  if (ticket && ticket !== panelRankLast && String(req.get('session')) === panelRankSession &&
      String(req.get('world')) === world && Date.now() < Number(req.get('expires'))) {
    panelRankLast = ticket
    let error = ''
    try { panelRankApply(server, world, req) } catch (err) { error = String(err) }
    panelRankSnapshot(server, world)
    JsonIO.write('local/panel-rank-result.json', {ticket: ticket, error: error})
  } else if (panelRankTick % 80 === 0 || panelRankTick === 20) {
    panelRankSnapshot(server, world)
  }
})
