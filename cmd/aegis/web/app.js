'use strict';

const $ = id => document.getElementById(id);
const dialog = $('pairing');
const input = $('text');
const drafts = new Map();
let state = { id: '', peers: [], contacts: [], messages: [] };
let active = '', sending = false, syncing = false, refreshing, toastTimer;
let qrURL, countdown, inviteVersion = 0;

const token = location.hash.slice(1) || sessionStorage.getItem('session');
if (location.hash) {
  history.replaceState(null, '', location.pathname);
  sessionStorage.setItem('session', token);
}

function notify(text) {
  $('toast').textContent = text;
  $('toast').hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { $('toast').hidden = true; }, 3200);
}

async function api(op, body) {
  const headers = { Authorization: 'Bearer ' + token };
  if (body instanceof ArrayBuffer) headers['Content-Type'] = 'image/png';
  else if (body) {
    headers['Content-Type'] = 'application/json';
    body = JSON.stringify(body);
  }
  const response = await fetch('/api/' + op, {
    method: op === 'state' ? 'GET' : 'POST', body, headers, redirect: 'error',
  });
  if (!response.ok) throw new Error(String(response.status));
  return op === 'invite' ? response.blob() : response.json();
}

function element(tag, text, cls) {
  const el = document.createElement(tag);
  el.textContent = text;
  if (cls) el.className = cls;
  return el;
}

function short(id) {
  return id.slice(0, 6) + '…' + id.slice(-7);
}

function sidebar(open) {
  $('sidebar').classList.toggle('open', open);
  $('shade').hidden = !open;
  $('show').setAttribute('aria-expanded', String(open));
  if (open) $('hide').focus();
}
$('show').onclick = () => sidebar(true);
$('hide').onclick = $('shade').onclick = () => sidebar(false);
document.addEventListener('keydown', e => {
  if (e.key === 'Escape' && !dialog.open) sidebar(false);
});

function conversation(id) {
  return state.messages.filter(m => m.From === id || m.To === id);
}

function renderList() {
  const query = $('filter').value.toLowerCase().trim();
  const list = $('list');
  list.replaceChildren();
  const last = new Map();
  for (const m of state.messages) last.set(m.From === state.id ? m.To : m.From, m.Text);
  for (const id of state.contacts) {
    if (!id.toLowerCase().includes(query) && !short(id).toLowerCase().includes(query)) continue;
    const button = element('button', '', 'contact' + (id === active ? ' selected' : ''));
    button.title = id;
    button.setAttribute('aria-pressed', String(id === active));
    const avatar = element('span', id.slice(-2).toUpperCase(), 'avatar');
    avatar.classList.toggle('online', state.peers.includes(id));
    const info = element('div', short(id));
    info.append(element('small', last.get(id) || '尚无消息'));
    button.append(avatar, info);
    button.onclick = () => {
      select(id);
      sidebar(false);
      input.focus();
    };
    list.append(button);
  }
  $('emptyList').hidden = list.childElementCount !== 0;
  $('emptyList').querySelector('p').textContent = query ? '没有匹配的会话' : '还没有会话';
}

function renderThread(switched) {
  const thread = $('thread');
  $('welcome').hidden = !!active;
  thread.hidden = $('composer').hidden = $('connection').hidden = $('copyPeer').hidden = !active;
  $('heading').querySelector('h1').textContent = active ? short(active) : '私密消息';
  if (!active) return;
  $('copyPeer').title = '复制好友 ID · ' + active;
  $('connection').textContent = state.peers.includes(active) ? '已连接' : '未连接';
  const messages = conversation(active);
  const bottom = thread.scrollHeight - thread.scrollTop - thread.clientHeight < 60;
  const scroll = thread.scrollTop;
  thread.replaceChildren();
  if (!messages.length) thread.append(element('p', '已安全配对，发送第一条消息吧。', 'prompt'));
  for (const m of messages) {
    thread.append(element('p', m.Text, m.From === state.id ? 'bubble mine' : 'bubble'));
  }
  thread.scrollTop = switched || bottom ? thread.scrollHeight : scroll;
}

function select(id) {
  if (active) drafts.set(active, input.value);
  active = id;
  input.value = drafts.get(id) || '';
  renderList();
  renderThread(true);
  ready();
}

function ready() {
  const offline = !$('warning').hidden || !state.id;
  for (const id of ['invite', 'importQR', 'add', 'copyMe']) $(id).disabled = offline;
  $('sync').disabled = offline || syncing;
  $('sendButton').disabled = offline || sending || !input.value.trim();
}

async function refresh() {
  if (refreshing) return refreshing;
  refreshing = api('state').then(next => {
    $('warning').hidden = true;
    if (JSON.stringify(next) === JSON.stringify(state)) return;
    const added = next.contacts.find(id => !state.contacts.includes(id));
    state = next;
    $('me').textContent = short(state.id);
    $('me').title = state.id;
    $('me').parentElement.previousElementSibling.classList.add('online');
    if (added && dialog.open && !$('share').hidden) {
      dialog.close();
      select(added);
      notify('已与好友配对');
    } else if (!state.contacts.includes(active)) {
      select(state.contacts[0] || '');
    } else {
      renderList();
      renderThread(false);
    }
  }).catch(err => {
    $('warning').textContent = err.message === '401' ?
      '请使用 Aegis 启动时显示的完整链接打开页面。' : '无法连接本机 Aegis，正在重试…';
    $('warning').hidden = false;
  }).finally(() => { refreshing = null; ready(); });
  return refreshing;
}

