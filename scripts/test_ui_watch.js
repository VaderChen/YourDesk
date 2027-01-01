'use strict';
// 執行 app.js 的正式等候迴圈，搭配假時鐘與假服務；不需要瀏覽器，也不連任何服務。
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
  part("const stateWatch =", 'let lastNotice'),
  part('async function api(', 'async function action('),
  part('let lastInput', 'initialize();'),
  part('async function refreshPresence()', 'function applyPresence('),
].join('\n');

function page({ versioned = true } = {}) {
  let now = 1e12, sequence = 0;
  const timers = new Map(), listeners = {}, waiting = new Set();
  const p = { requests: [], rendered: [], presence: [], dialog: null, content: { state: 1, presence: 1 }, failing: false };
  const elements = {};
  const document = {
    hidden: false,
    querySelector: selector => selector === 'dialog[open]' ? p.dialog : null,
    addEventListener: (type, callback) => (listeners[type] ||= []).push(callback),
  };
  const answer = (kind, status = 200) => ({
    status, ok: status < 400, json: async () => ({ value: p.content[kind], sites: p.content[kind], local: {} }),
    headers: { get: () => versioned ? String(p.content[kind]) : null },
  });
  // 假服務：版本相同時等到內容改變或 50 秒，與 watch.go 相同。
  const fetch = (url, { signal, method }) => new Promise((resolve, reject) => {
    const [address, after] = url.split('?after='), kind = address.includes('presence') ? 'presence' : 'state';
    p.requests.push({ at: now, address, after, method });
    if (signal.aborted) return reject(new DOMException('', 'AbortError'));
    if (p.failing) return reject(new TypeError('failed'));
    const entry = { check: () => { if (after !== String(p.content[kind])) done(answer(kind)); } };
    const timer = context.setTimeout(() => done(answer(kind, 204)), 50000);
    const done = value => { waiting.delete(entry); context.clearTimeout(timer); value instanceof Error ? reject(value) : resolve(value); };
    signal.addEventListener('abort', () => done(new DOMException('', 'AbortError')));
    if (p.hang) return context.clearTimeout(timer);
    waiting.add(entry);
    if (versioned && after) entry.check(); else done(answer(kind));
  });
  const context = vm.createContext({
    document, fetch, DOMException, AbortController, URL, console, Promise, Error,
    AbortSignal: { timeout: () => new AbortController().signal },
    Date: { now: () => now },
    setTimeout: (callback, delay) => { timers.set(++sequence, { at: now + Math.max(0, delay), callback }); return sequence; },
    clearTimeout: id => timers.delete(id),
    $: name => elements[name] ||= { hidden: true, open: false, close() {} },
    i18n: { t: value => value }, token: 'zz', busy: false, state: {}, checkingPresence: false, connectionWait: null, lastStatePoll: 0, siteRecovery: new Map(), deepHardwareState: null,
    startupOptimizationPending: () => false, failConnection: () => {},
    applyPresence: sites => p.presence.push(sites),
    updateRunning: async value => { p.rendered.push({ at: now, value: value.value }); },
  });
  vm.runInContext(code + '\nwatchState();watchPresence();', context);
  const settle = async () => { for (let i = 0; i < 4; i++) await new Promise(setImmediate); };
  return Object.assign(p, {
    elements, document, run: text => vm.runInContext(text, context),
    fire: type => (listeners[type] || []).forEach(callback => callback()),
    change(kind) { p.content[kind]++; for (const entry of [...waiting]) entry.check(); },
    async advance(duration) {
      const end = now + duration;
      for (await settle(); ; await settle()) {
        const [id, timer] = [...timers].sort((a, b) => a[1].at - b[1].at)[0] || [];
        if (!timer || timer.at > end) break;
        now = Math.max(now, timer.at); timers.delete(id); timer.callback();
      }
      now = end;
    },
    count(kind) { return p.requests.filter(r => r.address.includes(kind)).length; },
    clear() { p.requests.length = p.rendered.length = p.presence.length = 0; },
    waiting: () => waiting.size,
  });
}

test('沒有變更時幾乎不送出要求，變更後立即呈現', async () => {
  const p = page();
  await p.advance(5000);
  assert.deepEqual(p.rendered.map(r => r.value), [1]);
  assert.equal(p.presence.length, 1);
  p.clear();
  await p.advance(600000);
  assert.ok(p.requests.length <= 26, `10 分鐘內送出 ${p.requests.length} 次要求`);
  assert.equal(p.rendered.length + p.presence.length, 0);
  p.change('state'); p.change('presence');
  await p.advance(0);
  assert.deepEqual([p.rendered.length, p.presence.length], [1, 1]);
});

