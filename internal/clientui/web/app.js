'use strict';
const $ = (selector) => document.querySelector(selector);
document.querySelectorAll('a[href="https://github.com/VaderChen/YourDesk"], a[href="https://buymeacoffee.com/vaderchen"]').forEach(link => link.addEventListener('click', event => {
  if (typeof window.yourdeskOpenExternal !== 'function') return;
  event.preventDefault();
  action(() => window.yourdeskOpenExternal(link.href));
}));

// 裝置 ID 共用輸入格式；IP 在輸入分隔符號後保留原本形式。
function bindDeviceIDInput(input) {
  const format = () => {
    const original = input.value;
    if (!original) return;
    let value = original.normalize('NFKC').trim();
    const caret = input.selectionStart ?? original.length;
    if (/[.:[\]]/.test(value)) {
      // 使用者可能先輸入 IPv4／IPv6 的第一段，當時已自動加上 ID 格式。
      if (/^YD-/i.test(value)) {
        value = value.slice(3).replace(/-/g, '');
        input.value = value;
        input.setSelectionRange(value.length, value.length);
      }
      return;
    }
    if (!/^[a-z0-9\s-]*$/i.test(value)) return;
    const prefixed = /^YD-/i.test(value) || (/^YD/i.test(value) && value.replace(/[\s-]/g, '').length === 22);
    const prefixLength = prefixed ? (/^YD-/i.test(value) ? 3 : 2) : 0;
    const body = value.slice(prefixLength).replace(/[\s-]/g, '').toUpperCase();
    // 不截斷過長的貼上內容，以免悄悄改成另一個裝置 ID。
    if (body.length > 20) return;
    const formatted = body ? 'YD-' + body.match(/.{1,4}/g).join('-') : '';
    const before = original.normalize('NFKC').slice(0, caret).trimStart().slice(prefixLength).replace(/[\s-]/g, '').length;
    const count = Math.min(before, body.length);
    const position = body ? Math.min(formatted.length, 3 + count + Math.floor(Math.max(0, count - 1) / 4)) : 0;
    input.value = formatted;
    input.setSelectionRange(position, position);
  };
  input.addEventListener('input', event => { if (!event.isComposing) format(); });
  input.addEventListener('compositionend', format);
  input.addEventListener('keydown', event => {
    const value = input.value;
    const start = input.selectionStart;
    if (event.isComposing || start !== input.selectionEnd || !/^YD-[A-Z0-9-]*$/.test(value)) return;
    // 分隔線是格式的一部分；刪除鍵直接刪除相鄰資料，避免卡在分隔線。
    if (event.key === 'Backspace' && start > 3 && value[start - 1] === '-') {
      event.preventDefault();
      input.setRangeText('', start - 2, start, 'end');
      format();
    } else if (event.key === 'Delete' && value[start] === '-' && start >= 3) {
      event.preventDefault();
      input.setRangeText('', start, start + 2, 'end');
      format();
    } else if (event.key === 'Backspace' && start <= 3) {
      event.preventDefault();
      if (value === 'YD-') input.value = '';
    }
  });
}
document.querySelectorAll('#quick-room, #site-form input[name="room"]').forEach(bindDeviceIDInput);

// 視窗隱藏期間頁面可能已被釋放，rest 是當時由 yourdeskRest 留下的內容。
const [address, rest] = location.hash.slice(1).split('&rest=');
const rested = rest ? JSON.parse(decodeURIComponent(rest)) : null;
const token = address || sessionStorage.getItem('yourdesk-token') || '';
if (location.hash) {
  sessionStorage.setItem('yourdesk-token', token);
  history.replaceState(null, '', location.pathname);
}
let state = null;
let pendingFilesSite = null;
let startupMainReady = false;
let startupOptimizationDismissed = false;
let startupOptimizationFinished = false;
function startupOptimizationPending() {
  return ['not-started', 'running'].includes(state?.hardwareDetection?.status);
}
function renderStartupOptimization() {
  const dialog = $('#startup-optimization-dialog');
  if (!startupOptimizationPending()) {
    if (state?.hardwareDetection) startupOptimizationFinished = true;
    if (dialog.open) dialog.close();
    return;
  }
  if (state?.passwordPrompt || connectionWait) {
    if (dialog.open) dialog.close();
    return;
  }
  if (!startupMainReady || startupOptimizationDismissed || startupOptimizationFinished || document.hidden || busy) return;
  if (!dialog.open && !document.querySelector('dialog[open]')) openDialog('#startup-optimization-dialog');
}
$('#startup-optimization-dialog').addEventListener('close', () => { startupOptimizationDismissed = true; });
let selectedGroup = '*';
let groupSaveQueue = Promise.resolve();
function rememberGroup(id) {
 selectedGroup = id;
 if(state?.preferences)state.preferences.selectedGroup=id;
 groupSaveQueue=groupSaveQueue.then(()=>api('preferences','PUT',{selectedGroup:id})).catch(error=>toast(error.message,true));
}

