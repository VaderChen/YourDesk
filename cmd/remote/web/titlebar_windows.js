// Windows 共用 Mac 的工具列內容；僅視窗按鈕、原生橋接與泡泡容器因平台而異。
(() => {
 'use strict';
 document.documentElement.classList.add('windows');
 const style=document.createElement('style');
 style.textContent=`
 html.windows, .windows body{height:100%;background:transparent;font-family:'Segoe UI',sans-serif}
 .windows header{background:var(--bg)}
 .windows .title{padding-left:14px}
 .windows .window{width:138px;padding:0;gap:0;align-self:stretch;border-left:1px solid var(--edge)}
 .windows .window button{width:46px;height:51px;border:0;border-radius:0;background:transparent;color:var(--ink);font-size:16px;line-height:1}
 .windows .window button:hover{background:var(--hover)}
 .windows .window .close:hover{background:#c42b1c;color:white}
 .windows .actions{width:auto;padding-right:10px}
 .win-popup{position:fixed;z-index:10;min-width:190px;max-width:calc(100vw - 20px);padding:6px;background:var(--bg);border:1px solid var(--edge);border-radius:12px;box-shadow:0 4px 10px #0003;overflow:auto;max-height:calc(100vh - 72px)}
 .win-popup.crop-confirm{width:420px;padding:22px;max-height:calc(100vh - 72px)}
 .crop-confirm .system-shortcut-key{color:#c42b1c}
 @media(prefers-color-scheme:dark){.crop-confirm .system-shortcut-key{color:#ff6961}}
 .crop-confirm h2{font-size:17px;margin:0 0 14px}.crop-confirm p{line-height:1.6;white-space:normal;margin:0}.crop-confirm .buttons{display:flex;justify-content:flex-end;gap:10px;margin-top:22px}.crop-confirm .buttons button{width:auto;border:1px solid var(--edge)}.crop-confirm [data-confirm="16"]{background:#216b50;color:white}
 .win-popup[hidden]{display:none}
 .win-popup.tip{padding:12px 16px;min-width:0;white-space:pre-line;font-size:12px;line-height:1.6;pointer-events:none}
 .win-popup button{display:flex;align-items:center;gap:12px;width:100%;height:34px;text-align:left;padding:0 10px}
 .win-popup button .check{width:16px;color:var(--accent)}
 .win-popup button[aria-checked=true]{background:var(--hover)}
 .win-popup hr{border:0;border-top:1px solid var(--edge);margin:6px 4px}
 .win-popup .status-row{display:grid;grid-template-columns:auto 1fr;gap:18px;white-space:nowrap}
 .win-popup .status-row b{font-weight:600;color:var(--muted)}
 .win-popup.status-table:not([hidden]){display:grid;grid-template-columns:max-content 1fr;column-gap:18px}
 .win-popup.status-table .status-row{display:contents}
 .win-popup.status-table hr{grid-column:1 / -1;width:100%;margin:10px 0}
 @media(max-width:760px){.windows .fps{width:60px;margin-right:8px;padding-right:8px}.windows .title{padding-left:8px;padding-right:6px}}
 @media(max-width:640px){.windows .title svg{display:none}.windows .window{width:108px}.windows .window button{width:36px}.windows .actions{width:auto;gap:3px}.windows .title{font-size:11px}}
 `;
 document.head.append(style);
 const controls=document.querySelector('.window');
 const close=controls.querySelector('.close'), minimize=controls.querySelector('.minimize'), maximize=controls.querySelector('.maximize');
 minimize.textContent='−';maximize.innerHTML='<svg viewBox="0 0 20 20"><rect x="4" y="4" width="12" height="12"/></svg>';
 maximize.dataset.action='8';maximize.dataset.tip='最大化／還原';maximize.setAttribute('aria-label','最大化／還原');
 close.textContent='×';controls.replaceChildren(minimize,maximize,close);document.querySelector('header').append(controls);
 const popup=document.createElement('div');popup.className='win-popup';popup.hidden=true;document.body.append(popup);
 let state={},kind='',keyboardDispose=null;
 const tr=source=>(state.strings||{})[source]||source;
 const send=message=>window.ydTitlebar(message).catch(()=>{});
 const publishRegion=()=>{
  if(popup.hidden){send({popup:true,menu:false,width:0,height:0});return}
  const r=popup.getBoundingClientRect();
  send({popup:true,menu:kind==='menu'||kind==='confirm'||kind==='shortcut',keyboard:kind==='keyboard',x:r.x,y:r.y,width:r.width,height:r.height});
 };
 window.closeWindowsPopup=()=>{keyboardDispose?.();keyboardDispose=null;const cancel=kind==='confirm'?17:(kind==='shortcut'||kind==='keyboard')?42:0;popup.hidden=true;popup.style.width='';kind='';window.systemShortcutOpen=false;publishRegion();if(cancel)send({action:cancel})};
 const position=rect=>{
  popup.hidden=false;popup.style.left='10px';popup.style.top='62px';
  popup.style.left=Math.max(10,Math.min(rect.right-popup.offsetWidth,innerWidth-popup.offsetWidth-10))+'px';
  publishRegion();
 };
 window.showCropConfirmation=()=>{
  window.closeWindowsPopup();kind='confirm';popup.className='win-popup crop-confirm';popup.setAttribute('role','dialog');popup.setAttribute('aria-modal','true');
  const content=new DOMParser().parseFromString(window.cropConfirmationDocument(),'text/html');
  popup.replaceChildren(...content.body.children);
  popup.querySelectorAll('script').forEach(node=>node.remove());
  popup.querySelectorAll('[data-confirm]').forEach(button=>button.addEventListener('click',()=>{const action=Number(button.dataset.confirm);kind='';window.closeWindowsPopup();send({action})}));
  position({right:innerWidth/2+210});popup.style.top=Math.max(62,(innerHeight-popup.offsetHeight)/2)+'px';publishRegion();
  popup.querySelector('[data-confirm="17"]').focus();
 };
 window.showVirtualKeyboard=request=>{
  window.closeWindowsPopup();kind='keyboard';window.systemShortcutOpen=true;
  popup.className='win-popup virtual-keyboard';popup.style.width='1080px';popup.setAttribute('role','dialog');popup.setAttribute('aria-label',tr('虛擬鍵盤'));
  let dragOrigin=null;
  const keyboardUI=message=>{
   if(message.keyboardLayout){popup.style.width=message.keyboardLayout==='numeric'?'300px':'1080px';}
   if(message.keyboardDrag==='start')dragOrigin={x:popup.offsetLeft,y:popup.offsetTop};
   if(message.keyboardDrag==='move'&&dragOrigin){popup.style.left=Math.max(0,Math.min(innerWidth-popup.offsetWidth,dragOrigin.x+message.dx))+'px';popup.style.top=Math.max(52,Math.min(innerHeight-popup.offsetHeight,dragOrigin.y+message.dy))+'px';}
   if(message.keyboardDrag==='end')dragOrigin=null;
   if(message.keyboardLayout){popup.style.left=Math.max(0,Math.min(popup.offsetLeft,innerWidth-popup.offsetWidth))+'px';}
   publishRegion();
  };
  popup.replaceChildren();keyboardDispose=window.mountVirtualKeyboard(popup,request,action=>{if(action===42){window.closeWindowsPopup()}else send({action})},keyboardUI);
  position({right:innerWidth/2+540});popup.style.top='62px';publishRegion();
 };
 window.showSystemShortcut=request=>{
  window.closeWindowsPopup();kind='shortcut';window.systemShortcutOpen=true;
  popup.className='win-popup crop-confirm';popup.setAttribute('role','dialog');popup.setAttribute('aria-modal','true');popup.setAttribute('aria-labelledby','system-shortcut-title');
  const title=document.createElement('h2');title.id='system-shortcut-title';title.textContent=tr('快捷鍵要作用在哪裡？');
  const key=document.createElement('p');key.className='system-shortcut-key';key.textContent=request.label;
  const message=document.createElement('p');
  if(request.secure)message.textContent=tr('選擇遠端將透過 Windows 登入前服務傳送 Ctrl+Alt+Del；遠端需啟用服務並允許軟體 SAS。本機實體按鍵仍由 Windows 直接處理。');
  else if(request.remoteAvailable===false)message.textContent=tr('遠端目前無法接受輸入。');
  const buttons=document.createElement('div');buttons.className='buttons';
  for(const [label,action] of [['取消',42],['本機',40],['遠端',41]]){
   const button=document.createElement('button');button.textContent=tr(label);button.disabled=(!!request.secure&&action===40)||(action===41&&request.remoteAvailable===false);
   button.onclick=()=>{kind='';window.closeWindowsPopup();send({action})};buttons.append(button);
  }
  popup.replaceChildren(title,key,...(message.textContent?[message]:[]),buttons);position({right:innerWidth/2+210});popup.style.top=Math.max(62,(innerHeight-popup.offsetHeight)/2)+'px';publishRegion();
  (buttons.lastElementChild.disabled?buttons.firstElementChild:buttons.lastElementChild).focus();
 };
 window.windowsTitlebarBridge=message=>{
  if((kind==='confirm'||kind==='shortcut'||kind==='keyboard') && typeof message!=='number')return;
  if(typeof message==='number'){send({action:message});return}
  if(message.menu){
   window.closeWindowsPopup();
   const rect=document.querySelector('[data-menu="'+message.menu+'"]').getBoundingClientRect();
   send({nativeMenu:message.menu,x:rect.right,y:rect.bottom+10});return;
  }
  if('tooltip' in message){
   if(!message.tooltip){if(kind==='tooltip')window.closeWindowsPopup();return}
   kind='tooltip';popup.className='win-popup tip';popup.setAttribute('role','status');popup.replaceChildren();
   if(Array.isArray(message.rows)) {popup.classList.add('status-table');message.rows.forEach(row=>{
    if(row.separator){popup.append(document.createElement('hr'));return}
    const line=document.createElement('div');line.className='status-row';const label=document.createElement('b'),value=document.createElement('span');label.textContent=row.label;value.textContent=row.value;line.append(label,value);popup.append(line);
   });} else popup.textContent=message.tooltip;
   position({right:message.x+message.width});
  }
 };
 // 「介面風格」指定明亮或暗調時，樣式表的系統外觀條件改依設定判斷；其他值跟隨系統。
 const schemeRules=new Map(),applyTheme=theme=>{
  for(const sheet of document.styleSheets)for(const rule of sheet.cssRules)if(rule.media?.mediaText.includes('prefers-color-scheme'))schemeRules.set(rule,rule.media.mediaText);
  for(const [rule,text] of schemeRules)rule.media.mediaText=theme==='dark'?'all':theme==='light'?'not all':text;
  document.documentElement.style.colorScheme=theme==='dark'||theme==='light'?theme:'';
 };
 window.updateWindowsTitlebar=value=>{
  if(value.theme!==state.theme)applyTheme(value.theme);
  state=value;
  maximize.innerHTML=state.maximized?'<svg viewBox="0 0 20 20"><path d="M7 4h9v9M4 7h9v9H4z"/></svg>':'<svg viewBox="0 0 20 20"><rect x="4" y="4" width="12" height="12"/></svg>';
  maximize.setAttribute('aria-disabled',String(!!state.fullscreen));
 };
 document.addEventListener('pointerdown',event=>{
  if(event.button===0&&event.target.closest('header')&&!event.target.closest('button,.fps')){window.closeWindowsPopup();send({action:9});event.preventDefault()}
 });
 document.querySelector('.title').addEventListener('dblclick',()=>send({action:8}));
 document.addEventListener('keydown',event=>{if(event.key==='Escape')window.closeWindowsPopup()});
 document.addEventListener('keydown',event=>{
  if(kind!=='shortcut'||event.key!=='Tab')return;
  const buttons=[...popup.querySelectorAll('button:not(:disabled)')];
  const index=buttons.indexOf(document.activeElement),next=(index+(event.shiftKey?-1:1)+buttons.length)%buttons.length;
  event.preventDefault();buttons[next].focus();
 });
 window.addEventListener('blur',()=>{if(kind!=='keyboard')window.closeWindowsPopup()});
 window.addEventListener('resize',window.closeWindowsPopup);
 document.addEventListener('contextmenu',event=>event.preventDefault());
 window.addEventListener('DOMContentLoaded',()=>send({ready:true}));
})();
