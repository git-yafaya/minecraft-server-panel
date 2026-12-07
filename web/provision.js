'use strict';

// 创建和 Java 下载使用同一任务回执。取消与后续查询始终指向已经受理的任务。
async function provisionRequest(endpoint, body, signal) {
  const options = body === undefined ? {signal} : {
    method:'POST', headers:{'Content-Type':'application/json'}, body:JSON.stringify(body), signal
  };
  const response = await panelRequest('/api/provision/' + endpoint, options);
  if (!response.ok) {
    const data = await response.json().catch(() => ({}));
    throw Object.assign(Error(data.error || '操作失败，请重试'), {status:response.status});
  }
  const data = await response.json();
  signal?.throwIfAborted();
  return data;
}

function watchProvisionJob(id, update, report) {
  const query = '?' + new URLSearchParams({id});
  return new Promise((resolve, reject) => {
    let source, finished = false;
    function finish(job, error) {
      finished = true;
      source?.close();
      if (error) reject(error);
      else resolve(job);
    }
    function receive(job) {
      if (finished) return;
      if (job?.id !== id || !['running','done','error','cancelled'].includes(job.status)) {
        finish(null, Error('无法识别任务进度'));
        return;
      }
      update(job);
      if (job.status !== 'running') finish(job);
    }
    async function pollJob() {
      if (finished) return;
      try { receive(await provisionRequest('job' + query)); }
      catch (error) {
        if (error.status >= 400 && error.status < 500 && ![408,429].includes(error.status) || instanceStale || reloadingInstance) {
          finish(null, error);
          return;
        }
        report('进度连接中断，正在重连', true);
      }
      if (!finished) setTimeout(pollJob, 1000);
    }
    if (typeof EventSource === 'undefined') { void pollJob(); return; }
    function usePolling() {
      if (finished) return;
      if (source) { source.onmessage = source.onerror = null; source.close(); }
      void pollJob();
    }
    try {
      source = new EventSource('/api/provision/events' + query);
      source.onmessage = event => {
        try { receive(JSON.parse(event.data)); }
        catch { usePolling(); }
      };
      source.onerror = usePolling;
    } catch { usePolling(); }
  });
}

const provisionStages = {server:'下载服务端', java:'下载 Java', install:'安装', config:'写入配置'};
function makeProvisionProgress(host, stages) {
  const list = make('ol', undefined, 'provision-stages');
  const rows = stages.map(stage => {
    const row = make('li'), label = provisionStages[stage];
    const text = make('small','等待中'), bar = make('progress');
    bar.hidden = true;
    bar.setAttribute('aria-label', label + '进度');
    row.append(make('strong',label), text, bar);
    list.append(row);
    return {row, text, bar};
  });
  host.replaceChildren(list);
  return job => {
    const current = stages.indexOf(job.stage);
    rows.forEach(({row, text, bar}, i) => {
      const active = i === current && job.status === 'running';
      if (active) row.setAttribute('aria-current','step'); else row.removeAttribute('aria-current');
      let progress = '等待中';
      if (job.status === 'done' || i < current) progress = '已就绪';
      else if (i === current) progress = {running:'进行中', error:'失败', cancelled:'已取消'}[job.status];
      const download = active && ['java','server'].includes(stages[i]);
      if (download && (job.total > 0 || job.downloaded > 0 || job.speed > 0)) {
        progress = backupSize(job.downloaded || 0) + (job.total > 0 ? ' / ' + backupSize(job.total) : '') + ' · ' + backupSize(job.speed || 0) + '/s';
      }
      putMonitorText(text, progress);
      bar.hidden = !download || !(job.total > 0);
      if (!bar.hidden) { bar.max = job.total; bar.value = job.downloaded || 0; }
    });
  };
}

function startProvisionTask(endpoint, body, host, stages, report) {
  const paint = makeProvisionProgress(host, stages);
  const accepted = provisionRequest(endpoint, body).then(result => {
    if (!result?.id) throw Error('面板没有返回任务编号');
    return result.id;
  });
  const done = accepted.then(id => watchProvisionJob(id, job => {
    paint(job);
    if (job.status === 'running') report(provisionStages[job.stage] || '正在准备');
  }, report));
  return {done, cancel:async () => provisionRequest('cancel', {id:await accepted})};
}
