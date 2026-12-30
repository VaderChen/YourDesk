'use strict';
// Bounded browser-side metadata and 4 KiB reads; 本機下載由使用者選擇目的目錄。
const YourDeskFiles = (() => {
  const MAX_ITEMS = 64, MAX_BYTES = 2 * 1024 ** 3, MAX_DEPTH = 16, CHUNK = 4096;
  // 瀏覽器對同一來源最多 6 條連線，留一條給目錄與狀態查詢；每次要求最多合併 4 塊，才能用滿被控端的 16 塊。
  const WINDOW = 16, REQUESTS = 5, BATCH = 4;
  // 被控端允許時，每塊可放大到此大小；舊版被控端最多 11 KiB。
  const MAX_CHUNK = 32 * 1024;
  // 不超過此大小的檔案可同時傳送數個；總量不超過單一檔案原本可用的 16 塊。
  const SMALL = 4 * CHUNK;
  // 同時傳送的小檔案合計約需的上傳時間（毫秒）。超過時會拖慢同一條網路上的鍵鼠與影像。
  const SHARED_TIME = 110;
  class FileError extends Error { constructor(code) { super(code); this.code = code; } }
  const utf8 = new TextEncoder();
  function component(name) {
    if (typeof name !== 'string' || !name || name === '.' || name === '..' || /[\\/:<>"|?*\x00-\x1f\x7f]/.test(name) || /[. ]$/.test(name) || utf8.encode(name).length > 255 || /^\.yourdesk-transfer-/i.test(name) || /^(CON|PRN|AUX|NUL|COM[0-9]|LPT[0-9])(?:\.|$)/i.test(name)) throw new FileError('invalidName');
    return name;
  }
  function relative(path) {
    if (path === '' || path === '.') return '';
    if (typeof path !== 'string' || utf8.encode(path).length > 1024) throw new FileError('invalidName');
    return path.split('/').map(component).join('/');
  }
  const join = (parent, name) => relative([relative(parent), component(name)].filter(Boolean).join('/'));
  async function collect(items, files, destination, capacity = MAX_ITEMS, remaining = MAX_BYTES) {
    const out = [], paths = new Set(); let bytes = 0;
    const add = (name, directory, file) => {
      const path = relative(name);
      if (out.length >= capacity || out.length >= MAX_ITEMS) throw new FileError('tooMany');
      if (paths.has(path)) throw new FileError('duplicate');
      if (!directory && (!Number.isSafeInteger(file.size) || file.size < 0 || file.size > MAX_BYTES || bytes + file.size > remaining)) throw new FileError('tooLarge');
      paths.add(path); bytes += directory ? 0 : file.size; out.push({path, directory, file, size: directory ? 0 : file.size});
    };
    async function walk(entry, parent, depth) {
      if (depth > MAX_DEPTH) throw new FileError('tooDeep');
      const path = join(parent, entry.name);
      if (entry.isFile) {
        const file = await new Promise((resolve, reject) => entry.file(resolve, reject));
        add(path, false, file);
      } else if (entry.isDirectory && typeof entry.createReader === 'function') {
        add(path, true, null);
        const reader = entry.createReader();
        for (;;) {
          const batch = await new Promise((resolve, reject) => reader.readEntries(resolve, reject));
          if (!batch.length) break;
          if (batch.length > capacity - out.length) throw new FileError('tooMany');
          for (const child of batch) await walk(child, path, depth + 1);
        }
      } else throw new FileError('unsupportedDirectory');
    }
    if (items && items.length > MAX_ITEMS) throw new FileError('tooMany');
    const usable = items ? Array.from(items).filter(item => item.kind === 'file') : [];
    if (usable.length) {
      if (usable.length > capacity) throw new FileError('tooMany');
      // Capture entries during the drop event, before its data store is revoked.
      const roots = usable.map(item => {
        if (typeof item.webkitGetAsEntry === 'function') {
          const entry = item.webkitGetAsEntry();
          if (!entry) throw new FileError('unsupportedDirectory');
          return {entry};
        }
        const file = item.getAsFile();
        if (!file) throw new FileError('unsupportedDirectory');
        return {file};
      });
      for (const root of roots) {
        if (root.entry) await walk(root.entry, destination, 1);
        else { await root.file.slice(0, 1).arrayBuffer(); add(join(destination, root.file.name), false, root.file); }
      }
    } else {
      if (!files || files.length > capacity) throw new FileError('tooMany');
      for (const file of files) {
        // Folder pickers are intentionally unsupported here; never flatten paths.
        if (file.webkitRelativePath) throw new FileError('unsupportedDirectory');
        await file.slice(0, 1).arrayBuffer(); add(join(destination, file.name), false, file);
      }
    }
    return out;
  }

  function transfer(item) {
    return item.transfer ||= {id:'', token:'', offset:0, started:false, acknowledged:false, complete:false};
  }
  function confirmed(out, size) {
    if (!out || !Number.isSafeInteger(out.nextOffset) || out.nextOffset < 0 || out.nextOffset > size ||
        !['uploading','complete'].includes(out.state) || (out.state === 'complete' && out.nextOffset !== size)) throw new FileError('invalidReply');
    return out;
  }
  function newToken() {
    const bytes = new Uint8Array(32); crypto.getRandomValues(bytes);
    return Array.from(bytes,value => value.toString(16).padStart(2,'0')).join('');
  }
  // 舊版被控端沒有回覆 window，維持逐塊送出。
  function writeWindow(out) {
    return Number.isSafeInteger(out.window) && out.window > 1 ? Math.min(WINDOW,out.window) : 1;
  }
  function writeChunk(out) {
    return Number.isSafeInteger(out.block) && out.block > CHUNK ? Math.min(MAX_CHUNK,out.block) : CHUNK;
  }
  // 依回覆時間調整在途資料量，規則與下載的 blockWindow 相同。回覆時間明顯高於最低值代表資料已在途中排隊，
  // 再增加只會拖慢同一條網路上的影像。首次排隊前每次確認加一，之後每輪加一；每輪最多縮小一次。
  // 用滿 limit 塊而被控端允許較大的區塊時，改為放大每一塊；整輪最快的回覆也比最低值慢 10 毫秒以上就縮小。
  function blockWindow(limit, chunk = CHUNK) {
    const most = Math.floor(limit * chunk / CHUNK);
    let size = Math.min(limit,2), fastest = Infinity, round = Infinity, queued = false, hold = 0, confirmed = 0;
    const requests = () => Math.min(limit,size);
    const shrink = least => {hold = requests(); size = Math.max(least,size >> 1); queued = true; confirmed = 0; round = Infinity;};
    return {
      size:requests,
      length:() => Math.max(CHUNK,Math.floor(size * CHUNK / limit / 1024) * 1024),
      observe(elapsed, blocks) {
        hold = Math.max(0,hold - blocks);
        // 單獨送出的區塊沒有自己造成的排隊；仍然偏慢表示路徑已改變，須逐步上調基準，否則會一直停在一塊。
        fastest = Math.min(elapsed,size === 1 && !hold ? fastest * 1.25 + 1 : fastest);
        if (elapsed > 1.5 * fastest + 60) {
          if (!hold) shrink(1);
          return;
        }
        if (size < limit) {
          confirmed += blocks;
          if (!queued || confirmed >= size) {size++; confirmed = 0;}
          return;
        }
        if (hold || most <= limit) return;
        round = Math.min(round,elapsed);
        if ((confirmed += blocks) < limit) return;
        if (round <= fastest + 10) {size = Math.min(most,size + (queued ? 1 : 4)); confirmed = 0; round = Infinity;}
        else shrink(limit);
      },
    };
  }
  // 決定能否再同時傳送一個小檔案：數量依「開始」的回覆時間調整，總量依實測的上傳速度限制。
  function sharedUploads(limit) {
    const lanes = blockWindow(limit);
    let quick = Infinity, cost = 0; // 最快的往返時間；每位元組的上傳時間。
    return {
      begun(elapsed, alone) {
        // 單獨傳送時仍然偏慢表示路徑已改變，須逐步上調，否則會一直誤認為上傳很慢。
        quick = Math.min(elapsed,alone ? quick * 1.25 + 1 : quick); lanes.observe(elapsed,1);
      },
      // 其他檔案造成的排隊會使個別結果偏高，因此以最低值為準，並緩慢上調。
      written(elapsed, bytes) {
        const sample = Math.max(1e-6,(elapsed - quick) / bytes);
        cost = cost ? Math.min(sample,cost * 1.1) : sample;
      },
      fits:(count, bytes) => count < lanes.size() && (cost ? bytes * cost <= SHARED_TIME : bytes <= SMALL),
    };
  }
  // 上傳區塊直接附在 JSON 之後送給本機伺服器，不轉成 base64；格式見伺服器的 files_raw.go。
  function requestBody(request) {
    const {data,...params} = request.params || {};
    if (!ArrayBuffer.isView(data)) return {type:'application/json',body:JSON.stringify(request)};
    const info = new TextEncoder().encode(JSON.stringify({...request,params})), body = new Uint8Array(4 + info.length + data.length);
    new DataView(body.buffer).setUint32(0,info.length); body.set(info,4); body.set(data,4 + info.length);
    return {type:'application/octet-stream',body};
  }
  // 逐塊傳送到舊版被控端時才使用。較新的系統元件內建編碼，舊系統分段轉換，因為單次呼叫的參數數量有上限；
  // 展開語法會逐一取值，比直接交付陣列慢六倍以上。
  const base64 = bytes => {
    if (typeof bytes.toBase64 === 'function') return bytes.toBase64();
    let text = '';
    for (let at = 0; at < bytes.length; at += 8192) text += String.fromCharCode.apply(null,bytes.subarray(at,at + 8192));
    return btoa(text);
  };
  // 多塊同時送出，但只依檔案順序確認；record.offset 永遠是連續且已確認的位置。
  // 任何情況都等在途區塊有結果才返回，呼叫端接著取消或續傳時不會與舊寫入交錯。
  async function writeBlocks(item, record, call, progress, check) {
    const window = blockWindow(record.window,record.chunk), pending = [];
    let next = record.offset, flying = 0;
    // 依序讀檔並在送出前確認狀態；暫停後不會留下缺少前一塊的寫入，讓被控端空等。
    const read = async (offset, size) => {
      const bytes = new Uint8Array(await item.file.slice(offset,Math.min(offset + size,item.size)).arrayBuffer());
      check();
      if (!bytes.length || bytes.length > size || offset + bytes.length > item.size) throw new FileError('readFailed');
      return bytes;
    };
    // 新版被控端接受提前抵達的區塊，由本機伺服器把一次要求拆成多塊同時送出。
    const send = async (offset, bytes, block) => {
      const params = {id:record.id,offset}, started = Date.now();
      const out = await (record.window > 1 ? call('writes',{...params,data:bytes,block}) : call('write',{...params,data:base64(bytes)}));
      if (out.nextOffset !== offset + bytes.length) throw new FileError('invalidReply');
      return {end:out.nextOffset,elapsed:Date.now() - started};
    };
    const confirm = async () => {
      const {blocks,reply} = pending.shift(), {end,elapsed} = await reply;
      flying -= blocks; record.offset = end; progress(end,item.size); window.observe(elapsed,blocks);
    };
    try {
      while (record.offset < item.size) {
        check();
        while (flying < window.size() && pending.length < REQUESTS && next < item.size) {
          // 在途數量少時一次只送一塊，慢速網路仍可逐塊調整；小檔案一次送完，同時傳送數個時不會用盡瀏覽器連線。
          const blocks = item.size <= SMALL ? Math.min(BATCH,record.window) : Math.min(BATCH,Math.ceil(window.size() / (REQUESTS - 1)),window.size() - flying);
          const block = window.length(), bytes = await read(next,blocks * block), reply = send(next,bytes,block); reply.catch(()=>{});
          pending.push({blocks,reply}); flying += blocks; next += bytes.length;
        }
        await confirm();
      }
    } catch (error) {
      // 被控端只依順序寫入；後面的區塊若仍獲確認，代表更早的內容也已寫入。
      try { while (pending.length) await confirm(); } catch { /* 續傳時以被控端回覆的位置為準。 */ }
      await Promise.allSettled(pending.map(({reply}) => reply));
      throw error;
    }
  }
  async function upload(item, call, progress, control) {
    const record = transfer(item);
    const check = () => {
      if (control.cancelled) throw new FileError('cancelled');
      if (control.interrupted) throw new FileError('interrupted');
      if (control.paused) throw new FileError('paused');
    };
    check();
    if (record.complete) { progress(item.size,item.size); return; }
    if (item.directory) {
      // mkdir has no ownership receipt. An uncertain reply must not merge into
      // an existing folder on retry, nor release its dependent file uploads.
      if (record.started) throw new FileError('unknownDirectory');
      record.started = true;
      let out;
      try { out = await call('mkdir',{path:item.path}); }
      catch { throw new FileError('unknownDirectory'); }
      if (out.ok !== true) throw new FileError('unknownDirectory');
      record.complete = true; return;
    }
    if (record.acknowledged) {
      const out = confirmed(await call('resume',{id:record.id,token:record.token,path:item.path,size:item.size}),item.size);
      record.offset = out.nextOffset; record.window = writeWindow(out); record.chunk = writeChunk(out); progress(record.offset,item.size);
      if (out.state === 'complete') {record.complete = true; return;}
      check();
    } else {
      if (!record.started) {record.token = newToken(); record.id = record.token.slice(0,32);}
      record.started = true;
      const out = confirmed(await call('begin',{path:item.path,size:item.size,token:record.token}),item.size);
      if (out.id !== record.id || out.resumeToken !== record.token) throw new FileError('invalidReply');
      record.acknowledged = true;
      record.offset = out.nextOffset; record.window = writeWindow(out); record.chunk = writeChunk(out); progress(record.offset,item.size);
      if (out.state === 'complete') {record.complete = true; return;}
      check();
    }
    await writeBlocks(item,record,call,progress,check);
    check();
    const out = await call('commit',{id:record.id});
    if (out.ok !== true) throw new FileError('invalidReply');
    record.complete = true; progress(item.size,item.size);
  }
  async function cancelUpload(item, call) {
    const record = transfer(item);
    if (record.complete) return {complete:true};
    if (!record.id) return {complete:false,unknown:record.started && !item.directory};
    // Cancellation proves ownership without requiring the partial file or its
    // destination to remain resumable. Completed receipts make ACK-loss safe.
    const out = await call('cancel',{id:record.id,token:record.token,path:item.path,size:item.size});
    if (out.ok !== true || !['complete','cancelled'].includes(out.state)) throw new FileError('invalidReply');
    if (out.state === 'complete') {record.complete = true;record.offset = item.size;}
    return {complete:record.complete};
  }
  const contains = (parent, child) => child === parent || child.startsWith(parent + '/');
  const percent = (received,total,complete=false) => total > 0 ? Math.min(100,Math.floor(received / total * 100)) : complete ? 100 : 0;
  return {MAX_ITEMS, MAX_BYTES, MAX_DEPTH, CHUNK, SMALL, FileError, component, relative, join, collect, transfer, upload, cancelUpload, sharedUploads, requestBody, contains, percent};
})();
if (typeof module !== 'undefined' && module.exports) module.exports = YourDeskFiles;