test('不斷變更時，要求間隔不短於 0.5 秒', async () => {
  const p = page();
  await p.advance(3000);
  p.clear();
  for (let i = 0; i < 100; i++) { p.change('state'); p.change('presence'); await p.advance(100); }
  assert.ok(p.requests.length <= 42, `10 秒內送出 ${p.requests.length} 次要求`);
  assert.ok(p.rendered.length >= 18);
});

test('服務沒有提供版本時改用定期更新', async () => {
  const p = page({ versioned: false });
  await p.advance(60000);
  const states = p.requests.filter(r => r.address === '/api/state').length;
  assert.ok(states >= 23 && states <= 25, `60 秒內取得狀態 ${states} 次`);
  assert.ok(p.requests.filter(r => r.address === '/api/presence').length <= 13);
  assert.ok(p.rendered.length >= 23);
});

test('對話框、站台恢復與連線期間維持定期更新', async () => {
  const p = page();
  await p.advance(5000);
  p.dialog = {}; p.run('resetWatch(stateWatch)'); p.clear();
  await p.advance(10000);
  assert.ok(p.rendered.length >= 4 && p.rendered.length <= 5, `對話框開啟 10 秒內更新 ${p.rendered.length} 次`);
  // 對話框會擋住其他提示，關閉後即使內容沒有變更也要重新呈現一次。
  p.clear(); p.dialog = null; p.fire('close'); await p.advance(2600);
  assert.equal(p.rendered.length, 1);
  await p.advance(1000); p.clear();
  await p.advance(20000);
  assert.equal(p.rendered.length, 0);
  p.run("siteRecovery.set('a',{})"); p.change('state'); await p.advance(0); p.clear();
  await p.advance(10000);
  assert.ok(p.rendered.length >= 3);
  p.run("siteRecovery.clear();connectionWait={};resetWatch(stateWatch)"); await p.advance(600); p.clear();
  await p.advance(5000);
  assert.ok(p.rendered.length >= 9 && p.rendered.length <= 11, `連線期間 5 秒內更新 ${p.rendered.length} 次`);
});

test('操作後維持定期更新，閒置 30 秒後才改為等候', async () => {
  const p = page();
  await p.advance(40000); p.clear();
  await p.advance(20000);
  assert.equal(p.rendered.length, 0);
  p.fire('click');
  await p.advance(0);
  assert.equal(p.rendered.length, 1); // 原本在等候，立即取得一次。
  await p.advance(29000);
  assert.ok(p.rendered.length >= 11 && p.rendered.length <= 13, `操作後 29 秒內更新 ${p.rendered.length} 次`);
  await p.advance(5000); p.clear();
  await p.advance(20000);
  assert.equal(p.rendered.length, 0);
  // 連續打字不會妨礙定期更新。
  for (let i = 0; i < 100; i++) { p.fire('keydown'); await p.advance(100); }
  assert.ok(p.rendered.length >= 4 && p.rendered.length <= 5, `打字 10 秒內更新 ${p.rendered.length} 次`);
});

test('隱藏時停止，重新顯示時立即取得內容', async () => {
  const p = page();
  await p.advance(5000);
  p.document.hidden = true; p.fire('visibilitychange'); await p.advance(0); p.clear();
  assert.equal(p.waiting(), 0);
  await p.advance(600000);
  assert.equal(p.requests.length, 0);
  p.document.hidden = false; p.fire('visibilitychange');
  await p.advance(0);
  assert.deepEqual([p.rendered.length, p.presence.length], [1, 1]);
});

test('操作完成後重新取得；操作期間收到的內容不算已呈現', async () => {
  const p = page();
  await p.advance(5000); p.clear();
  p.run("api('library','PUT',{})");
  await p.advance(0);
  assert.equal(p.rendered.length, 1);
  await p.advance(3000); p.clear();
  p.run('busy=true'); p.change('state'); await p.advance(2600);
  assert.equal(p.rendered.length, 1);
  p.run('busy=false'); await p.advance(2600);
  assert.equal(p.rendered.length, 2);
  p.clear(); p.run('refreshPresence()'); await p.advance(600);
  assert.equal(p.presence.length, 1);
  assert.equal(p.count('presence'), 2); // 重新查詢一次，再開始等候。
});

test('服務失聯或沒有回應時顯示錯誤，恢復後自動清除', async () => {
  const p = page();
  await p.advance(5000);
  p.failing = true; await p.advance(51000); p.clear();
  assert.equal(p.elements['#connection-error'].hidden, false);
  await p.advance(10000);
  assert.ok(p.requests.length <= 7, `失聯 10 秒內重試 ${p.requests.length} 次`);
  p.failing = false; await p.advance(5000);
  assert.equal(p.elements['#connection-error'].hidden, true);
  p.hang = true; await p.advance(50000); await p.advance(56000);
  assert.equal(p.elements['#connection-error'].hidden, false);
});
