// 游戏线程直接读取名单，网页和面板进程都不参与玩家进服时的暂停。
const PanelChunkyUUID = Java.loadClass('java.util.UUID')
const PanelChunkyLevel = Java.loadClass('net.minecraft.world.level.storage.LevelResource')
const panelChunkySession = String(PanelChunkyUUID.randomUUID())
const panelChunkyDimension = 'minecraft:overworld'
const panelChunkyStatusFile = 'local/panel-chunky-status.json'
const panelChunkyRequestFile = 'local/panel-chunky-request.json'
const panelChunkyInstalled = Platform.isLoaded('chunky')
let panelChunky, panelChunkyWorld, panelChunkySave, panelChunkyFile, panelChunkyJob, panelChunkyTask
let panelChunkyPauseTarget = null, panelChunkyPercent = null, panelChunkyTicks = 0, panelChunkyEmpty = null, panelChunkyTicket = '', panelChunkyError = '', panelChunkyFault = ''

function panelChunkyActive() {
  return panelChunkyJob && ['waiting', 'running', 'pausing', 'paused'].includes(panelChunkyJob.phase)
}
function panelChunkySet(phase, detail) {
  if (panelChunkyJob.phase === phase && panelChunkyJob.detail === (detail || '')) return
  panelChunkyJob.phase = phase
  panelChunkyJob.detail = detail || ''
  JsonIO.write(panelChunkyFile, panelChunkyJob)
}
function panelChunkyInit(server) {
  panelChunkySave = String(server.getWorldPath(PanelChunkyLevel.ROOT).normalize().getFileName())
  if (!panelChunkyInstalled) return
  panelChunky = Java.loadClass('org.popcraft.chunky.ChunkyProvider').get()
  panelChunkyWorld = panelChunky.getServer().getWorld(panelChunkyDimension).orElseThrow()
  panelChunkyFile = 'local/panel-chunky-job-' + panelChunkySave + '.json'
  var old = JsonIO.read(panelChunkyFile)
  if (old) {
    panelChunkyJob = {id:String(old.get('id')), phase:String(old.get('phase')), detail:String(old.get('detail')),
      x:Number(old.get('x')), z:Number(old.get('z')), radius:Number(old.get('radius')), started:old.get('started') == true}
  }
}
function panelChunkyLive() {
  return panelChunky.getGenerationTasks().get(panelChunkyWorld.getName())
}
function panelChunkySaved() {
  return panelChunky.getTaskLoader().loadTask(panelChunkyWorld).orElse(null)
}
function panelChunkyMatches(task) {
  var s = task.getSelection(), j = panelChunkyJob
  return String(s.shape()) === 'circle' && s.centerX() === j.x && s.centerZ() === j.z &&
    s.radiusX() === j.radius && s.radiusZ() === j.radius
}
function panelChunkyOther() {
  if (panelChunkyLive()) return true
  var saved = panelChunkySaved()
  return saved && !saved.isCancelled()
}
function panelChunkyPause() {
  var live = panelChunkyLive()
  if (!live || !panelChunkyJob.started || (panelChunkyPauseTarget && panelChunkyPauseTarget === live)) return
  if (!panelChunkyMatches(live) || (panelChunkyTask && panelChunkyTask !== live)) {
    panelChunkySet('error', '主世界任务已被替换，面板已交还控制')
    return
  }
  if (panelChunky.getApi().pauseTask(panelChunkyDimension)) {
    panelChunkyPauseTarget = live
    panelChunkySet('pausing')
  }
}
function panelChunkyStep(server, backup) {
  var j = panelChunkyJob
  var occupied = server.getPlayerList().getPlayerCount() > 0
  if (occupied || backup) panelChunkyEmpty = null
  else if (panelChunkyEmpty === null) panelChunkyEmpty = Date.now()
  var quiet = !occupied && !backup && Date.now() - panelChunkyEmpty >= 60000
  var live = panelChunkyLive()
  if (live) {
    if (!j.started || !panelChunkyMatches(live) || (panelChunkyTask && panelChunkyTask !== live)) {
      panelChunkySet('error', '主世界已有其他 Chunky 任务，请先在游戏中处理')
      return
    }
    panelChunkyTask = live
    panelChunkyPercent = Number(live.getProgress().getPercentComplete())
    if (!quiet) panelChunkyPause()
    else if (j.phase !== 'pausing') panelChunkySet('running')
    return
  }
  panelChunkyPauseTarget = null
  if (j.started) {
    var saved = panelChunkySaved()
    if (!saved || !panelChunkyMatches(saved)) {
      panelChunkySet('error', '找不到原任务的进度，已停止自动续跑')
      return
    }
    panelChunkyPercent = 100 * Number(saved.getCount()) / Math.max(1, Number(saved.getChunkIterator().total()))
    if (saved.isCancelled()) {
      var finished = saved.getCount() >= saved.getChunkIterator().total() ||
        (panelChunkyTask && panelChunkyTask.getProgress().isComplete())
      panelChunkySet(finished ? 'done' : 'cancelled')
      return
    }
    panelChunkyTask = null
    if (!quiet) { panelChunkySet('paused'); return }
    if (!panelChunky.getApi().continueTask(panelChunkyDimension)) throw Error('Chunky 未能恢复已保存的任务')
  } else {
    if (!quiet) return
    if (panelChunkyOther()) throw Error('主世界已有其他 Chunky 任务')
    // 开始标记先落盘。中途断电且缺少 Chunky 检查点时，等待人工处理，避免从头再跑。
    j.started = true
    panelChunkySet('running')
    if (!panelChunky.getApi().startTask(panelChunkyDimension, 'circle', j.x, j.z, j.radius, j.radius, 'region')) {
      throw Error('Chunky 未接受这次预生成')
    }
  }
  panelChunkyTask = panelChunkyLive()
  panelChunkySet('running')
}
function panelChunkyRequest(req) {
  var action = String(req.get('action'))
  if (action === 'start-chunky') {
    if (panelChunkyActive() || panelChunkyOther()) throw Error('主世界已有预生成计划或未完成的 Chunky 任务')
    var x = Number(req.get('x')), z = Number(req.get('z')), radius = Number(req.get('radius'))
    if (![x,z,radius].every(Number.isSafeInteger) || radius < 1 || Math.max(Math.abs(x),Math.abs(z)) + radius > 29999984) {
      throw Error('中心和半径超出有效范围')
    }
    panelChunkyTask = null
    panelChunkyEmpty = null
    panelChunkyPercent = null
    panelChunkyJob = {id:panelChunkyTicket, x:x, z:z, radius:radius, started:false, phase:'', detail:''}
    panelChunkySet('waiting')
  } else if (action === 'cancel-chunky') {
    if (!panelChunkyActive() || String(req.get('id')) !== panelChunkyJob.id) throw Error('预生成计划已变化')
    if (panelChunkyJob.started) {
      var live = panelChunkyLive(), task = live || panelChunkySaved()
      if (!task || !panelChunkyMatches(task) || (live && panelChunkyTask && panelChunkyTask !== live)) {
        throw Error('原任务已被替换')
      }
      if (live) {
        if (!panelChunky.getApi().cancelTask(panelChunkyDimension)) throw Error('Chunky 未确认取消')
      } else if (!task.isCancelled()) panelChunky.getTaskLoader().cancelTask(panelChunkyWorld)
    }
    panelChunkySet('cancelled')
  } else throw Error('未知预生成操作')
}

