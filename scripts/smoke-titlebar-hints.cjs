// 實際工具列資產，隔離原生橋接；檢查「顯示使用提示」關閉後連線視窗不再出現提示泡泡。
const {chromium}=require(process.env.YOURDESK_PLAYWRIGHT_MODULE || 'playwright'),path=require('path'),assert=require('assert');
(async()=>{
 const browser=await chromium.launch({headless:true}),html=require('./smoke-titlebar-fixture.cjs')();
 try{
  for(const windows of [false,true]){
   const page=await browser.newPage({viewport:{width:1200,height:400}}),errors=[];
   page.on('pageerror',error=>errors.push(error.message));
   await page.setContent('<script>window.messages=[];window.webkit={messageHandlers:{titlebar:{postMessage:m=>messages.push(m)}}};window.ydTitlebar=async m=>messages.push(m);<\/script>'+html);
   if(windows){await page.addScriptTag({path:path.resolve(__dirname,'../cmd/remote/web/titlebar_windows.js')});await page.evaluate(()=>window.dispatchEvent(new Event('DOMContentLoaded')));}
   const name=windows?'Windows':'macOS',state={crop:0,count:2,display:0,videoCodec:'HEVC',sourceEncoding:'hardware',receiverDecoding:'hardware'};
   const set=hideHints=>page.evaluate(value=>setTitlebarState(value),{...state,hideHints});
   // 目前看得到的泡泡文字：Windows 為網頁內浮層，macOS 為最後一則交給原生視窗的訊息。
   const bubble=()=>page.evaluate(windows=>{
    if(windows){const popup=document.querySelector('.win-popup');return popup.hidden?'':popup.textContent;}
    return messages.filter(m=>m&&typeof m==='object'&&'tooltip' in m).at(-1)?.tooltip||'';
   },windows);
   const targets=await page.evaluate(()=>{setTitlebarState({crop:0,count:2,display:0});return [...document.querySelectorAll('[data-tip]')].map((element,index)=>{element.dataset.hintTest=index;return element.getClientRects().length?index:-1}).filter(index=>index>=0)});
   assert(targets.length>=10,name+' 應涵蓋整條工具列：'+targets.length);
   const away=()=>page.mouse.move(600,300);
   await set(false);
   for(const index of targets){await page.hover(`[data-hint-test="${index}"]`,{force:true});assert.notEqual(await bubble(),'',`${name} 開啟提示時第 ${index} 項應有泡泡`);await away();}
   // 泡泡顯示期間關閉設定，應立即收起。
   await page.hover('#audio-toggle');assert.notEqual(await bubble(),'');await set(true);assert.equal(await bubble(),'',name+' 關閉設定後應立即收起');
   for(const index of targets){
    await away();const element=page.locator(`[data-hint-test="${index}"]`);
    await element.hover({force:true});assert.equal(await bubble(),'',`${name} 關閉提示時第 ${index} 項滑過仍出現泡泡`);
    await element.focus();assert.equal(await bubble(),'',`${name} 關閉提示時第 ${index} 項聚焦仍出現泡泡`);
   }
   // 狀態內容仍可主動點開，移開即收起。
   for(const selector of ['#codec-status','.fps']){
    await away();await page.click(selector);assert.notEqual(await bubble(),'',`${name} 點擊 ${selector} 應顯示狀態`);await away();assert.equal(await bubble(),'');
   }
   // 輸入通知不是使用提示，關閉提示後仍須顯示。
   await page.evaluate(()=>showInputNotice('輸入通知'));assert.equal(await bubble(),'輸入通知');
   await away();await set(false);await page.hover('#audio-toggle');assert.notEqual(await bubble(),'',name+' 重新開啟設定應恢復提示');
   assert.deepEqual(errors,[]);await page.close();console.log(`PASS: ${name} 工具列 ${targets.length} 項依設定顯示或隱藏提示`);
  }
 }finally{await browser.close()}
})().catch(error=>{console.error(error);process.exitCode=1});