async function copy(id) {
  try {
    await navigator.clipboard.writeText(id);
    notify('设备 ID 已复制');
  } catch {
    window.prompt('请复制设备 ID', id);
  }
}
$('copyMe').onclick = () => copy(state.id);
$('copyPeer').onclick = () => copy(active);
$('filter').oninput = renderList;
input.oninput = ready;
input.onkeydown = e => {
  if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) {
    e.preventDefault();
    if (!$('sendButton').disabled) $('composer').requestSubmit();
  }
};

$('composer').onsubmit = async e => {
  e.preventDefault();
  const to = active, text = input.value;
  if (!to || sending || !text.trim()) return;
  if (new TextEncoder().encode(text).length > 16384) return notify('消息不能超过 16 KiB');
  sending = true;
  input.value = '';
  ready();
  try {
    const { via } = await api('send', { to, text });
    if (via === 'queued') notify('已在本机排队，稍后自动重试');
    else if (via === 'mailbox') notify('已存入加密邮箱，等待好友接收');
    else notify(via.includes('p2p-circuit') ? '已通过中继送达' : '消息已送达');
    await refresh();
    if (active === to) $('thread').scrollTop = $('thread').scrollHeight;
  } catch {
    if (active === to) input.value = text + input.value;
    else drafts.set(to, text + (drafts.get(to) || ''));
    notify('未确认发送结果，请先核对聊天记录');
  } finally {
    sending = false;
    ready();
  }
};

$('sync').onclick = async () => {
  syncing = true;
  ready();
  try {
    const stats = await api('sync');
    notify(stats.Pending ? '仍有 ' + stats.Pending + ' 条待发送' : '已同步消息');
  } catch {
    notify('同步失败，请检查连接');
  } finally {
    syncing = false;
    await refresh();
  }
};

function clearQR() {
  inviteVersion++;
  clearInterval(countdown);
  $('picture').removeAttribute('src');
  $('save').removeAttribute('href');
  if (qrURL) URL.revokeObjectURL(qrURL);
  qrURL = null;
  $('picture').hidden = $('save').hidden = true;
}

function pairError(message) {
  $('pairError').hidden = false;
  $('pairError').textContent = message;
}

async function openPair(generate) {
  if (dialog.open && generate === !$('share').hidden && $('renew').hidden) return;
  sidebar(false);
  clearQR();
  $('pairError').hidden = $('renew').hidden = true;
  $('share').hidden = !generate;
  $('receive').hidden = generate;
  $('generate').setAttribute('aria-pressed', String(generate));
  $('upload').setAttribute('aria-pressed', String(!generate));
  if (!dialog.open) dialog.showModal();
  if (!generate) return;
  $('clock').textContent = '正在生成…';
  const version = inviteVersion;
  const expires = Date.now() + 300000;
  try {
    const blob = await api('invite');
    if (version !== inviteVersion) return;
    qrURL = URL.createObjectURL(blob);
    $('save').href = $('picture').src = qrURL;
    $('picture').hidden = $('save').hidden = false;
    const tick = () => {
      const left = Math.ceil((expires - Date.now()) / 1000);
      if (left <= 0) {
        clearQR();
        $('clock').textContent = '邀请码已过期';
        $('renew').hidden = false;
        return;
      }
      $('clock').textContent = '仅可使用一次 · ' + Math.floor(left / 60) + ':' + String(left % 60).padStart(2, '0') + ' 后失效';
    };
    tick();
    countdown = setInterval(tick, 1000);
  } catch {
    if (version !== inviteVersion) return;
    $('clock').textContent = '无法生成二维码';
    $('renew').hidden = false;
  }
}

$('invite').onclick = $('generate').onclick = $('renew').onclick = () => openPair(true);
$('importQR').onclick = $('upload').onclick = $('add').onclick = () => openPair(false);
$('dismiss').onclick = () => dialog.close();
dialog.onclose = clearQR;
$('choose').onclick = () => $('file').click();
$('file').onchange = async () => {
  const file = $('file').files[0];
  if (!file) return;
  if (file.size > 4194304) {
    $('file').value = '';
    return pairError('图片大小不能超过 4 MiB');
  }
  $('pairError').hidden = true;
  $('choose').disabled = true;
  $('choose').querySelector('span').textContent = '正在配对…';
  try {
    const { id } = await api('pair', await file.arrayBuffer());
    dialog.close();
    await refresh();
    select(id);
    notify('配对成功');
  } catch {
    pairError('配对失败，请确认双方在线并使用有效的 PNG 邀请码。');
  } finally {
    $('file').value = '';
    $('choose').disabled = false;
    $('choose').querySelector('span').textContent = '选择 PNG 图片';
  }
};

ready();
refresh();
setInterval(() => { if (!document.hidden) refresh(); }, 2000);
document.addEventListener('visibilitychange', () => { if (!document.hidden) refresh(); });
