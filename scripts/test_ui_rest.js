'use strict';
// 主視窗隱藏後由原生端釋放頁面，開啟時重新載入；執行 app.js 的正式程式碼，確認何時可以釋放與還原的內容。
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const source = fs.readFileSync(path.join(__dirname, '../internal/clientui/web/app.js'), 'utf8');
function part(start, end) {
  const from = source.indexOf(start), to = source.indexOf(end, from);
  assert.ok(from >= 0 && to > from, `找不到 ${start}，請同步更新此測試`);
  return source.slice(from, to);
}
const code = [
  part('const [address, rest]', 'let state = null;'),
  part('async function initialize()', '// 閒置時等候變更通知。剛操作過'),
].join('\n');

async function page(hash, latest = {}) {
  const p = { toasts: [], replaced: [], ready: 0, rendered: [], requests: [] };
  const elements = {}, $ = name => elements[name] ||= { hidden: true, value: '', scrollTop: 0, textContent: '' };
  const window = { yourdeskInterfaceReady: () => p.ready++ };
  const context = vm.createContext({
    window, $, JSON, decodeURIComponent, requestAnimationFrame: () => {},
    document: { querySelector: selector => selector === 'dialog[open]' ? context.dialog : null },
    location: { hash, pathname: '/' }, history: { replaceState: (...args) => p.replaced.push(args[2]) },
    sessionStorage: { values: {}, getItem(key) { return this.values[key] ?? null; }, setItem(key, value) { this.values[key] = value; } },
    i18n: { load: async () => {}, t: value => value },
    api: async name => { p.requests.push([name, vm.runInContext('token', context)]); return { library: {}, preferences: {}, sessions: {}, ...latest }; },
    toast: (...args) => p.toasts.push(args), siteList: $('#site-list'),
    applyPreferences() {}, renderDevice() {}, renderQuick() {}, watchState() {}, watchPresence() {}, renderStartupOptimization() {},
    renderLibrary() { p.rendered.push($('#search').value); },
    releaseInProgress: () => context.releasing, startupOptimizationPending: () => context.optimizing,
    state: null, dialog: null, releasing: false, optimizing: false, busy: false, connectionWait: null, siteRecovery: new Map(), streamAutoRun: null, localUpdateUpload: null,
    deepHardwareState: null, lastNotice: '', lastHostConflict: '', releaseShown: '', passwordReminderDismissed: false, selectedGroup: '*', startupMainReady: false,
  });
  vm.runInContext(code, context);
  await vm.runInContext('initialize()', context);
  return Object.assign(p, { context, $, rest: () => window.yourdeskRest() });
}
// 與原生端相同，英數字以外都以百分號編碼。
const encode = text => [...Buffer.from(text, 'utf8')].map(byte => /[0-9A-Za-z]/.test(String.fromCharCode(byte)) ? String.fromCharCode(byte) : '%' + byte.toString(16).toUpperCase().padStart(2, '0')).join('');

test('釋放後重新載入，還原搜尋、捲動、連線狀態與已顯示過的提示', async () => {
  const before = await page('#abc123');
  Object.assign(before.context, { lastNotice: '遠端已中斷 & 50%', lastHostConflict: 'x', releaseShown: '9.9', passwordReminderDismissed: true });
  before.context.state.sessions = { 'viewer:s1': { stage: 'connected', error: '' } };
  before.$('#search').value = '辦公室 #2&rest=';
  before.$('#site-list').scrollTop = 321; before.$('#groups').scrollTop = 45;
  const after = await page('#abc123&rest=' + encode(before.rest()), { startupNotices: ['設定檔損壞'] });
  assert.deepEqual(after.requests, [['state', 'abc123']]);
  assert.deepEqual(after.replaced, ['/']);
  assert.equal(after.ready, 1);
  const { lastNotice, lastHostConflict, releaseShown, passwordReminderDismissed, state } = after.context;
  assert.deepEqual([lastNotice, lastHostConflict, releaseShown, passwordReminderDismissed], ['遠端已中斷 & 50%', 'x', '9.9', true]);
  // 沿用釋放前的狀態，第一次更新才會發現連線已結束。
  assert.equal(JSON.stringify(state.sessions), '{"viewer:s1":{"stage":"connected","error":""}}');
  assert.deepEqual(after.rendered, ['辦公室 #2&rest=']);
  assert.deepEqual([after.$('#site-list').scrollTop, after.$('#groups').scrollTop], [321, 45]);
  assert.equal(after.toasts.length, 0);
});

test('一般啟動不受影響', async () => {
  const p = await page('#abc123', { sessions: { quick: { stage: 'waiting' } }, startupNotices: ['設定檔損壞'] });
  assert.deepEqual(p.requests, [['state', 'abc123']]);
  assert.equal(p.toasts.length, 1);
  assert.equal(p.context.state.sessions.quick.stage, 'waiting');
});

test('有進行中的工作、提示或輸入時不釋放', async () => {
  const p = await page('#abc123');
  const c = p.context;
  const cases = {
    尚未載入: () => { c.state = null; }, 操作進行中: () => { c.busy = true; }, 連線中: () => { c.connectionWait = {}; },
    站台恢復中: () => { c.siteRecovery.set('s1', {}); }, 自動調整畫質: () => { c.streamAutoRun = {}; }, 上傳更新檔: () => { c.localUpdateUpload = {}; },
    安裝更新: () => { c.releasing = true; }, 偵測硬體: () => { c.optimizing = true; }, 深度測試: () => { c.deepHardwareState = { status: 'running' }; },
    等待輸入密碼: () => { c.state.passwordPrompt = { key: 'quick' }; }, 對話框: () => { c.dialog = {}; },
    提示: () => { p.$('#notice').hidden = false; }, 輸入到一半的ID: () => { p.$('#quick-room').value = 'YD-12'; },
  };
  const idle = () => {
    Object.assign(c, { state: { sessions: {} }, busy: false, connectionWait: null, streamAutoRun: null, localUpdateUpload: null, releasing: false, optimizing: false, deepHardwareState: { status: 'complete' }, dialog: null });
    c.siteRecovery.clear(); p.$('#notice').hidden = true; p.$('#quick-room').value = 'YD-';
  };
  for (const [name, start] of Object.entries(cases)) {
    idle(); assert.notEqual(p.rest(), '', `${name}之前應可釋放`);
    start(); assert.equal(p.rest(), '', name);
  }
});
