'use strict';
// Mock API / browser tests only; native OS drag-and-drop needs desktop testing.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const files = require('../internal/clientui/web/files-core.js');
const source = ['files-core.js','files-locales.js','files.js'].map(name => fs.readFileSync(path.join(__dirname,'../internal/clientui/web',name),'utf8')).join('\n');
const {webcrypto} = require('node:crypto');
const file = (name, data = 'abc') => Object.assign(new Blob([data]), {name});
const entryFile = value => ({name:value.name,isFile:true,isDirectory:false,file:resolve => resolve(value)});
const entryDir = (name,batches) => ({name,isFile:false,isDirectory:true,createReader:() => {let i = 0; return {readEntries:resolve => resolve(batches[i++] || [])};}});
const drop = entry => ({kind:'file',webkitGetAsEntry:() => entry});
const isCode = code => error => error.code === code;

test('accepts relative Unicode paths and refuses absolute/traversal paths', () => {
  assert.equal(files.join('工作 文件','月報 🗂.txt'),'工作 文件/月報 🗂.txt');
  for (const value of ['/home/file','../file','a/../b','a//b','C:\\file','a\u0000b']) assert.throws(() => files.relative(value),isCode('invalidName'));
  assert.equal(files.relative('.'),'');
});
test('collects files with bounded metadata without reading whole files', async () => {
  const calls = [], value = {name:'大檔',size:files.MAX_BYTES,slice:(start,end) => {calls.push([start,end]); return new Blob(['x']);}};
  const out = await files.collect(null,[value],'資料');
  assert.equal(out[0].path,'資料/大檔'); assert.deepEqual(calls,[[0,1]]);
});
test('directories preserve hierarchy and empty folders across reader batches', async () => {
  const root = entryDir('資料',[[entryDir('空',[])],[entryFile(file('檔案.txt'))]]);
  const result = await files.collect([drop(root)],[],'目的');
  assert.deepEqual(result.map(item => [item.path,item.directory]),[['目的/資料',true],['目的/資料/空',true],['目的/資料/檔案.txt',false]]);
});
test('captures every native entry before asynchronous file reads', async () => {
  let valid = true;
  const items = [0,1].map(n => ({kind:'file',webkitGetAsEntry:() => { assert.ok(valid); return {...entryFile(file(String(n))),file:resolve => {valid = false; resolve(file(String(n)));}};}}));
  assert.equal((await files.collect(items,[],'')).length,2);
});
test('rejects unsupported folders without flattening', async () => {
  await assert.rejects(files.collect([{kind:'file',webkitGetAsEntry:() => null}],[],''),isCode('unsupportedDirectory'));
  await assert.rejects(files.collect(null,[Object.assign(file('leaf'),{webkitRelativePath:'folder/leaf'})],''),isCode('unsupportedDirectory'));
});
test('limits count including directory entries and limits depth', async () => {
  await assert.rejects(files.collect(null,Array.from({length:65},(_,i) => file(String(i))),''),isCode('tooMany'));
  const large = entryDir('folder',[Array.from({length:64},(_,i) => entryFile(file(String(i))))]);
  await assert.rejects(files.collect([drop(large)],[],''),isCode('tooMany'));
  let nested = entryFile(file('leaf')); for (let i = 0; i < 16; i++) nested = entryDir('folder',[ [nested] ]);
  await assert.rejects(files.collect([drop(nested)],[],''),isCode('tooDeep'));
});
test('enforces per-file and aggregate 2 GiB, existing queue budget, duplicate destinations', async () => {
  const sized = size => ({name:String(size),size,slice:() => new Blob()});
  await assert.rejects(files.collect(null,[sized(files.MAX_BYTES + 1)],''),isCode('tooLarge'));
  await assert.rejects(files.collect(null,[sized(files.MAX_BYTES),file('other')],''),isCode('tooLarge'));
  await assert.rejects(files.collect(null,[file('a')],'',3,2),isCode('tooLarge'));
  await assert.rejects(files.collect(null,[file('a'),file('a')],''),isCode('duplicate'));
});

