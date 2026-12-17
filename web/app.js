'use strict';
const $ = (id) => document.getElementById(id);
const key = location.hash.slice(1) || sessionStorage.getItem('session');
if (location.hash) {
  history.replaceState(null, '', '/');
  sessionStorage.setItem('session', key);
}
let snapshot,
  inFlight = false,
  ended = false,
  timer,
  toastId,
  pending;
function toast(s) {
  clearTimeout(toastId);
  $('toast').textContent = String(s);
  $('toast').hidden = false;
  toastId = setTimeout(() => ($('toast').hidden = true), 2800);
}
async function rpc(action, fields = {}) {
  const r = await fetch(action ? '/action' : '/status', {
    method: action ? 'POST' : 'GET',
    cache: 'no-store',
    headers: { 'Content-Type': 'application/json', 'X-Dock-Session': key || '' },
    body: action ? JSON.stringify({ action, ...fields }) : undefined,
  });
  const d = await r.json();
  if (!r.ok) throw Error(d || '请重新打开控制台');
  return d;
}
function modal(title, text, action) {
  $('subject').textContent = title;
  $('detail').textContent = text;
  pending = action;
  $('cancel').hidden = !action;
  $('confirm').textContent = action ? '继续' : '知道了';
  $('dialog').showModal();
}
$('cancel').onclick = () => $('dialog').close();
$('confirm').onclick = () => {
  const f = pending;
  pending = null;
  $('dialog').close();
  if (f) f();
};
$('dialog').onclose = () => {
  $('detail').textContent = '';
  pending = null;
};
async function copy(text) {
  if (!text) return;
  try {
    await navigator.clipboard.writeText(text);
    toast('已复制到剪贴板');
  } catch {
    modal('请长按或选中复制', text);
  }
}
function elapsed(s) {
  const n = Math.max(0, Math.floor((Date.now() - s) / 1000));
  return (
    (n >= 3600 ? Math.floor(n / 3600) + ' 小时 ' : '') +
    (n >= 60 ? Math.floor((n % 3600) / 60) + ' 分钟' : n + ' 秒')
  );
}
function paint(v) {
  const { running, busy, port, error } = v,
    loading = !!busy || inFlight;
  document.body.className = [running ? 'running' : '', error ? 'error' : '', loading ? 'busy' : ''].join(' ');
  $('state').textContent = ended
    ? '控制台已关闭'
    : busy
      ? {
          boot: '准备中',
          start: '启动中',
          restart: '重启中',
          stop: '停止中',
          check: '检查中',
          port: '保存中',
        }[busy] || '切换中'
      : running
        ? '运行中'
        : error
          ? '需要处理'
          : '已停止';
  $('uptime').textContent = running && v.started ? '已运行 ' + elapsed(v.started) : '';
  $('ver').textContent = 'v' + v.version;
  $('platform').textContent = v.platform;
  const url = 'http://127.0.0.1:' + port;
  $('address').textContent = port ? url + '/v1' : '尚未分配地址';
  $('copy-url').disabled = !port;
  $('background-row').hidden = !v.platform.startsWith('android');
  const known = typeof v.pluginsEnabled === 'boolean';
  const on = v.pluginsEnabled === true;
  if (!busy) {
    $('plugin-state').textContent = !known ? '无法读取配置' : !on ? '已关闭' :
      !running ? '已开启 · 内核已停止' : !v.panelEnabled ? '已开启 · 面板已关闭' : '已开启 · 仅安装可信插件';
    $('plugin-toggle').dataset.action = on ? 'plugins-off' : 'plugins-on';
    $('plugin-toggle').textContent = on ? '关闭' : '开启';
  }
  for (const [k, route] of Object.entries({ panel: 'login', siwc: 'oauth', plugins: 'plugins' })) {
    const a = $(k),
      ok = running && v.panelEnabled && !ended && (k !== 'plugins' || (on && !loading));
    if (ok) a.href = url + '/management.html#/' + route;
    else a.removeAttribute('href');
    a.setAttribute('aria-disabled', String(!ok));
    if (v.platform.startsWith('android')) a.target = '_self';
  }
  if (document.activeElement !== $('port') && (!$('port').dataset.edited || running))
    $('port').value = port || '';
  $('port').disabled = running || loading || ended;
  $('toggle').dataset.action = running ? 'stop' : 'start';
  $('toggle').textContent = running ? '停止内核' : '启动内核';
  $('toggle').className = 'btn ' + (running ? 'stop' : 'primary');
  const defs = {
    restart: !running,
    port: running,
    rollback: !v.previous,
    core: !v.canCore,
    panel: !v.canPanel,
    'plugins-on': !known,
    'plugins-off': !known,
  };
  for (const el of document.querySelectorAll('[data-action]'))
    el.disabled = ended || (el.dataset.action !== 'quit' && (loading || !!defs[el.dataset.action]));
  for (const el of document.querySelectorAll('[data-secret]')) el.disabled = ended || !v.core;
  $('check-label').textContent = busy === 'check' ? '正在查询' : '检查更新';
  for (const k of ['core', 'panel']) {
    const next = k === 'core' ? v.latestCore : v.latestPanel,
      newer = k === 'core' ? v.canCore : v.canPanel;
    $(k + '-ver').textContent = (v[k] || '准备中') + (newer ? ' → ' + next : next ? ' · 已是最新' : '');
    document.querySelector('[data-action="' + k + '"]').classList.toggle('upgrade', !!newer);
  }
  $('message').textContent = error || v.note || '本机服务';
  $('progress').hidden = v.percent < 0 || !busy;
  $('progress').value = v.percent;
}
function closeView(message) {
  ended = true;
  clearTimeout(timer);
  if (snapshot) paint({ ...snapshot, busy: '', running: false, error: '', note: message, percent: -1 });
  else {
    $('state').textContent = '连接中断';
    $('message').textContent = message;
  }
}
let fetching = false;
async function poll() {
  if (ended || fetching) return;
  clearTimeout(timer);
  fetching = true;
  try {
    const s = await rpc();
    if (!ended) {
      snapshot = s;
      paint(s);
    }
  } catch (e) {
    if (!ended) {
      $('state').textContent = '连接中断';
      $('message').textContent = '请从应用重新打开控制台';
      document.body.className = 'error';
    }
  } finally {
    fetching = false;
    if (!ended) timer = setTimeout(poll, snapshot?.busy ? 450 : 2200);
  }
}
async function act(k) {
  if (inFlight && k !== 'quit') return;
  const opts = k === 'port' ? { port: Number($('port').value) } : {};
  if (k === 'port' && (!Number.isInteger(opts.port) || opts.port < 1024 || opts.port > 65535)) {
    toast('请填写 1024 到 65535 之间的整数');
    return;
  }
  inFlight = true;
  if (snapshot) paint(snapshot);
  try {
    await rpc(k, opts);
    if (k === 'quit') {
      sessionStorage.removeItem('session');
      closeView('CPA Dock 已退出，可以关闭此页。');
      return;
    }
    if (k === 'port') delete $('port').dataset.edited;
  } catch (e) {
    toast(e.message);
  } finally {
    inFlight = false;
    if (!ended) poll();
  }
}
$('port').oninput = () => ($('port').dataset.edited = '1');
$('copy-url').onclick = () => copy($('address').textContent);
for (const b of document.querySelectorAll('[data-secret]'))
  b.onclick = async () => {
    try {
      await copy(await rpc(b.dataset.secret));
    } catch (e) {
      toast(e.message);
    }
  };
