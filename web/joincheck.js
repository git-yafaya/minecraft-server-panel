'use strict';

const coreVersions = [['minecraft','Minecraft','mcVersion'], ['neoforge','NeoForge','neoForgeVersion'], ['forge','Forge','forgeVersion']];

function readClientLog(text) {
  const mods = new Map(), channels = new Map(), loader = new Map();
  let inList = false, complete = false;
  for (const line of text.split(/\r?\n/)) {
    if (line.trim() === 'Mod List:') { mods.clear(); inList = true; complete = false; continue; }
    if (inList) {
      const row = line.match(/^\s+(.+?)\s+(\S+)\s+\(([a-z][a-z0-9_]+)\)\s*$/);
      if (row) { mods.set(row[3], {name:row[1], version:row[2]}); continue; }
      if (line.startsWith('[')) { inList = false; complete = mods.has('minecraft') && (mods.has('neoforge') || mods.has('forge')); }
    }
    if (line.includes('ModLauncher running: args')) {
      for (const [id, , key] of coreVersions) {
        const match = line.match(new RegExp('--fml\\.' + key + '[,=\\s]+([\\w.+-]+)', 'i'));
        if (match) loader.set(id, match[1]);
      }
    }
    const match = line.match(/(?:Channel\s*\[|Received a modded payload\s+|No registration for payload\s+)([a-z0-9_.-]+:[a-z0-9_./-]+)/i);
    if (match && /failed to connect|disconnecting|refusing to decode|连接失败/i.test(line)) {
      let reason = '网络通道协商失败';
      if (/missing on the server side|failure\.missing\.client\.server|服务端缺少|服务器缺少/i.test(line)) reason = '服务端缺少客户端要求的通道';
      else if (/missing on the client side|failure\.missing\.server\.client|客户端缺少/i.test(line)) reason = '客户端缺少服务端要求的通道';
      else if (/version|版本/i.test(line)) reason = '网络通道版本不匹配';
      channels.set(match[1], reason);
    }
  }
  return {mods, channels, loader, complete};
}

// 只读取目录索引和模组元数据，跳过贴图、类文件等大型内容。
async function jarManifest(file) {
  const bytes = async (offset, length) => new DataView(await file.slice(offset, offset + length).arrayBuffer());
  const tail = await bytes(Math.max(0, file.size - 65557), 65557);
  let end = tail.byteLength - 22;
  while (end >= 0 && !(tail.getUint32(end, true) === 0x06054b50 &&
      end + 22 + tail.getUint16(end + 20, true) === tail.byteLength)) end--;
  if (end < 0) throw Error('JAR 目录损坏');
  const size = tail.getUint32(end + 12, true), offset = tail.getUint32(end + 16, true);
  if (size > 32 * 1024 * 1024 || offset + size > file.size) throw Error('不支持的 JAR 目录');
  const catalog = await bytes(offset, size), names = new Map(), decoder = new TextDecoder();
  const toml = 'META-INF/neoforge.mods.toml', forge = 'META-INF/mods.toml', fabric = 'fabric.mod.json', mf = 'META-INF/MANIFEST.MF';
  for (let pos = 0; pos < size;) {
    if (pos + 46 > size || catalog.getUint32(pos, true) !== 0x02014b50) throw Error('JAR 索引无效');
    const length = catalog.getUint16(pos + 28, true);
    const name = decoder.decode(new Uint8Array(catalog.buffer, pos + 46, length));
    if ([toml, forge, fabric, mf].includes(name)) names.set(name, pos);
    pos += 46 + length + catalog.getUint16(pos + 30, true) + catalog.getUint16(pos + 32, true);
  }
  async function read(name) {
    const pos = names.get(name), start = catalog.getUint32(pos + 42, true);
    const length = catalog.getUint32(pos + 20, true), plain = catalog.getUint32(pos + 24, true);
    if (Math.max(length, plain) > 1024 * 1024) throw Error('模组描述过大');
    const header = await bytes(start, 30);
    if (header.getUint32(0, true) !== 0x04034b50) throw Error('无效的文件头');
    const from = start + 30 + header.getUint16(26, true) + header.getUint16(28, true);
    if (from + length > file.size) throw Error('不完整的 JAR');
    const data = file.slice(from, from + length), method = catalog.getUint16(pos + 10, true);
    if (method === 0 && length === plain) return data.text();
    if (method !== 8) throw Error('不支持的压缩方式');
    const reader = data.stream().pipeThrough(new DecompressionStream('deflate-raw')).getReader();
    const output = new Uint8Array(plain);
    let used = 0;
    try {
      for (;;) {
        const {value, done} = await reader.read();
        if (done) break;
        output.set(value, used);
        used += value.length;
      }
    } finally { await reader.cancel(); }
    if (used !== plain) throw Error('模组描述不完整');
    return decoder.decode(output);
  }
  if (names.has(toml) || names.has(forge)) {
    const text = await read(names.has(toml) ? toml : forge);
    const manifest = names.has(mf) ? (await read(mf)).replace(/\r?\n /g, '') : '';
    const jarVersion = manifest.match(/^Implementation-Version:[ \t]*(.+?)\s*$/mi)?.[1];
    const mods = [];
    let mod = null;
    for (const line of text.replace(/'''[\s\S]*?'''|"""[\s\S]*?"""/g, '""').split(/\r?\n/)) {
      if (/^\s*\[/.test(line)) {
        mod = /^\s*\[\[mods\]\]\s*(?:#.*)?$/.test(line) ? {} : null;
        if (mod) mods.push(mod);
      } else if (mod) {
        const item = line.match(/^\s*(modId|version|displayName)\s*=\s*(["'])(.*?)\2\s*(?:#.*)?$/);
        if (item) mod[item[1]] = item[3];
      }
    }
    return mods.filter(m => /^[a-z][a-z0-9_]+$/.test(m.modId)).map(m => ({
      id:m.modId, name:m.displayName || m.modId,
      version:m.version === '${file.jarVersion}' ? jarVersion || null :
        m.version?.includes('${') ? null : m.version || null
    }));
  }
  if (names.has(fabric)) {
    const m = JSON.parse(await read(fabric));
    if (typeof m.id === 'string' && /^[a-z][a-z0-9_-]+$/.test(m.id)) {
      return [{id:m.id, name:typeof m.name === 'string' ? m.name : m.id, version:typeof m.version === 'string' ? m.version : null}];
    }
  }
  return [];
}

function compareClient(server, log, jars) {
  const present = log.complete ? log.mods : new Map([...log.mods, ...jars]);
  const differences = [], serverOnly = [], clientOnly = [], unknown = [];
  const core = new Set(coreVersions.map(([id]) => id));
  for (const [id, row] of present) {
    if (core.has(id)) continue;
    if (!Object.hasOwn(server, id)) { clientOnly.push(row.name + '（' + id + '）'); continue; }
    if (!row.version) unknown.push(id);
    else if (row.version !== server[id].version) differences.push(id + ' · 客户端 ' + row.version + ' · 服务端 ' + server[id].version);
  }
  if (log.complete || jars.size) {
    for (const [id, row] of Object.entries(server)) {
      if (!present.has(id) && !core.has(id)) serverOnly.push(row.name + '（' + id + '）');
    }
  }
  const versions = [], coreMismatch = [];
  for (const [id, label] of coreVersions.filter(([id]) => Object.hasOwn(server, id))) {
    const actual = log.mods.get(id)?.version || log.loader.get(id);
    if (id !== 'minecraft' && !actual) {
      const other = coreVersions.find(([key]) => key !== 'minecraft' && key !== id && (log.mods.has(key) || log.loader.has(key)));
      if (other) {
        versions.push('加载器 · 客户端 ' + other[1] + ' · 服务端 ' + label);
        coreMismatch.push('加载器');
        continue;
      }
    }
    versions.push(label + ' · 客户端 ' + (actual || '未读到') + ' · 服务端 ' + server[id].version);
    if (actual && actual !== server[id].version) coreMismatch.push(label);
  }
  const channels = [...log.channels].map(([id, reason]) => id + ' · ' + reason);
  return {versions, coreMismatch, channels, differences, serverOnly, clientOnly, unknown};
}

function startJoinCheck() {
  const el = id => document.getElementById(id), base = JSON.parse(el('baseline').textContent);
  const title = base.identity.name + ' · 进服自检';
  el('checkTitle').textContent = document.title = title;
  const copyTimers = new WeakMap();
  async function copyText(button, text, label, fallback) {
    clearTimeout(copyTimers.get(button));
    el('copyFeedback').textContent = '';
    try {
      await navigator.clipboard.writeText(text);
      button.textContent = '已复制 ✓';
    } catch {
      fallback();
      button.textContent = '已选中，请手动复制';
    }
    el('copyFeedback').textContent = button.textContent;
    copyTimers.set(button, setTimeout(() => { button.textContent = label; }, 2400));
  }
  if (base.entries?.length) {
    el('entryHeading').textContent = base.entryTitle;
    for (const {name, provider, address, note} of base.entries) {
      const item = document.createElement('li'), code = document.createElement('code');
      code.textContent = address;
      item.append([name, provider].filter(Boolean).join(' · ') + ' · ', code);
      const copy = document.createElement('button');
      copy.type = 'button'; copy.className = 'copy-address'; copy.textContent = '复制地址';
      copy.setAttribute('aria-label', '复制「' + name + '」的联机地址');
      copy.onclick = () => copyText(copy,address,'复制地址',() => {
        const range = document.createRange(); range.selectNodeContents(code);
        const selection = window.getSelection(); selection.removeAllRanges(); selection.addRange(range);
      });
      item.append(copy);
      if (note) { const hint = document.createElement('small'); hint.textContent = note; item.append(hint); }
      el('entryAddresses').append(item);
    }
    el('publicEntries').hidden = false;
  }
  const server = base.mods;
  setPlatformVersion(el('baselineSoftware'), base.identity);
  el('baselineInfo').append(' · 清单导出于 ' + new Date(base.exported).toLocaleString('zh-CN'));
  let generation = 0, report = '';
  function group(label, rows, open) {
    if (!rows.length) return;
    const box = document.createElement('details'), title = document.createElement('summary'), list = document.createElement('ul');
    title.textContent = label + '（' + rows.length + '）'; box.open = open;
    for (const line of rows) { const li = document.createElement('li'); li.textContent = line; list.append(li); }
    box.append(title, list); el('result').append(box);
  }
  async function inspect() {
    const run = ++generation, logFile = el('clientLog').files[0];
    const files = [...el('clientMods').files].filter(f => /\.jar$/i.test(f.name) &&
      (!f.webkitRelativePath || f.webkitRelativePath.split('/').length === 2));
    const status = el('status');
    el('result').replaceChildren(); el('copy').hidden = el('manualCopy').hidden = true;
    status.className = '';
    clearTimeout(copyTimers.get(el('copy')));
    el('copy').textContent = '复制检查摘要';
    if (!logFile && !files.length) { status.textContent = '请选择日志或含有顶层 JAR 的 mods 文件夹。'; return; }
    status.textContent = '正在读取本地文件……';
    const jars = new Map(), unrecognized = [], duplicates = [];
    try {
      let logText = '';
      if (logFile) {
        // 大日志取启动清单和最新的连接记录，避免整份日志常驻内存。
        const span = 8 * 1024 * 1024;
        logText = logFile.size <= 2 * span ? await logFile.text() :
          (await logFile.slice(0, span).text()) + '\n[...]\n' + (await logFile.slice(-span).text());
      }
      const log = readClientLog(logText);
      for (const [i, file] of files.entries()) {
        if (run !== generation) return;
        status.textContent = '正在读取模组 ' + (i + 1) + ' / ' + files.length;
        try {
          const rows = await jarManifest(file);
          if (!rows.length) unrecognized.push(file.name);
          for (const row of rows) {
            if (jars.has(row.id)) duplicates.push(row.id);
            jars.set(row.id, row);
          }
        } catch { unrecognized.push(file.name); }
      }
      if (run !== generation) return;
      const r = compareClient(server, log, jars);
      const scope = log.complete ? '已对照日志中 ' + log.mods.size + ' 项加载记录。' :
        '未读到完整的客户端加载清单。' + (jars.size ? '目录识别到 ' + jars.size + ' 项顶层模组。' : '可选择本次游戏的 latest.log。');
      let headline = r.channels.length ? '日志记录了 ' + r.channels.length + ' 个握手失败通道。' :
        r.coreMismatch.length ? r.coreMismatch.join('、') + ' 版本不同。' :
        r.differences.length ? '有 ' + r.differences.length + ' 个模组 ID 相同，但版本不同。' :
        duplicates.length ? '所选目录包含重复的模组 ID。' :
        log.complete ? '已读记录中未发现握手失败或同 ID 版本差异。' : '已完成可读取部分的检查。';
      status.textContent = headline + scope;
      status.classList.toggle('problem', Boolean(r.channels.length || r.coreMismatch.length || r.differences.length || duplicates.length));
      group('握手失败通道', r.channels, true);
      group('游戏与加载器版本', r.versions, true);
      group('同 ID 的版本差异', r.differences, true);
      group('仅在客户端识别到', r.clientOnly, false);
      group(log.complete ? '仅在服务端加载清单中' : '服务端已加载、所选顶层 JAR 中未识别（含内置组件）', r.serverOnly, false);
      group('目录内重复的模组 ID', duplicates, true);
      group('未识别版本的模组', r.unknown, false);
      group('未识别的 JAR', unrecognized, false);
      const help = document.createElement('p');
      help.textContent = '单端模组和内置组件可以不同。遇到通道错误时，请按通道名前的模组 ID 核对双方整合包。';
      el('result').append(help);
      report = [title, headline + scope, ...r.versions, ...r.channels, ...r.differences, ...duplicates.map(id => '重复模组 ID · ' + id),
        '仅见于客户端清单：' + r.clientOnly.length + ' 项',
        log.complete ? '仅见于服务端清单：' + r.serverOnly.length + ' 项' : '服务端独有项未核对'].join('\n');
      el('copy').hidden = false;
    } catch {
      if (run === generation) { status.className = 'problem'; status.textContent = '读取失败，请重新选择本次游戏的日志或 mods 文件夹。'; }
    }
  }
  el('clientLog').onchange = el('clientMods').onchange = inspect;
  el('copy').onclick = () => copyText(el('copy'), report, '复制检查摘要', () => {
    const field = el('manualCopy'); field.hidden = false; field.value = report; field.focus(); field.select();
  });
}

if (typeof document !== 'undefined') startJoinCheck();
if (typeof module !== 'undefined') module.exports = {readClientLog, jarManifest, compareClient};
