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
  // 網路暫時中斷時讀取遲遲沒有回覆：顯示提示，恢復後還原，視窗仍可使用。
  let held=false;const status=text=>pages[1].waitForFunction(text=>document.querySelector('#terminal-status').textContent.includes(text),text,{timeout:15000});
  await pages[1].route('**/api/terminal',async route=>{
   if(!held&&route.request().postDataJSON().action==='read'){held=true;await new Promise(resolve=>setTimeout(resolve,9000));}
   await route.continue();
  });
  await status('網路暫時中斷');await status('已連線');await pages[1].unroute('**/api/terminal');
  // 執行中的程式沒有讀取輸入時，貼上多行並持續按鍵不會停用視窗；程式開始讀取後內容完整送達。
  // 由程式讀取並計算長度：macOS 的 /bin/sh 逐行切換輸入模式，直接寫入系統 PTY 也會偶爾掉字。
  const paste=(page,text)=>page.evaluate(text=>{const data=new DataTransfer();data.setData('text/plain',text);document.querySelector('.xterm-helper-textarea').dispatchEvent(new ClipboardEvent('paste',{clipboardData:data,bubbles:true,cancelable:true}));},text);
  const box=pages[0].locator('.xterm-helper-textarea'),shown=text=>pages[0].waitForFunction(text=>document.querySelector('.xterm-rows')?.textContent.includes(text),text,{timeout:15000});
  await box.pressSequentially("sleep 3; head -c 66561 | wc -c | sed 's/^ */GOT_/'",{delay:1});await pages[0].keyboard.press('Enter');await pages[0].waitForTimeout(300);
  await paste(pages[0],('# '+'x'.repeat(60)+'\n').repeat(40));await box.pressSequentially('#'.repeat(40),{delay:5});await pages[0].keyboard.press('Enter');
  await paste(pages[0],('y'.repeat(63)+'\n').repeat(1000));await shown('GOT_66561');
  // 過多的貼上只略過那一次。
  await paste(pages[0],'z'.repeat(256*1024+1));await pages[0].waitForFunction(()=>document.querySelector('#terminal-status').textContent.includes('這次沒有送出'));
  await box.pressSequentially("printf 'AFTER_%s\\n' REFUSAL",{delay:1});await pages[0].keyboard.press('Enter');await shown('AFTER_REFUSAL');
  await pages[0].click('#terminal-close');
  await pages[1].locator('.xterm-helper-textarea').pressSequentially("printf 'STILL_%s\\n' ALIVE",{delay:1});await pages[1].keyboard.press('Enter');
  await pages[1].waitForFunction(()=>document.querySelector('.xterm-rows')?.textContent.includes('STILL_ALIVE'));
  await pages[1].click('#terminal-close');
  if(errors.length)throw Error(errors.join('\n'));
  console.log('PASS: 兩個獨立頁面 → 正式 API → Remote → P2P → PTY，真實 Prompt／輸入輸出；關閉一個不影響另一個；閒置不輪詢，快速輸入合併送出且順序正確。');
 }finally{await browser.close()}
})().catch(e=>{console.error(e);process.exit(1)});
