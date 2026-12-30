// 由 TestFilesPageEndToEnd 啟動：在真正的瀏覽器引擎操作正式檔案視窗頁面，經真實 Remote 執行檔上傳至被控端。
const playwright=require(process.env.YOURDESK_PLAYWRIGHT_MODULE || 'playwright'),fs=require('fs'),path=require('path'),os=require('os'),crypto=require('crypto'),assert=require('assert/strict');
const {FILES_URL:url,FILES_CONTROL_URL:controller,FILES_REMOTE_HOME:home,FILES_EXPECT_ACTION:expected}=process.env;
const MiB=1<<20,sleep=ms=>new Promise(resolve=>setTimeout(resolve,ms));
(async()=>{
 const browser=await playwright[process.env.YOURDESK_BROWSER||'webkit'].launch({headless:true}),local=fs.mkdtempSync(path.join(os.tmpdir(),'yourdesk-upload-'));
 try{
  const page=await browser.newPage(),errors=[],actions=new Map();
  page.on('pageerror',error=>errors.push(error.message));
  page.on('console',message=>{if(message.type()==='error'&&!/status of 400/.test(message.text()))errors.push(message.text());});
  page.on('request',request=>{if(request.url().endsWith('/api/files')){const raw=request.postDataBuffer(),{action}=JSON.parse(request.headers()['content-type']==='application/octet-stream'?raw.subarray(4,4+raw.readUInt32BE(0)):raw);actions.set(action,(actions.get(action)||0)+1);}});
  const until=async(what,ready,timeout=30000)=>{const end=Date.now()+timeout;for(;;){const value=await ready();if(value)return value;if(Date.now()>end)throw new Error(`逾時：${what}；${JSON.stringify(await rows())}`);await sleep(25);}};
  const rows=()=>page.locator('#files-queue li').evaluateAll(items=>items.map(item=>({name:item.querySelector('.transfer-name').textContent,text:item.querySelector('.transfer-state').textContent,value:item.querySelector('progress').value,max:item.querySelector('progress').max})));
  const row=async name=>(await rows()).find(item=>item.name.endsWith(name));
  const press=(name,action)=>page.locator('#files-queue li').filter({hasText:name}).locator(`[data-transfer-action=${action}]`).click();
  const create=(name,size)=>{const file=path.join(local,name);fs.writeFileSync(file,crypto.randomBytes(size));return file;};
  const pick=files=>page.locator('#files-input').setInputFiles(files);
  const same=file=>{const remote=path.join(home,path.basename(file));return fs.existsSync(remote)&&fs.readFileSync(remote).equals(fs.readFileSync(file));};
  const leftovers=()=>fs.readdirSync(home,{recursive:true}).filter(name=>path.basename(name).startsWith('.yourdesk-transfer-'));
  const ready=()=>until('檔案清單載入',()=>page.locator('#files-input').isEnabled());
  // 傳到一半：進度已超過起點，且尚未完成。
  const halfway=name=>until('傳輸進行中 '+name,async()=>{const item=await row(name);return item&&item.value>.1*item.max&&item.value<.9*item.max;});
  const control=async(name,value='')=>{const response=await fetch(new URL('/test/'+name+value,controller));assert.equal(response.status,200,name);};

  await page.goto(url);await ready();
  assert.match(await page.locator('#files-list').textContent(),/existing\.txt/);
  const files=[create('大型檔案.bin',24*MiB+123),create('one.bin',1),create('empty.bin',0),create('block.bin',4096),create('batch.bin',16385)];
  let started=Date.now();await pick(files);
  await until('全部上傳',()=>files.every(same),240000);
  console.log(`PASS: 頁面一次上傳 ${files.length} 個檔案，24 MiB 共 ${Date.now()-started} ms`);
  assert.ok(actions.get(expected)>0,'未使用預期的寫入方式：'+JSON.stringify([...actions]));
  assert.ok(!actions.has(expected==='writes'?'write':'writes'),'混用寫入方式：'+JSON.stringify([...actions]));
  await ready();

  const paused=create('paused.bin',32*MiB);await pick([paused]);await halfway('paused.bin');await press('paused.bin','pause');
  await until('已暫停',async()=>page.locator('#files-queue li').filter({hasText:'paused.bin'}).locator('[data-transfer-action=resume]').isEnabled());
  const held=(await row('paused.bin')).value;await sleep(700);assert.equal((await row('paused.bin')).value,held,'暫停後仍在傳送');assert.ok(!same(paused));
  await press('paused.bin','resume');await until('暫停後續傳完成',()=>same(paused),240000);await ready();
  console.log('PASS: 暫停後停止傳送，續傳後內容一致');

  const cancelled=create('cancelled.bin',32*MiB);await pick([cancelled]);await halfway('cancelled.bin');await press('cancelled.bin','cancel');
  await until('取消並清除暫存檔',()=>leftovers().length===0);await sleep(300);
  assert.ok(!fs.existsSync(path.join(home,'cancelled.bin')),'取消後仍留下檔案');await ready();
  console.log('PASS: 取消後被控端沒有留下檔案或暫存檔');

  const dropped=create('dropped.bin',32*MiB);await pick([dropped]);await halfway('dropped.bin');await control('disconnect');
  await until('偵測到中斷',async()=>!(await page.locator('#files-input').isEnabled()));await sleep(500);
  const before=(await row('dropped.bin')).value;assert.ok(before>0&&before<(await row('dropped.bin')).max);
  started=Date.now();await control('connect','?instance=second');console.log(`重新連線等待 ${Date.now()-started} ms`);
  await page.evaluate(()=>window.dispatchEvent(new CustomEvent('yourdesk-files-session',{detail:{instance:'second'}})));
  await until('可以續傳',()=>page.locator('#files-queue li').filter({hasText:'dropped.bin'}).locator('[data-transfer-action=resume]').isEnabled());
  await press('dropped.bin','resume');await sleep(50);assert.ok((await row('dropped.bin')).value>=before*.9,'重新連線後從頭開始傳送');
  await until('重新連線後續傳完成',()=>same(dropped),240000);await ready();
  console.log('PASS: 傳到一半斷線，重新連線後從中斷位置續傳，內容一致');

  const closing=create('closing.bin',32*MiB);await pick([closing]);await halfway('closing.bin');
  await page.evaluate(()=>{window.closed_=false;window.yourdeskCloseFiles=async()=>{window.closed_=true;};});
  await page.locator('#files-close').click();await until('關閉前清除暫存檔',()=>page.evaluate(()=>window.closed_));
  assert.deepEqual(leftovers(),[]);assert.ok(!fs.existsSync(path.join(home,'closing.bin')));
  console.log('PASS: 傳到一半關閉視窗，被控端沒有留下檔案或暫存檔');
  assert.deepEqual(errors,[]);
 }finally{await browser.close();fs.rmSync(local,{recursive:true,force:true});}
})().catch(error=>{console.error(error);process.exitCode=1});
