'use strict';
(async()=>{
 const $=s=>document.querySelector(s), settings=new URLSearchParams(location.hash.slice(1));
 const token=settings.get('token'),key=settings.get('session'),instance=settings.get('instance');
 history.replaceState(null,'',location.pathname);
 await i18n.load();i18n.apply(settings.get('language')||'auto');
 document.title=`${settings.get('name')||'YourDesk'} · ${i18n.t('命令列')}`;
 $('#terminal-title').textContent=document.title;
 const term=new Terminal({cursorBlink:true,scrollback:5000,fontSize:14,fontFamily:'Menlo, Consolas, monospace',theme:{background:'#142019',foreground:'#e0ece3'}});
 const fit=new FitAddon.FitAddon();term.loadAddon(fit);term.open($('#terminal-screen'));
 const state={closed:false,opened:false,failed:false,ack:0,sequence:0,queue:[],sending:false,received:false};
 // 暫時的提示蓋在原本的狀態上，各自清除後還原。
 let current=$('#terminal-status').textContent;const notices={};
 const paint=()=>{$('#terminal-status').textContent=notices.refused||notices.stalled||notices.waiting||current;};
 const status=text=>{current=i18n.t(text);paint();};
 const notice=(kind,text)=>{notices[kind]=text&&!state.closed&&!state.failed?i18n.t(text):'';paint();};
 // 讀取最多等待 2 秒就會回覆；久未回覆表示網路中斷，恢復後還原原本的訊息。
 async function noticeStall(request){
  const timer=setTimeout(()=>notice('stalled','網路暫時中斷，恢復後會自動繼續。'),7000);
  try{return await request;}finally{clearTimeout(timer);notice('stalled','');}
 }
 // 網路中斷約 30 秒內恢復時可繼續，期限由本機伺服器決定；關閉視窗不等待。
 const api=async(path,body,limit=40000)=>{
  const response=await fetch(`/api/${path}`,{method:'POST',headers:{'X-YourDesk-Token':token,'Content-Type':'application/json'},body:JSON.stringify(body),signal:AbortSignal.timeout(limit)});
  const out=await response.json();if(!response.ok)throw new Error(out.error||'操作未完成，請稍後重試。');return out;
 };
 const call=(action,params={})=>api('terminal',{session:key,instance,action,params},action==='close'?10000:undefined);
 async function closeAfterDisconnect(){
  try{
   const response=await fetch('/api/terminal/preferences',{headers:{'X-YourDesk-Token':token},signal:AbortSignal.timeout(3000)});
   if(response.ok&&(await response.json()).closeWindowOnDisconnect)await close();
  }catch{}
 }
 const fail=error=>{if(state.closed)return;state.failed=true;term.options.disableStdin=true;for(const kind in notices)notices[kind]='';status(error.message);};
 // 遠端程式沒有讀取輸入時，被控端會拒收並回覆固定文字，且沒有寫入任何內容；保留原序號再送，直到收下為止。
 async function write(data,sequence){
  try{
   for(;;){
    try{await call('write',{data,sequence});return;}
    catch(error){if(!error.message.includes('輸入過快'))throw error;}
    notice('waiting','遠端程式尚未讀取輸入，會在可以接收時繼續送出。');
    await new Promise(resolve=>setTimeout(resolve,250));
    if(state.closed||state.failed)return;
   }
  }finally{notice('waiting','');}
 }
 async function send(){
  if(state.sending||!state.opened||state.closed||state.failed)return;
  state.sending=true;
  // 等待前一次往返時累積的輸入合併送出；逐鍵往返會讓延遲高的網路愈打愈慢。
  try{while(state.queue.length&&!state.closed&&!state.failed){
   const bytes=state.queue.splice(0,2048);
   await write(btoa(String.fromCharCode(...bytes)),++state.sequence);
  }}
  catch(e){fail(e)}finally{state.sending=false}
 }
 const MAX_QUEUE=256*1024;let refusal;
 const enqueue=bytes=>{
  if(state.closed||state.failed)return;
  // 只略過這一次輸入；視窗與執行中的工作不受影響。
  if(state.queue.length+bytes.length>MAX_QUEUE){
   notice('refused','輸入超過 256 KB，這次沒有送出。');clearTimeout(refusal);refusal=setTimeout(()=>notice('refused',''),6000);return;
  }
  for(const byte of bytes)state.queue.push(byte);
  void send();
 };
 // 在第一批輸出前安裝回應通道，讓終端機查詢（例如游標位置）也能往返。
 const input=term.onData(value=>enqueue(new TextEncoder().encode(value)));
 const binary=term.onBinary(value=>enqueue(Uint8Array.from(value,c=>c.charCodeAt(0)&255)));
 let resizeTimer,waiting;
 const size=()=>({columns:Math.max(20,Math.min(500,term.cols)),rows:Math.max(5,Math.min(300,term.rows))});
 const resize=new ResizeObserver(()=>{clearTimeout(resizeTimer);resizeTimer=setTimeout(()=>{if(state.closed)return;fit.fit();if(state.opened&&!state.failed)call('resize',size()).catch(fail);},100)});
 resize.observe($('#terminal-screen'));
 window.addEventListener('focus',()=>term.focus());
 $('#terminal-screen').addEventListener('pointerdown',()=>term.focus());
 async function close(){
  if(state.closed)return;state.closed=true;clearTimeout(waiting);clearTimeout(resizeTimer);resize.disconnect();input.dispose();binary.dispose();
  try{await call('close')}catch{}finally{await call('disconnect').catch(()=>{});}
  term.dispose();if(typeof window.yourdeskCloseTerminal==='function')await window.yourdeskCloseTerminal();
 }
 $('#terminal-close').addEventListener('click',close);
 window.addEventListener('keydown',e=>{if((e.metaKey||e.ctrlKey)&&e.key.toLowerCase()==='w'){e.preventDefault();void close();}});
 try{
  await document.fonts.ready;await new Promise(requestAnimationFrame);fit.fit();term.focus();
  await call('open',size());state.opened=true;void send();term.focus();
  status('等待遠端命令列輸出…');
  waiting=setTimeout(()=>{if(!state.received&&!state.closed)status('尚未收到命令列輸出，請確認遠端 Shell 狀態。');},10000);
  while(!state.closed&&!state.failed){
   const out=await noticeStall(call('read',{ack:state.ack,wait:2000,limit:11264}));if(state.closed)break;
   if(out.data&&out.sequence>state.ack){
    const bytes=Uint8Array.from(atob(out.data),c=>c.charCodeAt(0));
    await new Promise(resolve=>term.write(bytes,resolve));state.ack=out.sequence;
    if(!state.received){for(let i=0;i<term.buffer.active.length;i++){if(term.buffer.active.getLine(i)?.translateToString(true).trim()){state.received=true;clearTimeout(waiting);status('已連線；關閉視窗會結束命令列。');break;}}}
   }
   if(out.ended){term.options.disableStdin=true;clearTimeout(waiting);status(out.error||'命令列已結束。');await closeAfterDisconnect();break;}
   // 新版被控端有輸出才回覆，可立即再讀；舊版沒有輸出也立即回覆，須間隔再問。
   if(!out.waited)await new Promise(resolve=>setTimeout(resolve,out.data?0:40));
  }
 }catch(e){clearTimeout(waiting);fail(e);}
})().catch(error=>{document.querySelector('#terminal-status').textContent=error.message;});
