// Run: node android/tests/frontend-regression.mjs
// BROWSER may point to a Chromium/Edge binary. Uses only an isolated temp profile,
// local repository assets and a mocked Native bridge; never contacts a Host.
import assert from 'node:assert/strict';
import fs from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import {fileURLToPath, pathToFileURL} from 'node:url';
import {spawn} from 'node:child_process';

const assets = fileURLToPath(new URL('../app/src/main/assets/', import.meta.url));
const candidates = [process.env.BROWSER,
  '/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge',
  '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
  '/usr/bin/chromium', '/usr/bin/chromium-browser', '/usr/bin/google-chrome'].filter(Boolean);
let executable;
for (const candidate of candidates) { try { await fs.access(candidate); executable = candidate; break; } catch {} }
if (!executable) throw new Error('Set BROWSER to an installed Chromium or Edge executable.');
const profile = await fs.mkdtemp(path.join(os.tmpdir(), 'yourdesk-android-input-test-'));
const browser = spawn(executable, ['--headless=new', '--disable-gpu', '--no-first-run',
  '--no-default-browser-check', '--disable-background-networking', '--remote-debugging-port=0',
  `--user-data-dir=${profile}`, 'about:blank'], {stdio: ['ignore', 'ignore', 'pipe']});
let stderr = '';
browser.stderr.on('data', data => { stderr = (stderr + data).slice(-4096); });
const browserExited = new Promise(resolve => browser.once('exit', resolve));
const delay = ms => new Promise(resolve => setTimeout(resolve, ms));
let ws, seq = 0, passed = 0;
const pending = new Map();
const errors = [];
function call(method, params = {}) {
  return new Promise((resolve, reject) => {
    const id = ++seq;
    const timer = setTimeout(() => { pending.delete(id); reject(new Error(`CDP timeout: ${method}`)); }, 10000);
    pending.set(id, {resolve: result => { clearTimeout(timer); resolve(result); }, reject: error => { clearTimeout(timer); reject(error); }});
    ws.send(JSON.stringify({id, method, params}));
  });
}
async function evaluate(expression) {
  const result = await call('Runtime.evaluate', {expression, returnByValue: true, awaitPromise: true});
  if (result.exceptionDetails) throw new Error(JSON.stringify(result.exceptionDetails));
  return result.result.value;
}
async function navigate(page, ready) {
  await call('Page.navigate', {url: pathToFileURL(path.join(assets, page)).href});
  for (let i = 0; i < 100; i++) {
    try { if (await evaluate(ready)) return; } catch {}
    await delay(30);
  }
  throw new Error(`Page not ready: ${page}`);
}
async function key(key, code, vk, modifiers = 0, text) {
  await call('Input.dispatchKeyEvent', {type: 'keyDown', key, code, windowsVirtualKeyCode: vk, modifiers,
    ...(text === undefined ? {} : {text})});
  await call('Input.dispatchKeyEvent', {type: 'keyUp', key, code, windowsVirtualKeyCode: vk, modifiers});
  await delay(40);
}
async function shellText() {
  while (await evaluate('writing')) await delay(5);
  const chunks = await evaluate('sent');
  return Buffer.concat(chunks.map(value => Buffer.from(value, 'base64'))).toString('utf8');
}
async function compose(text, intermediate = '中') {
  await call('Input.imeSetComposition', {text: intermediate, selectionStart: intermediate.length, selectionEnd: intermediate.length});
  await call('Input.imeSetComposition', {text, selectionStart: text.length, selectionEnd: text.length});
}
function pass(name) { passed++; console.log(`PASS ${name}`); }

