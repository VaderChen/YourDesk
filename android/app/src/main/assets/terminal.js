'use strict';
const term=new Terminal({disableStdin:true,cursorBlink:true,scrollback:5000,fontSize:14,theme:{background:'#142019',foreground:'#dcebe1'}});
const fit=new FitAddon.FitAddon();term.loadAddon(fit);term.open(document.getElementById('terminal'));
// Native 與觸控皆聚焦 xterm 自己的 textarea；控制鍵與 IME 只走同一條輸入路徑。
const inputProxy=term.textarea;
inputProxy.id='input-proxy';
for(const [name,value] of Object.entries({inputmode:'text',autocomplete:'off',autocorrect:'off',autocapitalize:'off',spellcheck:'false'}))inputProxy.setAttribute(name,value);
document.getElementById('terminal').addEventListener('pointerdown',()=>{term.focus();window.YourDesk?.showKeyboard?.();});
const status=document.getElementById('status');
const adjustFont=delta=>{term.options.fontSize=Math.max(8,Math.min(32,(term.options.fontSize||14)+delta));fit.fit();if(active)call('resize',size()).catch(fail);};
document.getElementById('font-down').onclick=()=>adjustFont(-1);
document.getElementById('font-up').onclick=()=>adjustFont(1);document.getElementById('keyboard').onclick=()=>window.YourDesk?.toggleKeyboard?.();
let attempt=0,timer;let next=0,ack=0,active=false,closed=false;const pending=new Map();
function call(method,args={}){return new Promise((resolve,reject)=>{const id=++next;pending.set(id,{resolve,reject});window.YourDesk.request(JSON.stringify({id,method,...args}));});}
window.shellReply=out=>{const p=pending.get(out.id);if(!p)return;pending.delete(out.id);out.error?p.reject(new Error(out.error)):p.resolve(out.result);};
// 遠端久未回覆表示網路中斷；約 30 秒內恢復就會自動繼續，之後才由連線本身判定結束。
async function noticeStall(request){
 let shown=false;
 const timer=setTimeout(()=>{if(active){shown=true;status.textContent='網路暫時中斷，恢復後會自動繼續。';}},7000);
 try{return await request;}finally{clearTimeout(timer);if(shown&&active)status.textContent='Shell 已連線';}
}
const size=()=>({columns:Math.max(20,Math.min(500,term.cols)),rows:Math.max(5,Math.min(300,term.rows))});
function fail(e){if(closed)return;active=false;closed=true;status.textContent=e.message;if(window.YourDesk.sessionFailed)window.YourDesk.sessionFailed();else window.YourDesk.closeTerminal();}
document.getElementById('back').onclick=()=>{closed=true;active=false;window.YourDesk.closeTerminal();};
async function startShell(){
 try{
  active=true;term.options.disableStdin=false;status.textContent='Shell 已連線';fit.fit();await call('resize',size());
  inputProxy.focus();window.YourDesk.showKeyboard();
  while(active&&!closed){
   const out=await noticeStall(call('read',{ack}));if(closed)break;
   if(out.data&&out.sequence>ack){await new Promise(r=>term.write(Uint8Array.from(atob(out.data),c=>c.charCodeAt(0)),r));ack=out.sequence;}
   if(out.ended){fail(new Error('Shell 已斷線'));break;}
   await new Promise(r=>setTimeout(r,out.data?0:80));
  }
 }catch(e){if(!closed)fail(e);}
}
// 等待前一次往返時累積的輸入合併送出；逐鍵往返會讓延遲高的行動網路愈打愈慢。
let typed=[],writing=false;
// 遠端程式沒有讀取輸入時，被控端會拒收且沒有寫入任何內容；稍後再送同一筆，不結束 Shell。
async function write(data){
 while(active){
  try{return await call('write',{data});}catch(e){if(!e.message.includes('輸入過快'))throw e;}
  await new Promise(resolve=>setTimeout(resolve,250));
 }
}
async function send(bytes){
 for(const byte of bytes)typed.push(byte);
 if(writing)return;
 writing=true;
 try{while(typed.length&&active)await write(btoa(String.fromCharCode(...typed.splice(0,2048))));}
 catch(e){fail(e);}finally{writing=false;}
}
term.onData(data=>{if(active)send(new TextEncoder().encode(data));});term.onBinary(data=>{if(active)send(Uint8Array.from(data,c=>c.charCodeAt(0)&255));});
// 原生 WebView 因鍵盤改變高度時，也必須更新先前設定的 body 高度。
const resizeViewport=()=>{const h=Math.min(window.visualViewport?.height||window.innerHeight,window.innerHeight);document.body.style.height=h+'px';fit.fit();if(active)call('resize',size()).catch(fail);};
window.visualViewport?.addEventListener('resize',resizeViewport);
let resizeTimer;window.addEventListener('resize',()=>{clearTimeout(resizeTimer);resizeTimer=setTimeout(resizeViewport,150);});requestAnimationFrame(resizeViewport);

requestAnimationFrame(startShell);

window.addEventListener('pagehide',()=>{closed=true;active=false;clearTimeout(resizeTimer);pending.clear();});