PlayerEvents.loggedIn(event => {
  panelChunkyEmpty = null
  if (panelChunky && panelChunkyActive()) panelChunkyPause()
})
ServerEvents.tick(event => {
  if (++panelChunkyTicks % 20 !== 1) return
  var previousTicket = panelChunkyTicket, wasActive = panelChunkyActive(), backupId = ''
  try {
    if (!panelChunkySave) panelChunkyInit(event.server)
    if (panelChunkyWorld && !panelChunkyFault) {
      var req = JsonIO.read(panelChunkyRequestFile)
      if (req && String(req.get('ticket')) !== panelChunkyTicket && String(req.get('session')) === panelChunkySession &&
          String(req.get('world')) === panelChunkySave && Number(req.get('expires')) > Date.now()) {
        panelChunkyTicket = String(req.get('ticket'))
        panelChunkyError = ''
        try { panelChunkyRequest(req) } catch (err) { panelChunkyError = String(err) }
      }
      if (panelChunkyActive()) {
        var hold = JsonIO.read('local/panel-chunky-backup.json')
        if (hold && String(hold.get('world')) === panelChunkySave && Number(hold.get('expires')) > Date.now()) {
          backupId = String(hold.get('id'))
        }
        try { panelChunkyStep(event.server, !!backupId) } catch (err) {
          var current = panelChunkyLive()
          if (current && panelChunkyJob.started && current === panelChunkyTask) panelChunky.getApi().pauseTask(panelChunkyDimension)
          panelChunkySet('error', String(err))
        }
        if (backupId && panelChunkyLive()) backupId = ''
      }
    }
  } catch (err) { panelChunkyFault = String(err) }
  var state = {world:panelChunkySave, session:panelChunkySession, installed:panelChunkyInstalled,
    fault:panelChunkyFault, backup:backupId, ticket:panelChunkyTicket, error:panelChunkyError, job:panelChunkyJob || null}
  if (panelChunkyActive() && panelChunkyPercent !== null) state.percent = panelChunkyPercent
  if (panelChunkyActive() && panelChunkyEmpty !== null) {
    state.remaining = Math.max(0, Math.ceil((panelChunkyEmpty + 60000 - Date.now()) / 1000))
  }
  if (panelChunkyTicks % 100 === 1 || panelChunkyActive() || wasActive || panelChunkyTicket !== previousTicket) JsonIO.write(panelChunkyStatusFile, state)
})
