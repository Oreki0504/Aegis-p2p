'use strict';

const $ = id => document.getElementById(id);
const dialog = $('pairing');
const aliasDialog = $('aliasDialog');
const input = $('text');
const drafts = new Map();
let state = { id: '', peers: [], contacts: [], messages: [], aliases: {} };
let active = '', sending = false, syncing = false, refreshing, toastTimer;
let qrURL, inviteCode = '', countdown, inviteVersion = 0;

const TEXT = document.documentElement.lang.startsWith('zh') ? {
  noMessages: '尚无消息',
  noMatch: '无匹配联系人',
  noChats: '暂无会话',
  defaultTitle: '点对点会话',
  copyPeerTitle: '复制好友 ID · ',
  aliasInvalid: '请输入单行备注，最多 32 个字符。',
  aliasFailed: '保存失败，请检查本机连接后重试。',
  aliasSaved: '备注已保存',
  aliasRemoved: '备注已清除',
  connected: '已连接',
  disconnected: '未连接',
  firstPrompt: '已安全配对，发送第一条消息吧。',
  pairedToast: '已与好友配对',
  authWarning: '请使用 Aegis 启动时显示的完整链接打开页面。',
  offlineWarning: '无法连接本机 Aegis，正在重试…',
  copiedToast: '设备 ID 已复制',
  codeCopiedToast: '一次性配对码已复制',
  copyPrompt: '请复制设备 ID',
  copyCodePrompt: '请复制一次性配对码',
  tooLongToast: '消息不能超过 16 KiB',
  queuedToast: '已在本机排队，稍后自动重试',
  mailboxToast: '已存入加密邮箱，等待好友接收',
  relayedToast: '已通过中继送达',
  deliveredToast: '消息已送达',
  sendUncertain: '未确认发送结果，请先核对聊天记录',
  syncPending: n => '仍有 ' + n + ' 条待发送',
  syncedToast: '已同步消息',
  syncFailed: '同步失败，请检查连接',
  generating: '正在生成…',
  expired: '邀请码已过期',
  countdown: (m, s) => '仅可使用一次 · ' + m + ':' + s + ' 后失效',
  qrFailed: '无法生成二维码',
  imgTooLarge: '图片大小不能超过 4 MiB',
  pairing: '正在配对…',
  pairSuccess: '配对成功',
  pairFailed: '配对失败，请确认双方在线且邀请未过期。',
  choosePng: '选择 PNG 图片',
} : {
  noMessages: 'No messages yet',
  noMatch: 'No matching contacts',
  noChats: 'No active sessions',
  defaultTitle: 'Direct Session',
  copyPeerTitle: 'Copy contact ID · ',
  aliasInvalid: 'Use one line of up to 32 characters.',
  aliasFailed: 'Could not save. Check your connection to Aegis and try again.',
  aliasSaved: 'Nickname saved',
  aliasRemoved: 'Nickname removed',
  connected: 'Connected',
  disconnected: 'Offline',
  firstPrompt: 'Paired securely. Send your first message.',
  pairedToast: 'Paired with contact',
  authWarning: 'Open this page using the full URL printed by Aegis at startup.',
  offlineWarning: 'Cannot reach local Aegis process, retrying...',
  copiedToast: 'Device ID copied',
  codeCopiedToast: 'One-time invite code copied',
  copyPrompt: 'Copy device ID',
  copyCodePrompt: 'Copy one-time invite code',
  tooLongToast: 'Message cannot exceed 16 KiB',
  queuedToast: 'Queued locally, will retry automatically',
  mailboxToast: 'Stored in encrypted mailbox for offline delivery',
  relayedToast: 'Delivered via relay',
  deliveredToast: 'Message delivered',
  sendUncertain: 'Delivery unconfirmed, check chat history first',
  syncPending: n => n + ' pending message(s) remaining',
  syncedToast: 'Messages synchronized',
  syncFailed: 'Sync failed, check connection',
  generating: 'Generating...',
  expired: 'Invitation expired',
  countdown: (m, s) => 'Single use · expires in ' + m + ':' + s,
  qrFailed: 'Cannot generate QR code',
  imgTooLarge: 'Image size cannot exceed 4 MiB',
  pairing: 'Pairing...',
  pairSuccess: 'Pairing complete',
  pairFailed: 'Pairing failed. Ensure both peers are online and the invite is valid.',
  choosePng: 'Select PNG File',
};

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
  else if (typeof body === 'string') headers['Content-Type'] = 'text/plain';
  else if (body) {
    headers['Content-Type'] = 'application/json';
    body = JSON.stringify(body);
  }
  const response = await fetch('/api/' + op, {
    method: op === 'state' ? 'GET' : 'POST', body, headers, redirect: 'error',
  });
  if (!response.ok) throw new Error(String(response.status));
  if (op === 'invite') {
    return { code: response.headers.get('X-Aegis-Invite') || '', blob: await response.blob() };
  }
  return response.json();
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