function host(limit=4096) {
  const calls=[],uploads=new Map();let hook=null;
  const call=async(action,params={})=>{
    calls.push({action,params});let out;
    if(action==='begin'){
      assert.match(params.token,/^[a-f0-9]{64}$/);const id=params.token.slice(0,32);
      const item=uploads.get(id)||{id,token:params.token,path:params.path,size:params.size,bytes:[],complete:false};uploads.set(id,item);
      out={id,resumeToken:params.token,state:item.complete?'complete':'uploading',nextOffset:item.bytes.length};
    }else if(action==='resume'){
      const item=uploads.get(params.id);if(!item)throw Error('missing');
      assert.equal(params.token,item.token);assert.equal(params.path,item.path);assert.equal(params.size,item.size);
      out={state:item.complete?'complete':'uploading',nextOffset:item.bytes.length};
    }else if(action==='write'){
      const item=uploads.get(params.id),bytes=Buffer.from(params.data,'base64');assert.equal(params.offset,item.bytes.length);assert.ok(bytes.length<=limit);
      item.bytes.push(...bytes);out={nextOffset:item.bytes.length};
    }else if(action==='commit'){const item=uploads.get(params.id);assert.equal(item.bytes.length,item.size);item.complete=true;out={ok:true};}
    else if(action==='cancel'){
      const item=uploads.get(params.id);
      if(item){assert.equal(params.token,item.token);assert.equal(params.path,item.path);assert.equal(params.size,item.size);}
      const complete=!!item?.complete;if(!complete)uploads.delete(params.id);out={ok:true,state:complete?'complete':'cancelled'};
    }
    else if(action==='mkdir')out={ok:true};
    else if(action==='list')out={path:params.path,entries:[],nextOffset:-1};
    if(hook)await hook(action,params,out);return out;
  };
  return{call,calls,uploads,setHook:value=>{hook=value;}};
}
const task=(name='a',data='abc')=>{const blob=file(name,data);return{path:name,size:blob.size,file:blob};};
test('uploads in 4 KiB chunks with client-generated begin token and percentage',async()=>{
  const h=host(),item=task('large',new Uint8Array(10000).map((_,i)=>i%251)),progress=[];
  await files.upload(item,h.call,n=>progress.push(n),{});
  assert.deepEqual(h.calls.map(call=>call.action),['begin','write','write','write','commit']);
  assert.equal(item.transfer.id,item.transfer.token.slice(0,32));assert.equal(item.transfer.complete,true);
  assert.equal(h.uploads.get(item.transfer.id).bytes.length,10000);assert.equal(files.percent(10000,10000),100);
});
// 模擬本機伺服器與新版被控端：一次要求拆成多塊同時送出，提前抵達的區塊等待前一塊寫入。
// offered 是被控端告知的每塊上限；較舊的版本沒有提供。
function windowedHost(latency=()=>2,offered=0){
  const h=host(Math.max(4096,offered)),state={largest:0,active:0,peak:0,requests:0,peakRequests:0,writes:[],fail:null},turns=new Map();
  const block=async(id,offset,bytes)=>{
    state.writes.push(offset);state.peak=Math.max(state.peak,++state.active);
    try{
      await new Promise(resolve=>setTimeout(resolve,latency(offset)));
      const item=h.uploads.get(id);
      while(item.bytes.length<offset){
        if(state.broken)throw Error('interrupted');
        await new Promise(resolve=>{const list=turns.get(id)||[];list.push(resolve);turns.set(id,list);});
      }
      if(state.fail?.(offset)){state.broken=true;throw Error('interrupted');}
      return await h.call('write',{id,offset,data:bytes.toString('base64')});
    }finally{state.active--;for(const resolve of turns.get(id)||[])resolve();turns.delete(id);}
  };
  const call=async(action,params)=>{
    assert.notEqual(action,'write');
    if(action!=='writes'){const out=await h.call(action,params);if(out.state==='uploading'){out.window=16;if(offered)out.block=offered;}return out;}
    assert.deepEqual(Object.keys(params).sort(),['block','data','id','offset']);
    const size=params.block;assert.ok(size>=4096&&size<=Math.max(4096,Math.min(offered,32768))&&size%1024===0,`每塊 ${size}`);state.largest=Math.max(state.largest,size);
    assert.ok(ArrayBuffer.isView(params.data),'區塊應直接附上原始位元組');const bytes=Buffer.from(params.data);assert.ok(bytes.length>0&&bytes.length<=4*size);
    state.peakRequests=Math.max(state.peakRequests,++state.requests);
    try{
      const blocks=[];for(let at=0;at<bytes.length;at+=size)blocks.push(block(params.id,params.offset+at,bytes.subarray(at,at+size)));
      const results=await Promise.allSettled(blocks),failed=results.find(result=>result.status==='rejected');
      if(failed)throw failed.reason;return results.at(-1).value;
    }finally{state.requests--;}
  };
  return{...h,call,state};
}
const pattern=size=>new Uint8Array(size).map((_,i)=>(i*7+(i>>12))%256);
test('windowed host receives concurrent blocks and an identical file',async()=>{
  const data=pattern(150*4096+99),h=windowedHost(offset=>offset/4096%3===0?6:1),item=task('large',data),progress=[],realNow=Date.now;
  // 固定時鐘：這裡只檢查並行上限，測試機忙碌造成的延遲不應被當成網路排隊。
  Date.now=()=>0;
  try{await files.upload(item,h.call,n=>progress.push(n),{});}finally{Date.now=realNow;}
  // 用滿被控端的 16 塊，但不超過瀏覽器可同時使用的連線。
  assert.equal(h.state.peak,16);assert.ok(h.state.peakRequests<=5,`requests ${h.state.peakRequests}`);assert.equal(h.state.active,0);
  assert.deepEqual(Buffer.from(h.uploads.get(item.transfer.id).bytes),Buffer.from(data));
  assert.deepEqual(progress,[...progress].sort((a,b)=>a-b));assert.equal(item.transfer.complete,true);
});
test('upload window recovers after the path becomes permanently slower',async()=>{
  // 一開始很快，之後固定變慢；基準若不上調，每塊都會被當成排隊而停在一塊。
  const total=60,h=windowedHost(offset=>offset/4096<6?2:90),item=task('slower',pattern(total*4096));
  let widest=0;
  await files.upload(item,(action,params)=>{
    const reply=h.call(action,params);
    if(action==='writes'&&params.offset/4096>=total/2)widest=Math.max(widest,h.state.active);
    return reply;
  },()=>{},{});
  assert.ok(widest>=4,`後半段最多同時 ${widest} 塊`);
});
test('upload window shrinks once per round trip and stays small while replies keep queueing',async()=>{
  // 每塊依序佔用 45 ms 的頻寬（約 1 Mbps），再加上固定往返時間；時間以模擬時鐘計算。
  const total=300,h=windowedHost(),item=task('slow',pattern(total*4096)),realNow=Date.now;let clock=0,free=0;const ends=[],waits=[];
  Date.now=()=>clock;
  try{
    await files.upload(item,async(action,params)=>{
      if(action!=='writes')return h.call(action,params);
      const sent=clock,blocks=Math.ceil(Buffer.from(params.data,'base64').length/4096);
      const out=await h.call(action,params);
      for(let i=0;i<blocks;i++)free=Math.max(free,sent+60)+45;
      ends.push(free);clock=Math.max(clock,free);waits.push(clock-sent);return out;
    },()=>{},{});
  }finally{Date.now=realNow;}
  assert.ok(Math.max(...waits.slice(20))<=450,`排隊過長 ${Math.max(...waits.slice(20))} ms`);
  assert.ok(clock<=total*45*1.25,`沒有用滿頻寬 ${clock} ms`);
});
test('larger blocks are used only when the host offers them, within the same limits',async()=>{
  const data=pattern(3200*4096+99),realNow=Date.now;
  for(const [offered,largest] of [[11264,11264],[32768,32768],[1<<20,32768],[0,4096],[4096,4096],[-1,4096],[8192,8192]]){
    const h=windowedHost(()=>0,offered),item=task('large',data);
    Date.now=()=>0;
    try{await files.upload(item,h.call,()=>{},{});}finally{Date.now=realNow;}
    assert.equal(h.state.largest,largest,`告知 ${offered}`);assert.ok(h.state.peak<=16);assert.ok(h.state.peakRequests<=5);
    assert.deepEqual(Buffer.from(h.uploads.get(item.transfer.id).bytes),Buffer.from(data));
  }
});
test('blocks stay small while the path is already queueing',async()=>{
  // 約 8 Mbps、往返 40 ms：16 塊已超過線路容量，再放大只會讓影像延遲。
  const total=240,h=windowedHost(()=>0,11264),item=task('busy',pattern(total*4096)),realNow=Date.now;let clock=0,free=0;const waits=[];
  Date.now=()=>clock;
  try{
    await files.upload(item,async(action,params)=>{
      if(action!=='writes')return h.call(action,params);
      const sent=clock,bytes=Buffer.from(params.data,'base64').length,out=await h.call(action,params);
      free=Math.max(free,sent)+bytes/1024;clock=Math.max(clock,free+40);waits.push(clock-sent);return out;
    },()=>{},{});
  }finally{Date.now=realNow;}
  assert.ok(Math.max(...waits)<=130,`排隊過長 ${Math.max(...waits)} ms`);assert.ok(h.state.largest<=6144,`每塊 ${h.state.largest}`);
});
test('host without a window still receives one block at a time without new fields',async()=>{
  const h=host(),item=task('large',pattern(20000));let active=0,peak=0;
  await files.upload(item,async(action,params)=>{peak=Math.max(peak,++active);await new Promise(resolve=>setTimeout(resolve,1));try{return await h.call(action,params);}finally{active--;}},()=>{},{});
  assert.equal(peak,1);assert.equal(h.calls.some(call=>call.action==='writes'),false);
  assert.ok(h.calls.filter(call=>call.action==='write').every(call=>!('wait' in call.params)&&Buffer.from(call.params.data,'base64').length<=4096));
});
test('pausing a windowed upload settles blocks in flight and resumes contiguously',async()=>{
  const data=pattern(30*4096),h=windowedHost(),item=task('large',data),control={};
  await assert.rejects(files.upload(item,h.call,n=>{if(n>=8*4096)control.paused=true;},control),isCode('paused'));
  const sent=h.state.writes.length;assert.equal(h.state.active,0);
  assert.equal(item.transfer.offset,h.uploads.get(item.transfer.id).bytes.length);assert.equal(item.transfer.offset,sent*4096);
  await new Promise(resolve=>setTimeout(resolve,20));assert.equal(h.state.writes.length,sent);
  control.paused=false;await files.upload(item,h.call,()=>{},control);
  assert.deepEqual(Buffer.from(h.uploads.get(item.transfer.id).bytes),Buffer.from(data));
});
test('a failed block rejects only after every other block has settled',async()=>{
  const data=pattern(30*4096),h=windowedHost(),item=task('large',data);h.state.fail=offset=>offset===10*4096;
  await assert.rejects(files.upload(item,h.call,()=>{},{}));
  assert.equal(h.state.active,0);assert.equal(h.uploads.get(item.transfer.id).bytes.length,10*4096);
  // 同一次要求內已寫入的部分由續傳取得；本機位置不得超前。
  assert.ok(item.transfer.offset<=10*4096&&item.transfer.offset>6*4096,`offset ${item.transfer.offset}`);
  h.state.fail=null;h.state.broken=false;await files.upload(item,h.call,()=>{},{});
  assert.deepEqual(Buffer.from(h.uploads.get(item.transfer.id).bytes),Buffer.from(data));
});
test('manual pause keeps token/File and resumes only from confirmed offset',async()=>{
  const h=host(),item=task('large',new Uint8Array(9000)),control={};
  await assert.rejects(files.upload(item,h.call,n=>{if(n>=4096)control.paused=true;},control),isCode('paused'));
  assert.equal(item.transfer.offset,4096);assert.ok(item.file);assert.equal(h.calls.some(call=>call.action==='cancel'),false);
  control.paused=false;const before=h.calls.length;await files.upload(item,h.call,()=>{},control);
  assert.equal(h.calls[before].action,'resume');assert.equal(h.calls[before+1].params.offset,4096);assert.equal(item.transfer.complete,true);
});
test('single writes to an older host are identical with and without the built-in base64 encoder',async()=>{
  const native=Object.getOwnPropertyDescriptor(Uint8Array.prototype,'toBase64'),data=pattern(40*4096+5);
  try{
    for(const encoder of [undefined,function(){return Buffer.from(this).toString('base64');}]){
      let used=0;delete Uint8Array.prototype.toBase64;
      if(encoder)Object.defineProperty(Uint8Array.prototype,'toBase64',{configurable:true,value(){used++;return encoder.call(this);}});
      const h=host(),item=task('encoded',data);await files.upload(item,h.call,()=>{},{});
      assert.deepEqual(Buffer.from(h.uploads.get(item.transfer.id).bytes),Buffer.from(data));assert.equal(used>0,Boolean(encoder));
    }
  }finally{delete Uint8Array.prototype.toBase64;if(native)Object.defineProperty(Uint8Array.prototype,'toBase64',native);}
});
test('upload blocks follow the JSON as raw bytes and other requests stay JSON',()=>{
  const request={session:'檔案',instance:'one',action:'writes',params:{id:'a',offset:7,data:pattern(9000),block:4096}},{type,body}=files.requestBody(request);
  assert.equal(type,'application/octet-stream');
  const size=Buffer.from(body).readUInt32BE(0),info=JSON.parse(Buffer.from(body).subarray(4,4+size));
  assert.deepEqual(info,{session:'檔案',instance:'one',action:'writes',params:{id:'a',offset:7,block:4096}});
  assert.deepEqual(Buffer.from(body).subarray(4+size),Buffer.from(request.params.data));
  for(const params of [{path:'x',data:'AQ=='},{}])assert.deepEqual(files.requestBody({action:'write',params}),{type:'application/json',body:JSON.stringify({action:'write',params})});
});
test('lost write ACK resumes confirmed server bytes, never blindly resending',async()=>{
  const h=host(),item=task('large',new Uint8Array(9000));let lost=true;
  h.setHook(action=>{if(action==='write'&&lost){lost=false;throw Error('lost ACK');}});
  await assert.rejects(files.upload(item,h.call,()=>{},{}));assert.equal(item.transfer.offset,0);
  const start=h.calls.length;await files.upload(item,h.call,()=>{},{});
  assert.equal(h.calls[start].action,'resume');assert.equal(h.calls[start+1].params.offset,4096);
  assert.equal(h.uploads.get(item.transfer.id).bytes.length,9000);
});
test('lost begin ACK retries the same idempotent begin token on manual continuation',async()=>{
  const h=host(),item=task();let lost=true;h.setHook(action=>{if(action==='begin'&&lost){lost=false;throw Error('lost ACK');}});
  await assert.rejects(files.upload(item,h.call,()=>{},{}));assert.match(item.transfer.token,/^[a-f0-9]{64}$/);
  await files.upload(item,h.call,()=>{},{});const begins=h.calls.filter(call=>call.action==='begin');assert.equal(begins.length,2);assert.equal(begins[0].params.token,begins[1].params.token);assert.equal(item.transfer.complete,true);
});
test('begin never received can be retried manually with the same idempotent token',async()=>{
  const h=host(),item=task(),call=(action,params)=>action==='begin'?Promise.reject(Error('offline')):h.call(action,params);
  await assert.rejects(files.upload(item,call,()=>{},{}));assert.ok(item.transfer.id);
  const token=item.transfer.token;await files.upload(item,h.call,()=>{},{});assert.equal(h.calls[0].action,'begin');assert.equal(h.calls[0].params.token,token);assert.equal(item.transfer.complete,true);
});
test('lost commit ACK resolves through complete receipt without rereading/resending',async()=>{
  const h=host(),item=task();let lost=true;h.setHook(action=>{if(action==='commit'&&lost){lost=false;throw Error('lost ACK');}});
  await assert.rejects(files.upload(item,h.call,()=>{},{}));const start=h.calls.length;
  item.file={slice:()=>assert.fail('no reread')};await files.upload(item,h.call,()=>{},{});
  assert.deepEqual(h.calls.slice(start).map(call=>call.action),['resume']);assert.equal(item.transfer.complete,true);
});
test('cancel proves ownership directly, but never deletes a completed file',async()=>{
  const h=host(),item=task('a',new Uint8Array(5000)),control={};
  await assert.rejects(files.upload(item,h.call,n=>{if(n>0)control.paused=true;},control),isCode('paused'));
  const start=h.calls.length;await files.cancelUpload(item,h.call);assert.deepEqual(h.calls.slice(start).map(call=>call.action),['cancel']);
  const completed=task('complete');await files.upload(completed,h.call,()=>{},{});
  completed.transfer.complete=false;const startComplete=h.calls.length;assert.equal((await files.cancelUpload(completed,h.call)).complete,true);
  assert.deepEqual(h.calls.slice(startComplete).map(call=>call.action),['cancel']);
});
test('empty file commits with 100 percent and empty directory is created',async()=>{
  const h=host(),item=task('empty','');await files.upload(item,h.call,()=>{},{});
  assert.equal(files.percent(0,0,item.transfer.complete),100);
  const directory={path:'folder',directory:true,size:0};await files.upload(directory,h.call,()=>{},{});assert.equal(directory.transfer.complete,true);
});
test('directory acknowledgement loss never automatically merges on retry',async()=>{
  const h=host(),item={path:'folder',directory:true,size:0};h.setHook(action=>{if(action==='mkdir')throw Error('lost');});
  await assert.rejects(files.upload(item,h.call,()=>{},{}),isCode('unknownDirectory'));
  await assert.rejects(files.upload(item,h.call,()=>{},{}),isCode('unknownDirectory'));assert.equal(h.calls.length,1);
});
test('bad acknowledgement retains upload for explicit resume or cancel',async()=>{
  const h=host(),item=task(),call=async(action,params)=>{const out=await h.call(action,params);return action==='write'?{nextOffset:99999}:out;};
  await assert.rejects(files.upload(item,call,()=>{},{}),isCode('invalidReply'));assert.ok(item.transfer.id);
  assert.equal(h.calls.some(call=>call.action==='cancel'),false);
});
test('pausing before any request does not create remote state',async()=>{
  await assert.rejects(files.upload(task(),()=>assert.fail('no request'),()=>{},{paused:true}),isCode('paused'));
});
class Element {
  constructor(tag='div'){this.tagName=tag;this.children=[];this.events=new Map();this.dataset={};this.hidden=false;this.textContent='';this.classList={toggle:()=>{},add:()=>{},remove:()=>{}};}
  append(...children){for(const child of children){child.parent=this;this.children.push(child);}}
  replaceChildren(...children){this.children=[];this.append(...children);}
  remove(){if(this.parent)this.parent.children=this.parent.children.filter(item=>item!==this);}
  setAttribute(name,value){this[name]=value;}
  addEventListener(name,callback){this.events.set(name,callback);}
  querySelector(tag){for(const child of this.children){if(child.tagName===tag)return child;const found=child.querySelector(tag);if(found)return found;}return null;}
  showModal(){this.open=true;}close(){this.open=false;this.events.get('close')?.();}focus(){}click(){this.events.get('click')?.();}
}
function browser(respond,language='en',bindings={},extra=''){
  const elements=new Map(),calls=[],events=new Map(),timers=new Map(),closeTimers=new Map();let replaced='',connection=true;
  const get=id=>{if(!elements.has(id))elements.set(id,new Element());return elements.get(id);};
  const document={documentElement:{},getElementById:get,querySelectorAll:()=>[],createElement:tag=>new Element(tag),addEventListener:()=>{}};
  const window={yourdeskListDirectories:async()=>({path:'/local',parent:'/',entries:[],nextOffset:-1}),...bindings,addEventListener:(name,callback)=>events.set(name,callback)};
  const schedule=(callback,delay)=>{if(delay!==3000&&delay!==8000)return setTimeout(callback,delay);const id=Symbol('timer');(delay===3000?timers:closeTimers).set(id,callback);return id;};
  const clear=id=>{if(typeof id==='symbol'){timers.delete(id);closeTimers.delete(id);}else clearTimeout(id);};
  const context={document,window,location:{hash:'#token=secret-token&session=demo&instance=one&language='+language+'&name=Example'+extra,pathname:'/files.html'},history:{replaceState:(_,__,value)=>{replaced=value;}},navigator:{language:'en'},URLSearchParams,AbortController,TextEncoder,setTimeout:schedule,clearTimeout:clear,Uint8Array,btoa,crypto:webcrypto,fetch:async(url,options)=>{
    const body=JSON.parse(options.body);if(body.action==='location')return{ok:false,status:400,json:async()=>({error:'old host'})};
    calls.push({url,options});
    if(body.action==='status'){const connected=typeof connection==='function'?await connection():connection;return{ok:true,status:200,json:async()=>typeof connected==='object'?connected:({connected})};}
    return respond(body);
  }};
  vm.runInNewContext(source,context);
  return{get,calls,events,document,window,replaced,setConnection:value=>{connection=value;},pendingPolls:()=>timers.size,expireClose:()=>{for(const callback of [...closeTimers.values()])callback();},poll:async()=>{const next=timers.entries().next().value;if(!next)return false;timers.delete(next[0]);await next[1]();return true;}};
}
const flush=()=>new Promise(resolve=>setImmediate(resolve));
async function chooseDownload(env){await env.get('files-prepare').events.get('click')();await flush();return {done:env.get('destination-select').events.get('click')()};}
const response=value=>({ok:true,status:200,json:async()=>value});
const fileEntry=(name='a',directory=false)=>({name,path:name,directory,size:directory?0:3,modified:'2026-01-01T00:00:00Z'});
function uiHost(entries=[fileEntry()]){
  const h=host(),env=browser(async request=>response(request.action==='list'?{path:request.params.path,entries:request.params.path?[]:entries,nextOffset:-1}:await h.call(request.action,request.params)));
  return{...env,h};
}
function input(env,...files){env.get('files-input').events.get('change')({target:{files,value:''}});}
function action(env,index,name){return env.get('files-queue').children[index].children[3].children.find(button=>button.dataset.transferAction===name).events.get('click')();}
const rowText=(env,index=0)=>env.get('files-queue').children[index].children[2].children[0].textContent;
test('browser strips fragment token and renders only relative plain-text names',async()=>{
  const entry=fileEntry('Unicode & 文字.txt'),env=uiHost([entry]);await flush();
  assert.equal(env.replaced,'/files.html');assert.equal(env.calls[0].options.headers['X-YourDesk-Token'],'secret-token');
  assert.equal(env.get('files-list').children[1].querySelector('bdi').textContent,entry.name);
  assert.equal(env.get('files-status').textContent,'Connected');
});
test('a full disk is explained instead of suggesting a reconnect',async()=>{
  const h=host(),env=browser(async request=>{
    if(request.action==='begin')return{ok:false,status:400,json:async()=>({error:'no_space：目的磁碟空間不足',code:'files_no_space'})};
    return response(request.action==='list'?{path:request.params.path,entries:[fileEntry()],nextOffset:-1}:await h.call(request.action,request.params));
  });
  await flush();input(env,file('large','abc'));
  const failed=()=>env.get('files-queue').children.length>0&&/space/i.test(rowText(env));
  for(let i=0;i<100&&!failed();i++)await new Promise(resolve=>setTimeout(resolve,5));
  assert.match(rowText(env),/Not enough space on the destination disk/);
  env.window.yourdeskPrepareFile=async()=>{throw Object.assign(Error('目的磁碟空間不足'),{code:'noSpace'});};env.window.yourdeskCancelFile=async()=>{};
  env.get('files-list').children[1].querySelector('button').events.get('click')({});await flush();
  const {done}=await chooseDownload(env);await done;
  assert.match(env.get('download-status').textContent,/Not enough space on the destination disk/);
});
test('an upload interrupted by a full disk can be started again once there is space',async()=>{
  const h=host();let full=true;
  const env=browser(async request=>{
    if(request.action==='list')return response({path:request.params.path,entries:[],nextOffset:-1});
    if(request.action==='write'&&full&&request.params.offset>0){
      h.uploads.delete(request.params.id); // 被控端寫入失敗時會刪除這份上傳。
      return{ok:false,status:400,json:async()=>({error:'no_space：目的磁碟空間不足',code:'files_no_space'})};
    }
    try{return response(await h.call(request.action,request.params));}catch{return{ok:false,status:400,json:async()=>({error:'x'})};}
  });
  await flush();input(env,file('large','x'.repeat(10000)));
  const settle=async wanted=>{for(let i=0;i<200&&!wanted.test(rowText(env));i++)await new Promise(resolve=>setTimeout(resolve,5));assert.match(rowText(env),wanted);};
  for(let i=0;i<100&&!env.get('files-queue').children.length;i++)await new Promise(resolve=>setTimeout(resolve,5));
  await settle(/Not enough space/);
  action(env,0,'resume');await flush();await settle(/Not enough space/); // 仍然沒有空間：說明不變。
  full=false;action(env,0,'resume');await settle(/Done/);
  assert.equal([...h.uploads.values()].filter(item=>item.complete&&item.bytes.length===10000).length,1);
});
test('every language has the same messages',()=>{
  const locales=vm.runInNewContext(fs.readFileSync(path.join(__dirname,'../internal/clientui/web/files-locales.js'),'utf8')+';YourDeskFileLocales');
  const [first,...rest]=Object.values(locales).map(messages=>Object.keys(messages).sort());
  assert.ok(first.length>50&&rest.length===3);for(const keys of rest)assert.deepEqual(keys,first);
});
test('files picked while the list refreshes are queued instead of being dropped',async()=>{
  const h=host();let release=null,hold=false;
  const env=browser(async request=>{
    if(request.action!=='list')return response(await h.call(request.action,request.params));
    if(hold)await new Promise(resolve=>{release=resolve;});
    return response({path:request.params.path,entries:[],nextOffset:-1});
  });
  await flush();
  hold=true;env.get('files-refresh').events.get('click')();await flush();assert.ok(release,'清單應在載入中');
  input(env,file('first','abc'));input(env,file('second','abc')); // 前一批剛傳完，清單正在自動重新整理。
  await flush();assert.equal(env.get('files-queue').children.length,0);
  hold=false;release();
  for(let i=0;i<100&&h.calls.filter(call=>call.action==='commit').length<2;i++)await new Promise(resolve=>setTimeout(resolve,10));
  assert.deepEqual([...h.uploads.values()].map(item=>[item.path,item.complete]),[['first',true],['second',true]]);
});
test('disabled hints remove explanatory bubbles and keep only truncated names',async()=>{
  const respond=async request=>response({path:request.params.path,entries:[fileEntry('Docs',true),fileEntry('long.txt')],nextOffset:-1});
  const buttons=env=>env.get('files-list').children.map(row=>row.querySelector('button'));
  const shown=browser(respond);await flush();
  assert.deepEqual(buttons(shown).map(button=>Boolean(button.title)),[true,true,true]);
  const quiet=browser(respond,'en',{},'&hints=0');await flush();
  const [up,folder,long]=buttons(quiet);
  assert.deepEqual([up,folder,long].map(button=>button.title||''),['','','']);
  // 說明移除後，輔助閱讀仍要知道「..」的用途。
  assert.match(up['aria-label'],/\.\. · ./);assert.equal(up.events.get('pointerenter'),undefined);
  Object.assign(folder.querySelector('bdi'),{scrollWidth:50,clientWidth:50});Object.assign(long.querySelector('bdi'),{scrollWidth:90,clientWidth:50});
  folder.events.get('pointerenter')();long.events.get('pointerenter')();
  assert.equal(folder.title,'');assert.equal(long.title,'long.txt');
});
test('listing merges pages with folders first, hides dot names, and uses distinct icons',async()=>{
  const pages=[{entries:[fileEntry('Zulu.txt'),fileEntry('.hidden'),fileEntry('zeta',true)],nextOffset:3},{entries:[fileEntry('Bravo.txt'),fileEntry('alpha.txt'),fileEntry('.private',true),fileEntry('Alpha',true)],nextOffset:-1}];
  const env=browser(async request=>response({path:'',...pages[request.params.offset===0?0:1]}));await flush();
  env.get('files-more').click();await flush();
  const rows=env.get('files-list').children.slice(1);
  assert.deepEqual(rows.map(row=>row.querySelector('bdi').textContent),['Alpha','zeta','alpha.txt','Bravo.txt','Zulu.txt']);
  assert.deepEqual(rows.map(row=>row.querySelector('span').className),['entry-icon entry-icon-folder','entry-icon entry-icon-folder','entry-icon entry-icon-file','entry-icon entry-icon-file','entry-icon entry-icon-file']);
  assert.equal(env.get('files-more').hidden,true);
  assert.equal(env.get('files-list').children[0].querySelector('button').textContent,'..');
});
test('ordinary spaced and bracketed names survive pagination and open correctly',async()=>{
  const names=['projects','My Code','[projects]','[My Code]'];
  const entries=[...Array.from({length:32},(_,i)=>fileEntry(`Folder ${String(i).padStart(2,'0')}`,true)),...names.map(name=>fileEntry(name,true)),...names.map(name=>fileEntry(name+'.txt'))];
  const env=browser(async request=>{
    const {path,offset}=request.params;
    return response({path,entries:path?[]:entries.slice(offset,offset+16),nextOffset:!path&&offset+16<entries.length?offset+16:-1});
  });
  await flush();
  while(!env.get('files-more').hidden){env.get('files-more').click();await flush();}
  const rows=env.get('files-list').children.slice(1);
  assert.equal(rows.length,entries.length);
  for(const name of names){
    assert(rows.some(row=>row.querySelector('bdi').textContent===name+'.txt'));
    const row=rows.find(row=>row.querySelector('bdi').textContent===name);assert(row);
    row.querySelector('button').events.get('dblclick')();await flush();
    assert.equal(JSON.parse(env.calls.at(-1).options.body).params.path,name);
  }
});
test('remote selection supports checkboxes, modifier ranges and select all',async()=>{
  const env=uiHost(['a','b','c','d'].map(name=>fileEntry(name)));await flush();
  const rows=env.get('files-list').children.slice(1),click=(i,options={})=>rows[i].querySelector('button').events.get('click')(options);
  click(0);click(2,{ctrlKey:true});assert.deepEqual(rows.map(row=>row.querySelector('input').checked),[true,false,true,false]);
  click(3,{shiftKey:true});assert.deepEqual(rows.map(row=>row.querySelector('input').checked),[false,false,true,true]);
  rows[0].querySelector('input').events.get('click')({});assert.equal(rows[0].querySelector('input').checked,true);
  env.get('files-select-all').events.get('change')({target:{checked:true}});assert(rows.every(row=>row.querySelector('input').checked));
  env.get('files-select-all').events.get('change')({target:{checked:false}});assert(rows.every(row=>!row.querySelector('input').checked));
  assert.equal(env.get('files-prepare').disabled,true);
});
test('multiple remote downloads share one chosen destination and stop the batch on failure',async()=>{
  const env=uiHost(['a','b','c'].map(name=>fileEntry(name)));await flush();
  env.get('files-select-all').events.get('change')({target:{checked:true}});
  const requests=[];env.window.yourdeskPrepareFile=async(path,directory)=>{requests.push({path,directory});if(path==='b')throw Error('disk full');return{name:path,size:3};};env.window.yourdeskCancelFile=async()=>{};
  const {done}=await chooseDownload(env);await done;
  assert.deepEqual(requests,[{path:'a',directory:'/local'},{path:'b',directory:'/local'}]);
  assert.match(env.get('download-status').textContent,/1 of 3/);assert.equal(env.get('files-prepare').disabled,false);
});
test('cancelling a multiple download never starts the next selected file',async()=>{
  const env=uiHost(['a','b'].map(name=>fileEntry(name)));await flush();env.get('files-select-all').events.get('change')({target:{checked:true}});
  let reject;const requests=[];env.window.yourdeskPrepareFile=path=>{requests.push(path);return new Promise((_,fail)=>{reject=fail;});};env.window.yourdeskCancelFile=async()=>reject(Error('cancelled'));
  const {done}=await chooseDownload(env);await env.get('download-cancel').events.get('click')();await done;
  assert.deepEqual(requests,['a']);assert.match(env.get('download-status').textContent,/Cancelled/);
});
test('pause at a download boundary keeps the next file waiting for explicit resume',async()=>{
  const env=uiHost(['a','b'].map(name=>fileEntry(name)));await flush();env.get('files-select-all').events.get('change')({target:{checked:true}});
  let finish;const requests=[];env.window.yourdeskPrepareFile=path=>{requests.push(path);return path==='a'?new Promise(resolve=>{finish=resolve;}):Promise.resolve({name:path,size:3});};env.window.yourdeskCancelFile=async()=>{};
  env.window.yourdeskPauseFile=async()=>({paused:true,received:0,total:3});env.window.yourdeskResumeFile=async()=>assert.fail('上一檔已完成，不能續傳不存在的原生工作');
  const {done}=await chooseDownload(env);await env.get('download-pause').events.get('click')();finish({name:'a',size:3});await flush();
  assert.deepEqual(requests,['a']);await env.get('download-resume').events.get('click')();await done;assert.deepEqual(requests,['a','b']);
  assert.match(env.get('download-status').textContent,/2 of 2/);
});
test('multiple local files upload independently and remote batch delete stops on uncertainty',async()=>{
  const env=uiHost(['a','b','c'].map(name=>fileEntry(name)));await flush();
  input(env,file('upload1','one'),file('upload2','two'));await flush();await flush();
  assert.equal(env.h.calls.filter(call=>call.action==='commit').length,2);
  const calls=[],failed=browser(async request=>{if(request.action==='list')return response({path:'',entries:['a','b','c'].map(name=>fileEntry(name)),nextOffset:-1});calls.push(request.params.path);if(request.params.path==='b')throw Error('unknown');return response({ok:true,removedCount:1});});await flush();
  failed.get('files-select-all').events.get('change')({target:{checked:true}});failed.get('files-delete').click();
  await failed.get('delete-form').events.get('submit')({preventDefault(){}});
  assert.deepEqual(calls,['a','b']);assert.equal(failed.get('delete-confirm').disabled,true);
});
test('folder single-click selects, explicit Open browses, and create validates a single name',async()=>{
  const env=uiHost([fileEntry('folder',true)]);await flush();const button=env.get('files-list').children[1].querySelector('button');button.click();
  assert.equal(env.calls.length,1);assert.equal(env.get('files-open').disabled,false);env.get('files-open').click();await flush();
  assert.equal(JSON.parse(env.calls.at(-1).options.body).params.path,'folder');
  env.get('files-new-folder').click();env.get('folder-name').value='../escape';await env.get('folder-form').events.get('submit')({preventDefault(){}});
  assert.match(env.get('folder-error').textContent,/Unsupported/);assert.equal(env.h.calls.some(call=>call.action==='mkdir'),false);
  env.get('folder-name').value='new';await env.get('folder-form').events.get('submit')({preventDefault(){}});
  assert.ok(env.h.calls.some(call=>call.action==='mkdir'&&call.params.path==='folder/new'));
});
test('folder delete requires typed name and recursive confirmation, preserving metadata',async()=>{
  const requests=[],entry=fileEntry('folder',true),env=browser(async request=>{
    requests.push(request);return response(request.action==='list'?{path:'',entries:[entry],nextOffset:-1}:{ok:true,removedCount:2});
  });await flush();env.get('files-list').children[1].querySelector('button').click();env.get('files-delete').click();
  env.get('delete-name').value='wrong';env.get('delete-recursive-check').checked=true;await env.get('delete-form').events.get('submit')({preventDefault(){}});
  assert.equal(requests.some(request=>request.action==='remove'),false);
  env.get('delete-name').value='folder';await env.get('delete-form').events.get('submit')({preventDefault(){}});
  assert.deepEqual(requests.find(request=>request.action==='remove').params,{path:'folder',directory:true,modified:entry.modified,size:0,confirm:'folder',recursive:true});
});
test('partial delete reports removed count; unknown outcome never promises rollback',async()=>{
  for(const partial of [true,false]){
    const env=browser(async request=>request.action==='list'?response({path:'',entries:[fileEntry()],nextOffset:-1}):response(partial?{ok:false,partial:true,removedCount:2,error:'private details'}:{error:'private details'}));
    await flush();env.get('files-list').children[1].querySelector('button').click();env.get('files-delete').click();
    await env.get('delete-form').events.get('submit')({preventDefault(){}});
    assert.match(env.get('delete-error').textContent,partial?/2 items were deleted/:/outcome is unknown/);assert.doesNotMatch(env.get('delete-error').textContent,/private/);assert.equal(env.get('delete-confirm').disabled,true);
  }
});
test('shared uploads are limited by measured upload speed and adapt to a new path',()=>{
  const run=(shared,trip,rate,size,rounds)=>{ // rate 為每毫秒位元組數；同時傳送的檔案共用線路。
    let count=1;
    for(let i=0;i<rounds;i++){
      count=1;while(count<4&&shared.fits(count,(count+1)*size))count++;
      for(let n=1;n<=count;n++){shared.begun(trip+(n-1)*size/rate,count===1);shared.written(trip+n*size/rate,size);}
    }
    return count;
  };
  const fast=files.sharedUploads(4);assert.equal(run(fast,60,1250,16000,10),4);
  const slow=files.sharedUploads(4);assert.equal(run(slow,60,250,16000,30),1);assert.equal(run(files.sharedUploads(4),60,250,3000,30),4);
  assert.equal(files.sharedUploads(4).fits(1,files.SMALL+1),false);assert.equal(files.sharedUploads(4).fits(1,0),true);
  // 換到往返時間較長但同樣快的網路後，仍可恢復同時傳送。
  assert.equal(run(fast,300,1250,16000,40),4);
});
// 記錄同時進行的上傳；每個要求都延後回覆，讓其他檔案有機會開始。
function overlapHost(fail=()=>false){
  const env=uiHost(),running=new Set(),state={peak:0,together:[]};
  env.h.setHook(async(name,params)=>{
    const id=params.token?.slice(0,32)||params.id;
    if(name==='begin'){
      running.add(id);state.peak=Math.max(state.peak,running.size);state.together.push([...running].map(each=>env.h.uploads.get(each).path));
      const failed=fail(running.size,params);await new Promise(resolve=>setTimeout(resolve,2));
      if(failed){running.delete(id);env.h.uploads.delete(id);throw Error('quota');}
    }else await new Promise(resolve=>setTimeout(resolve,2));
    if(name==='commit'||name==='cancel')running.delete(id);
  });
  return{...env,overlap:state};
}
const settled=async(env,count,ready)=>{for(let i=0;i<500;i++){if(env.get('files-queue').children.length===count&&Array.from({length:count},(_,n)=>rowText(env,n)).every(ready))return;await new Promise(resolve=>setTimeout(resolve,4));}assert.fail(Array.from({length:count},(_,n)=>rowText(env,n)).join('\n'));};
test('small files upload together within four slots while larger files stay alone',async()=>{
  const env=overlapHost();await flush();
  const list=[...Array.from({length:12},(_,i)=>file('small'+i,'x'.repeat(i*40))),file('large',new Uint8Array(files.SMALL+1)),...Array.from({length:6},(_,i)=>file('later'+i,'y'))];
  input(env,...list);await settled(env,list.length,text=>/Done.*100%/.test(text));
  assert.equal(env.overlap.peak,4);
  for(const together of env.overlap.together)if(together.includes('large'))assert.deepEqual(together,['large']);
  const commits=env.h.calls.filter(call=>call.action==='commit').map(call=>env.h.uploads.get(call.params.id).path);
  assert.equal(new Set(commits).size,list.length);assert.equal(commits.length,list.length);
});
test('a shared upload slot shortage retries alone once, but a real failure is still reported',async()=>{
  const env=overlapHost((count,params)=>count>1||params.path==='bad');await flush();
  const names=['a','b','bad','c','d'];input(env,...names.map(name=>file(name)));
  await settled(env,names.length,text=>/Done|failed/i.test(text));
  names.forEach((name,index)=>assert.match(rowText(env,index),name==='bad'?/failed/i:/Done/));
  const begins=env.h.calls.filter(call=>call.action==='begin'&&call.params.path==='bad').length;assert.ok(begins<=2,`begin ${begins}`);
  assert.equal(new Set(env.h.calls.filter(call=>call.action==='begin'&&call.params.path==='b').map(call=>call.params.token)).size,1);
});
test('cancelling one of several running small uploads leaves the others untouched',async()=>{
  const env=uiHost();await flush();const waiting=new Map();
  env.h.setHook((name,params)=>name==='write'?new Promise(resolve=>waiting.set(env.h.uploads.get(params.id).path,resolve)):undefined);
  input(env,file('a'),file('b'),file('c'));for(let i=0;i<20&&waiting.size<2;i++)await flush();
  assert.deepEqual([...waiting.keys()],['a','b']);
  action(env,0,'cancel');env.h.setHook(null);for(const release of waiting.values())release();
  await settled(env,3,text=>/Done|Cancelled/.test(text));
  assert.match(rowText(env,0),/Cancelled/);assert.match(rowText(env,1),/Done/);assert.match(rowText(env,2),/Done/);
  assert.equal(env.h.calls.filter(call=>call.action==='cancel').length,1);assert.equal(env.h.uploads.size,2);
});
test('disconnecting interrupts every small upload in progress and resumes them on request',async()=>{
  const env=uiHost();await flush();const waiting=[];
  env.h.setHook(name=>name==='write'?new Promise(resolve=>waiting.push(resolve)):undefined);
  input(env,file('a'),file('b'),file('c'));for(let i=0;i<20&&waiting.length<2;i++)await flush();
  env.setConnection(false);await env.poll();env.h.setHook(null);for(const release of waiting)release();await flush();await flush();
  for(let i=0;i<3;i++)assert.match(rowText(env,i),/Interrupted/);
  env.setConnection(true);env.events.get('yourdesk-files-session')({detail:{instance:'two'}});await flush();
  for(let i=0;i<3;i++)action(env,i,'resume');
  await settled(env,3,text=>/Done.*100%/.test(text));
  for(const upload of env.h.uploads.values())assert.equal(Buffer.from(upload.bytes).toString(),'abc');
});
test('resuming after a reconnect is not lost while another small upload is still settling',async()=>{
  const env=uiHost();await flush();const waiting=new Map();
  env.h.setHook((name,params)=>name==='write'?new Promise(resolve=>waiting.set(env.h.uploads.get(params.id).path,resolve)):undefined);
  input(env,file('a'),file('b'));for(let i=0;i<20&&waiting.size<2;i++)await flush();
  assert.deepEqual([...waiting.keys()],['a','b']);
  env.setConnection(false);await env.poll();env.h.setHook(null);waiting.get('a')();await flush();await flush();
  assert.match(rowText(env,0),/Interrupted/);
  env.setConnection(true);env.events.get('yourdesk-files-session')({detail:{instance:'two'}});await flush();
  action(env,0,'resume');await flush();waiting.get('b')();
  await settled(env,2,(text)=>/Done.*100%|Interrupted/.test(text));
  assert.match(rowText(env,0),/Done.*100%/);assert.match(rowText(env,1),/Interrupted/);
});
test('resuming several uploads at once starts every one of them',async()=>{
  const env=uiHost();await flush();const list=['a','b','c','d','e','f'].map(name=>file(name,'x'.repeat(files.SMALL+1)));
  const until=async ready=>{for(let i=0;i<500&&!ready();i++)await new Promise(resolve=>setTimeout(resolve,1));assert.ok(ready());};
  const hold=async start=>{let release;env.h.setHook(name=>name==='write'?new Promise(resolve=>{release=resolve;}):undefined);start();await until(()=>release);return()=>{env.h.setHook(null);release();};};
  const first=await hold(()=>input(env,file('first'),...list));
  for(let n=1;n<=list.length;n++)action(env,n,'pause');first();
  await settled(env,7,text=>/Done|Paused/.test(text));
  // 四個未完成的上傳占滿名額；先續傳還不能開始的項目，再續傳其餘項目。
  for(let n=1;n<=4;n++){
    const release=await hold(()=>action(env,n,'resume'));
    action(env,n,'pause');release();await until(()=>/Paused/.test(rowText(env,n)));
  }
  for(let n=list.length;n>0;n--)action(env,n,'resume');
  await settled(env,7,text=>/Done.*100%/.test(text));
});
test('sequential downloads name the next small files so they can be read early',async()=>{
  const sizes={a:3,b:files.SMALL,c:files.SMALL+1,d:0,e:9,f:9};
  const env=uiHost(Object.entries(sizes).map(([name,size])=>({...fileEntry(name),size})));await flush();
  env.get('files-select-all').events.get('change')({target:{checked:true}});
  const requests=[];env.window.yourdeskPrepareFile=async(path,_,following)=>{requests.push([path,...following]);return{name:path,size:sizes[path]};};env.window.yourdeskCancelFile=async()=>{};
  const {done}=await chooseDownload(env);await done;
  assert.deepEqual(requests,[['a','b','d','e'],['b','d','e','f'],['c','d','e','f'],['d','e','f'],['e','f'],['f']]);
});
test('UI pause retains job and gives explicit resume button, with percentage',async()=>{
  const env=uiHost();await flush();let release;env.h.setHook(actionName=>{if(actionName==='write')return new Promise(resolve=>{release=resolve;});});
  input(env,file('large',new Uint8Array(9000)));await flush();action(env,0,'pause');release();await flush();await flush();
  assert.match(rowText(env),/Paused.*45%/);assert.equal(env.h.calls.some(call=>call.action==='cancel'),false);
  env.h.setHook(null);action(env,0,'resume');await flush();await flush();assert.match(rowText(env),/Done.*100%/);
  assert.equal(env.h.calls.filter(call=>call.action==='resume').length,1);
});
test('upload progress preserves controls without rescanning a 1000-entry remote list',async()=>{
  const env=uiHost(Array.from({length:1000},(_,i)=>fileEntry('remote-'+i)));await flush();
  const writes=[];env.h.setHook(actionName=>actionName==='write'?new Promise(resolve=>writes.push(resolve)):undefined);
  input(env,file('large',new Uint8Array(9000)));await flush();assert.equal(writes.length,1);
  const rows=env.get('files-list').children;
  const elements=['files-close','files-up','files-pick','files-refresh','files-more','files-new-folder','files-open','files-delete','files-prepare','files-select-all','files-input'].map(env.get);
  for(const row of rows){elements.push(row.querySelector('button'));const check=row.querySelector('input');if(check)elements.push(check);}
  elements.push(...env.get('files-queue').children[0].children[3].children);
  const snapshot=()=>elements.map(element=>[element.hidden,element.disabled,element.checked,element.indeterminate]);
  const before=snapshot();let queries=0;
  for(const row of rows){const query=row.querySelector.bind(row);row.querySelector=tag=>{queries++;return query(tag);};}
  writes.shift()();await flush();assert.equal(writes.length,1);
  assert.equal(queries,0);assert.deepEqual(snapshot(),before);
  assert.equal(env.get('queue-progress').value,4096);assert.equal(env.get('files-queue').children[0].children[1].value,4096);assert.match(rowText(env),/45%/);
  action(env,0,'pause');assert.ok(queries>=2002);writes.shift()();await flush();await flush();assert.match(rowText(env),/Paused/);
  env.h.setHook(null);action(env,0,'resume');await flush();await flush();
  assert.match(rowText(env),/Done/);const actions=env.get('files-queue').children[0].children[3].children;
  assert.ok(actions.every(button=>button.hidden));assert.equal(env.get('queue-progress').value,9000);
});
test('disconnect preserves upload and new session does not auto-resume',async()=>{
  const env=uiHost();await flush();let release;env.h.setHook(actionName=>{if(actionName==='write')return new Promise(resolve=>{release=resolve;});});
  input(env,file('large',new Uint8Array(9000)));await flush();env.setConnection(false);await env.poll();release();await flush();await flush();
  assert.match(rowText(env),/Interrupted/);assert.equal(env.h.calls.some(call=>call.action==='cancel'),false);assert.equal(env.pendingPolls(),0);
  env.events.get('yourdesk-files-session')({detail:{instance:'two'}});await flush();assert.equal(env.get('files-pick').disabled,false);
  assert.equal(env.h.calls.filter(call=>call.action==='resume').length,0);
  env.h.setHook(null);action(env,0,'resume');await flush();await flush();assert.match(rowText(env),/Done.*100%/);
  const resumed=env.calls.find(call=>JSON.parse(call.options.body).action==='resume');assert.equal(JSON.parse(resumed.options.body).instance,'two');
});
test('scanning across disconnect or rebind preserves selected Files for manual continuation',async()=>{
  for(const disconnected of [true,false]){
    const env=uiHost();await flush();let release;
    const value=file('slow-scan','original contents'),slice=value.slice.bind(value);
    value.slice=(start,end)=>start===0&&end===1?{arrayBuffer:()=>new Promise(resolve=>{release=resolve;})}:slice(start,end);
    input(env,value);await flush();assert.equal(typeof release,'function');
    if(disconnected){env.setConnection(false);await env.poll();}
    else env.events.get('yourdesk-files-session')({detail:{instance:'two'}});
    release(new ArrayBuffer(1));await flush();await flush();
    assert.equal(env.h.calls.length,0);assert.match(rowText(env),/Interrupted/);
    if(disconnected)env.events.get('yourdesk-files-session')({detail:{instance:'two'}});
    await flush();assert.equal(env.h.calls.length,0);
    action(env,0,'resume');await flush();await flush();
    assert.deepEqual(env.h.calls.map(request=>request.action),['begin','write','commit']);
    assert.equal(Buffer.from([...env.h.uploads.values()][0].bytes).toString(),'original contents');
    assert.match(rowText(env),/Done/);
    const begun=env.calls.find(call=>JSON.parse(call.options.body).action==='begin');assert.equal(JSON.parse(begun.options.body).instance,'two');
  }
});
test('a paused queued descendant prevents deleting its ancestor',async()=>{
  const env=uiHost([fileEntry('folder',true)]);await flush();let release;env.h.setHook(actionName=>{if(actionName==='write')return new Promise(resolve=>{release=resolve;});});
  env.get('files-list').children[1].querySelector('button').click();env.get('files-open').click();await flush();
  input(env,file('a'));await flush();action(env,0,'pause');release();await flush();await flush();env.get('files-up').click();await flush();
  env.get('files-list').children[1].querySelector('button').click();assert.equal(env.get('files-delete').disabled,true);
});
test('directory creation failure blocks children without starting them',async()=>{
  const env=uiHost();await flush();env.h.setHook(actionName=>{if(actionName==='mkdir')throw Error('exists');});
  const root=entryDir('existing',[[entryFile(file('a'))]]);
  env.get('drop-target').events.get('drop')({preventDefault(){},stopPropagation(){},dataTransfer:{items:[drop(root)],files:[]}});await flush();await flush();
  assert.deepEqual(env.h.calls.map(call=>call.action),['mkdir']);assert.match(rowText(env,1),/parent folder was not created/);
});
test('native download pause/resume and disconnect preserve pending promise',async()=>{
  const env=uiHost();await flush();env.get('files-list').children[1].querySelector('button').click();
  let finish,cancelled=0,paused=0,resumed=0;
  env.window.yourdeskPrepareFile=()=>new Promise(resolve=>{finish=resolve;});
  env.window.yourdeskPauseFile=async()=>{paused++;return{paused:true,received:1,total:3};};
  env.window.yourdeskResumeFile=async()=>{resumed++;return{resumed:true};};
  env.window.yourdeskCancelFile=async()=>{cancelled++;};
  const {done:prepare}=await chooseDownload(env);await env.get('download-pause').events.get('click')();
  assert.match(env.get('download-status').textContent,/Paused.*33%/);await env.get('download-resume').events.get('click')();assert.equal(resumed,1);
  env.setConnection(false);await env.poll();await flush();assert.equal(cancelled,0);assert.equal(paused,2);
  env.events.get('yourdesk-files-session')({detail:{instance:'two'}});assert.equal(resumed,1);
  await env.get('download-resume').events.get('click')();finish({name:'a',size:3});await prepare;
  assert.match(env.get('download-status').textContent,/Downloaded.*100%/);assert.equal(cancelled,0);
});
test('a stalled network shows a notice and restores the previous message',async()=>{
  const env=uiHost();await flush();const before=env.get('files-status').textContent;
  env.setConnection({connected:true,stalled:true});await env.poll();
  assert.match(env.get('files-status').textContent,/continue when it returns/);assert.equal(env.get('files-pick').disabled,false);
  env.setConnection({connected:true,stalled:false});await env.poll();assert.equal(env.get('files-status').textContent,before);
  env.setConnection({connected:true,stalled:true});await env.poll();env.setConnection(false);await env.poll();
  assert.match(env.get('files-status').textContent,/Disconnected/);
});
test('completed download survives disconnect and status polling is single-flight',async()=>{
  const env=uiHost();await flush();env.get('files-list').children[1].querySelector('button').click();let cancelled=0;
  env.window.yourdeskPrepareFile=async()=>({name:'a',size:3});env.window.yourdeskCancelFile=async()=>{cancelled++;};
  const {done}=await chooseDownload(env);await done;let release;env.setConnection(()=>new Promise(resolve=>{release=resolve;}));
  const check=env.poll();assert.equal(await env.poll(),false);release(false);await check;
  assert.equal(cancelled,0);assert.match(env.get('download-status').textContent,/Downloaded/);assert.equal(env.pendingPolls(),0);
});
test('portable path validation mirrors byte limits and reserved names',()=>{
  for(const value of ['x*','a?','a<','a>','a"','a|','end.','end ','CON','con.txt','COM0','LPT9.doc','.YOURDESK-transfer-x','中'.repeat(86)])assert.throws(()=>files.component(value),isCode('invalidName'));
  assert.equal(files.component('中'.repeat(85)).length,85);
  assert.throws(()=>files.relative(Array.from({length:5},()=> '中'.repeat(80)).join('/')),isCode('invalidName'));
});
test('acknowledged expired upload never silently starts a replacement',async()=>{
  const h=host(),item=task('a',new Uint8Array(5000)),control={};
  await assert.rejects(files.upload(item,h.call,n=>{if(n>0)control.paused=true;},control),isCode('paused'));
  h.uploads.clear();control.paused=false;const start=h.calls.length;await assert.rejects(files.upload(item,h.call,()=>{},control));
  assert.deepEqual(h.calls.slice(start).map(call=>call.action),['resume']);
});
test('rebind during in-flight cancellation schedules one cleanup pass on new instance',async()=>{
  const env=uiHost();await flush();let release;
  env.h.setHook(actionName=>{if(actionName==='write')return new Promise(resolve=>{release=resolve;});});
  input(env,file('a',new Uint8Array(5000)));await flush();action(env,0,'pause');release();await flush();await flush();
  let failOld;env.h.setHook(actionName=>{if(actionName==='cancel')return new Promise((_,reject)=>{failOld=reject;});});
  action(env,0,'cancel');await flush();assert.equal(typeof failOld,'function');
  env.events.get('yourdesk-files-session')({detail:{instance:'two'}});env.h.setHook(null);failOld(Error('old connection'));await flush();await flush();await flush();
  assert.match(rowText(env),/Cancelled/);
  const cancel=env.calls.filter(call=>JSON.parse(call.options.body).action==='cancel');assert.equal(cancel.length,2);assert.equal(JSON.parse(cancel[1].options.body).instance,'two');
});
test('native cancel keeps Prepare disabled until original promise settles',async()=>{
  const env=uiHost();await flush();env.get('files-list').children[1].querySelector('button').click();let rejectPrepare;
  env.window.yourdeskPrepareFile=()=>new Promise((_,reject)=>{rejectPrepare=reject;});env.window.yourdeskCancelFile=async()=>({cancelled:true});
  const {done:prepare}=await chooseDownload(env);await env.get('download-cancel').events.get('click')();
  assert.equal(env.get('files-prepare').disabled,true);assert.match(env.get('download-status').textContent,/Cancelling/);
  rejectPrepare(Error('cancelled'));await prepare;assert.equal(env.get('files-prepare').disabled,false);assert.match(env.get('download-status').textContent,/Cancelled/);
});
test('native cleanup failure keeps ownership pending and allows cancellation retry',async()=>{
  for(const requested of [true,false]){
    const env=uiHost();await flush();env.get('files-list').children[1].querySelector('button').click();let rejectPrepare,cancels=0;
    env.window.yourdeskPrepareFile=()=>new Promise((_,reject)=>{rejectPrepare=reject;});env.window.yourdeskCancelFile=async()=>{cancels++;};
    const {done:prepare}=await chooseDownload(env);
    if(requested)await env.get('download-cancel').events.get('click')();
    env.events.get('yourdesk-file-progress')({detail:{state:'cancelFailed',received:1,total:3}});
    assert.match(env.get('download-status').textContent,/Choose Cancel to retry/);
    assert.equal(env.get('files-prepare').disabled,true);assert.equal(env.get('download-cancel').disabled,false);assert.equal(env.get('download-resume').hidden,true);
    await env.get('download-cancel').events.get('click')();assert.equal(cancels,requested?2:1);
    assert.match(env.get('download-status').textContent,/Cancelling/);
    // A progress event already queued before cancellation cannot reopen Resume.
    env.events.get('yourdesk-file-progress')({detail:{state:'interrupted',received:1,total:3}});
    assert.match(env.get('download-status').textContent,/Cancelling/);assert.equal(env.get('download-resume').hidden,true);
    rejectPrepare(Error('cancelled'));await prepare;
    assert.equal(env.get('files-prepare').disabled,false);assert.match(env.get('download-status').textContent,/Cancelled/);
  }
});
test('failed native cleanup preserves the window until an explicit close retry succeeds',async()=>{
  const env=uiHost();await flush();env.get('files-list').children[1].querySelector('button').click();let rejectPrepare,closed=false,cancels=0;
  env.window.yourdeskPrepareFile=()=>new Promise((_,reject)=>{rejectPrepare=reject;});
  env.window.yourdeskCancelFile=async()=>{cancels++;env.events.get('yourdesk-file-progress')({detail:{state:'cancelFailed',received:1,total:3}});};
  env.window.yourdeskCloseFiles=async()=>{closed=true;};
  const {done:prepare}=await chooseDownload(env);env.get('files-close').click();await flush();env.expireClose();await flush();
  assert.equal(closed,false);assert.equal(env.get('files-close').disabled,false);assert.equal(env.get('files-prepare').disabled,true);
  assert.match(env.get('files-status').textContent,/window and resume data were kept/);
  env.window.yourdeskCancelFile=async()=>{cancels++;rejectPrepare(Error('cancelled'));};
  env.get('files-close').click();await prepare;await flush();await flush();
  assert.equal(cancels,2);assert.equal(closed,true);
});
test('stable local unavailable code changes to interrupted rather than a generic failure',async()=>{
  const env=browser(async()=>({ok:false,status:400,json:async()=>({code:'files_session_unavailable',error:'private backend details'})}));
  await flush();assert.match(env.get('files-status').textContent,/Disconnected/);assert.equal(env.get('files-pick').disabled,true);assert.doesNotMatch(env.get('files-status').textContent,/private/);
});
test('native initial session snapshot cannot overwrite a newer rebind event',async()=>{
  let release;
  const env=browser(async()=>response({path:'',entries:[],nextOffset:-1}),'en',{yourdeskFilesSession:()=>new Promise(resolve=>{release=resolve;})});
  assert.equal(env.calls.length,0);assert.equal(env.get('files-pick').disabled,true);
  env.events.get('yourdesk-files-session')({detail:{instance:'newest'}});release({instance:'older'});await flush();
  assert.equal(JSON.parse(env.calls[0].options.body).instance,'newest');
});

