// 檢查「介面風格」指定明亮或暗調時，檔案視窗與 Windows 工具列不受系統外觀影響；預設則跟隨系統。
const {chromium}=require(process.env.YOURDESK_PLAYWRIGHT_MODULE || 'playwright'),fs=require('fs'),path=require('path'),assert=require('assert');
const web=path.resolve(__dirname,'../internal/clientui/web'),remote=path.resolve(__dirname,'../cmd/remote/web');
(async()=>{
 const browser=await chromium.launch({headless:true}),html=require('./smoke-titlebar-fixture.cjs')(),origin='http://127.0.0.1:1234';
 // 取實際算出的背景色；亮度低於一半即為暗調。
 const dark=(page,selector)=>page.evaluate(selector=>{const [r,g,b]=getComputedStyle(document.querySelector(selector)).backgroundColor.match(/[\d.]+/g).map(Number);return r+g+b<384},selector);
 const type={'.js':'text/javascript','.css':'text/css','.html':'text/html'};
 try{
  for(const system of ['light','dark']){
   const context=await browser.newContext({colorScheme:system}),errors=[];
   context.on('page',page=>page.on('pageerror',error=>errors.push(error.message)));
   await context.route('**/*',route=>{
    const name=new URL(route.request().url()).pathname;
    if(name.startsWith('/api/'))return route.fulfill({json:{path:'',entries:[{name:'a.txt',path:'a.txt',directory:false,size:1,modified:'2026-01-01T00:00:00Z'}],nextOffset:-1,connected:true}});
    const file=path.join(web,name);return fs.existsSync(file)?route.fulfill({body:fs.readFileSync(file),contentType:type[path.extname(file)]||'application/octet-stream'}):route.fulfill({status:404});
   });
   for(const theme of ['','light','dark']){
    const page=await context.newPage(),expected=(theme||system)==='dark',label=`系統 ${system}／設定 ${theme||'預設'}`;
    await page.goto(`${origin}/files.html#token=t&session=s&instance=i&language=zh-Hant${theme&&'&theme='+theme}`);
    assert.equal(await dark(page,':root'),expected,'檔案視窗背景：'+label);assert.equal(await dark(page,'.remote-panel'),expected,'檔案視窗面板：'+label);
    await page.close();
   }
   const page=await context.newPage();
   await page.setContent('<script>window.ydTitlebar=async()=>{};<\/script>'+html);
   await page.addScriptTag({path:path.join(remote,'titlebar_windows.js')});
   // 連線中切換設定須立即生效，改回預設須恢復跟隨系統。
   for(const theme of ['default','dark','light','dark','default','light','default']){
    await page.evaluate(theme=>setTitlebarState({crop:0,theme}),theme);
    assert.equal(await dark(page,'header'),(theme==='default'?system:theme)==='dark',`Windows 工具列：系統 ${system}／設定 ${theme}`);
   }
   assert.deepEqual(errors,[]);await context.close();console.log(`PASS: 系統外觀 ${system} 時，檔案視窗與 Windows 工具列依設定顯示`);
  }
 }finally{await browser.close()}
})().catch(error=>{console.error(error);process.exitCode=1});