// Labels are local to this database. Always address messages and drafts by peer ID.
function contactName(id) {
  const alias = state.aliases[id];
  if (!alias) return short(id);
  return duplicateNames.has(alias) ? id.slice(-6) + ' · ' + alias : alias;
}

const duplicateNames = new Set();
function indexAliases() {
  duplicateNames.clear();
  const seen = new Set();
  for (const name of Object.values(state.aliases)) {
    if (seen.has(name)) duplicateNames.add(name);
    seen.add(name);
  }
}

function matchesContact(id, query) {
  return [contactName(id), id, short(id)].some(value => value.toLowerCase().includes(query));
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
  if (e.key === 'Escape' && !dialog.open && !aliasDialog.open) sidebar(false);
});

function conversation(id) {
  return state.messages.filter(m => m.From === id || m.To === id);
}

function renderList() {
  indexAliases();
  const query = $('filter').value.toLowerCase().trim();
  const list = $('list');
  list.replaceChildren();
  const last = new Map();
  for (const m of state.messages) last.set(m.From === state.id ? m.To : m.From, m.Text);
  for (const id of state.contacts) {
    if (!matchesContact(id, query)) continue;
    const button = element('button', '', 'contact' + (id === active ? ' selected' : ''));
    button.title = state.aliases[id] ? state.aliases[id] + ' · ' + id : id;
    button.setAttribute('aria-pressed', String(id === active));
    const alias = state.aliases[id];
    const avatar = element('span', (alias ? [...alias][0] : id.slice(-2)).toUpperCase(), 'avatar');
    avatar.setAttribute('aria-hidden', 'true');
    avatar.classList.toggle('online', state.peers.includes(id));
    const info = element('div', contactName(id));
    info.append(element('small', last.get(id) || TEXT.noMessages));
    button.append(avatar, info);
    button.onclick = () => {
      select(id);
      sidebar(false);
      input.focus();
    };
    list.append(button);
  }
  $('emptyList').hidden = list.childElementCount !== 0;
  $('emptyList').querySelector('p').textContent = query ? TEXT.noMatch : TEXT.noChats;
}

function renderThread(switched) {
  const thread = $('thread');
  $('welcome').hidden = !!active;
  thread.hidden = $('composer').hidden = $('connection').hidden = $('copyPeer').hidden = $('editAlias').hidden = !active;
  const heading = $('heading').querySelector('h1');
  heading.textContent = active ? contactName(active) : TEXT.defaultTitle;
  heading.title = active;
  if (!active) return;
  $('copyPeer').title = TEXT.copyPeerTitle + active;
  $('connection').textContent = state.peers.includes(active) ? TEXT.connected : TEXT.disconnected;
  const messages = conversation(active);
  const bottom = thread.scrollHeight - thread.scrollTop - thread.clientHeight < 60;
  const scroll = thread.scrollTop;
  thread.replaceChildren();
  if (!messages.length) thread.append(element('p', TEXT.firstPrompt, 'prompt'));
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
  $('editAlias').disabled = offline || !active;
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
      notify(TEXT.pairedToast);
    } else if (!state.contacts.includes(active)) {
      select(state.contacts[0] || '');
    } else {
      renderList();
      renderThread(false);
    }
  }).catch(err => {
    $('warning').textContent = err.message === '401' ? TEXT.authWarning : TEXT.offlineWarning;
    $('warning').hidden = false;
  }).finally(() => { refreshing = null; ready(); });
  return refreshing;
}

