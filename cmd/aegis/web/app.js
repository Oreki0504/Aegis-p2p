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
  pairFailed: '配对未完成，请检查本机连接后重试。',
  relay: {
    off: '本机仅启用了局域网配对',
    connecting: '本机正在连接中继…',
    ready: '本机中继已就绪',
    direct: '本机已注册，跨网仅可尝试直连',
    unavailable: '本机中继未就绪，正在重试。跨网配对可尝试切换到手机热点。',
  },
  pairErrors: {
    invalid_invite: '无法识别邀请。请粘贴完整配对码或选择原始二维码 PNG。',
    own_invite: '这是本机的邀请。请在另一台设备上接受。',
    busy: '有其他配对正在进行，请稍后重试。',
    already_paired: '已与这台设备配对，请在联系人列表中打开会话。',
    incompatible: '配对协议不兼容。请将两台设备更新到同一版本。',
    lan_only: '本机仅启用了局域网配对。请连接同一局域网或启用中继。',
    relay_unavailable: '本机无法连接中继。请检查网络是否允许 UDP 出站，等中继就绪后重试。',
    peer_unregistered: '中继未找到对方。请确认双方版本一致，且对方显示“本机中继已就绪”。',
    unreachable: '无法连接对方。请确认两台设备都在线，并检查双方的网络连接。',
    rejected: '对方未接受此邀请。配对码可能已过期、用过或被替换，请对方生成新邀请。',
    handshake_failed: '配对确认未完成。请保持双方在线，用新邀请重试。',
  },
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
  pairFailed: 'Pairing failed. Check your connection to Aegis and try again.',
  relay: {
    off: 'This device is in LAN-only mode',
    connecting: 'Connecting this device to the relay…',
    ready: 'Relay ready on this device',
    direct: 'Registered for direct connections only',
    unavailable: 'Relay unavailable. Retrying… For pairing across networks, try a mobile hotspot.',
  },
  pairErrors: {
    invalid_invite: 'Cannot read this invite. Paste the full code or select the original QR PNG.',
    own_invite: 'This invite is from this device. Accept it on the other device.',
    busy: 'Another pairing is in progress. Try again shortly.',
    already_paired: 'Already paired. Open the conversation in your contacts.',
    incompatible: 'Incompatible pairing protocols. Update both devices to the same version.',
    lan_only: 'This device is in LAN-only mode. Join the same local network or enable the relay.',
    relay_unavailable: 'Cannot reach the relay. Check that your network allows outgoing UDP and retry when the relay is ready.',
    peer_unregistered: 'The relay could not find the other device. Check that both versions match and the other device shows “Relay ready”.',
    unreachable: 'Cannot reach the other device. Check that both devices are online and connected.',
    rejected: 'Invite rejected. It may have expired, been used or been replaced. Ask for a new invite.',
    handshake_failed: 'Pairing confirmation failed. Keep both devices online and retry with a new invite.',
  },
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
  if (!response.ok) {
    const error = new Error(String(response.status));
    if (op === 'pair' && response.status === 422) {
      const body = await response.json().catch(() => null);
      error.reason = body?.error;
    }
    throw error;
  }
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
    const relay = $('relayStatus');
    relay.hidden = typeof next.relay !== 'string' || !Object.hasOwn(TEXT.relay, next.relay);
    if (!relay.hidden && relay.textContent !== TEXT.relay[next.relay]) {
      relay.textContent = TEXT.relay[next.relay];
      relay.classList.toggle('ready', next.relay === 'ready');
      relay.classList.toggle('limited', ['off', 'direct', 'unavailable'].includes(next.relay));
    }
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
    $('relayStatus').hidden = true;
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
async function acceptInvite(invite) {
  if (!invite || $('pairCodeBtn').disabled) return;
  const byCode = typeof invite === 'string';
  const button = byCode ? $('pairCodeBtn') : $('choose').querySelector('span');
  const label = button.textContent;
  $('pairError').hidden = true;
  $('pairCodeBtn').disabled = $('choose').disabled = $('codeInput').readOnly = true;
  button.textContent = TEXT.pairing;
  try {
    const { id } = await api('pair', byCode ? invite : await invite.arrayBuffer());
    $('codeInput').value = '';
    dialog.close();
    await refresh();
    select(id);
    notify(TEXT.pairSuccess);
  } catch (err) {
    const known = typeof err.reason === 'string' && Object.hasOwn(TEXT.pairErrors, err.reason);
    pairError(known ? TEXT.pairErrors[err.reason] : TEXT.pairFailed);
  } finally {
    $('pairCodeBtn').disabled = $('choose').disabled = $('codeInput').readOnly = false;
    button.textContent = label;
  }
}
$('pairCodeBtn').onclick = () => acceptInvite($('codeInput').value.trim());
$('codeInput').oninput = () => { $('pairError').hidden = true; };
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
$('file').onchange = () => {
  const file = $('file').files[0];
  if (!file) return;
  $('file').value = '';
  if (file.size > 4194304) return pairError(TEXT.imgTooLarge);
  return acceptInvite(file);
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
