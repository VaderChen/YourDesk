'use strict';
const codes = ['zh-Hant', 'en', 'ja', 'ko'], key = 'yourdesk-language';
const saved = () => { try { return localStorage.getItem(key); } catch { return null; } };
// 依序看瀏覽器偏好的語言，第一個有支援的就採用；都沒有時使用英文。
function preferred() {
  for (const tag of navigator.languages?.length ? navigator.languages : [navigator.language || 'en']) {
    const found = codes.find(code => code.split('-')[0] === tag.toLowerCase().split('-')[0]);
    if (found) return found;
  }
  return 'en';
}
const file = document.currentScript.dataset.choose;
if (file) {
  const asked = new URLSearchParams(location.search).get('lang'), stored = saved(); // App 開啟隱私權頁時會帶入它的語言。
  const lang = codes.includes(asked) ? asked : codes.includes(stored) ? stored : preferred();
  location.replace(`${lang}/${file === 'index.html' ? '' : file}${location.hash}`);
} else {
  const select = document.getElementById('language');
  if (!saved()) { // 沒有指定過語言時顯示「自動選擇」；直接開啟某個語言的網址時仍照網址顯示。
    if (document.documentElement.lang === preferred()) select.value = 'auto';
  }
  select.onchange = () => {
    const lang = select.value === 'auto' ? preferred() : select.value;
    try { if (select.value === 'auto') localStorage.removeItem(key); else localStorage.setItem(key, select.value); } catch { /* 無法儲存時只切換這一次。 */ }
    const name = location.pathname.split('/').pop();
    location.href = `../${lang}/${name === 'index.html' ? '' : name}${location.hash}`;
  };
  const video = document.querySelector('video'), steps = [...document.querySelectorAll('.steps button')];
  for (const step of steps) step.onclick = () => {
    const go = () => { video.currentTime = Number(step.dataset.time) + 0.05; video.play(); };
    if (video.readyState) go(); else { video.addEventListener('loadedmetadata', go, { once: true }); video.load(); }
  };
  video?.addEventListener('timeupdate', () => {
    const current = steps.findLast(step => Number(step.dataset.time) <= video.currentTime);
    for (const step of steps) step.toggleAttribute('aria-current', step === current);
  });
  // 下載按鈕預設開啟發行頁；查得到最新版本時改為直接下載對應的檔案。
  const links = [...document.querySelectorAll('[data-download]')];
  if (links.length) fetch('https://api.github.com/repos/VaderChen/YourDesk/releases/latest', { headers: { Accept: 'application/vnd.github+json' } })
    .then(response => response.ok ? response.json() : Promise.reject(new Error(String(response.status))))
    .then(({ assets }) => {
      const ends = { mac: '-macos-arm64.dmg', windows: '-windows-x64-portable.zip', windowsArm: '-windows-arm64-portable.zip' };
      for (const link of links) {
        const asset = ends[link.dataset.download] && assets.find(item => item.name.endsWith(ends[link.dataset.download]));
        if (asset) link.href = asset.browser_download_url;
      }
    }).catch(() => {});
}
