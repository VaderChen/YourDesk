'use strict';
// 執行標題列的正式程式碼，計算每次更新改寫了哪些內容；以假的 DOM 執行，不需要瀏覽器。
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const html = fs.readFileSync(path.join(__dirname, '../cmd/remote/web/titlebar.html'), 'utf8');
const body = html.slice(html.indexOf('<body'));
const code = body.slice(body.indexOf('<script>') + 8, body.indexOf('</script>'));

function page() {
  const writes = [], elements = new Map(), observers = [], messages = [];
  const element = name => {
    if (elements.has(name)) return elements.get(name);
    const attributes = {}, note = what => writes.push(`${name} ${what}`);
    let content = '';
    const e = {
      hidden: false, childElementCount: 0, addEventListener() {}, replaceChildren() { note('children'); },
      style: new Proxy({}, { set: (target, key, value) => { if (target[key] !== value) note(`style.${key}`); target[key] = value; return true; } }),
      dataset: new Proxy({}, { set: (target, key, value) => { note(`data-${key}`); target[key] = value; return true; } }),
      classList: { toggle: () => note('class') },
      getAttribute: key => attributes[key] ?? null, hasAttribute: key => key in attributes,
      setAttribute: (key, value) => { note(key); attributes[key] = value; },
      querySelector: selector => element(`${name} ${selector}`),
      getClientRects: () => [1], getBoundingClientRect: () => ({ x: 0, y: 0, left: 0, width: 10, height: 10 }),
    };
    Object.defineProperty(e, 'textContent', { get: () => content, set: value => { note('text'); content = String(value); } });
    Object.defineProperty(e, 'parentElement', { get: () => element(`${name}^`) });
    elements.set(name, e);
    return e;
  };
  const document = {
    documentElement: element('html'), getElementById: id => element(`#${id}`), querySelector: element,
    querySelectorAll: selector => selector === '[data-mode]' ? [] : [element(selector)],
    createElement: () => element('new'), createTextNode: value => value, addEventListener() {},
  };
  const window = { addEventListener() {}, webkit: { messageHandlers: { titlebar: { postMessage: m => messages.push(m) } } } };
  vm.runInNewContext(code, {
    window, document, navigator: { platform: 'MacIntel' }, setTimeout, clearTimeout,
    ResizeObserver: class { constructor(callback) { observers.push(callback); } observe() {} },
  });
  return { window, writes, element, observers, take: () => writes.splice(0) };
}
const state = { title: 'YourDesk', strings: { 裁切: 'Crop' }, language: 'en', crop: 0, count: 2, display: 0, mode: 0, videoCodec: 'HEVC', tx: 1000, rx: 2048, fps: 29.6 };

test('只有流量改變時，只改寫改變的數字', () => {
  const p = page();
  p.window.setTitlebarState(state);
  assert.ok(p.take().length > 20);
  assert.equal(p.element('#viewer-fps').textContent, '30');
  assert.equal(p.element('#traffic-rx').textContent, '2.0 KB/s');
  p.window.setTitlebarState({ ...state, rx: 4096 });
  assert.deepEqual(p.take(), ['#traffic-rx text']);
  p.window.setTitlebarTraffic(1000, 4096, 58);
  assert.deepEqual(p.take(), ['#viewer-fps text']);
  p.window.setTitlebarTraffic(1001, 4097, 58.2); // 顯示的文字相同。
  p.window.setTitlebarState({ ...state, tx: 1001, rx: 4097, fps: 58.2 });
  assert.deepEqual(p.take(), []);
});

test('其他內容改變時完整更新', () => {
  const p = page();
  p.window.setTitlebarState(state);
  for (const change of [{ title: 'YD-1234' }, { display: 1 }, { pending: true }, { crop: 1 }, { hideHints: true }, { strings: {} }, { videoCodec: 'H.264' }, { audio: { enabled: true } }]) {
    p.take();
    p.window.setTitlebarState(Object.assign(state, change));
    assert.ok(p.take().length > 10, JSON.stringify(change));
  }
});

test('尺寸改變時重新安排位置', () => {
  const p = page();
  p.window.setTitlebarState(state);
  assert.equal(p.observers.length, 1);
  p.element('#display-buttons').getBoundingClientRect = () => ({ x: 0, y: 0, left: 0, width: 99, height: 10 });
  p.take();
  p.observers[0]();
  assert.ok(p.take().includes('.title style.minWidth'));
});
