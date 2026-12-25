const {chromium}=require(process.env.YOURDESK_PLAYWRIGHT_MODULE);
(async()=>{
 const browser=await chromium.launch({executablePath:process.env.YOURDESK_SMOKE_BROWSER,headless:true});
 try{
  const pages=[],errors=[];
  for(const id of ['one','two']){
   const page=await browser.newPage();pages.push(page);page.on('pageerror',e=>errors.push(e.message));
   await page.goto(`${process.env.YOURDESK_TERMINAL_TEST_URL}/terminal.html#token=local-e2e-token&session=viewer%3A${id}&instance=${id}&name=${id}&language=zh-Hant`);
   await page.waitForFunction(()=>document.querySelector('#terminal-status').textContent.includes('已連線'),{timeout:15000});
   await page.locator('.xterm-helper-textarea').pressSequentially(`printf 'HELLO_${id}_%s\\n' OK`,{delay:1});await page.keyboard.press('Enter');
   await page.waitForFunction(id=>document.querySelector('.xterm-rows')?.textContent.includes(`HELLO_${id}_OK`),id);
  }
  // 沒有輸出時由被控端等待，不應持續往返；快速輸入會合併送出，內容與順序不變。
  let calls=0;const count=request=>{if(request.url().endsWith('/api/terminal'))calls++;};
  await pages[1].waitForTimeout(500);pages[1].on('request',count);await pages[1].waitForTimeout(3000);
  if(calls>4)throw Error(`閒置 3 秒仍往返 ${calls} 次`);
  const text='abcdefghijklmnopqrstuvwxyz0123456789'.repeat(3);calls=0;
  await pages[1].evaluate(text=>{const box=document.querySelector('.xterm-helper-textarea');for(const c of `printf '<%s>' ${text}`)box.dispatchEvent(new KeyboardEvent('keypress',{key:c,charCode:c.charCodeAt(0),keyCode:c.charCodeAt(0),which:c.charCodeAt(0),bubbles:true,cancelable:true}));},text);
  await pages[1].keyboard.press('Enter');
  await pages[1].waitForFunction(text=>document.querySelector('.xterm-rows')?.textContent.includes(`<${text}>`),text);
  if(calls>60)throw Error(`輸入 ${text.length} 字往返 ${calls} 次，沒有合併`);
  pages[1].off('request',count);
  await pages[0].click('#terminal-close');
  await pages[1].locator('.xterm-helper-textarea').pressSequentially("printf 'STILL_%s\\n' ALIVE",{delay:1});await pages[1].keyboard.press('Enter');
  await pages[1].waitForFunction(()=>document.querySelector('.xterm-rows')?.textContent.includes('STILL_ALIVE'));
  await pages[1].click('#terminal-close');
  if(errors.length)throw Error(errors.join('\n'));
  console.log('PASS: 兩個獨立頁面 → 正式 API → Remote → P2P → PTY，真實 Prompt／輸入輸出；關閉一個不影響另一個；閒置不輪詢，快速輸入合併送出且順序正確。');
 }finally{await browser.close()}
})().catch(e=>{console.error(e);process.exit(1)});