let busy = false;
let preferencesBaseline = {};
let toastTimer;
let confirmAction = null;
let confirmCancelAction = null;
let groupDrag = null;
let siteDrag = null;
let sitePresence = {};
let localPresence = null;
const siteRecovery = new Map();
let passwordReminderDismissed = false;
let checkingPresence = false;
let connectionWait = null;
let pendingDiagnosticSite = null;
let lastStatePoll = 0;
// 等候本機服務通知變更。version 是畫面目前呈現的版本，空白表示須重新取得。
const stateWatch = { path: 'state', version: '' };
const presenceWatch = { path: 'presence/watch', version: '' };
let lastNotice = '';
// 定期輪詢會重複呈現相同內容；內容不變時不改寫，避免清掉使用者選取的文字。
const setText = (element, value) => {
  const next = String(value ?? '');
  if (element.textContent !== next) element.textContent = next;
};
const text = (tag, value, className) => {
  const element = document.createElement(tag);
  element.textContent = value;
  if (className) element.className = className;
  return element;
};
const button = (label, className, action, title) => {
  const element = text('button', label, className);
  element.type = 'button';
  if (title) { element.dataset.tooltip = title; element.setAttribute('aria-label', title); }
  element.addEventListener('click', action);
  return element;
};
function toast(message, error = false, { warning = false, duration = 4500 } = {}) {
  if (error && document.querySelector('dialog[open]')) {
    const dialog = document.querySelector('dialog[open]');
    let warning = dialog.querySelector('.form-error');
    if (!warning) { warning = text('p', '', 'form-error'); warning.setAttribute('role', 'alert'); dialog.querySelector('form').append(warning); }
    warning.textContent = i18n.t(message);
    warning.hidden = false;
    return;
  }
  clearTimeout(toastTimer);
  $('#notice').textContent = i18n.t(message);
  $('#notice').className = error ? 'error' : warning ? 'warning' : '';
  $('#notice').hidden = false;
  toastTimer = setTimeout(() => { $('#notice').hidden = true; }, duration);
}
async function api(path, method = 'GET', body) {
  const response = await fetch(`/api/${path}`, {
    method,
    headers: { 'X-YourDesk-Token': token, 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
    signal: AbortSignal.timeout(10000)
  });
  const result = await response.json();
  if (method !== 'GET') resetWatch(stateWatch);
  if (!response.ok) throw new Error(result.error || i18n.t('操作未完成，請稍後重試。'));
  return result;
}
// 內容與 version 相同時，要求會停在本機服務直到有變更；期限內沒有變更則不回傳 value。
async function waitForChange(watch) {
  const controller = watch.controller = new AbortController();
  let expired = false; // 服務最久 50 秒會回覆一次。
  const timer = setTimeout(() => { expired = true; controller.abort(); }, watch.version ? 55000 : 10000);
  try {
    const response = await fetch(`/api/${watch.path}?after=${watch.version}`, { headers: { 'X-YourDesk-Token': token }, signal: controller.signal });
    if (response.status === 204) return {};
    const value = await response.json();
    if (controller.signal.aborted) throw new DOMException('', 'AbortError'); // 收完的同時要求重新取得。
    if (!response.ok) throw new Error(value.error || i18n.t('操作未完成，請稍後重試。'));
    watch.version = response.headers.get('X-YourDesk-Version') || '';
    return { value };
  } catch (error) {
    throw expired ? new Error('timeout') : error;
  } finally { clearTimeout(timer); }
}
// 直接取得內容或畫面可能需要重新呈現時呼叫，下一次一定會取得完整內容。
function resetWatch(watch) {
  watch.version = '';
  watch.controller?.abort();
  watch.wake?.();
}
const nap = (watch, duration) => new Promise(resolve => {
  const timer = duration < Infinity ? setTimeout(resolve, duration) : 0;
  watch.wake = () => { clearTimeout(timer); resolve(); };
});
async function action(callback) {
  if (busy) return;
  busy = true;
  document.querySelectorAll('dialog[open] button[type="submit"]').forEach(el => { el.disabled = true; });
  try { await callback(); }
  catch (error) { toast(error.message, true); }
  finally {
    busy = false;
    document.querySelectorAll('button[type="submit"]').forEach(el => { el.disabled = false; });
    if (state) renderQuick();
  }
}
function openDialog(id) {
  // 使用者操作或其他重要對話框優先；不把背景偵測疊在它們上方。
  if (id !== '#startup-optimization-dialog' && $('#startup-optimization-dialog').open) {
    startupOptimizationDismissed = true;
    $('#startup-optimization-dialog').close();
  }
  const dialog = $(id);
  dialog.querySelectorAll('.form-error').forEach(el => { if(el.id){el.hidden=true;el.textContent='';}else el.remove(); });
  dialog.showModal();
  resetWatch(stateWatch); // 開啟期間維持定期更新。
  // 標題可供鍵盤查看泡泡，但初始焦點應落在實際操作欄位。
  const visible = el => !el.disabled && el.getClientRects().length > 0;
  const initial = [...dialog.querySelectorAll('[autofocus]')].find(visible)
    || [...dialog.querySelectorAll('input:not([type="hidden"]):not([type="checkbox"]):not([type="radio"]), select, textarea')].find(visible)
    || [...dialog.querySelectorAll('button')].find(visible);
  initial?.focus({ preventScroll: true });
}
async function save(library) {
  await api('library', 'PUT', library);
  state.library = library;
  renderLibrary();
  refreshPresence();
}
function groupName(id) {
  return state.library.groups.find(group => group.id === id)?.name || i18n.t('未分組');
}
// 本機與遠端站台皆依 Server 實際註冊結果顯示在線狀態。
// 已建立的連線優先於 Presence，避免查詢失敗或 Host 忙碌時顯示成離線。
function applySiteDeviceStatus(icon, site) {
 const key=`viewer:${site?.id}`,stage=state.sessions?.[key]?.stage;
 const online=siteOnline(site);
 const connected=stage==='connected';
 const connecting=!connected && (['waiting','password','authenticating','reconnecting'].includes(stage) || (!stage && Object.hasOwn(state.running||{},key)));
 const status=connected?'connected':connecting?'connecting':online===true?'online':'offline';
 for(const name of ['connected','connecting','online','offline'])icon.classList.toggle(name,name===status);
 const label=connected?'遠端桌面已連線':connecting?'遠端桌面連線中':online===true?'Client 在線上':online===false?'Client 不在線上':'無法確認 Client 狀態';
 icon.dataset.tooltip=i18n.t(label);
 icon.setAttribute('aria-label',i18n.t(label));
}
function refreshSiteDeviceStatuses() {
 const sites=indexById(state.library.sites);
 document.querySelectorAll('.site-card').forEach(card=>{
  const icon=card.querySelector('.mini-device');
  if(icon)applySiteDeviceStatus(icon,sites.get(card.dataset.siteId));
 });
}
// Per-pass indexes cannot outlive mutable library data. Keep the first entry,
// matching Array.find even if imported data contains duplicate IDs.
function indexById(items) {
 const index=new Map();
 for(const item of items)if(!index.has(item.id))index.set(item.id,item);
 return index;
}
function refreshSiteCapabilities() {
 const sites=indexById(state.library.sites);
 document.querySelectorAll('.site-card').forEach(card=>applySiteCapabilities(card,sites.get(card.dataset.siteId)));
}
function siteOnline(site) { const value=sitePresence[site?.id]; return value && typeof value==='object'?value.online:value; }
function siteCapability(site,name) { return sitePresence[site?.id]?.capabilities?.[name]; }
function applySiteCapabilities(card,site) {
 const recovering=siteRecovery.has(site?.id);
 const device=card.querySelector('.mini-device');
 if(device){
  device.classList.toggle('mode-recovering',recovering);
  device.setAttribute('aria-busy',String(recovering));
 }

 for(const [name,label] of [['desktop','此裝置沒有桌面環境，請改用命令列連線。'],['terminal','對方尚未支援命令列，請更新對方的 YourDesk 後再試。'],['files','對方尚未支援檔案傳輸，請更新對方的 YourDesk 後再試。']]){
  const btn=card.querySelector(`[data-connect-mode="${name}"]`);if(!btn)continue;
  const capability=siteCapability(site,name);
  btn.disabled=capability===false||recovering;
  btn.classList.toggle('mode-recovering',recovering&&capability!==false);
  btn.setAttribute('aria-busy',String(recovering&&capability!==false));
  const available=!recovering && capability===true && siteOnline(site)===true && !Object.hasOwn(state.running,`viewer:${site.id}`);
  btn.classList.toggle('mode-available',available);
  btn.dataset.tooltip=i18n.t(recovering?'等待遠端恢復連線…':btn.disabled?label:name==='desktop'?'開啟桌面':name==='files'?'開啟檔案傳輸':'開啟命令列');
 }
 const diagnostic=card.querySelector('[data-connect-mode="diagnostics"]');if(diagnostic)diagnostic.disabled=recovering||siteCapability(site,'desktop')===false;
}
function serviceManaged(service) { return !!(service?.installed||service?.enabled); }
function localPresenceRoom() {
 return serviceManaged(state?.prelogin)?state.prelogin.room||'':state?.info?.room||'';
}
function renderHostStatus() {
 const service=state.prelogin,managed=serviceManaged(service);
 const presence=localPresence?.room===localPresenceRoom()?localPresence:null;
 let label='正在確認連線狀態…',status='unknown';
 if(state.incomingConnected){label='遠端已連線';status='connected';}
 else if(presence?.online===true){label='一切就緒';status='online';}
 else if(presence?.online===false){label='配對服務未連線';status='offline';}
 else if(presence){label='無法確認連線狀態';}
 setText($('#host-status'), i18n.t(label));
 const badge=$('.local-badge');badge.dataset.state=status;
 const details=[`${state.info.hostname} · ${state.info.platform} / ${state.info.architecture}`];
 if(managed)details.push(i18n.t(service.enabled?'登入前啟動已開啟':'系統操作服務模式'));
 if(service?.error)details.push(i18n.t(service.error));
 if(presence?.online===false)details.push(i18n.t('此 ID 尚未註冊到配對伺服器；已安裝服務不代表連線正常。'));
 const version=presence?.capabilities?.version;
 if(managed&&version&&version!==state.info.version)details.push(i18n.t('服務 Host 版本：{0}').replace('{0}',version),i18n.t('服務版本與 APP 不同；手動替換 ZIP 不會更新已安裝的服務副本。'));
 badge.dataset.tooltip=details.join('\n');
}
// 密碼可能被離線大量嘗試，因此以可能的組合數量判斷，不只看長度。
function isWeakSecret(value) {
  const pool = [[/[a-z]/, 26], [/[A-Z]/, 26], [/[0-9]/, 10], [/[^a-zA-Z0-9\u0080-\uffff]/, 32], [/[\u0080-\uffff]/, 2000]]
    .reduce((total, [pattern, size]) => total + (pattern.test(value) ? size : 0), 0);
  const characters = [...value];
  return Math.min(characters.length, new Set(characters).size * 2) * Math.log2(pool || 1) < 64;
}
function renderSecretNote() {
  const secret = $('#new-local-secret').value || $('#local-secret').value;
  $('#weak-secret-note').hidden = !secret || !isWeakSecret(secret);
}
function renderDevice() {
 $('#stop-incoming').hidden=!state.incomingConnected;
  const { info } = state;
  const managed=serviceManaged(state.prelogin);
  setText($('#device-room'), managed && state.prelogin.room ? state.prelogin.room : info.room);
  setText($('#footer-version'), info.version);
  $('#local-secret').value = managed ? '' : info.secret;
 $('#local-secret').placeholder=managed?i18n.t('服務模式使用啟用時的密碼'):'';
 $('#toggle-secret').disabled=managed;
  renderSecretNote();
  $('#password-reminder').hidden = info.passwordNeedsChange !== 'true' || passwordReminderDismissed;
  renderHostStatus();

}
function renderLibrary() {
  const { groups, sites } = state.library;
  const counts = new Map();
  for (const site of sites) counts.set(site.group, (counts.get(site.group) || 0) + 1);
  if(selectedGroup!=='*' && selectedGroup!=='' && !groups.some(group=>group.id===selectedGroup))rememberGroup('*');
  $('#groups').replaceChildren();
  const options = [{ id: '*', name: i18n.t('所有站台') }, ...groups, { id: '', name: i18n.t('未分組') }];
  for (const group of options) {
    const row = text('div', '', `group-row${selectedGroup === group.id ? ' active' : ''}`);
    const select = button('', 'group-button', () => { rememberGroup(group.id); renderLibrary(); });
    select.setAttribute('aria-current', selectedGroup === group.id ? 'true' : 'false');
    select.append(text('span', group.id === '*' ? '▦' : '▱'), text('span', group.name, 'group-name'), text('span', group.id === '*' ? sites.length : counts.get(group.id) || 0, 'group-count'));
    row.append(select);
    if (group.id && group.id !== '*') {
      row.dataset.groupId = group.id;
      row.draggable = true;
      row.addEventListener('contextmenu', event => { event.preventDefault(); openGroupMenu(group, event.clientX, event.clientY, select); });
      select.addEventListener('keydown', event => {
        if (event.key === 'ContextMenu' || (event.shiftKey && event.key === 'F10')) {
          event.preventDefault(); const bounds = row.getBoundingClientRect(); openGroupMenu(group, bounds.left, bounds.bottom, select);
        }
      });
    }
    $('#groups').append(row);
  }
  $('#filter-name').textContent = selectedGroup === '*' ? i18n.t('所有站台') : groupName(selectedGroup);
  renderSites();
}
// 圖示共用一致的線寬與按鈕尺寸，名稱保留給提示與輔助閱讀。
function siteIconButton(icon, label, onClick, active = false) {
  const control = button('', `icon-button site-action${icon === 'delete' ? ' site-action-delete' : ''}${active ? ' active' : ''}`, onClick, label);
  const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
  for (const [key, value] of Object.entries({ viewBox: '0 0 24 24', width: '18', height: '18', fill: 'none', stroke: 'currentColor', 'stroke-width': '1.8', 'stroke-linecap': 'round', 'stroke-linejoin': 'round', 'aria-hidden': 'true' })) svg.setAttribute(key, value);
  const path = document.createElementNS('http://www.w3.org/2000/svg', 'path');
  path.setAttribute('d', {
    packets: 'M3 7h17l-4-4M21 17H4l4 4',
    speed: 'M4 18a9 9 0 1 1 16 0M12 13l5-5M5 13h2M12 5v2M17 13h2M10 18h4',
    delete: 'M3 6h18M9 6V3h6v3M5 6l1 15h12l1-15M10 10v7M14 10v7',
    edit: 'M14 5l5 5M4 20l5-1L21 7l-5-5L4 14z',
    connect: 'M3 3h18v14H3zM12 17v4M8 21h8',
    terminal: 'M3 4h18v16H3zM6 8l4 4-4 4M13 16h5',
    files: 'M3 7V4h6l2 3h10v13H3V7zM7 11h9l-2-2M17 16H8l2 2',
    stop: 'M6 6h12v12H6z'
  }[icon]);
  svg.append(path); control.append(svg);
  if (["connect","terminal","speed","files"].includes(icon)) control.dataset.connectMode=icon==="connect"?"desktop":icon==="speed"?"diagnostics":icon==="files"?"files":"terminal";
  return control;
}
function renderSites() {
  if (siteDrag) return;
  const query = $('#search').value.trim().toLocaleLowerCase();
  const sites = state.library.sites.filter(site => (selectedGroup === '*' || site.group === selectedGroup) && (!query || `${site.name} ${site.room} ${site.note}`.toLocaleLowerCase().includes(query)));
  const groups = indexById(state.library.groups);
  $('#filter-count').textContent = i18n.t(`${sites.length} 個站台`);
  $('#site-list').replaceChildren();
  if (!sites.length) {
    const empty = text('div', '', 'empty-state');
    empty.append(text('div', query ? '⌕' : '＋', 'empty-symbol'), text('h3', query ? i18n.t('沒有符合的站台') : i18n.t('讓你的工作空間，從一個站台開始')), text('p', query ? i18n.t('試試其他名稱、裝置 ID 或備註。') : i18n.t('新增遠端裝置，將常用的連線整理在這裡。')));
    empty.append(button(query ? i18n.t('清除搜尋') : i18n.t('＋ 新增第一個站台'), 'button', () => { if (query) { $('#search').value = ''; renderSites(); } else editSite(); }));
    $('#site-list').append(empty);
    return;
  }
  for (const site of sites) {
    const card = text('article', '', 'site-card');
    card.dataset.siteId = site.id;
    card.draggable = true;
    card.addEventListener('pointerdown', event => { card.draggable = !event.target.closest('button, input, a'); });
    card.addEventListener('dblclick', event => {
      if (event.target.closest('button, input, select, textarea, a') || siteDrag || busy || document.querySelector('dialog[open]')) return;
      if (siteRecovery.has(site.id)||Object.hasOwn(state.running, `viewer:${site.id}`)) return;
      event.preventDefault();
      chooseConnection(site);
    });
    const header = text('div', '', 'card-header');
    const title = text('div', '', 'card-title');
    const name = text('h3', site.name); name.dataset.tooltip = site.name;
    title.append(name, text('p', groups.get(site.group)?.name || i18n.t('未分組')));
    const device = text('span', '', 'mini-device');
    applySiteDeviceStatus(device,site);
    const screen = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
    for (const [key, value] of Object.entries({ viewBox: '0 0 24 24', width: '20', height: '20', fill: 'none', stroke: 'currentColor', 'stroke-width': '1.8', 'stroke-linecap': 'round', 'stroke-linejoin': 'round', 'aria-hidden': 'true' })) screen.setAttribute(key, value);
    const outline = document.createElementNS('http://www.w3.org/2000/svg', 'path');
    outline.setAttribute('d', 'M4 3h16a1 1 0 0 1 1 1v12a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1ZM12 17v4M8 21h8');
    screen.append(outline); device.append(screen);
    header.append(device, title);
    const footer = text('div', '', 'card-footer');
    const active = Object.hasOwn(state.running, `viewer:${site.id}`);
    footer.append(
      siteIconButton('delete', i18n.t(`刪除 ${site.name}`), () => deleteSite(site)),
      siteIconButton('edit', i18n.t(`編輯 ${site.name}`), () => editSite(site)),
      siteIconButton('terminal', i18n.t('開啟命令列'), () => active ? toast(i18n.t('請先關閉目前連線。'),true) : connect(site,true)),
      siteIconButton('files', i18n.t('開啟檔案傳輸'), () => active ? toast(i18n.t('請先關閉目前連線。'),true) : connect(site,false,true)),
      siteIconButton(active ? 'stop' : 'connect', active ? i18n.t('關閉連線') : i18n.t('開啟桌面'), () => active ? stop(`viewer:${site.id}`) : connect(site), active)
    );
    const note = text('p', site.note || '', 'card-note'); note.dataset.tooltip = site.note;
    const identity = text('div', '', 'card-id');
    if (typeof networkDebugEnabled !== 'undefined' && networkDebugEnabled) identity.append(siteIconButton('packets', i18n.t('雙向封包測試'), () => openPacketTest(site)));
    identity.append(siteIconButton('speed', i18n.t('連線測速與分析'), () => openDiagnostics(site)), text('code', site.room));
    card.append(header, identity, note, footer);
    applySiteCapabilities(card,site);
    $('#site-list').append(card);
  }
}
function editSite(site) {
  if (!state) return;
  const form = $('#site-form');
  form.reset();
  const values = site || { id: '', name: '', room: '', group: selectedGroup === '*' ? '' : selectedGroup, note: '' };
  const select = form.elements.group;
  select.replaceChildren();
  for (const group of [{ id: '', name: i18n.t('未分組') }, ...state.library.groups]) {
    const option = text('option', group.name); option.value = group.id; select.append(option);
  }
  for (const [key, value] of Object.entries(values)) if (form.elements[key]) form.elements[key].value = value;
  $('#site-dialog-title').textContent = site ? i18n.t('編輯站台') : i18n.t('新增站台');
  openDialog('#site-dialog');
}
function editGroup(group) {
  if (!state) return;
  $('#group-form').reset();
  $('#group-form').elements.id.value = group?.id || '';
  $('#group-form').elements.name.value = group?.name || '';
  $('#group-dialog-title').textContent = group ? i18n.t('編輯群組') : i18n.t('新增群組');
  openDialog('#group-dialog');
}
function confirmDelete(title, description, callback, onCancel = null) {
  $('#confirm-form button[type="submit"]').textContent = i18n.t('確認刪除');
  $('#confirm-title').textContent = title;
  $('#confirm-description').textContent = description;
  confirmAction = callback;
  confirmCancelAction = onCancel;
  openDialog('#confirm-dialog');
}
function deleteSite(site) {
  confirmDelete(i18n.t('刪除站台'), i18n.t(`確定刪除「${site.name}」？這只會移除本機保存的站台資料。`), async () => {
    const library = structuredClone(state.library);
    library.sites = library.sites.filter(value => value.id !== site.id);
    await save(library);
    toast(i18n.t('站台已刪除'));
  });
}
function deleteGroup(group) {
  confirmDelete(i18n.t('刪除群組'), i18n.t(`確定刪除「${group.name}」？群組中的站台會移到「未分組」。`), async () => {
    const library = structuredClone(state.library);
    library.groups = library.groups.filter(value => value.id !== group.id);
    library.sites.forEach(site => { if (site.group === group.id) site.group = ''; });
    await save(library);
    if (selectedGroup === group.id) { rememberGroup('*'); renderLibrary(); }
    toast(i18n.t('群組已刪除，站台已保留'));
  });
}
// 記住密碼、手動密碼與快速連線共用等待流程。
async function startConnection(key, name, request) {
 document.querySelectorAll('#connect-dialog[open], #quick-password-dialog[open]').forEach(dialog=>dialog.close());
 connectionWait={key,name,accepted:false,failed:false};
 const dialog=$('#connection-progress-dialog');
 dialog.dataset.failed='false';
 $('#connection-progress-title').textContent=i18n.t('正在建立連線');
 $('#connection-progress-name').textContent=name;
 $('#connection-progress-status').textContent=i18n.t('等待遠端回應…');
 $('#connection-progress-cancel').textContent=i18n.t('取消連線');
 openDialog('#connection-progress-dialog');
 try { await request(); connectionWait.accepted=true; await updateRunning(); }
 catch(error) { failConnection(error.message); }
}
function failConnection(message) {
 pendingFilesSite=null;
 pendingTerminalSite=null;
 pendingDiagnosticSite=null;
 if(!connectionWait)return;
 connectionWait.failed=true;
 const dialog=$('#connection-progress-dialog');dialog.dataset.failed='true';
 $('#connection-progress-title').textContent=i18n.t('連線未完成');
 $('#connection-progress-status').textContent=i18n.t(message);
 $('#connection-progress-cancel').textContent=i18n.t('關閉');
}
function renderConnectionWait() {
 if(!connectionWait||connectionWait.failed||!connectionWait.accepted)return;
 const {key}=connectionWait, session=state.sessions?.[key];
 const dialog=$('#connection-progress-dialog');
 if(state.passwordPrompt?.key===key){if(dialog.open)dialog.close();return;}
 if(session?.stage==='connected'){dialog.close();connectionWait=null;if(pendingFilesSite && key===`viewer:${pendingFilesSite.id}`){const site=pendingFilesSite;pendingFilesSite=null;openFiles(site);return;}if(pendingTerminalSite && key===`viewer:${pendingTerminalSite.id}`){const site=pendingTerminalSite;pendingTerminalSite=null;openTerminal(site);return;}if(pendingDiagnosticSite && key===`viewer:${pendingDiagnosticSite.id}`){const site=pendingDiagnosticSite;pendingDiagnosticSite=null;openDiagnostics(site);}return;}
 if(session?.error){failConnection(session.error);return;}
 if(!Object.hasOwn(state.running,key)){failConnection(state.notice||'遠端連線已結束，請確認網路與遠端裝置後重試。');return;}
 const labels={waiting:'等待遠端回應…',authenticating:'正在驗證密碼…',connecting:pendingFilesSite?'正在準備檔案傳輸…':pendingTerminalSite?'正在準備命令列…':'正在啟動 遠端顯示，等待遠端畫面…'};
 setText($('#connection-progress-status'), i18n.t(labels[session?.stage]||'正在建立安全連線…'));
}
function cancelConnectionWait(){
 pendingFilesSite=null;
 pendingTerminalSite=null;
 pendingDiagnosticSite=null;
 if(!connectionWait)return;
 if(connectionWait.failed){$('#connection-progress-dialog').close();connectionWait=null;return;}
 action(async()=>{await api('stop','POST',{key:connectionWait.key});$('#connection-progress-dialog').close();connectionWait=null;await updateRunning();});
}
$('#connection-progress-dialog form').addEventListener('submit',event=>event.preventDefault());
$('#connection-progress-cancel').addEventListener('click',cancelConnectionWait);
$('#connection-progress-dialog').addEventListener('cancel',event=>{event.preventDefault();if(!busy)cancelConnectionWait();});

async function openFiles(site) {
 try { await api('files/window','POST',{session:`viewer:${site.id}`}); }
 catch(error){toast(i18n.t(error.message),true);await api('stop','POST',{key:`viewer:${site.id}`}).catch(()=>{});}
}
function connect(site,terminal=false,files=false) {
 if(siteRecovery.has(site.id)){toast(i18n.t('等待遠端恢復連線…'));return;}
 if(files && siteCapability(site,'files')===false){toast(i18n.t('對方尚未支援檔案傳輸，請更新對方的 YourDesk 後再試。'),true);return;}
 if(!files && siteCapability(site,terminal?'terminal':'desktop')===false){toast(i18n.t(terminal?'對方尚未支援命令列，請更新對方的 YourDesk 後再試。':'此裝置沒有桌面環境，請改用命令列連線。'),true);return;}
  action(async () => {
    pendingTerminalSite=terminal?site:null;
    pendingFilesSite=files?site:null;
    if(terminal||files)pendingDiagnosticSite=null;
    const saved = await api('remembered', 'POST', { id: site.id });
    if (saved.remembered) { await startConnection(`viewer:${site.id}`,site.name,()=>api('viewer/start','POST',{id:site.id,terminal,files,diagnostics:pendingDiagnosticSite?.id===site.id})); return; }
    $('#connect-form').reset();
    $('#connect-form').elements.id.value = site.id;
    $('#connect-name').textContent = site.name;
    $('#connect-room').textContent = site.room;
    openDialog('#connect-dialog');
  });
}

async function updateRunning(latest) {
  if (!latest) {
    latest = await api('state');
    resetWatch(stateWatch);
  }
  if(!busy && !$('#ui-remote-audio').disabled && typeof latest.preferences?.remoteAudio==='boolean'){
   state.preferences.remoteAudio=latest.preferences.remoteAudio;
   $('#ui-remote-audio').checked=latest.preferences.remoteAudio;
   preferencesBaseline.remoteAudio=latest.preferences.remoteAudio;
  }
  state.hardwareDetection = latest.hardwareDetection;
 state.audioCapabilities=latest.audioCapabilities;renderAudioSettings();
  if(!$('#settings-panel-hardware').hidden||deepHardwareState?.status==='running')deepHardwareState=await api('hardware-deep');
  renderHardwareAnalysis();
  state.passwordPrompt = latest.passwordPrompt;
  renderStartupOptimization();
  const now=Date.now();
  for(const site of state.library.sites){
   const key=`viewer:${site.id}`;
   if(state.sessions?.[key]?.stage==='connected' && latest.sessions?.[key]?.stage!=='connected'){
    siteRecovery.set(site.id,{readyAfter:now+3000,expires:now+15000});
    setTimeout(refreshPresence,3100);
   }
  }
  for(const [id,recovery] of siteRecovery){
   if(now>=recovery.expires)siteRecovery.delete(id);
  }

  const changed = JSON.stringify(state.running) !== JSON.stringify(latest.running);
  const codecsChanged = JSON.stringify(state.videoCapabilities) !== JSON.stringify(latest.videoCapabilities) || state.hardwareJPEG !== latest.hardwareJPEG;
  const srChanged=JSON.stringify(state.superResolutionCapabilities)!==JSON.stringify(latest.superResolutionCapabilities);
  const modelsChanged=JSON.stringify(state.coreMLModels)!==JSON.stringify(latest.coreMLModels);
  state.coreMLModels=latest.coreMLModels;
  if(modelsChanged)refreshCoreMLModels($('#ui-coreml-model').value||state.preferences?.coreMLModel);
  state.superResolutionCapabilities=latest.superResolutionCapabilities;
  if(srChanged)refreshSuperResolution($('#ui-super-resolution').value||state.preferences?.superResolution);
  state.videoCapabilities = latest.videoCapabilities;
  state.hardwareJPEG = latest.hardwareJPEG;
  if (codecsChanged) refreshCodecOptions($('#stream-codec').value || state.preferences?.codec);
  state.incomingConnected=latest.incomingConnected;
 state.prelogin=latest.prelogin;
 renderPrelogin();
 state.running = latest.running;
  state.quick = latest.quick;
  state.sessions = latest.sessions;
  refreshSiteDeviceStatuses();
  state.notice = latest.notice;
  showHostConflict(latest.hostConflict);
  state.passwordPrompt = latest.passwordPrompt;
 state.updates = latest.updates;
 renderRelease(latest.updates);
  renderConnectionWait();
  state.info = latest.info;
  if (!connectionWait && latest.notice && latest.notice !== lastNotice) toast(latest.notice, false, { warning: true, duration: 15000 });
  lastNotice = latest.notice;
  renderDevice();
  if (changed) renderSites();
  refreshSiteCapabilities();
  renderQuick();
}
function stop(key) {
  action(async () => {
    await api('stop', 'POST', { key });
    delete state.running[key];
    renderDevice(); renderSites();
    toast(i18n.t('已送出停止指令'));
  });
}
$('#copy-room').addEventListener('click', () => action(async () => { if (!state) return; await navigator.clipboard.writeText(state.info.room); toast(i18n.t('本機 ID 已複製')); }));
$('#toggle-secret').addEventListener('click', () => {
  const visible = $('#local-secret').type === 'password';
  $('#local-secret').type = visible ? 'text' : 'password';
  $('#toggle-secret').textContent = visible ? i18n.t('隱藏') : i18n.t('顯示');
  $('#toggle-secret').setAttribute('aria-label', visible ? i18n.t('隱藏連線密碼') : i18n.t('顯示連線密碼'));
});
let deepHardwareState=null;
let deepHardwareSubmitting=false;
let hardwareHold=null;
const hardwareDeepButton=$('#hardware-deep-test');
function cancelHardwareHold(){clearTimeout(hardwareHold);hardwareHold=null;hardwareDeepButton.classList.remove('holding');}
function startHardwareHold(){
 if(hardwareHold!==null||hardwareDeepButton.disabled)return;
 hardwareDeepButton.classList.add('holding');
 hardwareHold=setTimeout(()=>{
  cancelHardwareHold();
  if($('#settings-panel-hardware').hidden||!$('#settings-dialog').open||document.hidden)return;
  deepHardwareSubmitting=true;renderHardwareAnalysis();
  action(async()=>{try{deepHardwareState=await api('hardware-deep','POST');}finally{deepHardwareSubmitting=false;renderHardwareAnalysis();}});
 },1000);
}
hardwareDeepButton.addEventListener('pointerdown',event=>{if(event.button===0){event.preventDefault();startHardwareHold();}});
for(const event of ['pointerup','pointerleave','pointercancel','blur'])hardwareDeepButton.addEventListener(event,cancelHardwareHold);
hardwareDeepButton.addEventListener('keydown',event=>{if([' ','Enter'].includes(event.key)){event.preventDefault();if(!event.repeat)startHardwareHold();}});
hardwareDeepButton.addEventListener('keyup',event=>{if([' ','Enter'].includes(event.key)){event.preventDefault();cancelHardwareHold();}});
hardwareDeepButton.addEventListener('click',event=>event.preventDefault());
hardwareDeepButton.addEventListener('contextmenu',event=>event.preventDefault());
window.addEventListener('blur',cancelHardwareHold);
document.addEventListener('visibilitychange',cancelHardwareHold);
$('#settings-dialog').addEventListener('close',cancelHardwareHold);
function renderHardwareAnalysis() {
 const panel=$('#settings-panel-hardware');
 if(panel.hidden)return;
 const detection=deepHardwareState&&deepHardwareState.status!=='not-started'?deepHardwareState:state?.hardwareDetection;
 const busy=deepHardwareSubmitting||deepHardwareState?.status==='running';
 hardwareDeepButton.disabled=busy||!state?.hardwareDetection||['running','not-started'].includes(state.hardwareDetection.status);
 hardwareDeepButton.setAttribute('aria-busy',String(busy));
 const progress=$('#hardware-deep-progress');
 progress.hidden=!busy;
 const progressLabel=$('#hardware-deep-progress-label');
 progressLabel.hidden=progress.hidden;
 if(deepHardwareSubmitting){
  progress.removeAttribute('value');
  progressLabel.textContent=i18n.t('正在啟動深度測試…');
 }else{
  const total=Math.max(1,deepHardwareState?.total||0);
  const completed=deepHardwareState?.completed||0;
  progress.max=total;progress.value=completed;
  progressLabel.textContent=`${i18n.t('深度測試')} · ${Math.round(completed/total*100)}% · ${completed}/${deepHardwareState?.total||0}`;
 }
 const t=value=>i18n.t(value);
 const unknown=t('未確認');
 const states={'not-started':'尚未開始偵測',running:'偵測中',complete:'偵測完成',partial:'部分偵測未完成',failed:'偵測未完成',cancelled:'偵測已取消',pending:'等待偵測'};
 const status=t(states[detection?.status]||'尚未開始偵測');
 const elapsed=Number.isFinite(detection?.durationMS)?` · ${Math.round(detection.durationMS)} ms`:'';
 $('#hardware-analysis-status').hidden=!busy&&detection?.status!=='running';
 $('#hardware-analysis-status').textContent=`${status}${detection?` · ${detection.completed}/${detection.total}`:''}${elapsed}`;
 const root=$('#hardware-analysis-results');
 // 狀態輪詢不重建未變動的內容，保留使用者選取與捲動位置。
 const signature=JSON.stringify([detection,i18n.t('編解碼分析'),state?.info]);
 if(root.dataset.signature===signature)return;
 root.dataset.signature=signature;root.replaceChildren();
 const heading=label=>root.append(text('h4',t(label)));
 const list=()=>{const node=document.createElement('dl');node.className='settings-details';root.append(node);return node;};
 const row=(node,label,value)=>{const item=document.createElement('div');item.append(text('dt',t(label)),text('dd',String(value??unknown)));node.append(item);};
 const results=detection?.results||[];
 const inventory=results.find(r=>r.key==='inventory'&&r.state==='complete')?.data||{};
 heading('硬體概況');const overview=list();
 row(overview,'CPU',inventory.cpu?.brand||unknown);
 row(overview,'邏輯處理器',inventory.logicalCPUs??inventory.cpu?.['hw.logicalcpu']);
 row(overview,'GPU',inventory.gpus?.map(g=>g.name).filter(Boolean).join(' / ')||unknown);
 const memory=inventory.memoryBytes??inventory.cpu?.['hw.memsize'];
 row(overview,'記憶體',Number.isFinite(memory)&&memory>0?`${Number((memory/1024**3).toFixed(1))} GiB`:unknown);
 if(typeof inventory.preferredGraphicsAPI==='string'){
  const api=inventory.preferredGraphicsAPI, level=inventory.preferredGraphicsFeatureLevel;
  row(overview,'優先圖形 API',api?`${api}${level?` (FL ${level})`:''}`:t(inventory.graphicsDetectionIncomplete?'偵測未完成':'不支援'));
 }
 for(const gpu of inventory.gpus||[]){
  for(const apiName of ['d3d11','d3d12']){
   if(!(apiName in gpu))continue;
   const level=gpu[`${apiName}FeatureLevel`];
   row(overview,`${gpu.name} · ${apiName.toUpperCase()}`,gpu[apiName]?`${t('可用')}${level?` (FL ${level})`:''}`:t(gpu[apiName]===false?'不支援':'偵測未完成'));
  }
 }
 heading('加速指令集');const features=list();
 const flags=inventory.cpuFeatures||Object.fromEntries(Object.entries({'NEON / ASIMD':'hw.optional.neon',DotProd:'hw.optional.arm.FEAT_DotProd',I8MM:'hw.optional.arm.FEAT_I8MM',SVE:'hw.optional.arm.FEAT_SVE',SME:'hw.optional.arm.FEAT_SME',SSE2:'hw.optional.sse2',SSSE3:'hw.optional.supplementalsse3',AVX2:'hw.optional.avx2_0',AVX512F:'hw.optional.avx512f'}).map(([name,key])=>[name,inventory.cpu?.[key]]));
 // 指令集缺少可用證據時，介面保守顯示不支援。
 for(const [name,value] of Object.entries(flags))row(features,name,value===true||value===1?t('可用'):value===false||value===0?t('未提供'):t('不支援'));
 if(!Object.keys(flags).length)row(features,'偵測結果',t('不支援'));
 root.append(text('p',t('結果僅代表列出的格式與尺寸；實測未通過或未確認的項目，保守顯示為不支援。'),'help-description'));
 // 原生 NSNumber 與 Go JSON 的布林表示不同；缺值仍保留未知。
 const probeBool=value=>value===true||value===1?true:value===false||value===0?false:undefined;
 const outcome=(data,decode)=>{
  const statusKeys=decode?['decoder_create_status','decode_status','decode_callback_status']:['create_status','prepare_status','buffer_status','buffer_lock_status','encode_status','encode_callback_status'];
  if(statusKeys.some(key=>Number.isFinite(data[key])&&data[key]!==0))return t('不支援');
  if(!decode&&data.status==='unavailable')return t('不支援');
  const ok=probeBool(decode?(data.decodeOK??data.decoded_size_matches):(data.encodeOK??data.sample_produced));
  if(ok===false)return t('不支援');
  if(ok!==true)return t('不支援');
  const hardware=probeBool(decode?(data.hardwareDecoder??data.hardware_decoder?.value):(data.hardwareEncoder??data.hardware_encoder?.value));
  const mode=decode?data.decodingMode:null;
  return t(hardware===true||mode==='hardware'?'硬體加速可用':hardware===false||mode==='software'?'軟體運算':'可用 (加速未知)');
 };
 const audio=results.find(r=>r.key==='audio-codecs/PCM/48000x2'&&r.state==='complete')?.data?.capabilities||[];
 if(audio.length){heading('聲音編解碼實測');const section=list();for(const cap of audio){row(section,cap.codec.toUpperCase()+' · '+t('編碼實測'),t(cap.encode?(cap.hardwareEncode?'硬體加速可用':'軟體運算'):'不支援'));row(section,cap.codec.toUpperCase()+' · '+t('解碼實測'),t(cap.decode?(cap.hardwareDecode?'硬體加速可用':'軟體運算'):'不支援'));}}
 const separated=results.some(r=>/\/(encode|decode)$/.test(r.key));
 for(const decode of [false,true]){
  heading(decode?'解碼實測':'編碼實測');
  const wrap=document.createElement('div');wrap.className='hardware-table-wrap';
  const table=document.createElement('table');table.className='hardware-table';
  const head=table.createTHead().insertRow();
  for(const label of [decode?'格式 / 輸出':'格式 / 輸入','結果','後端','耗時']){const th=text('th',t(label));th.scope='col';head.append(th);}
  const body=table.createTBody();
  for(const result of results.filter(r=>r.key!=='inventory'&&!r.key.startsWith('audio-')&&!(r.data?.width===128&&r.data?.height===128)&&!/(?:^|\/)128x128(?:\/|$)/.test(r.key)&&(!separated||r.key.endsWith(decode?'/decode':'/encode')))){
   const data=result.data||{};const tr=body.insertRow();const base=result.key.replace(/\/(encode|decode)$/,'').replace(/\/1920x1080$/,'');
   tr.append(text('td',(data.probeKind==='windows-software'||data.probeKind==='software')?`${data.codec} / ${t('軟體獨立測試')}${data.width===1920&&data.height===1080?'':` / ${data.width}×${data.height}`}`:data.probeKind==='windows-native'?`${t('Windows 原生格式')} / ${base}`:base));
   tr.append(text('td',result.state==='complete'?outcome(data,decode):t(states[result.state]||'偵測未完成')));
   tr.append(text('td',(decode?data.decoderBackend:(data.encoderBackend||data.backend))||'—'));
   tr.append(text('td',separated&&Number.isFinite(result.durationMS)&&result.state!=='pending'?`${Math.round(result.durationMS)} ms`:'—'));
  }
  wrap.append(table);root.append(wrap);
 }

}
function selectSettingsTab(name) {
  cancelHardwareHold();
  document.querySelectorAll('[data-settings-tab]').forEach(tab => {
    const active = tab.dataset.settingsTab === name;
    tab.setAttribute('aria-selected', String(active));
    tab.tabIndex = active ? 0 : -1;
    document.getElementById(tab.getAttribute('aria-controls')).hidden = !active;
  });
  // 切換功能頁時重新遮蔽密碼。
  if(name==='hardware')renderHardwareAnalysis();
  $('#local-secret').type = 'password';
  $('#toggle-secret').textContent = i18n.t('顯示');
  $('#toggle-secret').setAttribute('aria-label', i18n.t('顯示連線密碼'));
}
const settingsTabs = [...document.querySelectorAll('[data-settings-tab]')];
settingsTabs.forEach((tab, index) => {
  tab.addEventListener('click', () => selectSettingsTab(tab.dataset.settingsTab));
  tab.addEventListener('keydown', event => {
    let next = index;
    if (event.key === 'ArrowDown') next = (index + 1) % settingsTabs.length;
    else if (event.key === 'ArrowUp') next = (index + settingsTabs.length - 1) % settingsTabs.length;
    else if (event.key === 'Home') next = 0;
    else if (event.key === 'End') next = settingsTabs.length - 1;
    else return;
    event.preventDefault();
    selectSettingsTab(settingsTabs[next].dataset.settingsTab);
    settingsTabs[next].focus();
  });
});
$('#open-settings').addEventListener('click', () => {
  if (!state) { toast(i18n.t('本機資訊尚未載入，請稍後再試。'), true); return; }
  const { info } = state;
  $('#settings-hostname').textContent = info.hostname || i18n.t('本機電腦');
  $('#settings-platform').textContent = `${{ darwin: 'macOS', windows: 'Windows', linux: 'Linux' }[info.platform] || info.platform} / ${info.architecture}`;
  $('#settings-room').textContent = info.room;
  $('#settings-version').textContent = info.version;
  $('#settings-path').textContent = info.configPath;
  $('#settings-path').dataset.tooltip = info.configPath;
  selectSettingsTab('general');
  openDialog('#settings-dialog');
});
$('#add-site').addEventListener('click', () => editSite());
$('#search').addEventListener('input', () => { if (state) renderSites(); });
$('.brand').addEventListener('click', event => { event.preventDefault(); rememberGroup('*'); $('#search').value = ''; if (state) renderLibrary(); });
document.querySelectorAll('dialog .close').forEach(element => element.addEventListener('click', () => { if (!busy) element.closest('dialog').close(); }));
document.querySelectorAll('dialog').forEach(dialog => dialog.addEventListener('cancel', event => { if (busy) event.preventDefault(); }));
$('#connect-dialog').addEventListener('close', () => { $('#connect-form').elements.secret.value = ''; });
$('#site-form').addEventListener('submit', event => {
  event.preventDefault();
  action(async () => {
    const values = Object.fromEntries(new FormData(event.target));
    for (const key of Object.keys(values)) values[key] = values[key].trim();
    values.id ||= crypto.randomUUID();
    const library = structuredClone(state.library);
    const index = library.sites.findIndex(site => site.id === values.id);
    if (index === -1) library.sites.push(values); else library.sites[index] = values;
    await save(library);
    $('#site-dialog').close(); toast(i18n.t('站台已儲存'));
  });
});
$('#group-form').addEventListener('submit', event => {
  event.preventDefault();
  action(async () => {
    const group = Object.fromEntries(new FormData(event.target));
    group.name = group.name.trim();
    group.id ||= crypto.randomUUID();
    const library = structuredClone(state.library);
    const index = library.groups.findIndex(value => value.id === group.id);
    if (index === -1) library.groups.push(group); else library.groups[index] = group;
    await save(library);
    $('#group-dialog').close(); toast(i18n.t('群組已儲存'));
  });
});
$('#connect-form').addEventListener('submit', event => {
  event.preventDefault();
  action(async () => {
    const form = event.target;
    const payload={id:form.elements.id.value,secret:form.elements.secret.value,remember:form.elements.remember.checked};
    payload.terminal=pendingTerminalSite?.id===payload.id;
    payload.files=pendingFilesSite?.id===payload.id;
    payload.diagnostics=pendingDiagnosticSite?.id===payload.id;
    await startConnection(`viewer:${payload.id}`,$('#connect-name').textContent,()=>api('viewer/start','POST',payload));
  });
});
$('#confirm-form').addEventListener('submit', event => {
  event.preventDefault();
  action(async () => { if (confirmAction) await confirmAction(); confirmCancelAction = null; $('#confirm-dialog').close(); confirmAction = null; });
});
$('#confirm-dialog').addEventListener('close', () => {
  const onCancel = confirmCancelAction;
  confirmAction = confirmCancelAction = null;
  if (onCancel) Promise.resolve().then(onCancel).catch(error => toast(error.message, true));
});
function renderQuick() {
  const quick = state.quick;
  $('#quick-room').disabled = !!quick;
  $('#quick-submit').disabled = !!quick;
  $('#quick-stop').hidden = !quick;
  $('#quick-status').hidden = !quick;
  if (quick) {
    const labels = { waiting: i18n.t('等待遠端回應'), password: i18n.t('等待輸入連線密碼'), authenticating: i18n.t('正在驗證密碼'), connected: i18n.t('已收到遠端畫面') };
    setText($('#quick-status'), `${quick.room} · ${labels[quick.stage] || i18n.t('連線中')}`);
    $('#quick-stop').dataset.tooltip = quick.stage === 'connected' ? i18n.t('關閉快速連線') : i18n.t('取消快速連線');
  }
  const prompt = state.passwordPrompt;
  const dialog = $('#quick-password-dialog');
  if (!prompt) { if (dialog.open) dialog.close(); return; }
  setText($('#quick-password-room'), prompt.room);
  setText($('#quick-password-message'), i18n.t(prompt.message));
  if (!dialog.open && !document.querySelector('dialog[open]')) {
    $('#quick-password-form').reset();
    $('#quick-password-form').elements.remember.checked = !!prompt.remember;
    dialog.dataset.processKey = prompt.key;
    openDialog('#quick-password-dialog');
  }
}
$('#quick-form').addEventListener('submit', event => {
	event.preventDefault();
	action(async () => {
		const room = $('#quick-room').value.trim();
		if (!room) throw new Error(i18n.t('請先貼上遠端 ID'));
		$('#quick-password-form').reset();
		$('#quick-password-room').textContent = room;
		$('#quick-password-message').textContent = i18n.t('此裝置需要連線密碼，請輸入被控端提供的密碼。');
		$('#quick-password-dialog').dataset.processKey = 'new';
		openDialog('#quick-password-dialog');
	});
});
function cancelQuick(key = 'quick') {
	if (key === 'new') {
		$('#quick-password-dialog').close();
		return;
	}
	action(async () => {
    await api('stop', 'POST', { key });
    $('#quick-password-dialog').close();
    if(connectionWait?.key===key)connectionWait=null;
    if (key === 'quick') state.quick = null;
    state.passwordPrompt = null;
    renderQuick();
    toast(i18n.t('快速連線已關閉'));
  });
}
$('#quick-stop').addEventListener('click', () => cancelQuick());
document.querySelectorAll('.quick-cancel').forEach(element => element.addEventListener('click', () => cancelQuick($('#quick-password-dialog').dataset.processKey)));
$('#quick-password-dialog').addEventListener('cancel', event => { event.preventDefault(); if (!busy) cancelQuick($('#quick-password-dialog').dataset.processKey); });
$('#quick-password-dialog').addEventListener('close', () => { $('#quick-password-form').elements.secret.value = ''; });
$('#quick-password-form').addEventListener('submit', event => {
	event.preventDefault();
	action(async () => {
		const key = $('#quick-password-dialog').dataset.processKey;
    const payload={secret:event.target.elements.secret.value,remember:event.target.elements.remember.checked};
    const room=$('#quick-room').value.trim();
    await startConnection(key==='new'?'quick':key,$('#quick-password-room').textContent,()=>key==='new'?api('quick/start','POST',{...payload,room}):api('quick/password','POST',{...payload,key}));
  });
});
$('#settings-dialog').addEventListener('close', () => {
  $('#local-secret').type = 'password';
  $('#toggle-secret').textContent = i18n.t('顯示');
  $('#toggle-secret').setAttribute('aria-label', i18n.t('顯示連線密碼'));
});
const systemTheme = matchMedia('(prefers-color-scheme: dark)');
function applyPreferences(preferences) {
  $('#ui-mcp-enabled').checked=!!preferences?.mcpEnabled;
 $('#ui-mcp-open-display').checked=!!preferences?.mcpOpenDisplay;
 $('#ui-mcp-whitelist-enabled').checked=preferences?.mcpWhitelistEnabled!==false;
 $('#ui-mcp-whitelist').value=(preferences?.mcpWhitelist || ['127.0.0.1']).join('\n');
 $('#ui-mcp-whitelist').disabled=!$('#ui-mcp-whitelist-enabled').checked;
  const values = preferences || { language: 'auto', theme: 'default' };
  i18n.apply(values.language);
  document.documentElement.dataset.theme = values.theme === 'default' ? (systemTheme.matches ? 'dark' : 'light') : values.theme;
  $('#ui-language').value = values.language;
  $('#ui-theme').value = values.theme;
  $('#ui-hints').checked = !values.disableHints;
 $('#ui-key-mapping').checked=!values.disableKeyMapping;
 $('#ui-fit-window').checked=!!values.fitWindow;
 $('#ui-close-on-disconnect').checked=!!values.closeWindowOnDisconnect;
 $('#ui-close-when-idle').checked=!!values.closeWhenIdle;
 $('#ui-remote-audio').checked=!!values.remoteAudio;renderAudioSettings(values.audioCodec||'opus');
 $('#ui-auto-reconnect').checked=!!values.autoReconnect;
 if(values.autoReconnect)$('#ui-close-on-disconnect').checked=false;
 $('#ui-enhancement').checked=!!values.imageEnhancement;
 $('#ui-interpolation').checked=!!values.interpolation;
 $('#ui-interpolation-method').value=values.interpolationMethod||'';
 $('#ui-gop').value=values.keyframeInterval||10;
 $('#ui-source-fps').value=(values.sourceFPSLimit>=5&&values.sourceFPSLimit<=60?values.sourceFPSLimit:20);$('#ui-bitrate-limit').value=(values.bitrateLimitMbps>=1&&values.bitrateLimitMbps<=64?values.bitrateLimitMbps:12);
 renderInterpolationSupport();
 refreshSuperResolution(values.superResolution);
 refreshCoreMLModels(values.coreMLModel);
 $('#ui-enhancement-strategy').value=values.enhancementStrategy||'quality';
 $('#ui-enhancement-budget').value=values.enhancementBitrateMbps||12;
 renderEnhancementStrategy();
	$('#direct-listen').checked = !!values.directListen;
 $('#tailcat-mode').checked = !!values.tailcatEnabled;
 $('#transport-summary').textContent=i18n.t(values.tailcatEnabled?'WebRTC / Tailcat 虛擬傳輸':'WebRTC / 自動協商');
 renderPrelogin();
  hints.setEnabled(!values.disableHints);
  refreshCodecOptions(values.codec);
 $('#stream-codec-goal').value=values.codecGoal||'balanced';
  if (state) { renderDevice(); renderLibrary(); renderQuick();
 renderRelease(state.updates); }
 preferencesBaseline=readPreferenceControls();
}
function refreshAudioCodecOptions(selected){
 const codecs=$('#ui-audio-codec'),capabilities=state?.audioCapabilities;
 const pending=!Array.isArray(capabilities);
 // 此偏好要求遠端使用指定格式；本機須能解碼，來源能力仍由連線協商確認。
 // AAC 硬體優先允許軟體備援，不能只因本機沒有硬體加速就停用。
 const options=[['auto','自動 (按排列順序優先)'],['aac','AAC 硬體'],['opus','Opus 軟體'],['aac-software','AAC 軟體'],['pcm','PCM 未壓縮']]
  .map(([value,label])=>[value,i18n.t(label),!!capabilities?.some(cap=>(value==='auto'||cap.codec===value.replace('-software',''))&&cap.decode)]);
 const labels=[i18n.t('可用'),i18n.t('不支援'),i18n.t('聲音能力偵測中…')];
 const signature=JSON.stringify([pending,options,labels]);
 if(codecs.dataset.optionsSignature!==signature){
  const available=document.createElement('optgroup');available.label=labels[0];
  const unsupported=document.createElement('optgroup');unsupported.label=labels[1];unsupported.disabled=true;
  codecs.replaceChildren();
  if(pending){
   const option=text('option',labels[2]);option.value=selected;option.disabled=true;codecs.append(option);
  }else{
   for(const [value,label,supported] of options){
    const option=text('option',label);option.value=value;option.disabled=!supported;
    (supported?available:unsupported).append(option);
   }
  }
  codecs.append(available,unsupported);
  codecs.dataset.optionsSignature=signature;
 }
 if(pending)codecs.querySelector('option').value=selected;
 codecs.value=selected;
 codecs.disabled=pending||busy;
}
function renderAudioSettings(selected=$('#ui-audio-codec').value||state?.preferences?.audioCodec||'opus'){
 refreshAudioCodecOptions(selected);
 const enabled=$('#ui-remote-audio').checked;
 for(const id of ['#audio-quality-note','#audio-capabilities'])$(id).hidden=!enabled;
 const codec=$('#ui-audio-codec').value.replace('-software','');
 if(codec==='auto'&&Array.isArray(state?.audioCapabilities)){setText($('#audio-capabilities'), ['AAC 硬體','Opus 軟體','AAC 軟體','PCM 未壓縮'].map(label=>i18n.t(label)).join(' → '));return;}
 const caps=state?.audioCapabilities?.find(c=>c.codec===codec);
 setText($('#audio-capabilities'), !caps?i18n.t('聲音能力偵測中…'):i18n.t(caps.hardwareDecode?'本機 {codec}：硬體解碼可用':caps.decode?'本機 {codec}：軟體解碼可用':'本機 {codec}：不可用').replace('{codec}',codec==='opus'?'Opus':codec.toUpperCase()));
}
function refreshCodecGoalState() {
 const codecs=$('#stream-codec');
 $('#stream-codec-goal').disabled=codecs.disabled||codecs.value!=='auto';
}
function refreshCodecOptions(selected) {
  const codecs = $('#stream-codec');
  codecs.replaceChildren();
  const available = document.createElement('optgroup'); available.label = i18n.t('可用');
  const unsupported = document.createElement('optgroup'); unsupported.label = i18n.t('不支援'); unsupported.disabled = true;
  for (const [value, label, supported] of [
    ['auto', '自動 (按排列順序優先)', true],
    ['hardware-hevc', 'HEVC (H.265) 硬體', !!state?.videoCapabilities?.some(cap => cap.codec === 'hardware-hevc' && cap.encode)],
    ['hardware-h264', 'H.264 硬體', !!state?.videoCapabilities?.some(cap => cap.codec === 'hardware-h264' && cap.encode)],
    ['software-av1', 'AV1 軟體', !!state?.videoCapabilities?.some(cap => cap.codec === 'software-av1' && cap.encode)],
    ['hardware-av1', 'AV1 硬體', !!state?.videoCapabilities?.some(cap => cap.codec === 'hardware-av1' && cap.encode)],
    ['hardware-jpeg', 'JPEG 硬體', !!state?.hardwareJPEG],
    ['software-jpeg', 'JPEG 軟體', true]
  ]) {
    if (value === 'hardware-av1' && !state?.videoCapabilities?.some(cap => cap.codec === 'hardware-av1')) continue;
    const option = text('option', i18n.t(label)); option.value = value; option.disabled = !supported;
    (supported ? available : unsupported).append(option);
  }
  codecs.append(available, unsupported); codecs.value = selected || 'auto';
 refreshCodecGoalState();

}
function readPreferenceControls() {
 return { remoteAudio:$('#ui-remote-audio').checked, audioCodec:$('#ui-audio-codec').value, tailcatEnabled:$('#tailcat-mode').checked, mcpOpenDisplay:$('#ui-mcp-open-display').checked, mcpWhitelistEnabled:$('#ui-mcp-whitelist-enabled').checked, mcpWhitelist:[...new Set($('#ui-mcp-whitelist').value.split(/\r?\n/).map(v=>v.trim()).filter(Boolean))], mcpEnabled:$('#ui-mcp-enabled').checked, fitWindow:$('#ui-fit-window').checked, autoReconnect:$('#ui-auto-reconnect').checked, closeWhenIdle:$('#ui-close-when-idle').checked, closeWindowOnDisconnect:$('#ui-close-on-disconnect').checked, sourceFPSLimit:Number($('#ui-source-fps').value), bitrateLimitMbps:Number($('#ui-bitrate-limit').value), keyframeInterval:Number($('#ui-gop').value), interpolation: $('#ui-interpolation').checked, interpolationMethod: $('#ui-interpolation-method').value, coreMLModel: $('#ui-coreml-model').value || 'quicksrnet-small', enhancementStrategy: $('#ui-enhancement-strategy').value, enhancementBitrateMbps: Number($('#ui-enhancement-budget').value), superResolution: $('#ui-super-resolution').value, imageEnhancement: $('#ui-enhancement').checked, language: $('#ui-language').value, theme: $('#ui-theme').value, codec: $('#stream-codec').value, codecGoal: $('#stream-codec-goal').value, disableHints: !$('#ui-hints').checked, disableKeyMapping:!$('#ui-key-mapping').checked, directListen: $('#direct-listen').checked };
}
async function savePreferences() {
  if (!state || busy) return;
 for(const id of ['#ui-source-fps','#ui-bitrate-limit','#ui-gop']){if(!$(id).checkValidity()){$(id).reportValidity();return}}
  const previous = state.preferences;
 if(!$('#ui-enhancement-budget').checkValidity()){$('#ui-enhancement-budget').reportValidity();return}
  const values=readPreferenceControls();
  const preferences=Object.fromEntries(Object.entries(values).filter(([key,value])=>JSON.stringify(value)!==JSON.stringify(preferencesBaseline[key])));
  if(!Object.keys(preferences).length)return;
  $('#ui-mcp-whitelist-enabled').disabled=true;$('#ui-mcp-whitelist').disabled=true;
 $('#ui-mcp-enabled').disabled=true;
 $('#ui-language').disabled = true;
  $('#ui-theme').disabled = true;
  $('#ui-hints').disabled = true;
 $('#ui-key-mapping').disabled=true;
 $('#ui-fit-window').disabled=true;$('#ui-remote-audio').disabled=true;$('#ui-audio-codec').disabled=true;
 $('#ui-source-fps').disabled=true;$('#ui-bitrate-limit').disabled=true;$('#ui-gop').disabled=true;$('#ui-interpolation').disabled=true;$('#ui-interpolation-method').disabled=true;$('#ui-enhancement').disabled=true;$('#ui-super-resolution').disabled=true;$('#ui-coreml-model').disabled=true;$('#ui-enhancement-strategy').disabled=true;$('#ui-enhancement-budget').disabled=true;
  $('#stream-codec').disabled = true;
 $('#stream-codec-goal').disabled = true;
	$('#direct-listen').disabled = true;
 $('#tailcat-mode').disabled = true;
  await action(async () => {
    try {
      await api('preferences', 'PUT', preferences);
      state.preferences = {...state.preferences, ...preferences};
      applyPreferences(state.preferences);
    } catch (error) { applyPreferences(previous); throw error; }
  });
  $('#ui-mcp-whitelist-enabled').disabled=false;$('#ui-mcp-whitelist').disabled=!$('#ui-mcp-whitelist-enabled').checked;
 $('#ui-mcp-enabled').disabled=false;
 $('#ui-language').disabled = false;
  $('#ui-theme').disabled = false;
  $('#ui-hints').disabled = false;
 $('#ui-key-mapping').disabled=false;
 $('#ui-fit-window').disabled=false;$('#ui-remote-audio').disabled=false;renderAudioSettings();
 $('#ui-source-fps').disabled=false;$('#ui-bitrate-limit').disabled=false;$('#ui-gop').disabled=false;$('#ui-interpolation').disabled=false;renderInterpolationSupport();$('#ui-enhancement').disabled=false;$('#ui-super-resolution').disabled=false;$('#ui-coreml-model').disabled=false;$('#ui-enhancement-strategy').disabled=false;$('#ui-enhancement-budget').disabled=false;
  $('#stream-codec').disabled = false;
 refreshCodecGoalState();
	$('#direct-listen').disabled = false;
 $('#tailcat-mode').disabled = false;
}
$('#ui-mcp-whitelist-enabled').addEventListener('change',savePreferences);
$('#ui-mcp-whitelist').addEventListener('change',savePreferences);
$('#ui-mcp-enabled').addEventListener('change',savePreferences);
$('#ui-mcp-open-display').addEventListener('change',savePreferences);
$('#ui-language').addEventListener('change', savePreferences);
$('#ui-theme').addEventListener('change', savePreferences);
$('#ui-hints').addEventListener('change', savePreferences);
$('#ui-key-mapping').addEventListener('change',savePreferences);
$('#ui-fit-window').addEventListener('change',savePreferences);
$('#ui-close-on-disconnect').addEventListener('change',()=>{if($('#ui-close-on-disconnect').checked)$('#ui-auto-reconnect').checked=false;savePreferences();});
$('#ui-auto-reconnect').addEventListener('change',()=>{if($('#ui-auto-reconnect').checked)$('#ui-close-on-disconnect').checked=false;savePreferences();});
$('#ui-close-when-idle').addEventListener('change',savePreferences);
$('#ui-remote-audio').addEventListener('change',()=>{renderAudioSettings();if($('#ui-remote-audio').checked)$('#audio-quality-note').scrollIntoView({block:'nearest'});savePreferences()});
$('#ui-audio-codec').addEventListener('change',()=>{renderAudioSettings();savePreferences()});
 $('#ui-enhancement').addEventListener('change',savePreferences);
 $('#ui-interpolation').addEventListener('change',savePreferences);
 $('#ui-interpolation-method').addEventListener('change',savePreferences);
 $('#ui-gop').addEventListener('change',savePreferences);
 $('#ui-source-fps').addEventListener('change',savePreferences);$('#ui-bitrate-limit').addEventListener('change',savePreferences);
 $('#ui-super-resolution').addEventListener('change',()=>{renderCoreMLModelRow();savePreferences();});
 $('#ui-coreml-model').addEventListener('change',savePreferences);
 $('#ui-enhancement-strategy').addEventListener('change',()=>{renderEnhancementStrategy();savePreferences()});
 $('#ui-enhancement-budget').addEventListener('change',()=>{renderEnhancementStrategy();savePreferences()});
$('#stream-codec').addEventListener('change', () => { refreshCodecGoalState(); savePreferences(); });
$('#stream-codec-goal').addEventListener('change', savePreferences);
$('#direct-listen').addEventListener('change', savePreferences);
systemTheme.addEventListener('change', () => { if (state) applyPreferences(state.preferences); });
window.addEventListener('languagechange', () => { if (state?.preferences.language === 'auto') applyPreferences(state.preferences); });
async function initialize() {
  try {
    await i18n.load();
    state = await api('state');
    state.library.groups ||= [];
    state.library.sites ||= [];
    selectedGroup=state.preferences?.selectedGroup ?? '*';
    if (rested) {
      // 沿用釋放前的連線狀態，期間結束的連線才會照常等待遠端恢復。
      state.sessions = rested.sessions;
      ({ lastNotice, lastHostConflict, releaseShown, passwordReminderDismissed } = rested);
      $('#search').value = rested.search;
    }
    applyPreferences(state.preferences);
    renderDevice(); renderLibrary(); renderQuick();
    if (rested) { siteList.scrollTop = rested.siteScroll; $('#groups').scrollTop = rested.groupScroll; }
    // 設定檔損壞時須告知原檔位置，停留較久讓使用者記下。
    if (!rested && state.startupNotices?.length) toast(state.startupNotices.map(i18n.t).join('\n'), true, { duration: 60000 });
    // 先讓主畫面完成一次繪製，再決定是否需要顯示背景最佳化提示。
    requestAnimationFrame(() => requestAnimationFrame(() => {
      startupMainReady = true;
      renderStartupOptimization();
    }));
    window.yourdeskInterfaceReady?.();
  } catch (error) {
    $('#connection-error').textContent = i18n.t(`無法載入介面：${error.message}。請重新執行 runUITest.command。`);
    $('#connection-error').hidden = false;
    return;
  }
  watchState();
  watchPresence();
}
// 視窗隱藏一段時間後，原生端會結束這個頁面以釋放記憶體，開啟時重新載入。傳回屆時要還原的內容；
// 有進行中的工作、提示或輸入時傳回空字串，暫不釋放。
window.yourdeskRest = () => {
  const active = !state || busy || connectionWait || siteRecovery.size || streamAutoRun || localUpdateUpload || releaseInProgress() ||
    startupOptimizationPending() || state.passwordPrompt || deepHardwareState?.status === 'running' ||
    !$('#notice').hidden || !/^(YD-)?$/.test($('#quick-room').value.trim()) || document.querySelector('dialog[open]');
  return active ? '' : JSON.stringify({ sessions: state.sessions, lastNotice, lastHostConflict, releaseShown, passwordReminderDismissed,
    search: $('#search').value, siteScroll: siteList.scrollTop, groupScroll: $('#groups').scrollTop });
};
// 閒置時等候變更通知。剛操作過、連線中、有對話框或站台正在恢復時，畫面也會因本機操作或時間而改變，
// 維持定期更新，由後端狀態校正。
let lastInput = 0;
async function watchState() {
  for (;;) {
    const urgent = connectionWait || startupOptimizationPending() || deepHardwareState?.status === 'running';
    const quiet = stateWatch.version && !urgent && Date.now() - lastInput > 30000 && !siteRecovery.size && !document.querySelector('dialog[open]');
    const wait = document.hidden && !connectionWait ? Infinity : lastStatePoll + (urgent || quiet ? 500 : 2500) - Date.now();
    if (busy || wait > 0) {
      await nap(stateWatch, busy ? 500 : wait);
      continue;
    }
    if (!quiet) stateWatch.version = '';
    lastStatePoll = Date.now();
    try {
      const { value } = await waitForChange(stateWatch);
      if (value) await updateRunning(value);
      if (busy) stateWatch.version = ''; // 操作進行中略過了部分內容，結束後須重新取得。
      $('#connection-error').hidden = true;
    } catch (error) {
      if (error.name === 'AbortError') continue;
      stateWatch.version = '';
      // 本機服務失聯時不要留下無限旋轉的 modal；偵測仍由後端自行管理。
      if ($('#startup-optimization-dialog').open) $('#startup-optimization-dialog').close();
      $('#connection-error').textContent = i18n.t('本機 Client UI 服務無法連線，請確認啟動終端仍在執行。');
      $('#connection-error').hidden = false;
      if(connectionWait)failConnection('本機 Client UI 服務無法連線，請確認啟動終端仍在執行。');
    }
  }
}
async function watchPresence() {
  for (;;) {
    if (document.hidden) { await nap(presenceWatch, Infinity); continue; }
    const requestedAt = Date.now();
    try {
      const { value } = await waitForChange(presenceWatch);
      if (presenceWatch.version) {
        if (value) applyPresence(value.sites, value.local, requestedAt);
      } else await refreshPresence(); // 沒有版本時無法等候變更，直接查詢。
    } catch (error) {
      if (error.name === 'AbortError') continue;
      presenceWatch.version = '';
      applyPresence({}, null, requestedAt);
    }
    await nap(presenceWatch, requestedAt + (presenceWatch.version ? 500 : 5000) - Date.now());
  }
}
for (const watch of [stateWatch, presenceWatch]) document.addEventListener('visibilitychange', () => {
  if (document.hidden) watch.controller?.abort();
  else resetWatch(watch);
});
for (const type of ['click', 'keydown', 'change', 'drop']) document.addEventListener(type, () => {
  lastInput = Date.now();
  if (stateWatch.version) resetWatch(stateWatch);
}, true);
// 對話框會擋住其他提示，關閉後須重新呈現。
document.addEventListener('close', () => resetWatch(stateWatch), true);
initialize();

async function checkUpdate(prerelease=false) {
  if(prerelease && !$('#force-update').checked)return;
  const control = $(prerelease?'#install-prerelease':'#check-update');
  control.disabled = true;
  $('#download-update').hidden = true;
  $('#update-status').textContent = i18n.t('正在檢查更新…');
  try {
    const result = await api(prerelease?'updates?force=true&prerelease=true':$('#force-update').checked?'updates?force=true':'updates');
    $('#update-status').textContent = i18n.t(result.message) + (result.version ? ` ${result.version}` : '');
    $('#download-update').hidden = !result.available;
    state.updates=result;renderRelease(result,true);
  } catch (error) { $('#update-status').textContent = i18n.t(error.message); }
  finally {
    const value=state?.updates || {};
    control.disabled=!!(value.notesTest || value.downloading || value.opening || value.installAt || value.local&&value.local.phase!=='failed');
  }
}
$('#check-update').addEventListener('click', () => checkUpdate());
$('#install-prerelease').addEventListener('click', () => checkUpdate(true));
$('#force-update').addEventListener('change', () => { $('#install-prerelease').hidden = !$('#force-update').checked; });
$('#download-update').addEventListener('click', () => action(downloadUpdate));

// 使用原生拖曳影像預覽；篩選時僅重排可見站台，隱藏項目保留原位置。
const siteList = $('#site-list');
function clearSiteDrag() {
  siteDrag = null;
  siteList.querySelectorAll('.dragging, .drop-before, .drop-after').forEach(card => card.classList.remove('dragging', 'drop-before', 'drop-after'));
}
siteList.addEventListener('dragstart', event => {
  const card = event.target.closest('.site-card');
  if (!card || busy) { event.preventDefault(); return; }
  siteDrag = { id: card.dataset.siteId, target: null, after: false };
  event.dataTransfer.effectAllowed = 'move';
  event.dataTransfer.setData('text/plain', siteDrag.id);
  const bounds = card.getBoundingClientRect();
  event.dataTransfer.setDragImage(card, event.clientX - bounds.left, event.clientY - bounds.top);
  requestAnimationFrame(() => { if (siteDrag?.id === card.dataset.siteId) card.classList.add('dragging'); });
});
siteList.addEventListener('dragover', event => {
  if (!siteDrag) return;
  event.preventDefault();
  event.dataTransfer.dropEffect = 'move';
  siteList.querySelectorAll('.drop-before, .drop-after').forEach(card => card.classList.remove('drop-before', 'drop-after'));
  const cards = [...siteList.querySelectorAll('.site-card')];
  const target = cards.find(card => event.clientY < card.getBoundingClientRect().bottom) || cards.at(-1);
  siteDrag.target = target?.dataset.siteId || null;
  if (target && siteDrag.target !== siteDrag.id) {
    const bounds = target.getBoundingClientRect();
    siteDrag.after = event.clientY >= bounds.top + bounds.height / 2;
    target.classList.add(siteDrag.after ? 'drop-after' : 'drop-before');
  }
  const bounds = siteList.getBoundingClientRect();
  if (event.clientY < bounds.top + 36) siteList.scrollTop -= 18;
  else if (event.clientY > bounds.bottom - 36) siteList.scrollTop += 18;
});
siteList.addEventListener('dragleave', event => {
  if (siteDrag && !siteList.contains(event.relatedTarget)) {
    siteDrag.target = null;
    siteList.querySelectorAll('.drop-before, .drop-after').forEach(card => card.classList.remove('drop-before', 'drop-after'));
  }
});
siteList.addEventListener('drop', event => {
  if (!siteDrag) return;
  event.preventDefault();
  const { id, target, after } = siteDrag;
  const visible = [...siteList.querySelectorAll('.site-card')].map(card => card.dataset.siteId);
  clearSiteDrag();
  if (!target || id === target || busy) return;
  const ordered = visible.filter(value => value !== id);
  ordered.splice(ordered.indexOf(target) + (after ? 1 : 0), 0, id);
  if (ordered.every((value, index) => value === visible[index])) return;
  action(async () => {
    const library = structuredClone(state.library);
    const byID = new Map(library.sites.map(site => [site.id, site]));
    const visibleIDs = new Set(visible);
    let index = 0;
    library.sites = library.sites.map(site => visibleIDs.has(site.id) ? byID.get(ordered[index++]) : site);
    await save(library);
    toast(i18n.t('站台順序已儲存'));
  });
});
siteList.addEventListener('dragend', () => { clearSiteDrag(); if (state) renderSites(); });

async function refreshPresence() {
  if (!state || checkingPresence || document.hidden) return;
  if (presenceWatch.version) { resetWatch(presenceWatch); return; } // 由等候變更的迴圈立即重新查詢。
  checkingPresence = true;
  const requestedAt=Date.now();
  try {
   const [sites,local]=await Promise.allSettled([api('presence'),api('presence/local')]);
   applyPresence(sites.status==='fulfilled'?sites.value:{},local.status==='fulfilled'?local.value:null,requestedAt);
  }
  finally { checkingPresence = false; }
}
function applyPresence(sites,local,requestedAt) {
  sitePresence=sites;
  localPresence=local||{room:localPresenceRoom(),online:null};
  renderHostStatus();
  for(const [id,recovery] of siteRecovery){
   const site=state.library.sites.find(site=>site.id===id);
   if(Date.now()>=recovery.expires || (requestedAt>=recovery.readyAfter && siteOnline(site)===true))siteRecovery.delete(id);
  }
  // 僅更新圖示，避免干擾拖拉或鍵盤焦點。
  document.querySelectorAll('.site-card').forEach(card => {
    const site=state.library.sites.find(site=>site.id===card.dataset.siteId);
    applySiteCapabilities(card,site);
    const icon = card.querySelector('.mini-device');
    applySiteDeviceStatus(icon,site);
  });
}

$('#sidebar-add-group').addEventListener('click', () => editGroup());
const groupMenu = text('div', '', 'group-context-menu');
groupMenu.setAttribute('role', 'menu'); groupMenu.hidden = true;
document.body.append(groupMenu);
let groupMenuAnchor;
function closeGroupMenu(restoreFocus = false) {
  groupMenu.hidden = true;
  if (restoreFocus) groupMenuAnchor?.focus();
}
function openGroupMenu(group, x, y, anchor) {
  if (busy) return;
  groupMenuAnchor = anchor;
  groupMenu.replaceChildren();
  for (const [label, handler, danger] of [['改名', () => editGroup(group), false], ['刪除', () => deleteGroup(group), true]]) {
    const item = button(i18n.t(label), `group-menu-item${danger ? ' danger' : ''}`, () => { closeGroupMenu(); handler(); });
    item.setAttribute('role', 'menuitem'); groupMenu.append(item);
  }
  groupMenu.hidden = false;
  groupMenu.style.left = `${Math.max(8, Math.min(x, innerWidth - groupMenu.offsetWidth - 8))}px`;
  groupMenu.style.top = `${Math.max(8, Math.min(y, innerHeight - groupMenu.offsetHeight - 8))}px`;
  groupMenu.firstElementChild.focus();
}
document.addEventListener('pointerdown', event => { if (!groupMenu.contains(event.target)) closeGroupMenu(); });
window.addEventListener('resize', () => closeGroupMenu());
$('#groups').addEventListener('scroll', () => closeGroupMenu());
groupMenu.addEventListener('keydown', event => {
  if (event.key === 'Escape' || event.key === 'Tab') { closeGroupMenu(true); if (event.key === 'Escape') event.preventDefault(); return; }
  const items = [...groupMenu.children];
  const index = items.indexOf(document.activeElement);
  if (event.key === 'ArrowDown' || event.key === 'ArrowUp') { event.preventDefault(); items[(index + (event.key === 'ArrowDown' ? 1 : items.length - 1)) % items.length].focus(); }
});
function clearGroupDrag() {
  groupDrag = null;
  $('#groups').querySelectorAll('.dragging, .drop-before, .drop-after').forEach(row => row.classList.remove('dragging', 'drop-before', 'drop-after'));
}
$('#groups').addEventListener('dragstart', event => {
  const row = event.target.closest('[data-group-id]');
  if (!row || busy) { event.preventDefault(); return; }
  closeGroupMenu(); groupDrag = { id: row.dataset.groupId, target: null, after: false };
  event.dataTransfer.effectAllowed = 'move'; event.dataTransfer.setData('text/plain', groupDrag.id);
  requestAnimationFrame(() => { if (groupDrag?.id === row.dataset.groupId) row.classList.add('dragging'); });
});
$('#groups').addEventListener('dragover', event => {
  if (!groupDrag) return;
  event.preventDefault(); event.dataTransfer.dropEffect = 'move';
  const rows = [...$('#groups').querySelectorAll('[data-group-id]')];
  rows.forEach(row => row.classList.remove('drop-before', 'drop-after'));
  const target = rows.find(row => event.clientY < row.getBoundingClientRect().bottom) || rows.at(-1);
  groupDrag.target = target?.dataset.groupId;
  if (target && groupDrag.target !== groupDrag.id) {
    const bounds = target.getBoundingClientRect(); groupDrag.after = event.clientY >= bounds.top + bounds.height / 2;
    target.classList.add(groupDrag.after ? 'drop-after' : 'drop-before');
  }
  const bounds = $('#groups').getBoundingClientRect();
  if (event.clientY < bounds.top + 25) $('#groups').scrollTop -= 12;
  else if (event.clientY > bounds.bottom - 25) $('#groups').scrollTop += 12;
});
$('#groups').addEventListener('drop', event => {
  if (!groupDrag) return;
  event.preventDefault();
  const { id, target, after } = groupDrag; clearGroupDrag();
  if (!target || id === target || busy) return;
  action(async () => {
    const library = structuredClone(state.library);
    const moved = library.groups.find(group => group.id === id);
    if (!moved) return;
    library.groups = library.groups.filter(group => group.id !== id);
    const index = library.groups.findIndex(group => group.id === target);
    if (index < 0) return;
    library.groups.splice(index + (after ? 1 : 0), 0, moved);
    await save(library); toast(i18n.t('群組順序已儲存'));
  });
});
$('#groups').addEventListener('dragend', clearGroupDrag);

$('#dismiss-password-reminder').addEventListener('click', () => { passwordReminderDismissed = true; $('#password-reminder').hidden = true; });
$('#change-initial-password').addEventListener('click', () => { $('#open-settings').click(); selectSettingsTab('security'); $('#new-local-secret').focus(); });
$('#save-local-password').addEventListener('click', () => action(async () => {
  const input = $('#new-local-secret');
  if (!input.value || !input.reportValidity()) return;
  await api('local-password', 'PUT', { secret: input.value });
  input.value = '';
  await updateRunning();
  toast(i18n.t('連線密碼已更新'));
}));
$('#new-local-secret').addEventListener('input', renderSecretNote);
$('#generate-local-password').addEventListener('click', () => {
  const letters = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567';
  $('#new-local-secret').value = Array.from(crypto.getRandomValues(new Uint8Array(16)), byte => letters[byte & 31]).join('');
  renderSecretNote();
});
$('#settings-dialog').addEventListener('close', () => { $('#new-local-secret').value = ''; renderSecretNote(); });

$('#export-config').addEventListener('click', () => action(async () => {
  const result = await api('library/export', 'POST');
  toast(i18n.t('已匯出至下載資料夾') + '：' + result.path);
}));
$('#import-config').addEventListener('click', () => { if (!busy) $('#import-config-file').click(); });
$('#import-config-file').addEventListener('change', async event => {
  const file = event.target.files[0];
  event.target.value = '';
  if (!file) return;
  await action(async () => {
    if (file.size > 1024 * 1024) throw new Error(i18n.t('設定檔不可超過 1 MB'));
    let library;
    try { library = JSON.parse(await file.text()); } catch { throw new Error(i18n.t('設定檔格式無效')); }
    if (!library || !Array.isArray(library.groups) || !Array.isArray(library.sites)) throw new Error(i18n.t('設定檔格式無效'));
    // 僅匯入站台欄位，連線服務與密碼由本機管理。
    library = { groups: library.groups.map(g => ({ id: g.id, name: g.name })), sites: library.sites.map(s => ({ id: s.id, name: s.name, room: s.room, group: s.group || '', note: s.note || '' })) };
    confirmDelete(i18n.t('匯入站台設定檔'), i18n.t('匯入將取代目前的站台與群組，是否繼續？') + ` (${library.groups.length} / ${library.sites.length})`, async () => {
      await save(library);
      rememberGroup('*'); renderLibrary();
      toast(i18n.t('站台設定已匯入'));
    });
    $('#confirm-form button[type="submit"]').textContent = i18n.t('確認匯入');
  });
});

// 更新檢查在 Go 常駐程序執行，視窗隱藏時仍依 12 小時週期運作。
let releaseShown = '';
let localUpdateUpload = null;
let localUpdateCancelling = false;
function renderLocalUpdate(value) {
 const local=value?.local || (localUpdateUpload&&!localUpdateUpload.id?localUpdateUpload.preview:null);
 const extension=value?.localExtension || ({windows:'.zip',darwin:'.dmg'}[state?.info?.platform] || '');
 const otaBusy=value?.downloading || value?.opening || Number(value?.installAt)>0;
 const localBusy=!!localUpdateUpload || !!local&&local.phase!=='failed';
 $('#local-update').hidden=!extension;
 $('#local-update-file').accept=extension;
 $('#local-update').disabled=!!(otaBusy || localBusy || value?.notesTest);
 $('#install-prerelease').disabled=!!(otaBusy || localBusy || value?.notesTest);
 if(!local)return localBusy;
 if(!$('#local-update-dialog').open&&!document.querySelector('dialog[open]'))openDialog('#local-update-dialog');
 setText($('#local-update-name'), local.name);
 setText($('#local-update-version'), local.version?`${state?.info?.version || ''} → ${local.version} · ${local.architecture || state?.info?.architecture || ''}`:'');
 const labels={selected:'正在準備套件…',uploading:'正在準備套件…',validating:'正在驗證更新…',ready:'套件驗證完成，請確認後開始更新。',installing:'正在準備自動安裝…',failed:'本地更新未完成。'};
 setText($('#local-update-status'), i18n.t(localUpdateCancelling?'正在取消…':labels[local.phase] || '正在準備套件…'));
 const progress=$('#local-update-progress');
 progress.hidden=!['selected','uploading','validating','installing'].includes(local.phase);
 if(['validating','installing'].includes(local.phase))progress.removeAttribute('value');
 else progress.value=local.size?Math.min(100,Math.floor(Number(local.bytes || 0)/local.size*100)):0;
 $('#local-update-authorization').hidden=!local.requiresAuthorization;
 $('#local-update-error').hidden=!local.error;
 setText($('#local-update-error'), i18n.t(local.error || ''));
 $('#local-update-install').disabled=local.phase!=='ready' || localUpdateCancelling;
 $('#local-update-cancel').disabled=local.phase==='installing' || localUpdateCancelling;
 $('#local-update-close').disabled=local.phase==='installing' || localUpdateCancelling;
 setText($('#local-update-cancel'), i18n.t(local.phase==='failed'?'關閉':'取消'));
 return localBusy;
}

$('#local-update').addEventListener('click',()=>{
 if(!busy&&!$('#local-update').disabled)$('#local-update-file').click();
});
$('#local-update-file').addEventListener('change',async event=>{
 const file=event.target.files[0];event.target.value='';
 if(!file || busy || $('#local-update').disabled)return;
 const extension=$('#local-update-file').accept;
 if(!file.name.toLowerCase().endsWith(extension) || !extension){toast(i18n.t('請選擇此系統的 YourDesk 更新套件。'),true);return;}
 if(!file.size || file.size>2*1024*1024*1024){toast(i18n.t('更新套件必須介於 1 byte 與 2 GB。'),true);return;}
 const run={id:null,cancelled:false,controller:new AbortController(),preview:{name:file.name,size:file.size,phase:'selected'}};
 localUpdateUpload=run;
 trackRelease();
 $('#local-update-error').hidden=true;
 openDialog('#local-update-dialog');
 renderRelease(state.updates);
 try {
  run.begin=api('updates/local','POST',{name:file.name,size:file.size});
  const initial=await run.begin;
  run.id=initial.local.id;
  if(run.cancelled)return;
  state.updates=initial;renderRelease(initial);
  const timeout=setTimeout(()=>run.controller.abort(),10*60*1000);
  let response;
  try {
   response=await fetch(`/api/updates/local?id=${encodeURIComponent(run.id)}`,{method:'PUT',headers:{'X-YourDesk-Token':token,'Content-Type':'application/octet-stream'},body:file,signal:run.controller.signal});
  } finally {clearTimeout(timeout);}
  const result=await response.json();
  if(!response.ok)throw new Error(result.error || i18n.t('本地更新未完成。'));
  if(run.cancelled)return;
  state.updates=result;
 } catch(error) {
  if(run.cancelled)return;
  try {state.updates=await api('updates/state');}catch{}
  // 連線在建立工作或傳送檔案途中中斷時，也提供可關閉的結果。
  const local=state.updates.local;
  if(!local || local.id===run.id&&local.phase!=='failed'){
   if(run.id)try{await api('updates/local/cancel','POST',{id:run.id});}catch{}
   state.updates.local={...run.preview,id:'',phase:'failed',error:error.name==='AbortError'?i18n.t('套件準備逾時，請重新選擇檔案。'):error.message};
  }
 } finally {
  if(localUpdateUpload===run)localUpdateUpload=null;
  if(!run.cancelled)renderRelease(state.updates);
 }
});

async function cancelLocalUpdate(){
 if(localUpdateCancelling || state?.updates?.local?.phase==='installing')return;
 localUpdateCancelling=true;
 const run=localUpdateUpload;
 if(run){run.cancelled=true;run.controller.abort();}
 renderRelease(state.updates);
 try {
  // 建立工作尚在途中時也等待 ID，確保伺服器端的暫存工作一起取消。
  if(run?.begin)try{await run.begin;}catch{}
  const id=run?.id || state?.updates?.local?.id;
  if(id)state.updates=await api('updates/local/cancel','POST',{id});
  else if(state?.updates)state.updates.local=null;
  $('#local-update-dialog').close();
 }catch(error){if(state?.updates?.local)state.updates.local.error=error.message;toast(error.message,true);}
 finally{localUpdateCancelling=false;if(localUpdateUpload===run)localUpdateUpload=null;renderRelease(state.updates);}
}
$('#local-update-close').addEventListener('click',cancelLocalUpdate);
$('#local-update-cancel').addEventListener('click',cancelLocalUpdate);
$('#local-update-dialog').addEventListener('cancel',event=>{event.preventDefault();cancelLocalUpdate();});
$('#local-update-dialog form').addEventListener('submit',event=>event.preventDefault());
$('#local-update-install').addEventListener('click',async()=>{
 const local=state?.updates?.local;
 if(!local || local.phase!=='ready' || $('#local-update-install').disabled)return;
 $('#local-update-install').disabled=true;
 try {state.updates=await api('updates/local/install','POST',{id:local.id});}
 catch(error){local.error=error.message;toast(error.message,true);}
 renderRelease(state.updates);
});

function renderRelease(value, manual=false) {
 if (!value) return;
 trackRelease();
 const localBusy=renderLocalUpdate(value);
 // 更新重點是更新完成後的結果；與版本通知同時存在時，優先顯示更新重點。
 const showingNotes=!!(value.showNotes || value.notesTest);
 if (showingNotes) value = {...value, showNotes:true, available:false, installAt:0, downloading:false, opening:false, downloadPath:'', message:'', downloadError:'', openError:''};
 $('#check-update').disabled = !!(value.notesTest || localBusy || value.downloading || value.opening || value.installAt);
 const dialog=$('#release-dialog');
 const pending=value.available && value.version!==value.notifiedVersion && value.version!==releaseShown;
 if ((pending || value.showNotes || (manual && value.available)) && !dialog.open && !document.querySelector('dialog[open]')) {
  releaseShown=value.version;openDialog('#release-dialog');
  if (!value.showNotes) api('updates/ack','POST',{version:value.version}).catch(()=>{releaseShown='';});
 }
 setText($('#release-version'), (value.showNotes ? value.notesVersion || value.version : value.version) || '');
 const noteLanguage = i18n.preference === 'auto' ? ({'zh-Hant':'zh-Hant',en:'en',ja:'ja',ko:'ko'}[document.documentElement.lang] || 'en') : i18n.preference;
 const notes = value.showNotes ? (value.notes?.[noteLanguage] || value.notes?.en || value.notes?.['zh-Hant'] || []) : [];
 const notesElement = $('#release-notes');
 const shownNotes = notes.slice(0,3);
 if (JSON.stringify([...notesElement.children].map(item => item.textContent)) !== JSON.stringify(shownNotes)) notesElement.replaceChildren(...shownNotes.map(note => text('li', note)));
 notesElement.hidden = notes.length === 0;
 const busy=value.downloading || value.opening;
 const countdown=Number(value.installAt)>0;
 if(countdown && !dialog.open) openDialog('#release-dialog');
 setText($('#release-later'), i18n.t(countdown?'取消':'稍後'));
 $('#release-later').hidden=showingNotes;
 $('#release-later').disabled=!!value.opening;
 $('#release-close').disabled=!!value.opening;
 const total=Math.max(0,Number(value.asset?.size)||0);
 const downloaded=Math.min(total,Math.max(0,Number(value.downloadBytes)||0));
 const percent=total?Math.floor(downloaded/total*100):0;
 const downloadLabel=total && downloaded>=total?'正在驗證更新…':'正在下載更新…';
 $('#release-progress-area').hidden=!value.available || !(busy || value.downloadPath || downloaded>0);
 $('#release-progress').value=percent;
 const formatSize=bytes=>bytes>=1024*1024?(bytes/(1024*1024)).toFixed(1)+' MB':(bytes/1024).toFixed(1)+' KB';
 const progressText=`${percent}% · ${formatSize(downloaded)} / ${formatSize(total)}`;
 setText($('#release-progress-label'), progressText);
 $('#release-progress').setAttribute('aria-valuetext',progressText);
 const automatic=value.automaticInstall===true;
 const openingLabel=automatic?'正在準備自動安裝…':'正在開啟下載檔案…';
 const label=value.downloading?downloadLabel:value.opening?openingLabel:countdown?'立即更新':value.downloadPath?(automatic?'開始更新':'開啟下載檔案'):(automatic?'下載並自動更新':'下載並開啟');
 setText($('#release-title'), i18n.t(value.showNotes?'更新重點':value.downloadPath?'下載完成':value.available?'發現新版本':''));
 const updateHint=(value.prerelease?i18n.t('測試版本可能尚未穩定，請確認後安裝。')+' ':'')+i18n.t(automatic?'下載完成後將自動關閉程式、安裝新版並重新啟動。遠端連線會中斷。':'下載完成後將開啟解壓縮目錄，請手動更新。程式與遠端連線不會自動關閉。');
 const message=value.downloading?downloadLabel:value.opening?openingLabel:value.downloadError || value.openError || (value.available && value.asset?.browser_download_url?updateHint:value.message);
 $('#release-status').classList.toggle('update-countdown',countdown);
 $('#release-status').hidden=showingNotes;
 setText($('#release-status'), countdown?i18n.t('即將自動更新，可按取消。')+' '+Math.max(0,Math.ceil((Number(value.installAt)-Date.now())/1000))+' s':i18n.t(message || ''));
 setText($('#release-path'), value.downloadPath ? i18n.t('下載目錄：')+'\n'+value.downloadPath : '');
 $('#release-download').disabled=!showingNotes && (busy || !value.available || !value.asset?.browser_download_url);
 setText($('#release-download'), i18n.t(showingNotes?'確定':label));
 $('#release-download').classList.toggle('danger',!!value.downloadPath && automatic);
 $('#release-download').classList.toggle('primary',!value.downloadPath || !automatic);
 $('#download-update').disabled=busy || localBusy;
 setText($('#download-update'), i18n.t(label));
}
async function downloadUpdate() {
 const result=await api(state?.updates?.installAt?'updates/install-now':'updates/download','POST');
 state.updates=result;
 if (!$('#release-dialog').open) openDialog('#release-dialog');
 renderRelease(result);
}
$('#release-download').addEventListener('click',()=>action(async()=>{
 if(state?.updates?.showNotes || state?.updates?.notesTest){
  await cancelUpdateCountdown();
  return;
 }
 await downloadUpdate();
}));
async function cancelUpdateCountdown(){
 if(state?.updates?.showNotes || state?.updates?.notesTest){
  await api('updates/notes/ack','POST');
  state.updates.showNotes=false;
  state.updates.notesTest=false;
  state.updates.notes=null;
 }else{
  const downloading=!!state?.updates?.downloading;
  await api('updates/cancel','POST');
  if(downloading) toast('下載完成後不會自動安裝，需要時請按「開始更新」。');
 }
 if(state?.updates)state.updates.installAt=0;
 $('#release-dialog').close();
}
$('#release-close').addEventListener('click',()=>action(cancelUpdateCountdown));
$('#release-later').addEventListener('click',()=>action(cancelUpdateCountdown));
$('#release-dialog').addEventListener('cancel',e=>{e.preventDefault();if(!state?.updates?.opening)action(cancelUpdateCountdown);});
window.addEventListener('yourdesk-update',async()=>{
 try { const value=await api('updates/state'); if(state){state.updates=value;renderRelease(value);} } catch {}
});

// 下載、驗證與安裝期間才輪詢輕量進度 API，不重做 GitHub 更新檢查。
let releaseTimer=0,releaseProgressPolling=false;
function releaseInProgress(){
 const updates=state?.updates;
 return !!updates && !!(localUpdateUpload || ['selected','uploading','validating','installing'].includes(updates.local?.phase) || updates.downloading || updates.opening || updates.installAt);
}
function trackRelease(){
 if(releaseTimer || !releaseInProgress())return;
 releaseTimer=setInterval(async()=>{
  if(releaseProgressPolling)return;
  if(!releaseInProgress()){clearInterval(releaseTimer);releaseTimer=0;return;}
  releaseProgressPolling=true;
  try {const value=await api('updates/state');state.updates=value;renderRelease(value);}catch{}finally{releaseProgressPolling=false;}
 },500);
}

function refreshSuperResolution(selected) {
 const select=$('#ui-super-resolution');select.replaceChildren();
 const capabilities=state?.superResolutionCapabilities||[{id:'fsr1',name:'FSR 1 · EASU + RCAS',available:true},{id:'coreml',name:'Core ML',available:false,reason:'正在偵測'}];
 for(const available of [true,false]) {
  const group=document.createElement('optgroup');group.label=i18n.t(available?'可使用':'不支援');
  for(const capability of capabilities.filter(c=>c.available===available)) {
   const option=document.createElement('option');option.value=capability.id;option.textContent=capability.name;option.disabled=!available;group.append(option);
  }
  if(!group.children.length) {
   const option=document.createElement('option');option.value='';option.textContent=i18n.t('無');option.disabled=true;group.append(option);
  }
  select.append(group);
 }
 select.value=selected||'fsr1';
 const current=capabilities.find(c=>c.id===select.value);
 select.title=current?.reason?i18n.t(current.reason):'';
 renderCoreMLModelRow();
}

function renderEnhancementStrategy(){
 const mode=$('#ui-enhancement-strategy').value;
 if(mode==='quality'&&!$('#ui-enhancement-budget').checkValidity())$('#ui-enhancement-budget').value=12;
 const budget=Number($('#ui-enhancement-budget').value)||12;
 $('#enhancement-budget-row').hidden=mode==='quality';
 $('#enhancement-rate-summary').textContent=mode==='quality'?i18n.t('沿用原畫質設定，不額外降低'):String(mode==='traffic'?budget/2:budget)+' Mbps';
}

function renderCoreMLModelRow(){
 $('#coreml-model-row').hidden=$('#ui-super-resolution').value!=='coreml';
}
function refreshCoreMLModels(selected){
 const select=$('#ui-coreml-model');select.replaceChildren();
 const models=state?.coreMLModels||[
  {id:'quicksrnet-small',name:'QuickSRNet Small 2×',available:false,reason:'正在偵測'},
  {id:'sesr-m5',name:'SESR M5 2×',available:false,reason:'正在偵測'}
 ];
 for(const model of models){
  const option=document.createElement('option');option.value=model.id;option.textContent=model.name;
  option.disabled=!model.available;option.title=model.reason?i18n.t(model.reason):'';select.append(option);
 }
 select.value=selected||'quicksrnet-small';
 const current=models.find(m=>m.id===select.value);select.title=current?.reason?i18n.t(current.reason):'';
 renderCoreMLModelRow();
}

function renderInterpolationSupport(){
 const supported=state?.info?.platform==='darwin'&&state?.info?.architecture==='arm64';
 const control=$('#ui-interpolation');control.disabled=!supported;
 control.title=supported?'':i18n.t('RIFE 目前僅支援 Apple Silicon Mac');
 const method=$('#ui-interpolation-method');method.disabled=!supported;
 method.querySelector('[value=apple]').disabled=!state?.appleInterpolationSupported;
 method.title=state?.appleInterpolationSupported?'':i18n.t('Apple 補幀需要支援的 Mac 與 macOS 27 以上');
}

let streamAutoRun = null;
function setStreamAutoStep(index, progress, message) {
 $('#stream-auto-hint').hidden = index >= 2;
 $('#stream-auto-progress').value = progress;
 $('#stream-auto-message').textContent = message;
 [...$('#stream-auto-steps').children].forEach((step,i)=>{
  step.dataset.state=i<index?'done':i===index?'active':'waiting';
  if(i===index)step.setAttribute('aria-current','step');else step.removeAttribute('aria-current');
 });
}
function closeStreamAuto() {
 if(streamAutoRun?.applying) return;
 if(streamAutoRun) { streamAutoRun.cancelled=true; streamAutoRun.resolveStart?.(false); streamAutoRun.resolveApply?.(false); }
 $('#stream-auto-dialog').close();
}
$('#stream-auto-close').addEventListener('click',closeStreamAuto);
$('#stream-auto-cancel').addEventListener('click',closeStreamAuto);
$('#stream-auto-dialog').addEventListener('cancel',event=>{event.preventDefault();closeStreamAuto();});
$('#stream-auto-dialog').addEventListener('close',()=>{if(streamAutoRun&&!streamAutoRun.applying){streamAutoRun.cancelled=true;streamAutoRun.resolveStart?.(false); streamAutoRun.resolveApply?.(false);}});
$('#stream-auto-start').addEventListener('click',()=>{
 const run=streamAutoRun;
 if(!run?.resolveStart||run.cancelled)return;
 $('#stream-auto-start').hidden=true;
 run.resolveStart(true);run.resolveStart=null;
});
$('#stream-auto-apply').addEventListener('click',()=>{
 const run=streamAutoRun;
 if(!run?.resolveApply||run.cancelled)return;
 $('#stream-auto-apply').hidden=true;
 run.resolveApply(true);run.resolveApply=null;
});
async function autoConfigureStream(mode) {
 if (busy || streamAutoRun) return;
 const run={cancelled:false,applying:false};streamAutoRun=run;
 const buttons=[];
 buttons.forEach(button=>button.disabled=true);
 $('#settings-dialog').close();
 $('#stream-auto-message').dataset.error='false';
 $('#stream-auto-result').replaceChildren();
 $('#stream-auto-cancel').textContent=i18n.t('取消');
 $('#stream-auto-start').hidden=false;
 $('#stream-auto-apply').hidden=true;
 setStreamAutoStep(-1,0,i18n.t('準備好後，請按「開始」。'));
 const ready=new Promise(resolve=>{run.resolveStart=resolve;});
 openDialog('#stream-auto-dialog');
 $('#stream-auto-start').focus({preventScroll:true});
 const started=await ready;
 run.resolveStart=null;
 if(!started||run.cancelled){
  streamAutoRun=null;
  buttons.forEach(button=>button.disabled=false);
  return;
 }
 setStreamAutoStep(0,0,i18n.t('確認遠端連線'));
 await action(async()=>{
  try {
   const id=typeof diagnosticSite!=='undefined' && diagnosticSite && Object.hasOwn(state.running,`viewer:${diagnosticSite.id}`) ? diagnosticSite.id : '';
   let result=await api('stream-auto','POST',{mode,id});
   run.probe={mode,id:result.id,startedAt:result.startedAt};
   const deadline=performance.now()+24000;
   while(result.pending) {
    if(run.cancelled)return;
    const seconds=Number.isFinite(result.sampleSeconds)?result.sampleSeconds:0;
    setStreamAutoStep(1,10+Math.min(65,seconds/10*65),`${i18n.t('收集有效畫面樣本')} · ${seconds.toFixed(1)} / 10 s`);
    await new Promise(resolve=>setTimeout(resolve,1000));
    if(run.cancelled)return;
    if(performance.now()>deadline)throw new Error(i18n.t('有效樣本不足，設定未變更；請確認遠端畫面有變化，或改用有畫面的遠端連線後重試。'));
    result=await api('stream-auto','POST',{mode,id:result.id,startedAt:result.startedAt});
   }
   if(run.cancelled)return;
   setStreamAutoStep(2,80,i18n.t('計算建議配置'));
   const details=$('#stream-auto-result');
   const add=(label,value)=>{const line=text('div','','diagnostic-row');line.append(text('span',i18n.t(label)),text('strong',value));details.append(line);};
   add('動態樣本平均',`${result.measuredFPS.toFixed(1)} FPS`);
   add('有效動態取樣',`${result.activeSeconds.toFixed(1)} s`);
   add('建議來源 FPS',`${result.preferences.sourceFPSLimit} FPS`);
   add('GOP（關鍵影格間隔）',String(result.preferences.keyframeInterval));
   await new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve)));
   if(run.cancelled)return;
   setStreamAutoStep(3,85,i18n.t('偵測完成，按「套用」才會變更設定。'));
   const lastStep=$('#stream-auto-steps').lastElementChild;
   lastStep.dataset.state='waiting';lastStep.removeAttribute('aria-current');
   $('#stream-auto-apply').hidden=false;
   const confirmed=await new Promise(resolve=>{run.resolveApply=resolve;});
   run.resolveApply=null;
   if(!confirmed||run.cancelled)return;
   run.applying=true;
   $('#stream-auto-close').disabled=true;$('#stream-auto-cancel').disabled=true;
   setStreamAutoStep(3,90,i18n.t('套用並儲存設定'));
   result=await api('stream-auto','POST',{mode,id:result.id,startedAt:result.startedAt,apply:true});
   state.preferences=result.preferences;applyPreferences(result.preferences);
   setStreamAutoStep(4,100,i18n.t('設定已儲存'));
   details.replaceChildren();
   add('動態樣本平均',`${result.measuredFPS.toFixed(1)} FPS`);
   add('有效動態取樣',`${result.activeSeconds.toFixed(1)} s`);
   add('來源 FPS 上限',`${result.preferences.sourceFPSLimit} FPS`);
   add('GOP（關鍵影格間隔）',String(result.preferences.keyframeInterval));
   add('碼率上限（Mbps）',`${result.preferences.bitrateLimitMbps} Mbps`);
  } catch(error) {
   if(!run.cancelled){$('#stream-auto-message').dataset.error='true';$('#stream-auto-message').textContent=i18n.t(error.message);}
  } finally {
   $('#stream-auto-apply').hidden=true;
   if(run.probe) { try { await api('stream-auto','POST',{...run.probe,cancel:true}); } catch {} }
   run.applying=false;
   $('#stream-auto-close').disabled=false;$('#stream-auto-cancel').disabled=false;
   $('#stream-auto-cancel').textContent=i18n.t('關閉');
  }
 });
 streamAutoRun=null;
 buttons.forEach(button=>button.disabled=false);
}