try {
  let port;
  for (let i = 0; i < 200; i++) {
    try { port = (await fs.readFile(path.join(profile, 'DevToolsActivePort'), 'utf8')).split('\n')[0]; break; } catch {}
    if (browser.exitCode !== null) throw new Error(`Browser exited: ${stderr}`);
    await delay(25);
  }
  if (!port) throw new Error(`Browser startup timeout: ${stderr}`);
  const pages = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json();
  ws = new WebSocket(pages.find(page => page.type === 'page').webSocketDebuggerUrl);
  await new Promise((resolve, reject) => { ws.addEventListener('open', resolve, {once: true}); ws.addEventListener('error', reject, {once: true}); });
  ws.addEventListener('message', ({data}) => {
    const message = JSON.parse(data), waiter = pending.get(message.id);
    if (waiter) { pending.delete(message.id); message.error ? waiter.reject(message.error) : waiter.resolve(message.result); }
    if (message.method === 'Runtime.exceptionThrown') errors.push(message.params.exceptionDetails);
  });
  await call('Page.enable');
  await call('Runtime.enable');
  await call('Page.addScriptToEvaluateOnNewDocument', {source: `
    window.sent=[];window.controls=[];window.connections=[];window.textSupported=true;window.rawSupported=false;window.saveFails=false;window.scanStopped=0;
    window.fixtureSites=[{id:'fixture-peer',name:'Fixture',note:'',signal:'wss://custom.example/ws',terminal:true,desktop:true}];
    window.displaySelections=[];window.updateStates=[];
    window.YourDesk={showKeyboard(){},toggleKeyboard(){},closeTerminal(){},desktopLayout(){},
      setUpdateState(idle,language){window.updateStates.push({idle,language});},
      displayStateJSON(){return JSON.stringify({known:false,count:0,current:-1});},selectDisplay(index){window.displaySelections.push(index);},
      request(raw){const message=JSON.parse(raw);
        if(message.method==='write'&&window.refusals>0){window.refusals--;setTimeout(()=>window.shellReply?.({id:message.id,error:'輸入過快'}),0);return;}
        if(message.method==='write')sent.push(message.data);
        setTimeout(()=>window.shellReply?.({id:message.id,result:message.method==='read'?{}:null}),0);},
      sendControlJSON(raw){controls.push(JSON.parse(raw));return 'ok';},
      supportsTextInput(){return window.textSupported;},supportsRawKeyboard(){return window.rawSupported;},
      remembered(){return '{}';},rememberCredentials(){return true;},connectSession(raw){connections.push(JSON.parse(raw));},
      loadSites(){return JSON.stringify(window.fixtureSites);},
      saveSite(raw,original){if(window.saveFails)return '儲存失敗';const site=JSON.parse(raw);window.fixtureSites=[site,...window.fixtureSites.filter(item=>SiteModel.identity(item)!==original)];return '';},
      deleteSite(key){if(window.saveFails)return false;window.fixtureSites=window.fixtureSites.filter(item=>SiteModel.identity(item)!==key);return true;},
      saveSites(){return true;},stopQrScanner(){window.scanStopped++;},startQrScanner(){},requestCameraPermission(){},setSiteDialogVisible(){},abortConnection(){}
    };`});

  await navigate('terminal.html', "document.activeElement?.id==='input-proxy' && document.getElementById('status')?.textContent==='Shell 已連線'");
  assert.equal(await evaluate("document.querySelectorAll('#input-proxy').length"), 1);
  assert.equal(await evaluate('document.activeElement===term.textarea'), true);
  await key('a', 'KeyA', 65, 0, 'a');
  await key('Enter', 'Enter', 13, 0, '\r');
  await key('Backspace', 'Backspace', 8);
  await key('c', 'KeyC', 67, 2);
  assert.equal(await shellText(), 'a\r\x7f\x03');
  pass('Shell physical typing, Enter, Backspace and Ctrl+C exactly once');

  await evaluate('sent=[]');
  await compose('中文');
  assert.equal(await shellText(), '');
  await call('Input.insertText', {text: '中文'});
  await delay(80);
  assert.equal(await shellText(), '中文');
  pass('Shell Chinese composition commits once, without preedit leakage');

  await evaluate('sent=[]');
  const paste = '中文😀abc'.repeat(1500);
  await call('Input.insertText', {text: paste});
  await delay(80);
  assert.equal(await shellText(), paste);
  assert.equal(await evaluate('sent.every(value=>atob(value).length<=2048)'), true);
  pass('Shell large UTF-8 paste preserves all bytes with bounded writes');

  await evaluate(`window.realTimeout=window.setTimeout;window.setTimeout=(run,ms,...rest)=>realTimeout(run,ms===7000?20:ms,...rest);
    window.stalledRead=noticeStall(new Promise(resolve=>{window.endStall=resolve;}));window.setTimeout=realTimeout;0`);
  await delay(80);
  assert.equal(await evaluate("document.getElementById('status').textContent"), '網路暫時中斷，恢復後會自動繼續。');
  await evaluate('endStall({});stalledRead.then(()=>0)');
  assert.equal(await evaluate("document.getElementById('status').textContent"), 'Shell 已連線');
  pass('Shell shows a network stall and clears it once the reply arrives');

  await evaluate(`sent=[];window.quickReply=window.shellReply;window.shellReply=out=>setTimeout(()=>quickReply(out),60);
    for(const c of 'echo 0123456789')term.input(c)`);
  assert.equal(await shellText(), 'echo 0123456789');
  assert.equal(await evaluate('sent.length'), 2);
  await evaluate('window.shellReply=window.quickReply');
  pass('Shell typing on a slow link merges pending keys in order');

  await evaluate("sent=[];window.refusals=2;for(const c of 'busy ')term.input(c)");
  await delay(400);
  await evaluate("for(const c of 'program')term.input(c)");
  for (let i = 0; i < 40 && await shellText() !== 'busy program'; i++) await delay(50);
  assert.equal(await shellText(), 'busy program');
  assert.equal(await evaluate("document.getElementById('status').textContent"), 'Shell 已連線');
  pass('Shell keeps running and resends input the host refused');

  await navigate('desktop.html', "typeof window.desktopFrameStatus==='function'");
  assert.equal(await evaluate("displaySelect.disabled && displaySelect.options[0].textContent==='等待螢幕資訊'"),true);
  await evaluate("desktopDisplays({known:true,count:3,current:1,pending:false});displaySelect.value='2';displaySelect.dispatchEvent(new Event('change'))");
  assert.deepEqual(await evaluate('displaySelections'),[2]);
  assert.equal(await evaluate('displaySelect.options.length'),3);
  await evaluate("desktopDisplays({known:true,count:3,current:1,requested:2,pending:true})");
  assert.equal(await evaluate("displaySelect.disabled && displaySelect.value==='2' && displayState.textContent==='切換中…'"),true);
  await evaluate("desktopDisplays({known:true,count:3,current:2,pending:false,waitingFrame:true})");
  assert.equal(await evaluate("displayState.textContent==='等待影像…'"),true);
  await evaluate("desktopDisplays({known:true,count:1,current:0,pending:false})");
  assert.equal(await evaluate("displaySelect.disabled && displaySelect.value==='0' && displaySelect.options.length===1"),true);
  await evaluate("desktopDisplays({known:true,count:0,current:-1,pending:false})");
  assert.equal(await evaluate("displaySelect.disabled && displaySelect.options[0].textContent==='沒有可用螢幕'"),true);
  pass('Desktop display list handles selection, acknowledgement, image wait and monitor removal');
  await evaluate("desktopDisplays({known:true,count:3,current:1,pending:false});displaySelect.focus();controls=[]");
  await key('ArrowDown','ArrowDown',40);
  assert.deepEqual(await evaluate('controls'),[]);
  pass('Display selector keyboard navigation is not sent to the remote desktop');
  await evaluate("document.getElementById('keyboard-proxy').focus()");
  await call('Input.insertText', {text: '中文😀'});
  assert.deepEqual(await evaluate('controls'), [{type: 'text', text: '中文😀'}]);
  pass('Desktop direct IME text reaches the Unicode control protocol');

  await evaluate('controls=[]');
  await key('a', 'KeyA', 65, 0, 'a');
  assert.deepEqual(await evaluate('controls'), [{type: 'text', text: 'a'}]);
  pass('Desktop physical character does not send both key and text');

  await evaluate('controls=[]');
  await compose('中文');
  assert.deepEqual(await evaluate('controls'), []);
  await call('Input.insertText', {text: '中文'});
  await delay(40);
  assert.deepEqual(await evaluate('controls'), [{type: 'text', text: '中文'}]);
  pass('Desktop composition sends only one final commit');

  await evaluate(`controls=[];(()=>{const proxy=document.getElementById('keyboard-proxy');
    proxy.dispatchEvent(new CompositionEvent('compositionstart',{data:''}));proxy.value='測試';
    proxy.dispatchEvent(new InputEvent('input',{data:'測試',isComposing:true,inputType:'insertCompositionText'}));
    proxy.dispatchEvent(new CompositionEvent('compositionend',{data:'測試'}));
    proxy.dispatchEvent(new InputEvent('input',{data:'測試',inputType:'insertFromComposition'}));})();`);
  await delay(40);
  assert.deepEqual(await evaluate('controls'), [{type: 'text', text: '測試'}]);
  pass('Desktop trailing input after compositionend is not double-sent');

  await evaluate('controls=[]');
  await compose('取消');
  await call('Input.imeSetComposition', {text: '', selectionStart: 0, selectionEnd: 0});
  await delay(40);
  assert.deepEqual(await evaluate('controls'), []);
  pass('Desktop canceled composition does not leak preedit text');

  await evaluate('controls=[]');
  await key('Enter', 'Enter', 13, 0, '\r');
  await key('Backspace', 'Backspace', 8);
  await key('c', 'KeyC', 67, 2);
  assert.deepEqual(await evaluate('controls'), ['enter', 'backspace', 'c'].flatMap(key => [
    {type: 'key', key, down: true}, {type: 'key', key, down: false}]));
  pass('Desktop special keys are normalized and are not duplicated by beforeinput');

  await evaluate(`controls=[];document.getElementById('keyboard-proxy').dispatchEvent(new InputEvent('beforeinput',{inputType:'deleteContentBackward',cancelable:true}));`);
  assert.deepEqual(await evaluate('controls'), [{type: 'key', key: 'backspace', down: true}, {type: 'key', key: 'backspace', down: false}]);
  pass('Desktop Android-style IME delete works without a keydown');

  await evaluate('controls=[]');
  await call('Input.dispatchKeyEvent', {type:'keyDown',key:'Control',code:'ControlLeft',windowsVirtualKeyCode:17,modifiers:2});
  await key('c', 'KeyC', 67, 2);
  await evaluate("window.dispatchEvent(new Event('blur'))");
  assert.deepEqual(await evaluate('controls'), [
    {type:'key',key:'control',down:true},{type:'key',key:'c',down:true},
    {type:'key',key:'c',down:false},{type:'key',key:'control',down:false}]);
  await call('Input.dispatchKeyEvent', {type:'keyUp',key:'Control',code:'ControlLeft',windowsVirtualKeyCode:17});
  pass('Desktop shortcut modifiers are released on focus loss');

  await evaluate('controls=[]');
  await call('Input.insertText', {text: paste});
  const messages = await evaluate('controls');
  assert.equal(messages.map(message => message.text).join(''), paste);
  assert.ok(messages.length > 1);
  assert.ok(messages.every(message => message.type === 'text' && Buffer.byteLength(message.text, 'utf8') <= 16384 && !message.text.includes('\ufffd')));
  pass('Desktop large Unicode paste uses valid <=16 KiB chunks');

  await evaluate('controls=[];rawSupported=true');
  // 模擬 WebView 沒有收到 Control 按下，但主鍵帶有 Ctrl 狀態。
  await key('c','KeyC',67,2);
  let raw = await evaluate('controls');
  assert.equal(raw.length,2);
  assert.ok(raw.every(c=>c.type==='raw-key'&&c.rawKey.code===46&&c.rawKey.modifiers===2&&c.rawKey.disableMapping));
  assert.deepEqual(raw.map(c=>c.rawKey.down),[true,false]);
  pass('Desktop Ctrl+C carries modifier snapshot without a separate Ctrl down');
  await evaluate('controls=[]');
  for(const [k,code,vk] of [['1','Digit1',49],['u','KeyU',85],[' ','Space',32]]) await key(k,code,vk,0,k);
  assert.deepEqual(await evaluate('controls.map(c=>[c.type,c.rawKey?.code,c.rawKey?.down])'),
    [2,22,57].flatMap(scan=>[['raw-key',scan,true],['raw-key',scan,false]]));
  pass('Physical Zhuyin keys and candidate confirmation reach the Host IME as scan codes');
  await evaluate('controls=[]');
  await key('v','KeyV',86,2);
  assert.deepEqual(await evaluate('controls.map(c=>[c.rawKey.down,c.pasteShortcut??false])'),[[true,true],[false,false]]);
  pass('Only the paste press requests Android clipboard text before forwarding V');
  await evaluate('controls=[]');
  for(const [name,code,vk,mods,scan,mask] of [
    ['ArrowLeft','ArrowLeft',37,10,331,3],['F5','F5',116,2,63,2],
    ['Tab','Tab',9,1,15,4],['@','Digit2',50,10,3,3],
    ['Delete','Delete',46,2,339,2],['Meta','MetaRight',92,4,348,8]]){
    await key(name,code,vk,mods);
    raw=await evaluate('controls.slice(-2)');
    assert.ok(raw.every(c=>c.rawKey.code===scan&&c.rawKey.modifiers===mask));
    assert.deepEqual(raw.map(c=>c.rawKey.down),[true,false]);
  }
  pass('Desktop physical chords preserve E0, function keys, punctuation and Meta');
  await evaluate(`controls=[];for(const type of ['keydown','keyup'])window.dispatchEvent(new KeyboardEvent(type,{key:'ArrowRight',ctrlKey:true,bubbles:true,cancelable:true}));`);
  raw=await evaluate('controls');
  assert.equal(raw.length,2);
  assert.ok(raw.every(c=>c.rawKey.code===333&&c.rawKey.modifiers===2));
  pass('Android events without code retain named navigation chords');

  await evaluate("controls=[];window.dispatchEvent(new Event('blur'))");
  assert.deepEqual(await evaluate('controls'),[{type:'raw-key-reset'}]);
  pass('Focus loss clears inferred modifiers even after the main key is released');
  await evaluate('controls=[]');
  await call('Input.insertText',{text:'中文'});
  assert.deepEqual(await evaluate('controls'),[{type:'text',text:'中文'}]);
  await evaluate('rawSupported=false');
  pass('Raw keyboard capability preserves IME text and legacy fallback');

  await evaluate('controls=[];textSupported=false;window.desktopInputCapabilities(false)');
  await key('a', 'KeyA', 65, 0, 'a');
  assert.deepEqual(await evaluate('controls'), [{type:'key',key:'a',down:true},{type:'key',key:'a',down:false}]);
  await evaluate('controls=[]');
  await call('Input.insertText', {text:'Ab 1'});
  assert.deepEqual(await evaluate('controls'), [
    {type:'key',key:'shift',down:true},{type:'key',key:'a',down:true},{type:'key',key:'a',down:false},{type:'key',key:'shift',down:false},
    ...['b','space','1'].flatMap(key=>[{type:'key',key,down:true},{type:'key',key,down:false}])]);
  pass('Legacy Host retains physical and IME ASCII key input');

  await evaluate('controls=[]');
  await call('Input.insertText', {text:'中文'});
  assert.deepEqual(await evaluate('controls'), []);
  assert.match(await evaluate("document.getElementById('status').textContent"), /請更新 Host/);
  await evaluate('textSupported=true;window.desktopInputCapabilities(true)');
  await call('Input.insertText', {text:'中文'});
  assert.deepEqual(await evaluate('controls'), [{type:'text',text:'中文'}]);
  pass('Legacy Host gets an explicit upgrade notice; late capability enables Unicode');

  await navigate('index.html', "typeof openConnection==='function'");
  assert.deepEqual(await evaluate('updateStates.at(-1)'), {idle:true,language:'zh-Hant'});
  await evaluate("document.getElementById('add').click()");
  assert.equal(await evaluate('updateStates.at(-1).idle'), false);
  await evaluate("document.getElementById('site-cancel').click();document.querySelector('#sites .delete').click()");
  assert.equal(await evaluate('updateStates.at(-1).idle'), false);
  await evaluate("document.getElementById('delete-cancel').click();showNotice('fixture')");
  assert.equal(await evaluate('updateStates.at(-1).idle'), false);
  await evaluate("document.getElementById('notice-close').click()");
  assert.equal(await evaluate('updateStates.at(-1).idle'), true);
  for (const language of ['en','ja','ko','zh-Hant']) {
    await evaluate('document.documentElement.lang='+JSON.stringify(language));
    assert.equal(await evaluate('updateStates.at(-1).language'), language);
  }
  await evaluate("Object.defineProperty(document,'hidden',{value:true,configurable:true});document.dispatchEvent(new Event('visibilitychange'))");
  assert.equal(await evaluate('updateStates.at(-1).idle'), false);
  await evaluate("delete document.hidden;document.dispatchEvent(new Event('visibilitychange'))");
  assert.equal(await evaluate('updateStates.at(-1).idle'), true);
  await evaluate("window.dispatchEvent(new Event('pagehide'))");
  assert.equal(await evaluate('updateStates.at(-1).idle'), false);
  await evaluate("window.dispatchEvent(new Event('pageshow'))");
  assert.equal(await evaluate('updateStates.at(-1).idle'), true);
  pass('Updater pauses for site/delete/notice dialogs, background and navigation; follows all four languages');
  await evaluate(`document.querySelector('#sites .terminal').click();document.getElementById('connect-secret').value='fixture-only';document.getElementById('connection-form').dispatchEvent(new Event('submit',{cancelable:true,bubbles:true}));`);
  assert.equal((await evaluate('connections[0]')).signal, 'wss://custom.example/ws');
  assert.equal(await evaluate('updateStates.at(-1).idle'), false);
  await evaluate(`window.connectionFailed();document.getElementById('connect-room').value='another-peer';document.getElementById('connect-secret').value='fixture-only';document.getElementById('connection-form').dispatchEvent(new Event('submit',{cancelable:true,bubbles:true}));`);
  assert.equal((await evaluate('connections[1]')).signal, '');
  pass('Selected site signaling survives payload and does not leak into a different room');

  await evaluate("window.connectionFailed('遠端電腦正由另一台裝置連線中，請稍後再試。')");
  assert.equal(await evaluate("document.getElementById('connect-status').textContent"), '遠端電腦正由另一台裝置連線中，請稍後再試。');
  await evaluate("window.connectionFailed('')");
  assert.match(await evaluate("document.getElementById('connect-status').textContent"), /^連線失敗/);
  pass('Connection failure shows the reason given by the host, or the general message');
  await evaluate(`window.connectionFailed();openConnection('quick-peer','desktop');document.getElementById('connect-secret').value='fixture-only';document.getElementById('connection-form').dispatchEvent(new Event('submit',{cancelable:true,bubbles:true}));`);
  assert.equal((await evaluate('connections[2]')).signal, '');
  pass('Quick connection uses the native default signaling');

  await evaluate("window.connectionFailed();document.getElementById('connect-cancel').click();document.getElementById('add').click();document.getElementById('site-name').value='手機測試';document.getElementById('site-room').value='new-peer';document.getElementById('site-signal').value='wss://private.example/ws';document.getElementById('site-note').value='繁體中文備註';document.getElementById('site-form').dispatchEvent(new Event('submit',{cancelable:true}));");
  assert.equal(await evaluate('fixtureSites.length'),2);
  assert.equal(await evaluate("document.querySelector('#sites .name').textContent"),'手機測試');
  assert.equal(await evaluate('fixtureSites[0].signal'),'wss://private.example/ws');
  pass('Site creation persists a custom server and note through the native storage boundary');

  await evaluate("document.querySelector('#sites .edit').click();document.getElementById('site-name').value='已改名';document.getElementById('site-form').dispatchEvent(new Event('submit',{cancelable:true}));");
  assert.equal(await evaluate('fixtureSites.length'),2);
  assert.equal(await evaluate('fixtureSites[0].name'),'已改名');
  pass('Site editing replaces the original entry without duplication');

  await evaluate("document.querySelector('#sites .edit').click();document.getElementById('site-name').value='不得儲存';saveFails=true;document.getElementById('site-form').dispatchEvent(new Event('submit',{cancelable:true}));");
  assert.equal(await evaluate('fixtureSites[0].name'),'已改名');
  assert.equal(await evaluate("document.getElementById('site-dialog').hidden"),false);
  await evaluate("saveFails=false;document.getElementById('site-cancel').click();document.querySelector('#sites .delete').click();document.getElementById('delete-cancel').click();");
  assert.equal(await evaluate('fixtureSites.length'),2);
  await evaluate("document.querySelector('#sites .delete').click();document.getElementById('delete-confirm').click();");
  assert.equal(await evaluate('fixtureSites.length'),1);
  pass('Storage failure retains form and data; delete requires the explicit confirm action');

  const qr='yourdesk://site?v=1&name='+encodeURIComponent('辦公室 <測試>')+'&room=qr-peer&signal='+encodeURIComponent('wss://private.example/ws');
  await evaluate("document.getElementById('add').click();document.querySelector('[data-tab=qrcode]').click();window.qrCodeDetected("+JSON.stringify(qr)+");");
  assert.equal(await evaluate("document.getElementById('site-name').value"),'辦公室 <測試>');
  assert.equal(await evaluate('fixtureSites.length'),1);
  await evaluate("document.getElementById('site-form').dispatchEvent(new Event('submit',{cancelable:true}));");
  assert.equal(await evaluate('fixtureSites[0].id'),'qr-peer');
  assert.equal(await evaluate("document.querySelector('#sites .name').textContent"),'辦公室 <測試>');
  pass('QR v1 imports Unicode as text and waits for user save');

  for(const invalid of [qr.replace('yourdesk:','https:'),qr.replace('v=1','v=2'),qr+'&v=1',qr+'&secret=hidden',qr.replace('site?','other?'),qr.replace('wss%3A','ws%3A')]){
    assert.equal(await evaluate('(()=>{try{SiteModel.qr('+JSON.stringify(invalid)+');return false;}catch{return true;}})()'),true);
  }
  pass('QR rejects foreign schemes, unknown versions, duplicate fields, secrets and insecure servers');
  await evaluate("document.getElementById('add').click();document.querySelector('[data-tab=qrcode]').click();");
  assert.equal(await evaluate('window.dismissOverlay()'),true);
  assert.equal(await evaluate("document.getElementById('site-dialog').hidden"),true);
  assert.ok(await evaluate('scanStopped')>0);
  pass('Back dismisses the site dialog and stops scanning');
  await evaluate("openConnection('fixture-peer','shell','wss://custom.example/ws');document.getElementById('connect-secret').value='cached';document.getElementById('connect-room').value='changed-peer';document.getElementById('connect-room').dispatchEvent(new Event('input'));");
  assert.equal(await evaluate("document.getElementById('connect-secret').value"),'');
  pass('Changing the connection target clears the previous endpoint password');
  assert.deepEqual(errors, []);
  console.log(`${passed} browser regression cases passed; real Android IMEs and native injection still require device validation.`);
} finally {
  if (ws?.readyState === WebSocket.OPEN) {
    try { await call('Browser.close'); } catch {}
    ws.close();
  }
  if (browser.exitCode === null) browser.kill('SIGTERM');
  await Promise.race([browserExited, delay(2000)]);
  if (browser.exitCode === null) { browser.kill('SIGKILL'); await browserExited; }
  await fs.rm(profile, {recursive: true, force: true});
}