for (const b of document.querySelectorAll('[data-action]'))
  b.onclick = () => {
    const k = b.dataset.action;
    if (!snapshot) return;
    if (k === 'core' || k === 'panel' || k === 'rollback' || k === 'restore') {
      const label = {
        core: '安装内核 ' + snapshot.latestCore,
        panel: '安装管理面板 ' + snapshot.latestPanel,
        rollback: '回到 ' + snapshot.previous,
        restore: '使用随应用附带的内核和面板',
      }[k];
      modal(
        b.textContent,
        label +
          '。切换时会短暂重启并检查服务，失败时尝试恢复原版本。账号目录会保留。请先等待进行中的请求完成。',
        () => act(k),
      );
    } else if (k === 'plugins-on' || k === 'plugins-off') {
      const turnOn = k === 'plugins-on';
      modal(
        (turnOn ? '开启' : '关闭') + '插件系统',
        (turnOn
          ? '内核会加载已配置的原生插件。插件能接触请求和凭证，请确认目录中只有可信文件。'
          : '所有插件将停止工作，已有文件和设置会保留。') +
          (snapshot.running ? '\n\n内核将短暂重启，正在进行的请求会中断。' : '\n\n内核会短暂试启动，检查完成后保持停止。'),
        () => act(k),
      );
    } else if (k === 'quit') modal('退出 CPA Dock', '将同时停止本实例启动的内核。', () => act(k));
    else act(k);
  };
$('location').onclick = () =>
  snapshot &&
  modal('数据目录', snapshot.data + '\n\n配置文件与 OAuth 账号独立保存在这里。请勿公开分享该目录。');
$('help').onclick = () =>
  modal(
    '首次使用与 SIWC',
    '1. 复制初始管理密码，打开管理面板，填写密码并登录。已自行改过密码时请使用新密码。\n\n2. 在「OAuth 登录」添加自己的 Codex 账号，随后在「其他登录方式」里选择「绑定 SIWC」。此功能需要符合条件的本地文件型 Codex 账号。\n\n3. 在客户端填写上面的 API 地址和 API 密钥。管理密码仅供面板登录。\n\n本控制台使用独立配置。请在停止内核后从这里改端口，保持本机回环与 HTTP 设置。',
  );
if (!key) closeView('请双击启动器重新打开控制台');
else poll();