async function copy(id) {
  try {
    await navigator.clipboard.writeText(id);
    notify(TEXT.copiedToast);
  } catch {
    window.prompt(TEXT.copyPrompt, id);
  }
}
$('copyMe').onclick = () => copy(state.id);
$('copyPeer').onclick = () => copy(active);
$('editAlias').onclick = () => {
  if (!active) return;
  $('aliasPeer').textContent = active;
  $('aliasInput').value = state.aliases[active] || '';
  $('aliasError').hidden = true;
  aliasDialog.showModal();
  $('aliasInput').select();
};
$('aliasCancel').onclick = () => aliasDialog.close();
aliasDialog.oncancel = e => {
  if ($('aliasSave').disabled) e.preventDefault();
};
$('aliasInput').oninput = () => { $('aliasError').hidden = true; };
$('aliasForm').onsubmit = async e => {
  e.preventDefault();
  if ($('aliasSave').disabled) return;
  const id = $('aliasPeer').textContent;
  const alias = $('aliasInput').value.trim();
  const error = $('aliasError');
  error.hidden = true;
  if ([...alias].length > 32) {
    error.textContent = TEXT.aliasInvalid;
    error.hidden = false;
    return;
  }
  $('aliasSave').disabled = $('aliasCancel').disabled = $('aliasInput').readOnly = true;
  try {
    await api('alias', { id, alias });
    // Let any older poll finish before applying the successful change.
    if (refreshing) await refreshing;
    if (alias) state.aliases[id] = alias;
    else delete state.aliases[id];
    renderList();
    renderThread(false);
    aliasDialog.close();
    notify(alias ? TEXT.aliasSaved : TEXT.aliasRemoved);
  } catch (err) {
    error.textContent = err.message === '400' ? TEXT.aliasInvalid : TEXT.aliasFailed;
    error.hidden = false;
  } finally {
    $('aliasSave').disabled = $('aliasCancel').disabled = $('aliasInput').readOnly = false;
  }
};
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
  if (new TextEncoder().encode(text).length > 16384) return notify(TEXT.tooLongToast);
  sending = true;
  input.value = '';
  ready();
  try {
    const { via } = await api('send', { to, text });
    if (via === 'queued') notify(TEXT.queuedToast);
    else if (via === 'mailbox') notify(TEXT.mailboxToast);
    else notify(via.includes('p2p-circuit') ? TEXT.relayedToast : TEXT.deliveredToast);
    await refresh();
    if (active === to) $('thread').scrollTop = $('thread').scrollHeight;
  } catch {
    if (active === to) input.value = text + input.value;
    else drafts.set(to, text + (drafts.get(to) || ''));
    notify(TEXT.sendUncertain);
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
    notify(stats.Pending ? TEXT.syncPending(stats.Pending) : TEXT.syncedToast);
  } catch {
    notify(TEXT.syncFailed);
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
  inviteCode = '';
  $('picture').hidden = $('save').hidden = $('copyCode').hidden = true;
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
  $('clock').textContent = TEXT.generating;
  const version = inviteVersion;
  const expires = Date.now() + 300000;
  try {
    const { code, blob } = await api('invite');
    if (version !== inviteVersion) return;
    inviteCode = code;
    qrURL = URL.createObjectURL(blob);
    $('save').href = $('picture').src = qrURL;
    $('picture').hidden = $('save').hidden = false;
    $('copyCode').hidden = !inviteCode;
    const tick = () => {
      const left = Math.ceil((expires - Date.now()) / 1000);
      if (left <= 0) {
        clearQR();
        $('clock').textContent = TEXT.expired;
        $('renew').hidden = false;
        return;
      }
      $('clock').textContent = TEXT.countdown(Math.floor(left / 60), String(left % 60).padStart(2, '0'));
    };
    tick();
    countdown = setInterval(tick, 1000);
  } catch {
    if (version !== inviteVersion) return;
    $('clock').textContent = TEXT.qrFailed;
    $('renew').hidden = false;
  }
}

$('copyCode').onclick = async () => {
  if (!inviteCode) return;
  try {
    await navigator.clipboard.writeText(inviteCode);
    notify(TEXT.codeCopiedToast);
  } catch {
    window.prompt(TEXT.copyCodePrompt, inviteCode);
  }
};
$('pairCodeBtn').onclick = async () => {
  const code = $('codeInput').value.trim();
  if (!code) return;
  $('pairError').hidden = true;
  $('pairCodeBtn').disabled = $('choose').disabled = true;
  try {
    const { id } = await api('pair', code);
    $('codeInput').value = '';
    dialog.close();
    await refresh();
    select(id);
    notify(TEXT.pairSuccess);
  } catch {
    pairError(TEXT.pairFailed);
  } finally {
    $('pairCodeBtn').disabled = $('choose').disabled = false;
  }
};
$('codeInput').onkeydown = e => {
  if (e.key === 'Enter') {
    e.preventDefault();
    $('pairCodeBtn').click();
  }
};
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
    return pairError(TEXT.imgTooLarge);
  }
  $('pairError').hidden = true;
  $('pairCodeBtn').disabled = $('choose').disabled = true;
  $('choose').querySelector('span').textContent = TEXT.pairing;
  try {
    const { id } = await api('pair', await file.arrayBuffer());
    dialog.close();
    await refresh();
    select(id);
    notify(TEXT.pairSuccess);
  } catch {
    pairError(TEXT.pairFailed);
  } finally {
    $('file').value = '';
    $('pairCodeBtn').disabled = $('choose').disabled = false;
    $('choose').querySelector('span').textContent = TEXT.choosePng;
  }
};

(async function keepAlive() {
  if (!token) return;
  try {
    const response = await fetch('/api/alive', { headers: { Authorization: 'Bearer ' + token } });
    if (response.status === 401 || response.status === 403) return;
    if (response.body) {
      const reader = response.body.getReader();
      try {
        while (!(await reader.read()).done) {
          // Drain heartbeats with the same reader for the lifetime of this window.
        }
      } finally {
        reader.releaseLock();
      }
    }
  } catch {
    // A dropped connection should reconnect before the desktop shutdown grace period.
  }
  setTimeout(keepAlive, 1500);
})();

ready();
refresh();
setInterval(() => { if (!document.hidden) refresh(); }, 2000);
document.addEventListener('visibilitychange', () => { if (!document.hidden) refresh(); });