test('stale list failure cannot disconnect or stop polling the rebound session',async()=>{
  let resolveOld;
  const env=browser(async request=>request.instance==='one'?new Promise(resolve=>{resolveOld=resolve;}):response({path:'',entries:[],nextOffset:-1}));
  await flush();env.events.get('yourdesk-files-session')({detail:{instance:'two'}});
  resolveOld({ok:false,status:400,json:async()=>({code:'files_session_unavailable'})});await flush();await flush();
  assert.match(env.get('files-status').textContent,/Reconnected/);assert.equal(env.get('files-pick').disabled,false);assert.equal(env.pendingPolls(),1);
  await env.poll();assert.equal(env.pendingPolls(),1);
});
test('lost cancel ACK is manually retryable and does not block unrelated queued uploads',async()=>{
  const env=uiHost();await flush();let release,lost=true;
  env.h.setHook(actionName=>{
    if(actionName==='write'&&!release)return new Promise(resolve=>{release=resolve;});
    if(actionName==='cancel'&&lost){lost=false;throw new TypeError('lost cancel ACK');}
  });
  input(env,file('a',new Uint8Array(5000)),file('b','next'));await flush();action(env,0,'cancel');release();
  await flush();await flush();await flush();await env.poll();
  assert.match(rowText(env,0),/Choose Cancel to retry/);assert.match(rowText(env,1),/Done/);
  const cancel=env.get('files-queue').children[0].children[3].children.find(button=>button.dataset.transferAction==='cancel');
  assert.equal(cancel.disabled,false);assert.equal(env.h.calls.filter(call=>call.action==='cancel').length,1);
  action(env,0,'cancel');await flush();await flush();assert.match(rowText(env,0),/Cancelled/);
  assert.equal(env.h.calls.filter(call=>call.action==='cancel').length,2);
});
test('cancel ACK loss after commit preserves the complete receipt on manual retry',async()=>{
  const h=host(),item=task();await files.upload(item,h.call,()=>{},{});item.transfer.complete=false;
  let lost=true;h.setHook(actionName=>{if(actionName==='cancel'&&lost){lost=false;throw Error('lost ACK');}});
  await assert.rejects(files.cancelUpload(item,h.call));assert.equal((await files.cancelUpload(item,h.call)).complete,true);
  assert.ok(h.uploads.get(item.transfer.id).complete);
});
async function pausedUI(){
  const env=uiHost();await flush();let release;
  env.h.setHook(actionName=>actionName==='write'?new Promise(resolve=>{release=resolve;}):undefined);
  input(env,file('a',new Uint8Array(5000)));await flush();action(env,0,'pause');release();await flush();await flush();env.h.setHook(null);return env;
}
test('button, keyboard and native close request wait for confirmed upload cancellation',async()=>{
  for(const trigger of [env=>env.get('files-close').click(),env=>env.events.get('keydown')({ctrlKey:true,key:'w',preventDefault(){}}),env=>env.events.get('yourdesk-request-close')()]){
    const env=await pausedUI();let release,closed=false;
    env.window.yourdeskCloseFiles=async()=>{closed=true;};env.h.setHook(actionName=>actionName==='cancel'?new Promise(resolve=>{release=resolve;}):undefined);
    trigger(env);await flush();assert.equal(closed,false);assert.equal(env.get('files-close').disabled,true);
    assert.equal(env.h.calls.at(-1).action,'cancel');release();await flush();await flush();
    assert.equal(closed,true);assert.equal(env.h.uploads.size,0);assert.equal(env.pendingPolls(),0);
  }
});
test('failed close cleanup retains tokens and window and allows explicit close retry',async()=>{
  const env=await pausedUI();let closed=false,lost=true;
  env.window.yourdeskCloseFiles=async()=>{closed=true;};env.h.setHook(actionName=>{if(actionName==='cancel'&&lost){lost=false;throw Error('lost ACK');}});
  env.get('files-close').click();await flush();await flush();
  assert.equal(closed,false);assert.equal(env.get('files-close').disabled,false);assert.match(env.get('files-status').textContent,/window and resume data were kept/);
  env.get('files-close').click();await flush();await flush();assert.equal(closed,true);
  const attempts=env.h.calls.filter(call=>call.action==='cancel');assert.equal(attempts.length,2);assert.deepEqual(attempts[0].params,attempts[1].params);
});
test('bounded close deadline keeps window responsive without losing pending cleanup',async()=>{
  const env=await pausedUI();let release,closed=false;
  env.window.yourdeskCloseFiles=async()=>{closed=true;};env.h.setHook(actionName=>actionName==='cancel'?new Promise(resolve=>{release=resolve;}):undefined);
  env.get('files-close').click();await flush();env.expireClose();await flush();
  assert.equal(closed,false);assert.equal(env.get('files-close').disabled,false);assert.match(env.get('files-status').textContent,/window and resume data were kept/);
  release();await flush();await flush();env.get('files-close').click();await flush();assert.equal(closed,true);
});
test('closing while disconnected keeps unconfirmed transfers and their cancellation intent',async()=>{
  const env=await pausedUI();let closed=false;env.window.yourdeskCloseFiles=async()=>{closed=true;};
  env.setConnection(false);await env.poll();env.get('files-close').click();await flush();
  assert.equal(closed,false);assert.equal(env.h.uploads.size,1);assert.equal(env.get('files-close').disabled,false);
  env.events.get('yourdesk-files-session')({detail:{instance:'two'}});await flush();await flush();
  assert.match(rowText(env),/Cancelled/);env.get('files-close').click();await flush();assert.equal(closed,true);
});
test('late native pause and resume results cannot overwrite completed download state',async()=>{
  for(const operation of ['pause','resume']){
    const env=uiHost();await flush();env.get('files-list').children[1].querySelector('button').click();let finish,rejectControl;
    env.window.yourdeskPrepareFile=()=>new Promise(resolve=>{finish=resolve;});env.window.yourdeskCancelFile=async()=>{};
    env.window.yourdeskPauseFile=async()=>({paused:true,received:0,total:3});
    const {done:preparing}=await chooseDownload(env);
    if(operation==='resume')await env.get('download-pause').events.get('click')();
    env.window[operation==='pause'?'yourdeskPauseFile':'yourdeskResumeFile']=()=>new Promise((_,reject)=>{rejectControl=reject;});
    const control=env.get('download-'+operation).events.get('click')();finish({name:'a',size:3});await preparing;
    rejectControl(Error('no current download'));await control;
    assert.match(env.get('download-status').textContent,/Downloaded/);assert.equal(env.get('download-resume').hidden,true);
  }
});
test('late pause reply cannot overwrite a cancellation already in progress',async()=>{
  const env=uiHost();await flush();env.get('files-list').children[1].querySelector('button').click();let rejectPrepare,finishPause;
  env.window.yourdeskPrepareFile=()=>new Promise((_,reject)=>{rejectPrepare=reject;});env.window.yourdeskCancelFile=async()=>{};
  env.window.yourdeskPauseFile=()=>new Promise(resolve=>{finishPause=resolve;});
  const {done:preparing}=await chooseDownload(env),pausing=env.get('download-pause').events.get('click')();
  await env.get('download-cancel').events.get('click')();finishPause({paused:true,received:1,total:3});await pausing;
  assert.match(env.get('download-status').textContent,/Cancelling/);assert.equal(env.get('download-resume').hidden,true);
  rejectPrepare(Error('cancelled'));await preparing;assert.match(env.get('download-status').textContent,/Cancelled/);
});
test('native ready notification enables intercepted close only after the listener exists',async()=>{
  let ready=0;
  const env=browser(async()=>response({path:'',entries:[],nextOffset:-1}),'en',{yourdeskFilesReady:async()=>{ready++;}});
  assert.equal(typeof env.events.get('yourdesk-request-close'),'function');await flush();assert.equal(ready,1);assert.equal(env.get('files-pick').disabled,false);
});
test('close during a write waits for the active worker then cancels its upload',async()=>{
  const env=uiHost();await flush();let release,closed=false;
  env.window.yourdeskCloseFiles=async()=>{closed=true;};env.h.setHook(actionName=>actionName==='write'?new Promise(resolve=>{release=resolve;}):undefined);
  input(env,file('active',new Uint8Array(5000)));await flush();env.get('files-close').click();await flush();assert.equal(closed,false);
  release();await flush();await flush();assert.equal(closed,true);assert.equal(env.h.uploads.size,0);
  assert.deepEqual(env.h.calls.map(call=>call.action),['begin','write','cancel']);
});

test('mounted disk labels sort by visible name and navigate with opaque IDs',async()=>{
  const disks=[{...fileEntry('volume-a',true),root:true,displayName:'Z 工作'},{...fileEntry('volume-z',true),root:true,displayName:'Alpha:資料'}];
  const env=browser(async request=>response({path:request.params.path,entries:request.params.path?[]:disks,nextOffset:-1,location:{display:request.params.path?'/Volumes/Alpha:資料':'',parent:request.params.path?'':null,virtual:!request.params.path}}));await flush();
  const rows=env.get('files-list').children.slice(1);
  assert.deepEqual(rows.map(row=>row.querySelector('bdi').textContent),['Alpha:資料','Z 工作']);
  assert.equal(env.get('files-disks').hidden,false);assert.equal(env.get('files-pick').disabled,true);
  rows[0].querySelector('button').click();assert.equal(env.get('files-delete').disabled,true);
  rows[0].querySelector('button').events.get('dblclick')();await flush();
  assert.equal(JSON.parse(env.calls.at(-1).options.body).params.path,'volume-z');assert.equal(env.get('files-disks').disabled,false);
  env.get('files-disks').click();await flush();assert.equal(JSON.parse(env.calls.at(-1).options.body).params.path,'');
});