let lastHostConflict = '';
function showHostConflict(owner) {
 if(!owner){lastHostConflict='';return;}
 const key=JSON.stringify(owner);
 if(key===lastHostConflict||document.querySelector('dialog[open]'))return;
 lastHostConflict=key;
 confirmDelete(i18n.t('發現重複的 Host 程序'),
   i18n.t('是否停止下列程序？該程序目前的遠端連線將會中斷。')+'\nPID: '+owner.pid+'\n'+owner.path,
   async()=>{await api('host-conflict/stop','POST',owner);});
 $('#confirm-form button[type="submit"]').textContent=i18n.t('停止程序');
}

$('#copy-mcp-address').addEventListener('click',()=>action(async()=>{await navigator.clipboard.writeText($('#mcp-address').textContent);toast(i18n.t('MCP 位址已複製'));}));

let preloginWasBusy=false, sasToggleBusy=false, sasToggleTarget=false;
function requestSASPermission(){
 const service=state?.prelogin;
 if(!service?.sasSupported||service.busy)return;
 const message=serviceManaged(service)?'允許 YourDesk 服務傳送 Ctrl+Alt+Del？接著會要求 Windows 管理員授權。':'允許 YourDesk 傳送 Ctrl+Alt+Del？將安裝系統操作服務，接著會要求 Windows 管理員授權；不會開啟登入前啟動。';
 confirmDelete(i18n.t('授權 Ctrl+Alt+Del'),i18n.t(message),async()=>{await api('prelogin','POST',{enabled:true,secureAttention:true});await updateRunning();});
 $('#confirm-form button[type="submit"]').textContent=i18n.t('授權');
}
$('#authorize-sas').addEventListener('change',()=>{
 const toggle=$('#authorize-sas'),service=state?.prelogin,enabled=toggle.checked;
 if(busy||sasToggleBusy||!service?.sasSupported||service.busy){renderPrelogin();return;}
 if(enabled&&(!serviceManaged(service)||!service.sasAllowed)){
  toggle.checked=false;requestSASPermission();return;
 }
 sasToggleBusy=true;sasToggleTarget=enabled;renderPrelogin();
 action(async()=>{try{await api('prelogin/sas','POST',{enabled});await updateRunning();}finally{sasToggleBusy=false;renderPrelogin();}});
});
// 服務狀態由系統安裝結果決定，不存成一般偏好值。
function renderPrelogin() {
 const service=state?.prelogin;
 const toggle=$('#ui-prelogin');
 toggle.checked=!!service?.enabled;
 toggle.disabled=!service?.supported||!!service?.busy;
 const row=toggle.closest('.preference-row');
 row.classList.toggle('experimental-unavailable',toggle.disabled);
 row.dataset.tooltip=i18n.t(service?.message||'這台電腦目前不支援登入前連線。');
 setText($('#prelogin-access-reason'), row.dataset.tooltip);
 setText($('#prelogin-progress'), service?.busy ? i18n.t(service.message) : '');
 if (!service?.busy && preloginWasBusy && service?.error) toast(i18n.t(service.error),false,{warning:true,duration:15000});
 preloginWasBusy=!!service?.busy;
 const ready=serviceManaged(service)&&!!service?.sasAllowed&&!service?.sasDisabled;
 const desktopToggle=$('#ui-desktop-access'),desktopRow=$('#desktop-access-row');
 desktopRow.hidden=!service?.desktopAccessSupported;
 desktopToggle.checked=serviceManaged(service);
 desktopToggle.disabled=!service?.desktopAccessSupported||!!service?.busy||!!service?.enabled;
 desktopRow.dataset.tooltip=i18n.t(service?.enabled?'請先關閉登入前啟動，再移除系統操作授權。':'首次授權需管理員允許；登入前啟動關閉時，只在 APP 執行期間接受遠端連線。');
 $('#sas-permission-row').hidden=!service?.sasSupported;
 $('#authorize-sas').checked=sasToggleBusy?sasToggleTarget:ready;
 $('#authorize-sas').disabled=!service?.sasSupported||!!service?.busy||sasToggleBusy;
 $('#remove-service-row').hidden=!service?.desktopAccessSupported||!serviceManaged(service);
 $('#remove-system-service').disabled=!!service?.busy;
 // 啟動及背景輪詢只呈現狀態；授權只由使用者手動開啟 Switch 觸發。
}
$('#remove-system-service').addEventListener('click',()=>{
 const service=state?.prelogin;
 if(busy||!service?.desktopAccessSupported||!serviceManaged(service)||service.busy)return;
 confirmDelete(i18n.t('移除系統服務'),i18n.t('移除 YourDesk 系統服務？登入前啟動與系統操作授權都會關閉，遠端連線將中斷。接著會要求 Windows 管理員授權；服務故障時也可執行。'),async()=>{await api('prelogin','POST',{remove:true});await updateRunning();});
 $('#confirm-form button[type="submit"]').textContent=i18n.t('移除');
});
$('#ui-desktop-access').addEventListener('change',()=>{
 const toggle=$('#ui-desktop-access'),service=state?.prelogin,enabled=toggle.checked;
 renderPrelogin();
 if(busy||!service?.desktopAccessSupported||service.busy||service.enabled)return;
 const message=enabled?'允許 YourDesk 控制 Windows UAC 安全桌面？將安裝受保護的系統操作服務，接著會要求管理員授權。登入前啟動保持關閉，APP 關閉後停止遠端連線。':'移除 YourDesk 系統操作服務？接著會要求管理員授權，遠端控制將回到一般使用者模式。';
 confirmDelete(i18n.t(enabled?'授權系統操作':'移除系統操作授權'),i18n.t(message),async()=>{await api('prelogin','POST',{enabled,desktopAccess:true});await updateRunning();});
 $('#confirm-form button[type="submit"]').textContent=i18n.t(enabled?'授權':'移除');
});
$('#ui-prelogin').addEventListener('change',()=>action(async()=>{
 const toggle=$('#ui-prelogin');
 const enabled=toggle.checked;
 toggle.disabled=true;
 try {await api('prelogin','POST',{enabled});await updateRunning();}
 finally {renderPrelogin();}
}));

$('#stop-incoming').addEventListener('click',()=>action(async()=>{
 const button=$('#stop-incoming');button.disabled=true;
 try {await api('incoming/disconnect','POST',{});await updateRunning();}
 finally {button.disabled=false;}
}));

$('#tailcat-mode').addEventListener('change',savePreferences);

window.addEventListener("yourdesk-siri-site", event => {
 if(typeof event.detail!=="string"||!state)return;
 selectedGroup="*"; $("#search").value=event.detail; renderLibrary();
});
