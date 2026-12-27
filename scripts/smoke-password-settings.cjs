// 使用實際 HTML／JS 與隔離 API；不連遠端、不讀取或變更使用者的密碼。
const fs=require('fs'),path=require('path'),assert=require('assert'),{chromium}=require('playwright');
const root=path.resolve(__dirname,'../internal/clientui/web'),origin='https://yourdesk-password.test';
const pictures=process.argv[2]; // 指定資料夾時保存各語言的畫面。
(async()=>{const browser=await chromium.launch({headless:true});try{
 const page=await browser.newPage({viewport:{width:900,height:680}}),errors=[],saved=[];
 page.on('pageerror',error=>errors.push(error.message));
 const state={info:{room:'YD-USER',hostname:'Smoke',platform:'darwin',architecture:'arm64',version:'1.26.1226 build 0945',secret:'ABCDEFGHJKMNPQ23',passwordNeedsChange:'true'},library:{groups:[],sites:[]},preferences:{language:'zh-Hant',theme:'light',selectedGroup:'all',selectedPlatform:'all'},running:{host:true},sessions:{},prelogin:{supported:true},updates:{},hardwareDetection:{}};
 await page.route('**/*',route=>{
  const request=route.request(),url=new URL(request.url());if(url.origin!==origin)return route.abort();
  if(url.pathname.startsWith('/api/')){
   if(url.pathname==='/api/local-password'){const {secret}=request.postDataJSON();saved.push(secret);state.info.secret=secret;state.info.passwordNeedsChange='false';}
   return route.fulfill({json:url.pathname==='/api/state'?state:{}});
  }
  const file=path.resolve(root,url.pathname==='/'?'index.html':url.pathname.slice(1));
  if(!file.startsWith(root+path.sep)||!fs.existsSync(file))return route.abort();
  return route.fulfill({body:fs.readFileSync(file),contentType:({'.html':'text/html','.js':'text/javascript','.css':'text/css','.json':'application/json'})[path.extname(file)]||'application/octet-stream'});
 });
 await page.goto(origin+'/#smoke');
 await page.waitForFunction(()=>document.querySelector('#local-secret').value!=='');
 const weak=value=>page.evaluate(value=>isWeakSecret(value),value);
 for(const value of ['493817','password','Passw0rd!','abcdefghijkl','aaaaaaaaaaaaaaaaaaaaaaaa','12345678901234'])assert.equal(await weak(value),true,value);
 for(const value of ['ABCDEFGHJKMNPQ23','rainy7tulip4boat','我家的貓喜歡曬太陽'])assert.equal(await weak(value),false,value);
 const note=page.locator('#weak-secret-note'),input=page.locator('#new-local-secret');
 await page.locator('#change-initial-password').click();
 assert.equal(await note.isVisible(),false,'隨機產生的初始密碼不需要提醒');
 await input.fill('493817');assert.equal(await note.isVisible(),true,'輸入簡單的密碼時應提醒');
 if(pictures)for(const [language,theme] of [['zh-Hant','light'],['en','dark'],['ja','light'],['ko','light']]){
  await page.evaluate(([language,theme])=>{i18n.apply(language);document.documentElement.dataset.theme=theme;},[language,theme]);
  const box=await page.evaluate(()=>{const row=document.querySelector('.change-password-row');return {over:row.scrollWidth-row.clientWidth,input:document.querySelector('#new-local-secret').clientWidth}});
  assert.ok(box.over<=0&&box.input>=120,`${language} 版面 ${JSON.stringify(box)}`);
  await page.locator('#settings-dialog').screenshot({path:path.join(pictures,`password-${language}.png`)});
 }
 await page.evaluate(()=>{i18n.apply('zh-Hant');document.documentElement.dataset.theme='light';});
 await page.locator('#generate-local-password').click();
 const first=await input.inputValue();assert.match(first,/^[A-Z2-7]{16}$/);assert.equal(await note.isVisible(),false);
 await page.locator('#generate-local-password').click();assert.notEqual(await input.inputValue(),first,'每次都應不同');
 const value=await input.inputValue();await page.locator('#save-local-password').click();
 await page.waitForFunction(value=>document.querySelector('#local-secret').value===value,value);
 assert.deepEqual(saved,[value]);assert.equal(await input.inputValue(),'');
 state.info.secret='493817';await page.evaluate(()=>updateRunning());
 await page.waitForFunction(()=>!document.querySelector('#weak-secret-note').hidden);
 state.prelogin={supported:true,installed:true,enabled:true,room:'YD-SERVICE'};await page.evaluate(()=>updateRunning());
 assert.equal(await note.isVisible(),false,'服務模式看不到密碼，不應提醒');
 assert.deepEqual(errors,[]);
 console.log('PASS 簡單密碼提醒、隨機產生、儲存、目前密碼的提醒、服務模式'+(pictures?'與四語版面':''));
}finally{await browser.close()}})().catch(error=>{console.error(error);process.exitCode=1});
