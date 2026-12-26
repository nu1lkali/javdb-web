(function () {
  'use strict';

  const $ = (id) => document.getElementById(id);
  const state = {
    view: 'search',
    stack: [],           // entity viewer navigation history
    current: null,       // {kind, id, ...}
    results: [],         // current result list for export
    resultLabel: '',
    authed: false,
    accounts: [],
    rotation: 0,
    accountSummary: {},
    displayMode: 'wall',
    // Generation counters: a slow response must never overwrite a newer one.
    searchSeq: 0,
    browseSeq: 0,
    feedSeq: 0,
    librarySeq: 0,
    drawerSeq: 0,
  };

  const el = {};
  ['q','type','zone','sort','filter','limit','page','health','authBtn','authModal',
   'authStatus','loginForm','loginUser','loginPass','loginUse','accountList','checkAuth',
   'captchaBox','captchaImg','loginCaptcha','refreshCaptcha','loginSubmit',
   'accountBanner','checkAllAuth','accountSummary',
   'drawer','drawerTitle','drawerBody','backBtn','drawerWide','overlay',
   'searchResults','discoverResults','libraryResults',
   'browseZone','browseTag','browseTagSelect','browseYear','browseMonth','browseSort',
   'rankKind','rankZone','rankZoneWrap','rankPeriod','topYear','topZone',
   'browseControls','rankingsControls','top250Controls','libraryHint',
   'feedZone','feedRefresh','feedControls','feedLucky',
   'autoRelogin','captchaModelState','installCaptchaModel',
   'taskList','refreshTasks','clearDoneTasks','taskDelayMin','taskDelayMax','paceLive',
   'crawlDim','crawlParams','crawlHint','crawlIncremental','crawlPagesCap',
   'crawlMagnetsBtn','crawlMoviesBtn','crawlResetBtn','crawlScopeInfo',
   'listId','openListBtn','logPanel','logPause','logClear','logLevel','logSearch','logCopy','logCount',
   'imgViewer','imgViewerImg','imgViewerCap','imgViewerClose'
  ].forEach(id => el[id] = $(id));
  let taskPollTimer = null;

  // Request pacing is a random window chosen by the user, but the server
  // enforces a hard 4s floor and a 10-minute ceiling. We mirror both here so
  // the UI never promises a cadence the server will not honor.
  const DELAY_MIN_SEC = 4;
  const DELAY_MAX_SEC = 600;
  const DELAY_KEY = 'javdb_task_delay_range';
  function delayRangeSec() {
    let lo = parseInt(el.taskDelayMin && el.taskDelayMin.value, 10);
    let hi = parseInt(el.taskDelayMax && el.taskDelayMax.value, 10);
    if (!isFinite(lo) || lo < DELAY_MIN_SEC) lo = DELAY_MIN_SEC;
    if (!isFinite(hi) || hi < lo) hi = lo;
    if (lo > DELAY_MAX_SEC) lo = DELAY_MAX_SEC;
    if (hi > DELAY_MAX_SEC) hi = DELAY_MAX_SEC;
    if (hi < lo) hi = lo;
    return [lo, hi];
  }
  function currentDelayParams() {
    const [lo, hi] = delayRangeSec();
    return { delay_min_ms: String(lo * 1000), delay_max_ms: String(hi * 1000) };
  }
  function initDelay() {
    if (!el.taskDelayMin || !el.taskDelayMax) return;
    let lo = DELAY_MIN_SEC, hi = 8;
    try {
      const saved = JSON.parse(localStorage.getItem(DELAY_KEY) || 'null');
      if (Array.isArray(saved) && saved.length === 2) { lo = parseInt(saved[0], 10); hi = parseInt(saved[1], 10); }
    } catch (_) { /* ignore malformed storage */ }
    if (!isFinite(lo) || lo < DELAY_MIN_SEC) lo = DELAY_MIN_SEC;
    if (!isFinite(hi) || hi < lo) hi = lo;
    el.taskDelayMin.value = lo;
    el.taskDelayMax.value = hi;
    // The server keeps one live window shared by batch tasks. Pushing every edit
    // means a running crawl picks the new gap up on its next request instead of
    // finishing at the old speed.
    const push = () => {
      const [a, b] = delayRangeSec();
      post('/api/pace', { min_ms: a * 1000, max_ms: b * 1000 }).catch(() => {});
      paintPace(a, b);
    };
    const commit = () => {
      const [a, b] = delayRangeSec();
      el.taskDelayMin.value = a;
      el.taskDelayMax.value = b;
      localStorage.setItem(DELAY_KEY, JSON.stringify([a, b]));
      push();
    };
    el.taskDelayMin.addEventListener('change', commit);
    el.taskDelayMax.addEventListener('change', commit);
    paintPace(lo, hi);
    // Adopt the server value on load: another tab may have changed it, and the
    // running task is what the user is actually watching.
    api('/api/pace').then(d => {
      const a = Math.round((d.min_ms || 0) / 1000);
      const b = Math.round((d.max_ms || 0) / 1000);
      if (a >= DELAY_MIN_SEC && b >= a) {
        el.taskDelayMin.value = a;
        el.taskDelayMax.value = b;
        localStorage.setItem(DELAY_KEY, JSON.stringify([a, b]));
        paintPace(a, b);
      }
    }).catch(() => {});
  }
  function paintPace(lo, hi) {
    if (!el.paceLive) return;
    el.paceLive.textContent = '当前生效：' + (lo === hi ? lo + ' 秒' : lo + '–' + hi + ' 秒随机') + '，运行中的任务下一轮即按此执行';
  }

  // Which magnet edition a TXT download carries. Stored like the delay window so
  // the same choice is offered again next time, but it never affects a crawl:
  // every edition is collected and the pick happens at download.
  const PREFER_KEY = 'javdb_magnet_prefer';
  const PREFER_VALUES = ['max', 'cnsub', 'ltx', 'ed2k'];

  function text(v) {
    if (v === null || v === undefined) return '';
    if (typeof v === 'string') return v;
    if (typeof v === 'number') return String(v);
    return JSON.stringify(v);
  }
  function esc(s) { return String(s).replace(/&/g,'&amp;').replace(/</g,'&lt;').replace(/>/g,'&gt;').replace(/"/g,'&quot;'); }
  function idOf(item) { return text(item.id); }
  function coverOf(item) {
    return text(item.thumb_url || item.cover_url || item.avatar_url || item.cover || item.image || item.thumb || '');
  }
  // Bump IMAGE_VER whenever the server-side image decoding changes, to bust
  // browser caches that may hold a previously broken payload for 24h.
  const IMAGE_VER = '2';
  function imgUrl(u) { return u ? '/api/image?url=' + encodeURIComponent(u) + '&v=' + IMAGE_VER : ''; }

  // JavDB serves a small cover variant for thumbnails and a full one for the
  // detail page. Enlarging swaps the path; if that file does not exist the
  // viewer falls back to whatever the thumbnail already loaded.
  function largeCoverUrl(u) {
    if (!u) return '';
    return u.indexOf('/small_covers/') !== -1 ? u.replace('/small_covers/', '/covers/') : u;
  }

  function openImageViewer(url, caption) {
    if (!url || !el.imgViewer || !el.imgViewerImg) return;
    const img = el.imgViewerImg;
    el.imgViewer.classList.remove('hidden');
    el.imgViewer.classList.add('loading');
    img.alt = caption || '封面';
    img.dataset.fallback = url;
    img.dataset.tried = '';
    img.onload = () => el.imgViewer.classList.remove('loading');
    img.onerror = () => {
      if (img.dataset.tried !== 'fallback') {
        img.dataset.tried = 'fallback';
        img.src = imgUrl(img.dataset.fallback);
        return;
      }
      el.imgViewer.classList.remove('loading');
    };
    img.src = imgUrl(largeCoverUrl(url));
    if (el.imgViewerCap) el.imgViewerCap.textContent = caption || '';
    document.body.classList.add('viewer-open');
  }

  function closeImageViewer() {
    if (!el.imgViewer || el.imgViewer.classList.contains('hidden')) return;
    el.imgViewer.classList.add('hidden');
    if (el.imgViewerImg) {
      el.imgViewerImg.removeAttribute('src');
      el.imgViewerImg.onload = null;
      el.imgViewerImg.onerror = null;
    }
    document.body.classList.remove('viewer-open');
  }

  // One delegated handler serves every zoomable image: list thumbnails, the
  // detail cover and the preview gallery all just carry data-zoom.
  document.addEventListener('click', e => {
    const node = e.target && e.target.closest ? e.target.closest('[data-zoom]') : null;
    if (!node) return;
    e.preventDefault();
    openImageViewer(node.dataset.zoom, node.dataset.zoomTitle || '');
  });

  async function api(path, options) {
    const resp = await fetch(path, options);
    let data;
    try { data = await resp.json(); } catch (_) { throw new Error('服务返回了非 JSON 内容'); }
    if (!resp.ok) throw new Error(data.error || data.message || ('HTTP ' + resp.status));
    return data;
  }
  async function post(path, body) {
    return api(path, { method:'POST', headers:{'Content-Type':'application/json'}, body:JSON.stringify(body||{}) });
  }
  function toast(msg, isError) {
    const box = document.createElement('div');
    box.className = 'status' + (isError ? '' : ' info');
    box.textContent = msg;
    const top = document.querySelector('.container');
    top.insertBefore(box, top.firstChild);
    setTimeout(() => box.remove(), 3500);
  }

  // ---------- Bootstrap ----------
  async function loadOptions() {
    try {
      const data = await api('/api/options');
      fill(el.type, data.types, 'movie');
      fill(el.zone, data.zones, '');
      fill(el.sort, data.sorts, '');
      fill(el.filter, data.filters || [], '');
      fill(el.browseZone, data.zones, 'censored');
      fill(el.topZone, data.zones, 'censored');
    } catch (e) { toast('加载选项失败：' + e.message, true); }
  }
  function fill(select, options, selected) {
    select.innerHTML = '';
    (options || []).forEach(o => {
      const opt = document.createElement('option');
      opt.value = o.value; opt.textContent = o.label;
      if (o.value === selected) opt.selected = true;
      select.appendChild(opt);
    });
  }

  async function refreshAuth() {
    try {
      const [health, accounts] = await Promise.all([api('/api/health'), api('/api/auth/accounts')]);
      state.authed = !!health.authenticated;
      state.accounts = accounts.accounts || [];
      state.rotation = Number(accounts.rotation) || 0;
      state.accountSummary = accounts.summary || {};
      el.health.className = 'health ' + (state.authed ? 'ok' : 'ok');
      el.health.innerHTML = '<span class="dot"></span>' + (state.authed ? '本地服务 · 已登录' : '本地服务 · 未登录');
      el.authBtn.textContent = state.authed ? '账号 (' + state.accounts.length + ')' : '登录';
      renderAccountBanner();
      renderAccounts();
    } catch (e) {
      el.health.className = 'health error';
      el.health.innerHTML = '<span class="dot"></span>本地服务不可用';
    }
  }

  // The banner is the point of the account rework: an invalid token has to be
  // visible on the page the user is actually on, not buried in a dialog they
  // have no reason to open.
  const BANNER_DISMISS_KEY = 'javdb_account_banner_dismissed';
  function renderAccountBanner() {
    if (!el.accountBanner) return;
    const sum = state.accountSummary || {};
    const invalid = Number(sum.invalid) || 0;
    const untested = Number(sum.untested) || 0;
    const valid = (Number(sum.valid) || 0) + (Number(sum.relogged) || 0);
    let tone = '', text = '', action = '';
    if (!state.accounts.length) {
      tone = 'info';
      text = '还没有保存账号。搜索、浏览与发现可匿名使用；登录后才能访问个人库、标记与个人数据采集。';
      action = 'login';
    } else if (invalid > 0) {
      tone = 'bad';
      text = '有 ' + invalid + ' 个账号令牌无效，已退出请求分流；当前可用 ' + valid + ' 个。无效账号：' + badAccountNames() + '。';
      action = 'check';
    } else if (untested > 0 && state.rotation < state.accounts.length) {
      tone = 'warn';
      text = '有 ' + untested + ' 个账号尚未检测有效性，可能拖慢分流。建议批量检测一次。';
      action = 'check';
    } else {
      el.accountBanner.className = 'account-banner hidden';
      el.accountBanner.innerHTML = '';
      return;
    }
    if (sessionStorage.getItem(BANNER_DISMISS_KEY) === tone) {
      el.accountBanner.className = 'account-banner hidden';
      return;
    }
    el.accountBanner.className = 'account-banner ' + tone;
    el.accountBanner.innerHTML = '<span class="account-banner-text">' + esc(text) + '</span>';
    const act = document.createElement('button');
    act.className = 'btn small ' + (tone === 'bad' ? 'primary' : 'ghost');
    act.textContent = action === 'login' ? '去登录' : '立即检测';
    act.addEventListener('click', () => {
      if (action === 'login') { $('authModal').classList.remove('hidden'); resetLoginCaptcha(); refreshAuth(); syncAutoRelogin(); syncCaptchaModel(); return; }
      runBatchCheck();
    });
    const close = document.createElement('button');
    close.className = 'icon-btn account-banner-close';
    close.setAttribute('aria-label', '关闭提示');
    close.textContent = '×';
    close.addEventListener('click', () => {
      sessionStorage.setItem(BANNER_DISMISS_KEY, tone);
      el.accountBanner.className = 'account-banner hidden';
    });
    el.accountBanner.appendChild(act);
    el.accountBanner.appendChild(close);
  }

  function badAccountNames() {
    return state.accounts.filter(a => a.state === 'invalid')
      .map(a => a.username || ('#' + a.user_id)).join('、') || '未知';
  }

  // runBatchCheck verifies every saved account. Accounts are checked one at a
  // time on the server at a slow pace, so a large list takes a while and the
  // button has to say so instead of looking frozen.
  async function runBatchCheck() {
    if (!state.accounts.length) { toast('还没有保存账号', true); return; }
    const btns = [el.checkAllAuth, $('checkAuth')].filter(Boolean);
    btns.forEach(b => { b.disabled = true; });
    if (el.accountSummary) el.accountSummary.textContent = '正在逐个检测，每个账号间隔约 1.2 秒…';
    try {
      const data = await post('/api/auth/check-all', {});
      const s = data.summary || {};
      const valid = (s.valid || 0) + (s.relogged || 0);
      const bad = s.invalid || 0;
      toast('检测完成：可用 ' + valid + ' 个' + (s.relogged ? '（其中 ' + s.relogged + ' 个已自动刷新令牌）' : '') + (bad ? '，无效 ' + bad + ' 个' : ''), bad > 0);
      await refreshAuth();
    } catch (e) {
      toast('检测失败：' + e.message, true);
    } finally {
      btns.forEach(b => { b.disabled = false; });
    }
  }

  function accountStateMeta(a) {
    switch (a.state) {
      case 'valid': return { cls: 'ok', text: '有效' };
      case 'relogged': return { cls: 'ok', text: '已刷新令牌' };
      case 'invalid': return { cls: 'bad', text: '无效' };
      case 'checking': return { cls: 'warn', text: '检测中' };
      default: return { cls: 'idle', text: '未检测' };
    }
  }

  // ---------- View switching ----------
  document.querySelectorAll('.nav-btn').forEach(btn => {
    btn.addEventListener('click', () => switchView(btn.dataset.view));
  });
  function switchView(view) {
    state.view = view;
    // 目录与排行榜都复用「发现」页的控件和结果容器：目录其实就是按标签浏览，
    // 没必要为它维护一套独立的空 DOM。
    const section = (view === 'rankings' || view === 'catalog') ? 'discover' : view;
    if (view === 'rankings') activateDiscoverTab('rankings');
    if (view === 'catalog') activateDiscoverTab('browse');
    document.querySelectorAll('.nav-btn').forEach(b => b.classList.toggle('active', b.dataset.view === view));
    document.querySelectorAll('.view').forEach(v => v.classList.toggle('active', v.id === 'view-' + section));
    // 从「目录」切回「发现」时，发现页停留在浏览子页会让人以为没反应；
    // 显式回到推荐 feed，保证顶部导航切换总是看得见变化。
    if (view === 'discover') { activateDiscoverTab('feed'); loadDiscoverTab('feed'); }
    if (view === 'catalog') { loadTagOptions(); doBrowse(1); }
    if (view === 'rankings') ensureRankings();
    if (view === 'library') loadLibrary(document.querySelector('.subtab[data-library].active')?.dataset.library || 'watched');
    if (view === 'tasks') { loadTasks(); startTaskPolling(); }
    else stopTaskPolling();
    if (view === 'logs') startLogStream(); else stopLogStream();
  }
  $('homeBtn').addEventListener('click', () => switchView('search'));

  // ---------- Search ----------
  $('searchBtn').addEventListener('click', () => doSearch(1));
  el.q.addEventListener('keydown', e => { if (e.key === 'Enter') doSearch(1); });

  // Three search modes share one result slot. Switching a mode only swaps the
  // visible controls; each mode keeps its own query so coming back does not
  // throw away what was typed.
  const SEARCH_MODES = ['movie', 'advanced', 'magnet'];
  function setSearchMode(mode) {
    if (SEARCH_MODES.indexOf(mode) < 0) mode = 'movie';
    document.querySelectorAll('.subtab[data-searchmode]').forEach(b =>
      b.classList.toggle('active', b.dataset.searchmode === mode));
    const panels = {
      movie: $('searchMovieControls'),
      advanced: $('searchAdvancedControls'),
      magnet: $('searchMagnetControls'),
    };
    Object.keys(panels).forEach(k => { if (panels[k]) panels[k].classList.toggle('hidden', k !== mode); });
  }
  document.querySelectorAll('.subtab[data-searchmode]').forEach(btn => {
    btn.addEventListener('click', () => setSearchMode(btn.dataset.searchmode));
  });
  $('advBtn').addEventListener('click', () => doAdvancedSearch(1));
  $('magBtn').addEventListener('click', () => doMagnetSearch(1));
  $('magQ').addEventListener('keydown', e => { if (e.key === 'Enter') doMagnetSearch(1); });
  $('advQ').addEventListener('keydown', e => { if (e.key === 'Enter') doAdvancedSearch(1); });

  // ---------- Direct list access ----------
  // Accepts a bare list ID or a pasted JavDB list URL, so a known playlist can
  // be opened (and exported) without searching for it first.
  function parseListId(raw) {
    let s = String(raw || '').trim();
    if (!s) return '';
    const url = s.match(/\/(?:lists?|list)\/([A-Za-z0-9_-]+)/i);
    if (url) return url[1];
    s = s.split(/[?#]/)[0].replace(/\/+$/, '');
    const tail = s.split('/').pop() || '';
    return /^[A-Za-z0-9_-]{1,64}$/.test(tail) ? tail : '';
  }
  function openListById() {
    const id = parseListId(el.listId.value);
    if (!id) { toast('请输入有效的清单 ID 或清单链接', true); el.listId.focus(); return; }
    el.listId.value = id;
    openEntity('list', id, '清单 ' + id);
  }
  if (el.openListBtn) el.openListBtn.addEventListener('click', openListById);
  if (el.listId) el.listId.addEventListener('keydown', e => { if (e.key === 'Enter') openListById(); });

  async function doSearch(page, fixedParams) {
    let params;
    if (fixedParams) {
      // Re-run the exact query that produced the visible page, so pagination
      // and "export all" cannot drift when the user edits the filters meanwhile.
      params = new URLSearchParams(fixedParams);
      params.set('page', String(page));
    } else {
      const q = el.q.value.trim();
      if (!q) { toast('请输入关键词'); el.q.focus(); return; }
      params = new URLSearchParams({ q, page:String(page), limit:String(parseInt(el.limit.value,10)||30) });
      [['type','type'],['zone','zone'],['sort','sort'],['filter','filter_by']].forEach(([ui,api]) => {
        if (el[ui].value) params.set(api, el[ui].value);
      });
    }
    el.page.value = page;
    const seq = ++state.searchSeq;
    const query = params.get('q') || '';
    const exportParams = Object.fromEntries(params);
    delete exportParams.page;
    try {
      const data = await api('/api/search?' + params);
      if (seq !== state.searchSeq) return; // a newer search superseded this one
      state.results = data.items || [];
      state.resultLabel = '搜索：' + query;
      const ctx = {
        source:'search', isMovie: data.key === 'movies',
        itemKind: kindFromSearchKey(data.key),
        params: exportParams,
        pageSize: Number(exportParams.limit) || 30,
        pager: p => doSearch(p, exportParams),
      };
      renderResults(el.searchResults, state.results, state.resultLabel, ctx.isMovie, page, ctx);
    } catch (e) {
      if (seq === state.searchSeq) toast('搜索失败：' + e.message, true);
    }
  }

  function kindFromSearchKey(key) {
    return ({movies:'movie', lists:'list', actors:'actor', series:'series',
      makers:'maker', directors:'director', codes:'code'})[key] || 'movie';
  }

  // Advanced search sends only the fields the user actually filled. The server
  // drops empty values before forwarding upstream, so leaving a box blank never
  // narrows the result with an empty filter.
  async function doAdvancedSearch(page, fixedParams) {
    let params;
    if (fixedParams) {
      params = new URLSearchParams(fixedParams);
      params.set('page', String(page));
    } else {
      params = new URLSearchParams({ page: String(page) });
      const set = (ui, apiKey) => {
        const node = $(ui);
        if (node && String(node.value).trim() !== '') params.set(apiKey, String(node.value).trim());
      };
      set('advType', 'type'); set('advQ', 'q'); set('advQm', 'qm'); set('advSort', 'sort_by');
      set('advReleasedStart', 'released_start'); set('advReleasedEnd', 'released_end');
      set('advScoreMin', 'score_min'); set('advScoreMax', 'score_max');
      set('advActorIds', 'actor_ids'); set('advMakerId', 'maker_id');
      set('advSeriesId', 'series_id'); set('advDirectorId', 'director_id');
      set('advPublisherId', 'publisher_id'); set('advTagIds', 'tag_ids');
      set('advLimit', 'limit');
      [['advCanPlay','can_play'],['advDownloadable','downloadable'],['advCnsub','has_cnsub'],
       ['advSingle','is_single'],['advPreviewImages','has_preview_images'],
       ['advPreviewVideo','has_preview_video']].forEach(([ui, apiKey]) => {
        const node = $(ui);
        if (node && node.checked) params.set(apiKey, '1');
      });
    }
    const seq = ++state.searchSeq;
    const exportParams = Object.fromEntries(params);
    delete exportParams.page;
    try {
      const data = await api('/api/search/advanced?' + params);
      if (seq !== state.searchSeq) return;
      state.results = data.items || [];
      state.resultLabel = '高级搜索' + (params.get('q') ? '：' + params.get('q') : '');
      const ctx = {
        source: 'search', isMovie: true, itemKind: 'movie',
        params: exportParams,
        pageSize: Number(exportParams.limit) || 24,
        pager: p => doAdvancedSearch(p, exportParams),
      };
      renderResults(el.searchResults, state.results, state.resultLabel, true, page, ctx);
    } catch (e) {
      if (seq === state.searchSeq) toast('高级搜索失败：' + e.message, true);
    }
  }

  // Magnet search returns hash-based entries rather than movies, so it uses a
  // dedicated renderer with a copyable magnet:?xt=urn:btih: link per row.
  async function doMagnetSearch(page, fixedParams) {
    let params;
    if (fixedParams) {
      params = new URLSearchParams(fixedParams);
      params.set('page', String(page));
    } else {
      const q = $('magQ').value.trim();
      if (!q) { toast('请输入磁链关键词'); $('magQ').focus(); return; }
      params = new URLSearchParams({
        q, page: String(page), limit: String(parseInt($('magLimit').value, 10) || 24),
        sort_by: $('magSort').value || 'relevance',
      });
    }
    const seq = ++state.searchSeq;
    const exportParams = Object.fromEntries(params);
    delete exportParams.page;
    try {
      const data = await api('/api/search/magnet?' + params);
      if (seq !== state.searchSeq) return;
      renderMagnetSearchResults(el.searchResults, data.items || [], params.get('q') || '', page, p => doMagnetSearch(p, exportParams));
    } catch (e) {
      if (seq === state.searchSeq) toast('磁链搜索失败：' + e.message, true);
    }
  }

  function renderMagnetSearchResults(slot, items, query, page, pager) {
    slot.innerHTML = '';
    const card = document.createElement('div');
    card.className = 'card result-card';
    const head = document.createElement('div');
    head.className = 'result-head';
    const headText = document.createElement('div');
    const title = document.createElement('h2');
    title.textContent = '磁链搜索：' + query;
    const meta = document.createElement('p');
    meta.className = 'muted';
    meta.textContent = '共 ' + items.length + ' 条' + (page ? ' · 第 ' + page + ' 页' : '');
    headText.appendChild(title); headText.appendChild(meta);
    head.appendChild(headText);
    const actions = document.createElement('div');
    actions.className = 'actions';
    actions.appendChild(makeBtn('复制本页磁力', () => {
      const links = items.map(m => magnetUriOf(m)).filter(Boolean);
      if (!links.length) { toast('本页没有可复制的磁力', true); return; }
      navigator.clipboard.writeText(links.join('\n')).then(() => toast('已复制 ' + links.length + ' 条磁力'));
    }));
    head.appendChild(actions);
    card.appendChild(head);
    if (!items.length) {
      const empty = document.createElement('div');
      empty.className = 'empty';
      empty.textContent = '没有匹配的磁链，换个关键词试试';
      card.appendChild(empty); slot.appendChild(card); return;
    }
    const list = document.createElement('div');
    list.className = 'magnet-list';
    items.forEach(m => {
      const uri = magnetUriOf(m);
      const size = Number(m.size || 0);
      const sizeText = size ? (size >= 1024 ? (size / 1024).toFixed(1) + ' GB' : size + ' MB') : '';
      const when = text(m.created_at || '').replace('T', ' ').slice(0, 16);
      const metaBits = [sizeText, Number(m.files_count || 0) ? m.files_count + ' 个文件' : '', when].filter(Boolean).join(' · ');
      const div = document.createElement('div');
      div.className = 'magnet';
      const name = document.createElement('div');
      name.className = 'm-name';
      name.textContent = text(m.title || m.name || ('磁力 ' + text(m.id)));
      const metaLine = document.createElement('div');
      metaLine.className = 'm-meta';
      metaLine.textContent = metaBits;
      const code = document.createElement('code');
      code.textContent = uri || ('无可用 hash：' + text(m.hash));
      const ops = document.createElement('div');
      ops.className = 'm-ops';
      if (uri) ops.appendChild(makeBtn('复制磁力', () => navigator.clipboard.writeText(uri).then(() => toast('已复制')), 'link-btn'));
      div.appendChild(name); div.appendChild(metaLine); div.appendChild(code); div.appendChild(ops);
      list.appendChild(div);
    });
    card.appendChild(list);
    appendPager(card, { source: 'search', pager }, page, items.length);
    slot.appendChild(card);
  }

  function magnetUriOf(m) {
    const hash = text(m.hash || '').trim();
    if (!/^[A-Fa-f0-9]{40}$/.test(hash)) return '';
    return 'magnet:?xt=urn:btih:' + hash;
  }

  // ---------- Generic result renderer (all views share it) ----------
  // Display mode: 'list' (table) or 'wall' (poster grid). Persisted across reloads.
  function displayMode() { return state.displayMode || 'wall'; }
  // Empty-state copy differs per data source, so an empty page explains itself
  // instead of looking like a rendering failure.
  function emptyHintFor(source) {
    switch (source) {
      case 'user': return '该分类暂无内容（新账号或尚未收藏时为空）';
      case 'my-lists': return '还没有创建或收藏任何清单';
      case 'browse': return '当前筛选条件下没有结果，可更换区域或标签后重试';
      case 'rankings': return '该排行榜暂无数据';
      case 'top250': return '该年份或区域暂无 TOP250 数据';
      case 'list-movies': return '该清单暂无影片';
      case 'entity': return '该人物或系列下暂无影片';
      default: return '暂无结果';
    }
  }

  function renderResults(slot, items, label, isMovie, page, exportCtx) {
    slot.innerHTML = '';
    const card = document.createElement('div');
    card.className = 'card result-card';
    const head = document.createElement('div');
    head.className = 'result-head';
    // Built with DOM APIs instead of innerHTML: the label comes from upstream
    // data, so it must never be interpreted as markup.
    const headText = document.createElement('div');
    const title = document.createElement('h2');
    title.textContent = label;
    const meta = document.createElement('p');
    meta.className = 'muted';
    meta.textContent = '共 ' + items.length + ' 条' + (page ? ' · 第 ' + page + ' 页' : '');
    headText.appendChild(title);
    headText.appendChild(meta);
    head.appendChild(headText);
    const actions = document.createElement('div');
    actions.className = 'actions';
    // View mode toggle
    const modeWrap = document.createElement('div');
    modeWrap.className = 'view-toggle';
    [['wall','海报墙'],['list','列表']].forEach(([m, lbl]) => {
      const b = document.createElement('button');
      b.className = 'toggle-btn' + (displayMode() === m ? ' active' : '');
      b.textContent = lbl;
      b.addEventListener('click', () => {
        state.displayMode = m;
        localStorage.setItem('javdb_display_mode', m);
        renderResults(slot, items, label, isMovie, page, exportCtx);
      });
      modeWrap.appendChild(b);
    });
    actions.appendChild(modeWrap);
    // Pagination belongs to the data source that produced these results: each
    // caller supplies ctx.pager, so a drawer page never scrolls the search
    // results underneath it. Single-shot sources opt out entirely.
    // Pagination gets its own bar under the results (appendPager), so the header
    // keeps only the view toggle and the export buttons.
    const canPage = !(exportCtx && exportCtx.singlePage);
    // Page-scoped exports are named after what they cover. Inside a list drawer
    // the whole-list export belongs to the drawer's own bar above, so this grid
    // does not offer a second, differently-named "export everything".
    const listPage = !!(exportCtx && exportCtx.source === 'list-movies');
    actions.appendChild(makeBtn('本页 Excel', () => exportItems(items, label, isMovie, 'excel')));
    actions.appendChild(makeBtn('本页 TXT', () => exportItems(items, label, isMovie, 'txt')));
    if (exportCtx && exportCtx.source && !listPage) actions.appendChild(makeBtn('全部页 Excel（后台）', () => exportAll(exportCtx, label)));
    head.appendChild(actions);
    card.appendChild(head);

    if (!items.length) {
      const empty = document.createElement('div');
      empty.className = 'empty';
      empty.textContent = emptyHintFor(exportCtx && exportCtx.source);
      card.appendChild(empty);
      if (canPage && page) appendPager(card, exportCtx, page, 0);
      slot.appendChild(card); return;
    }

    if (displayMode() === 'wall') renderWall(card, items, isMovie, exportCtx);
    else renderTable(card, items, isMovie, exportCtx);
    // The pager knows the page size, so a short page marks the real last page and
    // the numbers stop at it instead of running off into empty pages.
    if (canPage && page) appendPager(card, exportCtx, page, items.length);
    slot.appendChild(card);
  }

  // Upstream returns no total count, so the pager shows the first page, a window
  // around the current one and a jump box. Once a short page has been seen the
  // exact last page is known and the numbers are capped there.
  function appendPager(card, ctx, page, count) {
    if (!ctx || typeof ctx.pager !== 'function') return;
    if (ctx.pageSize && count < ctx.pageSize) ctx.maxPage = Math.max(1, count === 0 ? page - 1 : page);
    const max = ctx.maxPage || 0;
    const bar = document.createElement('div');
    bar.className = 'pager';

    const add = (label, target, opts) => {
      const o = opts || {};
      const b = document.createElement('button');
      b.type = 'button';
      b.className = 'page-btn' + (o.active ? ' active' : '');
      b.textContent = label;
      if (o.active) b.setAttribute('aria-current', 'page');
      if (o.disabled) b.disabled = true;
      else b.addEventListener('click', () => gotoPage(ctx, target));
      bar.appendChild(b);
    };
    const gap = () => {
      const s = document.createElement('span');
      s.className = 'page-gap';
      s.textContent = '…';
      bar.appendChild(s);
    };

    add('‹', page - 1, { disabled: page <= 1 });
    const from = Math.max(1, page - 2);
    const to = max ? Math.min(max, page + 2) : page + 2;
    if (from > 1) { add('1', 1); if (from > 2) gap(); }
    for (let p = from; p <= to; p++) add(String(p), p, { active: p === page });
    if (max) { if (to < max - 1) gap(); if (to < max) add(String(max), max); }
    else gap();
    add('›', page + 1, { disabled: max ? page >= max : false });

    const jump = document.createElement('span');
    jump.className = 'pager-jump';
    const label = document.createElement('span');
    label.textContent = '跳至';
    const input = document.createElement('input');
    input.type = 'number';
    input.min = '1';
    input.placeholder = '页码';
    const go = document.createElement('button');
    go.type = 'button';
    go.className = 'page-btn';
    go.textContent = '跳转';
    const submit = () => {
      const p = parseInt(input.value, 10);
      if (!isFinite(p) || p < 1 || p === page) return;
      gotoPage(ctx, p);
    };
    go.addEventListener('click', submit);
    input.addEventListener('keydown', e => { if (e.key === 'Enter') { e.preventDefault(); submit(); } });
    jump.appendChild(label); jump.appendChild(input); jump.appendChild(go);
    bar.appendChild(jump);

    card.appendChild(bar);
  }

  function gotoPage(ctx, page) {
    if (ctx && typeof ctx.pager === 'function') { ctx.pager(page); return; }
    retryPage(page);
  }

  // Search results carry their own entity type; inferring it from fields alone
  // opened actors/codes as movies. Prefer the type the request asked for.
  function kindFor(item, ctx) {
    return (ctx && ctx.itemKind) || detectKind(item);
  }

  // Poster wall: responsive grid of cover cards. Items without artwork (lists,
  // actors, series…) fall back to a compact text card instead of an empty 3:4 box.
  function renderWall(card, items, isMovie, ctx) {
    const grid = document.createElement('div');
    grid.className = 'poster-wall';
    items.forEach(item => grid.appendChild(posterTile(item, kindFor(item, ctx))));
    card.appendChild(grid);
  }

  // One tile, shared by every poster wall (search, browse, feed), so a cover
  // looks and behaves the same wherever it shows up.
  function posterTile(item, kind) {
      const name = text(item.title || item.name || item.name_zht || item.number || item.code || '');
      const number = text(item.number || item.code || '');
      const cover = coverOf(item);
      const count = item.movies_count || item.videos_count;
      const tile = document.createElement('div');
      tile.className = 'poster-tile';
      // All text goes through textContent: upstream titles are untrusted, so
      // building markup from them would be an XSS vector.
      const meta = document.createElement('div');
      meta.className = 'poster-meta';
      if (number) {
        const n = document.createElement('span'); n.className = 'poster-number'; n.textContent = number;
        meta.appendChild(n);
      }
      if (cover) {
        const imgWrap = document.createElement('div');
        imgWrap.className = 'poster-img';
        const img = document.createElement('img');
        img.src = imgUrl(cover); img.alt = ''; img.loading = 'lazy'; img.referrerPolicy = 'no-referrer';
        img.addEventListener('error', () => imgWrap.classList.add('img-failed'));
        const fallback = document.createElement('div');
        fallback.className = 'poster-fallback'; fallback.textContent = '无封面';
        imgWrap.appendChild(img); imgWrap.appendChild(fallback);
        tile.appendChild(imgWrap);

        const info = document.createElement('div');
        info.className = 'poster-info';
        const title = document.createElement('div');
        title.className = 'poster-title'; title.title = name; title.textContent = name;
        if (item.magnets_count) {
          const m = document.createElement('span'); m.className = 'poster-magnet';
          m.textContent = '磁力 ' + item.magnets_count;
          meta.appendChild(m);
        }
        // Search and list rows carry a rating; showing it helps choosing between
        // covers that look equally interesting.
        if (item.score) {
          const s = document.createElement('span'); s.className = 'poster-score';
          s.textContent = '★ ' + text(item.score);
          meta.appendChild(s);
        }
        info.appendChild(title); info.appendChild(meta);
        tile.appendChild(info);
      } else {
        tile.classList.add('text-only');
        const textWrap = document.createElement('div');
        textWrap.className = 'poster-text';
        const kindTag = document.createElement('span');
        kindTag.className = 'poster-kind'; kindTag.textContent = kindLabel(kind);
        const title = document.createElement('span');
        title.className = 'poster-text-title'; title.title = name; title.textContent = name;
        // List rows (my lists, related lists) return size, views, collections
        // and a default flag; a single meta line keeps the tile compact.
        const sub = [];
        if (count) sub.push(count + ' 部');
        if (Number(item.views_count)) sub.push('浏览 ' + fmtNum(item.views_count));
        if (Number(item.collections_count)) sub.push('收藏 ' + fmtNum(item.collections_count));
        if (item.is_default) sub.push('默认');
        if (sub.length) {
          const c = document.createElement('span'); c.className = 'poster-magnet';
          c.textContent = sub.join(' · ');
          meta.appendChild(c);
        }
        textWrap.appendChild(kindTag); textWrap.appendChild(title); textWrap.appendChild(meta);
        tile.appendChild(textWrap);
      }
      // Keyboard users need a real focus target, not a click-only div.
      tile.tabIndex = 0;
      tile.setAttribute('role', 'button');
      tile.addEventListener('click', () => openEntityFromItem(item, kind));
      tile.addEventListener('keydown', e => {
        if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); openEntityFromItem(item, kind); }
      });
      return tile;
  }

  function renderTable(card, items, isMovie, ctx) {
    const wrap = document.createElement('div');
    wrap.className = 'table-wrap';
    const table = document.createElement('table');
    table.className = 'result-table';
    // Three columns, not eight. One column per field needed more width than the
    // 560px drawer has, so the action buttons spilled past the right edge and
    // "想看" could not be clicked. Everything secondary moved to a meta line
    // under the title, where it truncates instead of pushing its neighbours.
    table.innerHTML =
      '<colgroup><col class="c-cover"><col class="c-name"><col class="c-ops"></colgroup>' +
      '<thead><tr><th>封面</th><th>名称</th><th>操作</th></tr></thead>';
    const tbody = document.createElement('tbody');
    items.forEach(item => {
      const tr = document.createElement('tr');
      const name = text(item.title || item.name || item.name_zht || item.number || item.code || idOf(item));
      const number = text(item.number || item.code || '');
      const kind = kindFor(item, ctx);
      const cover = coverOf(item);

      const coverCell = document.createElement('td');
      coverCell.className = 'col-cover';
      if (cover) {
        // A button, not a bare img: the cover is focusable and has a label.
        const btn = document.createElement('button');
        btn.type = 'button';
        btn.className = 'thumb-btn';
        btn.title = '点击放大封面';
        btn.setAttribute('aria-label', '放大封面：' + name);
        btn.dataset.zoom = cover;
        btn.dataset.zoomTitle = name;
        const img = document.createElement('img');
        img.className = 'thumb';
        img.src = imgUrl(cover);
        img.alt = '';
        img.loading = 'lazy';
        img.referrerPolicy = 'no-referrer';
        img.addEventListener('error', () => img.remove());
        btn.appendChild(img);
        coverCell.appendChild(btn);
      }

      const nameCell = document.createElement('td');
      nameCell.className = 'col-name';
      const link = document.createElement('a');
      link.className = 'row-link';
      link.href = '#';
      link.title = name;
      link.textContent = name;
      link.addEventListener('click', e => { e.preventDefault(); openEntityFromItem(item, kind); });
      nameCell.appendChild(link);
      const meta = [];
      if (number) meta.push(number);
      if (kind) meta.push(kindLabel(kind));
      const date = text(item.release_date).slice(0, 10);
      if (date) meta.push(date);
      if (item.magnets_count) meta.push('磁力 ' + item.magnets_count);
      if (item.score) meta.push('★ ' + text(item.score));
      if (meta.length) {
        const sub = document.createElement('div');
        sub.className = 'row-meta';
        sub.textContent = meta.join(' · ');
        nameCell.appendChild(sub);
      }

      const opsCell = document.createElement('td');
      opsCell.className = 'col-ops';
      opsCell.appendChild(makeBtn('详情', () => openEntityFromItem(item, kind), 'link-btn'));
      if (isMovie) opsCell.appendChild(makeBtn('磁力', () => openEntityFromItem(item, 'movie', 'magnets'), 'link-btn'));
      if (state.authed && isMovie && idOf(item)) {
        opsCell.appendChild(makeBtn('已看', () => markMovie(idOf(item), 'watched'), 'link-btn'));
        opsCell.appendChild(makeBtn('想看', () => markMovie(idOf(item), 'want_watch'), 'link-btn'));
      }

      tr.appendChild(coverCell); tr.appendChild(nameCell); tr.appendChild(opsCell);
      tbody.appendChild(tr);
    });
    table.appendChild(tbody); wrap.appendChild(table); card.appendChild(wrap);
  }
  function makeBtn(label, fn, cls) {
    const b = document.createElement('button');
    b.className = cls || 'btn ghost small'; b.textContent = label; b.addEventListener('click', fn); return b;
  }
  function detectKind(item) {
    if (item.number) return 'movie';
    const t = text(item.type || '').toLowerCase();
    if (['actor','series','maker','director','code','list'].includes(t)) return t;
    if (item.movies_count !== undefined || item.description !== undefined) return 'list';
    return 'movie';
  }
  function kindLabel(k) {
    return ({movie:'影片',actor:'演员',series:'系列',maker:'片商',director:'导演',code:'番号',list:'清单'})[k] || k;
  }
  function retryPage(page) {
    if (state.view === 'search') doSearch(page);
    else if (state.view === 'discover' && el.browseControls.classList.contains('hidden') === false) doBrowse(page);
  }

  // ---------- Entity viewer with navigation stack ----------
  function openEntity(kind, id, title, tab) {
    state.stack.push({kind, id, title, tab});
    state.current = {kind, id, title, tab};
    renderViewer();
  }
  function back() {
    state.stack.pop();
    state.current = state.stack[state.stack.length-1] || null;
    state.drawerSeq++; // drop any in-flight response for the view we left
    if (state.current) renderViewer(); else closeViewer();
  }
  function closeViewer() {
    state.drawerSeq++;
    el.drawer.classList.add('hidden'); el.overlay.classList.add('hidden');
    state.current = null; state.stack = [];
  }
  $('closeDrawer').addEventListener('click', closeViewer);
  el.overlay.addEventListener('click', closeViewer);
  el.backBtn.addEventListener('click', back);

  // The viewer opens as a side panel but can expand to the whole window and
  // shrink back. The choice is remembered so reopening a detail keeps the same
  // reading mode instead of snapping back to the narrow column every time.
  const DRAWER_WIDE_KEY = 'javdb_drawer_full';
  function setDrawerWide(on) {
    el.drawer.classList.toggle('drawer-full', on);
    if (el.drawerWide) {
      el.drawerWide.textContent = on ? '⤡' : '⤢';
      el.drawerWide.title = on ? '缩回侧边' : '全屏';
      el.drawerWide.setAttribute('aria-pressed', on ? 'true' : 'false');
    }
    try { localStorage.setItem(DRAWER_WIDE_KEY, on ? '1' : '0'); } catch (_) { /* private mode */ }
  }
  if (el.drawerWide) {
    el.drawerWide.addEventListener('click', () => setDrawerWide(!el.drawer.classList.contains('drawer-full')));
  }
  try { if (localStorage.getItem(DRAWER_WIDE_KEY) === '1') setDrawerWide(true); } catch (_) { /* private mode */ }

  document.addEventListener('keydown', e => {
    if (e.key !== 'Escape') return;
    // The image viewer sits on top of everything, so it closes first.
    if (el.imgViewer && !el.imgViewer.classList.contains('hidden')) { closeImageViewer(); return; }
    if (!el.drawer.classList.contains('hidden')) closeViewer();
    else { $('authModal').classList.add('hidden'); resetLoginCaptcha(); }
  });
  if (el.imgViewerClose) el.imgViewerClose.addEventListener('click', closeImageViewer);
  if (el.imgViewer) el.imgViewer.addEventListener('click', e => {
    // Clicking the backdrop or the picture itself dismisses it; the caption and
    // the close button keep their own behaviour.
    if (e.target === el.imgViewer || e.target === el.imgViewerImg) closeImageViewer();
  });

  // Every drawer open/back/close bumps the generation; only the response that
  // belongs to the current generation may render content or bind actions.
  function drawerActive(seq, cur) {
    return seq === state.drawerSeq && state.current === cur;
  }

  function renderViewer() {
    const cur = state.current;
    if (!cur) return;
    el.drawer.classList.remove('hidden'); el.overlay.classList.remove('hidden');
    el.backBtn.disabled = state.stack.length <= 1;
    el.drawerTitle.textContent = cur.title || kindLabel(cur.kind);
    el.drawerBody.innerHTML = '<p class="muted">加载中…</p>';
    const seq = ++state.drawerSeq;
    if (cur.kind === 'movie') {
      // The row-level magnet button opens this drawer for magnets only: the full
      // detail is one click away, and repeating it here buries the list.
      if (cur.tab === 'magnets') renderMagnetsOnly(cur, seq);
      else loadMovie(cur, seq);
    }
    else if (cur.kind === 'list') loadList(cur, seq);
    else loadEntity(cur, seq);
  }

  // Magnet-only view: a short hint line plus the same magnet rows (name, size,
  // subtitle flags, copy button) the detail page uses.
  function renderMagnetsOnly(cur, seq) {
    el.drawerBody.innerHTML =
      '<div class="magnets-only"><p class="export-note">仅显示磁力链接，点「复制」即可粘贴到下载工具。</p>' +
      '<div id="vMagnets"><p class="muted">加载中…</p></div></div>';
    loadMagnets(cur.id, seq, $('vMagnets'));
  }

  function openEntityFromItem(item, kind, tab) {
    const id = idOf(item);
    const title = text(item.title || item.name || item.name_zht || item.number || item.code || '');
    if (kind === 'list' && id) openEntity('list', id, title);
    else if (kind === 'movie' && id) openEntity('movie', id, title, tab);
    else if (id) openEntity(kind, id, title);
    else toast('该条目没有可用 ID', true);
  }

  async function loadMovie(cur, seq) {
    try {
      const detail = await api('/api/detail?id=' + encodeURIComponent(cur.id));
      if (!drawerActive(seq, cur)) return;
      const cover = detail.cover_url || detail.thumb_url || detail.cover || detail.image;
      const fields = [['番号',detail.number],['标题',detail.title],['原标题',detail.origin_title],
        ['发行日期',detail.release_date],['时长',detail.duration],['评分',detail.score],
        ['片商',detail.maker_name],['系列',detail.series_name],['导演',detail.director_name],
        ['发行商',detail.publisher_name],['播放源',detail.play_sources],
        ['演员',detail.actors],['标签',detail.tags],['简介',detail.summary]];
      let html = cover ? '<img class="cover" src="'+esc(imgUrl(text(cover)))+'" alt="cover" data-zoom="'+esc(text(cover))+'" data-zoom-title="'+esc(text(detail.title||detail.number||''))+'" referrerpolicy="no-referrer" onerror="this.style.display=\'none\'">' : '';
      // Flags and counters ship with the detail payload but were never rendered:
      // a one-line badge row and a small stat strip surface them without pushing
      // the fields table down.
      const zoneLabel = ({0:'有码',1:'无码',2:'欧美',3:'FC2'})[detail.type];
      const previewUrl = detail.preview_video_url ? safeHttpUrl(detail.preview_video_url) : '';
      const badges = [];
      if (detail.can_play) badges.push(['可播放','ok','']);
      if (detail.has_cnsub) badges.push(['中文字幕','sub','']);
      if (zoneLabel) badges.push([zoneLabel,'','']);
      if (previewUrl) badges.push(['预览视频','info',previewUrl]);
      if (badges.length) {
        html += '<div class="badge-row">' + badges.map(([tone, cls, href]) => {
          const cls2 = 'badge' + (cls ? ' badge-'+cls : '');
          return href
            ? '<a class="'+cls2+' badge-link" href="'+esc(href)+'" target="_blank" rel="noopener noreferrer">'+esc(tone)+' ↗</a>'
            : '<span class="'+cls2+'">'+esc(tone)+'</span>';
        }).join('') + '</div>';
      }
      const stats = [['想看',detail.want_watch_count],['看过',detail.watched_count],
        ['评论',detail.comments_count],['磁力',detail.magnets_count]]
        .map(([k,v]) => [k, fmtNum(v)]).filter(pair => pair[1]);
      if (stats.length) {
        html += '<div class="stat-row">' + stats.map(([k,v]) =>
          '<div class="stat"><span class="stat-value">'+esc(v)+'</span><span class="stat-label">'+esc(k)+'</span></div>').join('') + '</div>';
      }
      const ranks = Array.isArray(detail.top_rankings) ? detail.top_rankings : [];
      if (ranks.length) {
        html += '<div class="rank-row">' + ranks.map(r =>
          '<span class="rank-chip">'+esc(text(r.title||'榜单'))+' · 第 '+esc(String(r.ranking||'-'))+' 名</span>').join('') + '</div>';
      }
      // Preview images gallery (large_url preferred, fallback thumb_url).
      const previews = detail.preview_images || [];
      const previewUrls = previews.map(p => {
        if (typeof p === 'string') return p;
        return (p && (p.large_url || p.thumb_url || p.url)) || '';
      }).filter(Boolean);
      if (previewUrls.length) {
        html += '<h3 class="section-title">预览图</h3><div class="preview-gallery">';
        previewUrls.forEach((u, i) => {
          html += '<img src="'+esc(imgUrl(u))+'" alt="preview" loading="lazy" referrerpolicy="no-referrer" data-zoom="'+esc(u)+'" data-zoom-title="预览图 '+(i+1)+' / '+previewUrls.length+'" onerror="this.style.display=\'none\'">';
        });
        html += '</div>';
      }
      html += '<div class="mark-actions">';
      if (state.authed) {
        html += '<button class="btn ghost small" data-mark="watched">标记已看</button>' +
                '<button class="btn ghost small" data-mark="want_watch">标记想看</button>' +
                '<button class="btn ghost small" data-mark="unmark">取消标记</button>';
      } else html += '<span class="muted">登录后可标记影片</span>';
      html += '</div><dl class="detail-grid">';
      fields.forEach(([k,v]) => { html += '<dt>'+esc(k)+'</dt><dd>'+esc(fmt(v))+'</dd>'; });
      html += '<dt>内部 ID</dt><dd>'+esc(cur.id)+'</dd></dl>';
      html += '<h3 class="section-title">相关清单</h3><div id="vRelated">加载中…</div>';
      html += '<h3 class="section-title">关联实体</h3><div id="vLinked">加载中…</div>';
      html += '<h3 class="section-title">相关影片</h3><div id="vRelatedMovies">加载中…</div>';
      html += '<h3 class="section-title">磁力链接 <span class="section-count">'+esc(String(detail.magnets_count||0))+'</span></h3><div id="vMagnets">加载中…</div>';
      html += '<h3 class="section-title">资源</h3><div id="vAssets">加载中…</div>';
      html += '<h3 class="section-title">评论 <span class="section-count">'+esc(fmtNum(detail.comments_count)||'0')+'</span></h3><div id="vComments">加载中…</div>';
      el.drawerBody.innerHTML = html;
      el.drawerBody.querySelectorAll('[data-mark]').forEach(b => b.addEventListener('click', () => {
        const s = b.dataset.mark;
        if (s === 'unmark') unmarkMovie(cur.id); else markMovie(cur.id, s);
      }));
      loadMovieSections(cur.id, seq);
    } catch (e) {
      if (drawerActive(seq, cur)) el.drawerBody.innerHTML = '<p class="status">加载失败：'+esc(e.message)+'</p>';
    }
  }

  function fmt(v) {
    if (v === null || v === undefined) return '-';
    if (Array.isArray(v)) return v.map(x => (x && typeof x === 'object') ? text(x.name||x.title||x.id) : text(x)).join(', ');
    if (typeof v === 'object') return text(v.name||v.title||v.id||JSON.stringify(v));
    return text(v);
  }

  // Counts on a detail page run into the tens of thousands, so they are shown
  // as 4.1万 rather than a six-digit number that breaks the row.
  function fmtNum(v) {
    const n = Number(v);
    if (!isFinite(n) || n <= 0) return '';
    if (n >= 10000) {
      const w = n / 10000;
      return (w >= 10 ? w.toFixed(0) : w.toFixed(1).replace(/\.0$/, '')) + '万';
    }
    return String(n);
  }

  async function loadMovieSections(id, seq) {
    loadRelated(id, seq);
    loadMagnets(id, seq);
    loadComments(id, seq);
    loadAssets(id, seq);
    loadLinked(id, seq);
    loadRelatedMovies(id, seq);
  }

  async function loadRelatedMovies(id, seq) {
    const box = $('vRelatedMovies'); if (!box) return;
    try {
      const d = await api('/api/detail?id='+encodeURIComponent(id));
      if (seq !== state.drawerSeq) return;
      const movies = d.relative_movies || d.actor_movies || [];
      if (!movies.length) { box.innerHTML='<p class="muted">暂无相关影片</p>'; return; }
      box.innerHTML = '';
      movies.forEach(m => {
        const name = text(m.number||m.title||m.id);
        // A native button keeps these reachable by keyboard.
        const chip = document.createElement('button'); chip.className='linked-chip'; chip.type='button';
        chip.textContent = name;
        chip.addEventListener('click', () => openEntity('movie', text(m.id), name));
        box.appendChild(chip);
      });
    } catch (e) { box.innerHTML='<p class="muted">加载失败</p>'; }
  }

  async function loadRelated(id, seq) {
    const box = $('vRelated'); if (!box) return;
    try {
      const data = await api('/api/related-lists?id='+encodeURIComponent(id)+'&limit=30');
      if (seq !== state.drawerSeq) return;
      const items = data.items || [];
      if (!items.length) { box.innerHTML = '<p class="muted">暂无相关清单</p>'; return; }
      box.innerHTML = '';
      items.forEach(l => {
        const b = document.createElement('button'); b.className = 'list-card';
        // A list row can carry its size, views and collections; they make the
        // difference between two similarly named lists visible at a glance.
        const parts = [(l.movies_count||0)+' 部'];
        if (Number(l.views_count)) parts.push('浏览 '+fmtNum(l.views_count));
        if (Number(l.collections_count)) parts.push('收藏 '+fmtNum(l.collections_count));
        const badge = l.is_default ? '<span class="badge badge-ok badge-sm">默认</span>' : '';
        b.innerHTML = '<span class="list-name">'+esc(text(l.name||l.title||l.name_zht||'清单'))+badge+'</span>'+
          '<span class="list-meta">'+esc(parts.join(' · '))+' →</span>';
        b.addEventListener('click', () => openEntity('list', text(l.id), text(l.name||l.title||l.name_zht||'清单')));
        box.appendChild(b);
      });
    } catch (e) { box.innerHTML = '<p class="muted">加载失败：'+esc(e.message)+'</p>'; }
  }

  async function loadLinked(id, seq) {
    const box = $('vLinked'); if (!box) return;
    try {
      const detail = await api('/api/detail?id='+encodeURIComponent(id));
      if (seq !== state.drawerSeq) return;
      const chips = [];
      (detail.actors||[]).forEach(a => chips.push(['actor', text(a.id), text(a.name||a.name_zht||a.id)]));
      if (detail.series_id) chips.push(['series', text(detail.series_id), text(detail.series_name||detail.series_id)]);
      if (detail.maker_id) chips.push(['maker', text(detail.maker_id), text(detail.maker_name||detail.maker_id)]);
      if (detail.director_id) chips.push(['director', text(detail.director_id), text(detail.director_name||detail.director_id)]);
      if (detail.publisher_id) chips.push(['maker', text(detail.publisher_id), text(detail.publisher_name||detail.publisher_id)]);
      if (detail.number_letter) chips.push(['code', text(detail.number_letter), text(detail.number_letter)]);
      box.innerHTML = chips.map(([kind,eid,name]) =>
        '<button type="button" class="linked-chip" data-kind="'+kind+'" data-id="'+esc(eid)+'">'+esc(kindLabel(kind))+'：'+esc(name)+'</button>').join('') || '<p class="muted">暂无关联实体</p>';
      box.querySelectorAll('.linked-chip').forEach(c => c.addEventListener('click', () =>
        openEntity(c.dataset.kind, c.dataset.id, c.textContent)));
    } catch (e) { box.innerHTML = '<p class="muted">加载失败</p>'; }
  }

  async function loadMagnets(id, seq, host) {
    const box = host || $('vMagnets'); if (!box) return;
    try {
      const data = await api('/api/magnets?id='+encodeURIComponent(id));
      if (seq !== state.drawerSeq) return;
      const items = data.items||[], uris = data.uris||[];
      if (!items.length) { box.innerHTML='<p class="muted">暂无磁力链接</p>'; return; }
      box.innerHTML = '';
      uris.forEach((uri,i) => {
        const m = items[i]||{}, size = Number(m.size||0);
        const div = document.createElement('div'); div.className='magnet';
        // The payload also carries file count, upload date and a PikPak save
        // link; showing them turns a bare hash into something you can judge
        // before copying.
        const sizeText = size ? (size >= 1024 ? (size/1024).toFixed(1)+' GB' : size+' MB') : '';
        const files = Number(m.files_count||0);
        const when = text(m.created_at||'').replace('T',' ').slice(0,10);
        const meta = [sizeText, m.cnsub?'中文字幕':'', m.hd?'HD':'',
          files?files+' 个文件':'', when].filter(Boolean).join(' · ');
        div.innerHTML = '<div class="m-name">'+esc(text(m.name||m.title||('磁力 '+(i+1))))+'</div>' +
          '<div class="m-meta">'+esc(meta)+'</div>' +
          '<code>'+esc(uri)+'</code>';
        const ops = document.createElement('div');
        ops.className = 'm-ops';
        ops.appendChild(makeBtn('复制磁力', () => navigator.clipboard.writeText(uri).then(()=>toast('已复制')), 'link-btn'));
        const pak = m.pikpak_url ? safeHttpUrl(m.pikpak_url) : '';
        if (pak) {
          const a = document.createElement('a');
          a.className = 'link-btn';
          a.href = pak;
          a.target = '_blank';
          a.rel = 'noopener noreferrer';
          a.textContent = '存到 PikPak';
          ops.appendChild(a);
        }
        div.appendChild(ops);
        box.appendChild(div);
      });
    } catch (e) { box.innerHTML='<p class="muted">加载失败：'+esc(e.message)+'</p>'; }
  }

  async function loadAssets(id, seq) {
    const box = $('vAssets'); if (!box) return;
    try {
      const data = await api('/api/assets?id='+encodeURIComponent(id));
      if (seq !== state.drawerSeq) return;
      const items = data.items||[];
      if (!items.length) { box.innerHTML='<p class="muted">暂无资源</p>'; return; }
      // Upstream asset URLs are untrusted: only http(s) may become a link, so a
      // javascript: payload cannot execute in this origin.
      box.innerHTML = items.map(a => {
        const href = safeHttpUrl(a.url);
        const open = href ? ' · <a class="row-link" href="'+esc(href)+'" target="_blank" rel="noopener noreferrer">打开</a>' : '';
        return '<div class="comment">'+esc(a.type)+open+'</div>';
      }).join('');
    } catch (e) { box.innerHTML='<p class="muted">加载失败</p>'; }
  }

  // Returns an absolute http(s) URL or '' when the input is not safe to link.
  function safeHttpUrl(raw) {
    const s = text(raw).trim();
    if (!s) return '';
    try {
      const u = new URL(s, location.origin);
      if (u.protocol === 'http:' || u.protocol === 'https:') return u.href;
    } catch (_) { /* not a URL */ }
    return '';
  }

  async function loadComments(id, seq) {
    const box = $('vComments'); if (!box) return;
    try {
      const data = await api('/api/comments?id='+encodeURIComponent(id));
      if (seq !== state.drawerSeq) return;
      const items = data.items||[];
      if (!items.length) { box.innerHTML='<p class="muted">暂无评论</p>'; return; }
      // Author, score and date form one header line; the text gets its own block
      // so a long nickname cannot squeeze the body into a narrow column.
      box.innerHTML = items.map(c => {
        const user = text(c.username || c.user || '匿名');
        const body = text(c.content || '');
        const when = text(c.created_at || '').replace('T', ' ').slice(0, 16);
        const status = text(c.status_title || '');
        const score = Math.max(0, Math.min(5, Number(c.score) || 0));
        const likes = Number(c.likes_count) || 0;
        const stars = score ? '<span class="comment-score" title="评分 '+score+'/5">'+'★'.repeat(score)+'☆'.repeat(5-score)+'</span>' : '';
        return '<div class="comment">' +
          '<div class="comment-head"><span class="comment-user">'+esc(user)+'</span>' +
            (status ? '<span class="comment-status">'+esc(status)+'</span>' : '') +
            stars + '<span class="comment-time">'+esc(when)+'</span></div>' +
          '<div class="comment-body">'+esc(body)+'</div>' +
          (likes ? '<div class="comment-foot"><span class="comment-likes">♥ '+likes+'</span></div>' : '') +
        '</div>';
      }).join('');
    } catch (e) { box.innerHTML='<p class="muted">加载失败</p>'; }
  }

  async function loadList(cur, seq) {
    try {
      const info = await api('/api/list-info?id='+encodeURIComponent(cur.id));
      if (!drawerActive(seq, cur)) return;
      const list = info.list || info;
      // A list opened by ID starts with a placeholder title; adopt the real name
      // so the drawer header and export filenames stay readable.
      const realName = text(list.name||list.title||list.name_zht||'');
      if (realName && (!cur.title || cur.title === '清单 '+cur.id)) {
        cur.title = realName;
        el.drawerTitle.textContent = realName;
      }
      let html = '<dl class="detail-grid">';
      [['名称',list.name||list.title||list.name_zht],['描述',list.description],['影片数',list.movies_count],['浏览数',list.views_count],['收藏数',list.collections_count||list.collects_count]].forEach(([k,v]) => {
        html += '<dt>'+esc(k)+'</dt><dd>'+esc(fmt(v))+'</dd>';
      });
      html += '<dt>清单 ID</dt><dd>'+esc(cur.id)+'</dd></dl>';
      // Export scope is spelled out once, above the buttons: these cover the
      // whole list and run in the background, unlike the per-page buttons in
      // the movie grid below, which only cover what is on screen.
      html += '<div class="export-block"><div class="export-note">整个清单 · 后台任务，完成后在「任务」页下载</div>'+
              '<div class="actions" id="listExportBar"></div></div><div id="vListMovies">加载中…</div>';
      el.drawerBody.innerHTML = html;
      $('listExportBar').appendChild(makeBtn('影片清单 Excel', () => exportListAll(cur)));
      // No edition in the label: the crawl keeps every edition and the choice is
      // made when the TXT is downloaded from the task card.
      $('listExportBar').appendChild(makeBtn('磁力清单 Excel + TXT', () => exportMagnetsReport(cur)));
      await loadListPage(cur, 1);
    } catch (e) {
      if (drawerActive(seq, cur)) el.drawerBody.innerHTML = '<p class="status">加载失败：'+esc(e.message)+'</p>';
    }
  }

  // One page of a list, with its own pager so the drawer's buttons never scroll
  // the search results behind it.
  async function loadListPage(cur, page) {
    const box = $('vListMovies'); if (!box) return;
    try {
      const res = await api('/api/list-movies?id='+encodeURIComponent(cur.id)+'&page='+page+'&limit=50');
      if (state.current !== cur) return;
      state.results = res.items||[]; state.resultLabel = '清单：'+cur.title;
      const ctx = {
        source:'list-movies', isMovie:true, itemKind:'movie',
        params:{id:cur.id, kind:'list'},
        pageSize: 50,
        pager: p => loadListPage(cur, p),
      };
      renderResults(box, state.results, state.resultLabel, true, page, ctx);
    } catch (e) { box.innerHTML = '<p class="status">加载失败：'+esc(e.message)+'</p>'; }
  }

  async function loadEntity(cur, seq) {
    try {
      const data = await api('/api/entity?kind='+encodeURIComponent(cur.kind)+'&ref='+encodeURIComponent(cur.id)+'&page=1&limit=30');
      if (!drawerActive(seq, cur)) return;
      const d = data.detail||{};
      let html = '<dl class="detail-grid">';
      [['名称',d.name||d.name_zht||d.title],['ID',data.id],['简介',d.description||d.intro],['影片数',d.movies_count||d.videos_count]].forEach(([k,v]) => {
        html += '<dt>'+esc(k)+'</dt><dd>'+esc(fmt(v))+'</dd>';
      });
      html += '</dl><div id="vEntityMovies"></div>';
      el.drawerBody.innerHTML = html;
      renderEntityPage(cur, data.items||[], 1);
    } catch (e) {
      if (drawerActive(seq, cur)) el.drawerBody.innerHTML = '<p class="status">加载失败：'+esc(e.message)+'</p>';
    }
  }

  async function loadEntityPage(cur, page) {
    try {
      const data = await api('/api/entity?kind='+encodeURIComponent(cur.kind)+'&ref='+encodeURIComponent(cur.id)+'&page='+page+'&limit=30');
      if (state.current !== cur) return;
      renderEntityPage(cur, data.items||[], page);
    } catch (e) { toast('加载失败：'+e.message, true); }
  }

  function renderEntityPage(cur, items, page) {
    const box = $('vEntityMovies'); if (!box) return;
    state.results = items; state.resultLabel = kindLabel(cur.kind)+'：'+cur.title;
    const ctx = {
      source:'entity', isMovie:true, itemKind:'movie',
      params:{id:cur.id, kind:cur.kind},
      pageSize: 30,
      pager: p => loadEntityPage(cur, p),
    };
    renderResults(box, state.results, state.resultLabel, true, page, ctx);
  }

  async function markMovie(id, status) {
    try { await post('/api/mark', {id, status}); toast(status==='watched'?'已标记为看过':'已标记为想看'); }
    catch (e) { toast('标记失败：'+e.message, true); }
  }
  async function unmarkMovie(id) {
    try { await post('/api/unmark', {id}); toast('已取消标记'); }
    catch (e) { toast('取消失败：'+e.message, true); }
  }

  // ---------- Discover ----------
  // Each sub-tab owns its own query and result, so switching back must reload
  // rather than leave the previous tab's rows (and export context) in place.
  function activateDiscoverTab(v) {
    document.querySelectorAll('.subtab[data-discover]').forEach(b => b.classList.toggle('active', b.dataset.discover === v));
    el.feedControls.classList.toggle('hidden', v !== 'feed');
    el.browseControls.classList.toggle('hidden', v !== 'browse');
    el.rankingsControls.classList.toggle('hidden', v !== 'rankings');
    el.top250Controls.classList.toggle('hidden', v !== 'top250');
  }
  function activeDiscoverTab() {
    return document.querySelector('.subtab[data-discover].active')?.dataset.discover || 'feed';
  }
  function loadDiscoverTab(v) {
    if (v === 'feed') loadFeed();
    else if (v === 'rankings') doRankings();
    else if (v === 'top250') doTop250();
    else { loadTagOptions(); doBrowse(1); }
  }
  document.querySelectorAll('.subtab[data-discover]').forEach(btn => btn.addEventListener('click', () => {
    const v = btn.dataset.discover;
    activateDiscoverTab(v);
    loadDiscoverTab(v);
  }));
  $('browseBtn').addEventListener('click', () => doBrowse(1));
  $('rankBtn').addEventListener('click', () => doRankings());
  $('topBtn').addEventListener('click', () => doTop250());

  // ---------- Recommendation feed ----------
  // One row per upstream view. Every row is a single one-page read with a fixed
  // sort, so the whole feed costs about as much as opening the browse tab a few
  // times, and the server keeps each section for ten minutes.
  const FEED_SECTIONS = [
    { id:'latest',   title:'最近更新',  note:'按更新时间取全站最新上架', kind:'latest' },
    { id:'release',  title:'最新发布',  note:'按发行日期倒序', sort:'release' },
    { id:'score',    title:'高分推荐',  note:'用户评分最高的一批', sort:'score' },
    { id:'hit',      title:'热门',      note:'近期点击最多', sort:'hit' },
    { id:'watched',  title:'大家都在看', note:'被标记为已看最多', sort:'watched_count' },
    { id:'update',   title:'信息补全',  note:'资料或资源最近有补充', sort:'update' },
    { id:'ranking',  title:'本周排行',  note:'本周影片排行榜', ranking:true, period:'week' },
    { id:'reviews',  title:'热门短评',  note:'本周点赞较多的短评', kind:'reviews' },
  ];
  const FEED_LIMIT = 12;
  // The latest endpoint takes a numeric zone; the rest of the UI speaks names.
  const LATEST_ZONE_TYPE = { censored:'0', uncensored:'1', western:'2', fc2:'3' };

  // feedURL picks the endpoint for one row, so adding a feed kind never means
  // branching inside the request loop.
  function feedURL(sec, zone, force) {
    const params = new URLSearchParams({ limit: String(FEED_LIMIT) });
    let path = '/api/discover';
    if (sec.kind === 'latest') {
      path = '/api/latest';
      params.set('type', LATEST_ZONE_TYPE[zone] || 'all');
      params.set('filter_by', 'all');
      params.set('sort_by', 'update');
      params.set('page', '1');
    } else if (sec.kind === 'reviews') {
      path = '/api/reviews/hot';
      params.set('period', 'week');
      params.set('page', '1');
      params.set('limit', '8');
    } else {
      params.set('section', sec.id);
      params.set('zone', zone);
      if (sec.period) params.set('period', sec.period);
      if (force) params.set('refresh', 'true');
    }
    return path + '?' + params;
  }

  async function loadFeed(force) {
    const seq = ++state.feedSeq;
    const zone = (el.feedZone && el.feedZone.value) || 'censored';
    const slot = el.discoverResults;
    slot.innerHTML = '';
    const wrap = document.createElement('div');
    wrap.className = 'feed';
    slot.appendChild(wrap);
    // Headers and placeholders are built before any request starts, so rows fill
    // in without the page jumping around as each answer lands.
    const rows = FEED_SECTIONS.map(sec => {
      const card = document.createElement('div');
      card.className = 'card feed-section';
      const head = document.createElement('div');
      head.className = 'feed-head';
      const left = document.createElement('div');
      const h = document.createElement('h2'); h.textContent = sec.title;
      const note = document.createElement('p'); note.className = 'muted'; note.textContent = sec.note;
      left.appendChild(h); left.appendChild(note);
      // "查看更多" hands the row over to the tab that owns the full list instead
      // of growing a second pagination inside the feed.
      const more = document.createElement('button');
      more.className = 'btn ghost feed-more';
      more.textContent = '查看更多';
      more.disabled = true;
      more.addEventListener('click', () => openFeedMore(sec));
      head.appendChild(left);
      // Reviews have no list tab of their own, so the jump button would lie.
      if (sec.kind !== 'reviews') head.appendChild(more);
      const body = document.createElement('div');
      body.className = 'feed-body';
      body.appendChild(feedSkeleton());
      card.appendChild(head); card.appendChild(body);
      wrap.appendChild(card);
      return { sec, body, more };
    });

    // Rows are independent: one slow or failing section must not hold the rest.
    await Promise.all(rows.map(async row => {
      try {
        const data = await api(feedURL(row.sec, zone, force));
        if (seq !== state.feedSeq) return;
        if (row.sec.kind === 'reviews') renderReviewRow(row, data.items || []);
        else renderFeedRow(row, data.items || []);
      } catch (e) {
        if (seq !== state.feedSeq) return;
        renderFeedError(row, e.message);
      }
    }));
  }

  function feedSkeleton() {
    const grid = document.createElement('div');
    grid.className = 'poster-wall feed-skeleton';
    for (let i = 0; i < 12; i++) {
      const box = document.createElement('div');
      box.className = 'skeleton-tile';
      grid.appendChild(box);
    }
    return grid;
  }

  function renderFeedRow(row, items) {
    row.body.innerHTML = '';
    if (!items.length) {
      const empty = document.createElement('div');
      empty.className = 'empty';
      empty.textContent = '该区域暂时没有内容，换个区域或稍后再试';
      row.body.appendChild(empty);
      return;
    }
    const grid = document.createElement('div');
    grid.className = 'poster-wall';
    items.forEach(item => grid.appendChild(posterTile(item, 'movie')));
    row.body.appendChild(grid);
    row.more.disabled = false;
  }

  // Reviews are text, not posters: one row of compact cards, each linking to the
  // movie it belongs to. Kept separate from the poster renderer so a review
  // without artwork still reads well.
  function renderReviewRow(row, items) {
    row.body.innerHTML = '';
    if (!items.length) {
      const empty = document.createElement('div');
      empty.className = 'empty';
      empty.textContent = '暂时没有短评';
      row.body.appendChild(empty);
      return;
    }
    const list = document.createElement('div');
    list.className = 'review-list';
    items.forEach(rv => {
      const movie = rv.movie || {};
      const card = document.createElement('button');
      card.type = 'button';
      card.className = 'review-card';
      const thumb = document.createElement('img');
      thumb.className = 'review-thumb';
      thumb.loading = 'lazy';
      thumb.alt = '';
      thumb.src = movie.thumb_url || movie.cover_url || '';
      const body = document.createElement('div');
      body.className = 'review-body';
      const head = document.createElement('div');
      head.className = 'review-head';
      head.textContent = (movie.number ? movie.number + ' · ' : '') + (movie.title || '');
      const text = document.createElement('p');
      text.className = 'review-text';
      text.textContent = rv.content || '';
      const meta = document.createElement('div');
      meta.className = 'review-meta';
      meta.textContent = '赞 ' + (rv.likes_count || 0) + (rv.created_at ? ' · ' + String(rv.created_at).slice(0, 10) : '');
      body.appendChild(head); body.appendChild(text); body.appendChild(meta);
      card.appendChild(thumb); card.appendChild(body);
      if (movie.id) {
        card.addEventListener('click', () => openEntity('movie', movie.id, movie.number || movie.title || '影片'));
      } else {
        card.disabled = true;
      }
      list.appendChild(card);
    });
    row.body.appendChild(list);
  }

  // "手气不错" is a single random batch from upstream; it replaces the feed with
  // its own column so the result is not mixed into a fixed section.
  async function loadLucky() {
    const seq = ++state.feedSeq;
    const slot = el.discoverResults;
    slot.innerHTML = '';
    const wrap = document.createElement('div');
    wrap.className = 'card feed-section';
    const head = document.createElement('div');
    head.className = 'feed-head';
    const left = document.createElement('div');
    const h = document.createElement('h2'); h.textContent = '手气不错';
    const note = document.createElement('p'); note.className = 'muted'; note.textContent = '随机抽取的一批影片，再点一次换下一批';
    left.appendChild(h); left.appendChild(note);
    const again = document.createElement('button');
    again.className = 'btn ghost feed-more';
    again.textContent = '再来一批';
    again.addEventListener('click', () => loadLucky());
    head.appendChild(left); head.appendChild(again);
    const body = document.createElement('div');
    body.className = 'feed-body';
    body.appendChild(feedSkeleton());
    wrap.appendChild(head); wrap.appendChild(body);
    slot.appendChild(wrap);
    try {
      const data = await api('/api/lucky');
      if (seq !== state.feedSeq) return;
      const items = data.items || [];
      body.innerHTML = '';
      if (!items.length) {
        body.innerHTML = '<div class="empty">这次没有抽到内容，再试一次</div>';
        return;
      }
      const grid = document.createElement('div');
      grid.className = 'poster-wall';
      items.forEach(item => grid.appendChild(posterTile(item, 'movie')));
      body.appendChild(grid);
    } catch (e) {
      if (seq !== state.feedSeq) return;
      body.innerHTML = '';
      const box = document.createElement('div');
      box.className = 'feed-error';
      box.textContent = '加载失败：' + e.message;
      body.appendChild(box);
    }
  }

  function renderFeedError(row, message) {
    row.body.innerHTML = '';
    const box = document.createElement('div');
    box.className = 'feed-error';
    box.textContent = '加载失败：' + message;
    row.body.appendChild(box);
  }

  function openFeedMore(sec) {
    const zone = (el.feedZone && el.feedZone.value) || 'censored';
    if (sec.kind === 'reviews') return;
    if (sec.ranking) {
      activateDiscoverTab('rankings');
      el.rankKind.value = 'movies';
      el.rankZone.value = zone;
      el.rankPeriod.value = sec.period || 'week';
      doRankings();
      return;
    }
    if (sec.kind === 'latest') {
      activateDiscoverTab('browse');
      el.browseZone.value = zone;
      el.browseSort.value = 'update';
      el.browseTag.value = '';
      el.browseYear.value = '';
      el.browseMonth.value = '';
      tagsLoadedForZone = null;
      loadTagOptions();
      doBrowse(1);
      return;
    }
    activateDiscoverTab('browse');
    el.browseZone.value = zone;
    el.browseSort.value = sec.sort;
    el.browseTag.value = '';
    el.browseYear.value = '';
    el.browseMonth.value = '';
    tagsLoadedForZone = null;
    loadTagOptions();
    doBrowse(1);
  }

  if (el.feedZone) el.feedZone.addEventListener('change', () => loadFeed());
  if (el.feedRefresh) el.feedRefresh.addEventListener('click', () => loadFeed(true));
  if (el.feedLucky) el.feedLucky.addEventListener('click', () => loadLucky());

  // Tag discovery: the taxonomy endpoint already exists, so the browse form can
  // offer real tag names instead of requiring the user to know raw tag IDs.
  let tagsLoadedForZone = null;
  let tagsSeq = 0;
  async function loadTagOptions() {
    if (!el.browseTagSelect) return;
    const zone = el.browseZone.value || 'censored';
    if (tagsLoadedForZone === zone) return;
    // Tag options belong to one zone. A slower response for the previously
    // selected zone must not overwrite the selector now that another zone is
    // active, so every request carries a generation and only the newest wins.
    const seq = ++tagsSeq;
    tagsLoadedForZone = zone;
    try {
      const doc = await api('/api/tags?zone='+encodeURIComponent(zone));
      if (seq !== tagsSeq) return;
      const cats = doc.categories || [];
      const current = el.browseTag.value;
      el.browseTagSelect.innerHTML = '<option value="">全部标签</option>';
      cats.forEach(cat => {
        const group = document.createElement('optgroup');
        group.label = cat.name_zh || cat.name_en || cat.id;
        (cat.tags || []).forEach(t => {
          const opt = document.createElement('option');
          opt.value = t.id;
          opt.textContent = t.name_zh || t.name_en || t.id;
          if (t.id === current) opt.selected = true;
          group.appendChild(opt);
        });
        el.browseTagSelect.appendChild(group);
      });
    } catch (e) {
      if (seq === tagsSeq) tagsLoadedForZone = null; // retry on next attempt
    }
  }
  if (el.browseTagSelect) {
    el.browseTagSelect.addEventListener('change', () => {
      el.browseTag.value = el.browseTagSelect.value;
      doBrowse(1);
    });
  }
  if (el.browseZone) el.browseZone.addEventListener('change', () => { tagsLoadedForZone = null; loadTagOptions(); });

  function ensureBrowse() { activateDiscoverTab('browse'); loadTagOptions(); loadDiscoverTab('browse'); }
  function ensureRankings() { activateDiscoverTab('rankings'); loadDiscoverTab('rankings'); }

  async function doBrowse(page, fixed) {
    let params;
    if (fixed) {
      params = new URLSearchParams(fixed);
      params.set('page', String(page));
    } else {
      params = new URLSearchParams({page:String(page), limit:'30', zone:el.browseZone.value, sort:el.browseSort.value});
      if (el.browseTag.value) params.set('tag', el.browseTag.value);
      if (el.browseYear.value) params.set('year', el.browseYear.value);
      if (el.browseMonth.value) params.set('month', el.browseMonth.value);
    }
    const exportParams = Object.fromEntries(params);
    delete exportParams.page;
    delete exportParams.limit;
    const seq = ++state.browseSeq;
    try {
      const data = await api('/api/browse?'+params);
      if (seq !== state.browseSeq) return;
      state.results=data.items||[]; state.resultLabel='浏览结果';
      const ctx = {
        source:'browse', isMovie:true, itemKind:'movie', params:exportParams,
        pageSize: 30,
        pager: p => doBrowse(p, exportParams),
      };
      renderResults(el.discoverResults, state.results, state.resultLabel, true, page, ctx);
    } catch(e) {
      if (seq === state.browseSeq) toast('浏览失败：'+e.message,true);
    }
  }
  // Upstream refuses a ranking request without type/filter_by, so the zone is
  // part of the query rather than an optional extra. Actor rankings have no
  // zone at all, which is why the selector hides for that kind.
  function syncRankZoneVisibility() {
    if (el.rankZoneWrap) el.rankZoneWrap.classList.toggle('hidden', el.rankKind.value === 'actors');
  }
  function rankingQuery() {
    const kind = el.rankKind.value;
    const query = { kind, period: el.rankPeriod.value };
    if (kind !== 'actors') query.type = el.rankZone.value || 'censored';
    return query;
  }
  if (el.rankKind) el.rankKind.addEventListener('change', syncRankZoneVisibility);

  async function doRankings() {
    syncRankZoneVisibility();
    const query = rankingQuery();
    const params = new URLSearchParams(query);
    const seq = ++state.browseSeq;
    try {
      const data = await api('/api/rankings?'+params);
      if (seq !== state.browseSeq) return;
      const isMovie = data.kind==='movies';
      state.results=data.items||[]; state.resultLabel='排行榜 · '+(isMovie?'影片':kindLabel(data.kind));
      const ctx = { source:'rankings', isMovie, itemKind: isMovie?'movie':data.kind, params:query, singlePage:true };
      renderResults(el.discoverResults, state.results, state.resultLabel, isMovie, 1, ctx);
    } catch(e) {
      if (seq === state.browseSeq) toast('加载失败：'+e.message,true);
    }
  }
  async function doTop250(page, fixed) {
    page = page || 1;
    const query = fixed ? Object.assign({}, fixed) : {year:el.topYear.value, zone:el.topZone.value};
    const params = new URLSearchParams(query);
    params.set('page', String(page));
    const seq = ++state.browseSeq;
    try {
      const data = await api('/api/top250?'+params);
      if (seq !== state.browseSeq) return;
      state.results=data.items||[]; state.resultLabel='TOP250'+(page>1 ? ' · 第 '+page+' 页' : '');
      // TOP250 holds 250 entries behind a paged endpoint, so it needs the same
      // pager as search/browse instead of pretending one page is everything.
      const ctx = { source:'top250', isMovie:true, itemKind:'movie', params:query, pageSize:20, pager:p => doTop250(p, query) };
      renderResults(el.discoverResults, state.results, state.resultLabel, true, page, ctx);
    } catch(e) {
      if (seq === state.browseSeq) toast('加载失败：'+e.message,true);
    }
  }

  // ---------- Library ----------
  document.querySelectorAll('.subtab[data-library]').forEach(btn => btn.addEventListener('click', () => {
    document.querySelectorAll('.subtab[data-library]').forEach(b => b.classList.toggle('active', b===btn));
    loadLibrary(btn.dataset.library);
  }));
  const LIB_LABELS = { watched:'已看', want:'想看', recent:'最近浏览', actors:'演员收藏', series:'系列收藏',
    makers:'片商收藏', directors:'导演收藏', codes:'番号收藏', lists:'我的清单' };
  async function loadLibrary(kind) {
    if (!state.authed) {
      el.libraryHint.textContent = '登录后可使用已看、想看、最近、收藏和我的清单。';
      el.libraryResults.innerHTML = ''; return;
    }
    const seq = ++state.librarySeq;
    el.libraryHint.textContent = '加载中…';
    try {
      if (kind === 'lists') {
        const data = await api('/api/my-lists?page=1&limit=50');
        if (seq !== state.librarySeq) return; // another tab was selected meanwhile
        state.results=data.items||[]; state.resultLabel='我的清单';
        el.libraryResults.innerHTML='';
        renderResults(el.libraryResults, state.results, state.resultLabel, false, 1,
          {source:'my-lists', isMovie:false, itemKind:'list', params:{}, singlePage:true});
      } else {
        const data = await api('/api/user?kind='+encodeURIComponent(kind));
        if (seq !== state.librarySeq) return;
        const isMovie = ['watched','want','recent'].includes(kind);
        state.results=data.items||[]; state.resultLabel='我的库 · '+(LIB_LABELS[kind]||kind);
        el.libraryResults.innerHTML='';
        const ctx = {source:'user', isMovie, itemKind: isMovie?'movie':kind, params:{kind}, singlePage:true};
        renderResults(el.libraryResults, state.results, state.resultLabel, isMovie, 1, ctx);
      }
      if (seq === state.librarySeq) el.libraryHint.textContent = '';
    } catch(e) { if (seq === state.librarySeq) el.libraryHint.textContent = '加载失败：'+e.message; }
  }

  // ---------- Auth ----------
  async function syncAutoRelogin() {
    if (!el.autoRelogin) return;
    try {
      const cfg = await api('/api/config');
      el.autoRelogin.checked = !!cfg.auto_relogin;
    } catch (_) { /* config unavailable; leave unchecked */ }
  }
  let captchaModelTimer = null;
  async function syncCaptchaModel() {
    if (!el.captchaModelState) return;
    try {
      const m = await api('/api/models/captcha');
      const ready = m.ready || (m.installed && m.runtime_installed);
      if (m.installing) {
        el.captchaModelState.textContent = '验证码识别模型：正在下载，完成后可用来自动重登…';
        if (el.installCaptchaModel) { el.installCaptchaModel.classList.add('hidden'); el.installCaptchaModel.disabled = true; }
        if (!captchaModelTimer) captchaModelTimer = setTimeout(() => { captchaModelTimer = null; syncCaptchaModel(); }, 2500);
        return;
      }
      if (m.install_error) {
        el.captchaModelState.textContent = '验证码识别模型安装失败：' + m.install_error;
      } else if (ready) {
        el.captchaModelState.textContent = '验证码识别模型：已就绪（自动重登遇到验证码会本地识别，最多重试 ' + (m.max_retries ?? 5) + ' 次）';
      } else {
        el.captchaModelState.textContent = '验证码识别模型：未安装（首次自动重登时会自动下载，也可手动点击下载）';
      }
      if (el.installCaptchaModel) {
        el.installCaptchaModel.disabled = false;
        el.installCaptchaModel.classList.toggle('hidden', !!ready);
        el.installCaptchaModel.textContent = m.install_error ? '重试下载' : '下载识别模型';
      }
    } catch (e) {
      el.captchaModelState.textContent = '验证码识别模型：状态获取失败（' + e.message + '）';
    }
  }
  if (el.installCaptchaModel) {
    el.installCaptchaModel.addEventListener('click', async () => {
      el.installCaptchaModel.disabled = true;
      try {
        await post('/api/models/captcha/install', {});
        toast('已开始下载验证码识别模型与运行库');
        if (captchaModelTimer) { clearTimeout(captchaModelTimer); captchaModelTimer = null; }
        syncCaptchaModel();
      } catch (e) {
        el.installCaptchaModel.disabled = false;
        toast('启动下载失败：' + e.message, true);
      }
    });
  }
  if (el.autoRelogin) {
    el.autoRelogin.addEventListener('change', async () => {
      // Remember the state this click intended and lock the control while the
      // write is in flight. Reverting with "!checked" would flip the wrong way
      // when a second toggle lands before the first response.
      const target = el.autoRelogin.checked;
      el.autoRelogin.disabled = true;
      try {
        await post('/api/config', {key:'auto_relogin', value: target ? 'true' : 'false'});
        toast(target ? '已开启自动重新登录' : '已关闭自动重新登录');
      } catch (e) {
        el.autoRelogin.checked = !target;
        toast('设置失败：'+e.message, true);
      } finally {
        el.autoRelogin.disabled = false;
      }
    });
  }
  let captchaChallengeId = '';
  async function fetchLoginCaptcha() {
    const d = await post('/api/auth/captcha', {});
    captchaChallengeId = d.challenge_id || '';
    if (el.captchaImg) el.captchaImg.src = d.image || '';
    if (el.loginCaptcha) el.loginCaptcha.value = '';
    if (el.captchaBox) el.captchaBox.classList.remove('hidden');
    if (el.loginSubmit) el.loginSubmit.textContent = '登录';
    if (el.loginCaptcha) el.loginCaptcha.focus();
  }
  function resetLoginCaptcha() {
    captchaChallengeId = '';
    if (el.captchaBox) el.captchaBox.classList.add('hidden');
    if (el.captchaImg) el.captchaImg.src = '';
    if (el.loginCaptcha) el.loginCaptcha.value = '';
    if (el.loginSubmit) el.loginSubmit.textContent = '登录';
  }
  el.authBtn.addEventListener('click', () => { $('authModal').classList.remove('hidden'); resetLoginCaptcha(); refreshAuth(); syncAutoRelogin(); syncCaptchaModel(); });
  $('closeAuth').addEventListener('click', () => { $('authModal').classList.add('hidden'); resetLoginCaptcha(); });
  if (el.refreshCaptcha) el.refreshCaptcha.addEventListener('click', async () => {
    try { await fetchLoginCaptcha(); }
    catch(err) { toast('获取验证码失败：'+err.message, true); }
  });
  $('checkAuth').addEventListener('click', async () => {
    try { const d = await api('/api/auth/check'); toast(d.ok?'登录状态有效':('登录状态无效：'+(d.error||'')), !d.ok); }
    catch(e) { toast('检查失败：'+e.message,true); }
  });
  if (el.checkAllAuth) el.checkAllAuth.addEventListener('click', runBatchCheck);
  el.loginForm.addEventListener('submit', async e => {
    e.preventDefault();
    try {
      if (!captchaChallengeId || !el.loginCaptcha.value.trim()) {
        await fetchLoginCaptcha();
        toast('请输入验证码后登录');
        return;
      }
      await post('/api/auth/login/captcha', {
        challenge_id: captchaChallengeId,
        username: el.loginUser.value,
        password: el.loginPass.value,
        captcha: el.loginCaptcha.value.trim(),
        use: el.loginUse.checked,
      });
      toast('登录成功'); el.loginPass.value=''; resetLoginCaptcha();
      await refreshAuth(); switchView('library'); loadLibrary('watched');
    } catch(err) {
      resetLoginCaptcha();
      toast('登录失败：'+err.message,true);
    }
  });
  function renderAccounts() {
    if (!el.accountList) return;
    el.accountList.innerHTML = '';
    state.accounts.forEach(a => {
      const meta = accountStateMeta(a);
      const div = document.createElement('div'); div.className = 'account-item';
      const name = document.createElement('span');
      name.className = 'account-name';
      name.textContent = (a.is_default ? '★ ' : '') + esc(a.username || a.user_id);
      const badge = document.createElement('span');
      badge.className = 'account-badge ' + meta.cls;
      badge.textContent = meta.text;
      if (a.error) badge.title = a.error;
      if (a.checked_at) badge.title = (badge.title ? badge.title + '\n' : '') + '检测时间：' + a.checked_at.replace('T', ' ').slice(0, 19);
      const ops = document.createElement('span');
      ops.className = 'account-ops';
      ops.appendChild(makeBtn('检测', async () => {
        badge.className = 'account-badge warn'; badge.textContent = '检测中';
        try {
          const h = await post('/api/auth/check', { user_id: a.user_id });
          toast(h.state === 'invalid' ? ('账号无效：' + (h.error || '')) : (h.state === 'relogged' ? '令牌已自动刷新' : '账号有效'), h.state === 'invalid');
          await refreshAuth();
        } catch (e) { toast('检测失败：' + e.message, true); }
      }, 'link-btn'));
      if (!a.is_default) ops.appendChild(makeBtn('设为默认', async () => { await post('/api/auth/use', { user_id: a.user_id }); refreshAuth(); }, 'link-btn'));
      ops.appendChild(makeBtn('删除', async () => { await post('/api/auth/remove', { user_id: a.user_id }); refreshAuth(); }, 'link-btn danger'));
      const top = document.createElement('div');
      top.className = 'account-top';
      top.appendChild(name); top.appendChild(badge);
      div.appendChild(top); div.appendChild(ops);
      if (a.error) {
        const err = document.createElement('div');
        err.className = 'account-error';
        err.textContent = a.error;
        div.appendChild(err);
      }
      el.accountList.appendChild(div);
    });
    // Rotation is automatic: every account with a token shares the public
    // requests, which lowers the per-account request rate. Say so, otherwise a
    // user has no way to tell the feature is on.
    let note = state.authed ? '已登录 ' + state.accounts.length + ' 个账号' : '未登录。登录后可访问个人库与标记功能。';
    if (state.rotation > 1) {
      note += ' · 其中 ' + state.rotation + ' 个账号轮流承担搜索/详情/磁力等接口请求';
    } else if (state.authed && state.accounts.length === 1) {
      note += ' · 再登录一个账号即可让公开接口在账号间分流';
    }
    el.authStatus.textContent = note;
    if (el.accountSummary) {
      const s = state.accountSummary || {};
      const parts = [];
      if (s.valid) parts.push('有效 ' + s.valid);
      if (s.relogged) parts.push('已刷新 ' + s.relogged);
      if (s.invalid) parts.push('无效 ' + s.invalid);
      if (s.untested) parts.push('未检测 ' + s.untested);
      el.accountSummary.textContent = parts.length ? parts.join(' · ') : '';
    }
  }

  // ---------- Export ----------
  function movieCols() {
    return [['番号',m=>text(m.number)],['标题',m=>text(m.title)],['ID',m=>text(m.id)],
      ['发行日期',m=>text(m.release_date).slice(0,10)],['时长',m=>text(m.duration)],
      ['评分',m=>text(m.score)],['磁力数',m=>text(m.magnets_count)],['封面',m=>text(m.cover_url||'')]];
  }
  function entityCols() {
    return [['名称',m=>text(m.name||m.title||m.name_zht||m.number)],['ID',m=>text(m.id)],
      ['番号',m=>text(m.number)],['类型',m=>kindLabel(detectKind(m))],['影片数',m=>text(m.movies_count||m.videos_count||'')]];
  }
  function rowsFromItems(items, isMovie) {
    const cols = isMovie ? movieCols() : entityCols();
    const rows = [cols.map(c=>c[0])];
    items.forEach(m => rows.push(cols.map(c=>c[1](m))));
    return rows;
  }
  function exportItems(items, label, isMovie, format) {
    const rows = rowsFromItems(items, isMovie);
    const name = 'javdb-'+safeName(label);
    if (format==='excel') downloadWorkbook([{name:'Results', rows}], name+'.xls');
    else download(new Blob(['\ufeff'+rows.map(r=>r.join('\t')).join('\r\n')],{type:'text/plain;charset=utf-8'}),name+'.txt');
  }

  // All long exports run as background tasks so the UI stays responsive and
  // shows live progress in the Tasks page.
  async function createTask(type, title, params) {
    try {
      // Always attach the user-tunable window. The server clamps both bounds to
      // its safe floor, so even a crafted small value cannot bypass the limit.
      const p = Object.assign({}, params||{}, currentDelayParams());
      const t = await post('/api/tasks', { type, title, params: p });
      const [lo, hi] = delayRangeSec();
      const span = (lo === hi) ? (lo + ' 秒') : (lo + '–' + hi + ' 秒随机');
      toast('已创建任务：'+title+'（间隔 '+span+'，在「任务」页查看进度）');
      switchView('tasks');
      loadTasks();
      return t;
    } catch (e) { toast('创建任务失败：'+e.message, true); }
  }

  function exportAll(ctx, label) {
    const p = Object.assign({}, ctx.params||{}, {source:ctx.source, is_movie:ctx.isMovie?'true':'false', title:label});
    createTask('export-all', '导出全部 · '+label, p);
  }

  function exportListAll(cur) {
    createTask('crawl-movies', '清单全部影片 · ' + cur.title, {
      dimension: 'list', id: cur.id, title: cur.title, incremental: 'false',
    });
  }

  // One task builds the workbook; the plain TXT is generated on download so the
  // edition can be picked there. Nothing is saved automatically: the task card
  // offers both downloads, so a save dialog does not appear while the user is
  // doing something else.
  function exportMagnetsReport(cur) {
    createTask('crawl-magnets', '清单磁力 · ' + cur.title, {
      dimension: 'list', id: cur.id, title: cur.title,
      incremental: 'false',
    });
  }

  // ---------- Crawl form ----------
  // The form is built from the server's dimension registry: each dimension
  // declares its own params, so adding a data entry point needs no front-end
  // change beyond the registry entry itself.
  let crawlDims = [];
  const CRAWL_DIM_KEY = 'javdb_crawl_dimension';
  const CRAWL_PARAM_PREFIX = 'javdb_crawl_params_';

  async function loadCrawlDims() {
    if (!el.crawlDim) return;
    try {
      const data = await api('/api/crawl/dimensions');
      crawlDims = data.dimensions || [];
    } catch (e) {
      el.crawlHint.textContent = '采集维度加载失败：' + e.message;
      return;
    }
    const saved = localStorage.getItem(CRAWL_DIM_KEY) || 'list';
    el.crawlDim.innerHTML = '';
    crawlDims.forEach(d => {
      const opt = document.createElement('option');
      opt.value = d.id;
      opt.textContent = d.name;
      if (d.note) opt.title = d.note;
      el.crawlDim.appendChild(opt);
    });
    el.crawlDim.value = crawlDims.some(d => d.id === saved) ? saved : (crawlDims[0] && crawlDims[0].id) || 'list';
    renderCrawlParams();
    refreshCrawlScopeInfo();
  }

  function currentCrawlDim() {
    const id = el.crawlDim ? el.crawlDim.value : '';
    return crawlDims.find(d => d.id === id) || crawlDims[0] || null;
  }

  function crawlParamStore(id) {
    try { return JSON.parse(localStorage.getItem(CRAWL_PARAM_PREFIX + id) || '{}') || {}; }
    catch (_) { return {}; }
  }

  function renderCrawlParams() {
    const dim = currentCrawlDim();
    if (!el.crawlParams) return;
    el.crawlParams.innerHTML = '';
    if (!dim) return;
    const saved = crawlParamStore(dim.id);
    (dim.params || []).forEach(p => {
      const label = document.createElement('label');
      label.textContent = p.label + (p.required ? ' *' : '');
      let input;
      if (p.options && p.options.length) {
        input = document.createElement('select');
        p.options.forEach(o => {
          const opt = document.createElement('option');
          opt.value = o.value;
          opt.textContent = o.label;
          input.appendChild(opt);
        });
        const prefer = saved[p.key] !== undefined ? saved[p.key] : p.options[0].value;
        if (p.options.some(o => o.value === prefer)) input.value = prefer;
        input.addEventListener('change', saveCrawlParams);
      } else {
        input = document.createElement('input');
        input.type = 'text';
        input.placeholder = p.placeholder || '';
        input.value = saved[p.key] || '';
        input.addEventListener('input', saveCrawlParams);
      }
      input.id = 'crawl_p_' + p.key;
      input.dataset.paramKey = p.key;
      label.appendChild(input);
      el.crawlParams.appendChild(label);
    });
    const inc = localStorage.getItem('javdb_crawl_incremental');
    if (el.crawlIncremental && inc !== null) el.crawlIncremental.checked = inc !== 'false';
    el.crawlHint.textContent = (dim.note || '') + (dim.single ? ' · 该维度一次返回全部结果，不分页' : '') + (dim.personal ? ' · 使用当前登录账号的数据' : '');
    refreshCrawlScopeInfo();
  }

  function saveCrawlParams() {
    const dim = currentCrawlDim();
    if (!dim) return;
    const out = {};
    (dim.params || []).forEach(p => {
      const input = $('crawl_p_' + p.key);
      if (input) out[p.key] = input.value;
    });
    localStorage.setItem(CRAWL_PARAM_PREFIX + dim.id, JSON.stringify(out));
    localStorage.setItem(CRAWL_DIM_KEY, dim.id);
    refreshCrawlScopeInfo();
  }

  function crawlFormParams() {
    const dim = currentCrawlDim();
    if (!dim) return null;
    const p = { dimension: dim.id };
    (dim.params || []).forEach(param => {
      const input = $('crawl_p_' + param.key);
      if (input) p[param.key] = String(input.value || '').trim();
    });
    // The visible target name makes the task list readable; the server ignores
    // it for collection and scope purposes.
    const target = p.id || p.q || '';
    p.title = target || dim.name;
    p.incremental = el.crawlIncremental && !el.crawlIncremental.checked ? 'false' : 'true';
    const cap = parseInt(el.crawlPagesCap && el.crawlPagesCap.value, 10);
    if (isFinite(cap) && cap > 0) p.max_pages = String(cap);
    return p;
  }

  function missingCrawlParam(dim, p) {
    const miss = (dim.params || []).find(x => x.required && !String(p[x.key] || '').trim());
    return miss ? miss.label : '';
  }

  async function startCrawl(kind) {
    const dim = currentCrawlDim();
    const p = crawlFormParams();
    if (!dim || !p) { toast('采集维度尚未加载', true); return; }
    const miss = missingCrawlParam(dim, p);
    if (miss) { toast('请填写' + miss, true); return; }
    if (dim.personal && !state.authed) { toast('该维度需要先登录账号', true); return; }
    // No edition is sent: the run stores every magnet edition it finds, and the
    // version is chosen when the TXT is downloaded.
    const title = (kind === 'crawl-magnets' ? '采集磁力 · ' : '采集影片 · ') + dim.name + ' · ' + (p.title || '');
    await createTask(kind, title, p);
  }

  async function refreshCrawlScopeInfo() {
    if (!el.crawlScopeInfo) return;
    const dim = currentCrawlDim();
    if (!dim) return;
    try {
      const data = await api('/api/crawl/state');
      const scopes = (data.scopes || []).filter(s => s.dimension === dim.id);
      const items = scopes.reduce((n, s) => n + (s.items || 0), 0);
      const runs = scopes.reduce((n, s) => n + (s.runs || 0), 0);
      el.crawlScopeInfo.textContent = scopes.length
        ? ('该维度已记录 ' + items + ' 条增量数据（' + scopes.length + ' 个范围，累计 ' + runs + ' 次运行）；勾选「仅采集新增」时会跳过这些条目')
        : '该维度还没有增量记录，第一次采集会完整收集';
    } catch (_) { el.crawlScopeInfo.textContent = ''; }
  }

  async function resetCrawlScope() {
    const dim = currentCrawlDim();
    if (!dim) return;
    if (!window.confirm('清空「' + dim.name + '」的全部增量记录？下次采集会重新收集已采集过的条目。')) return;
    try {
      const r = await post('/api/crawl/reset', { dimension: dim.id });
      toast('已清空 ' + (r.cleared || 0) + ' 个范围的增量记录');
      refreshCrawlScopeInfo();
    } catch (e) { toast('清空失败：' + e.message, true); }
  }

  if (el.crawlDim) el.crawlDim.addEventListener('change', () => { saveCrawlParams(); renderCrawlParams(); });
  if (el.crawlIncremental) el.crawlIncremental.addEventListener('change', () => {
    localStorage.setItem('javdb_crawl_incremental', el.crawlIncremental.checked ? 'true' : 'false');
  });
  if (el.crawlMagnetsBtn) el.crawlMagnetsBtn.addEventListener('click', () => startCrawl('crawl-magnets'));
  if (el.crawlMoviesBtn) el.crawlMoviesBtn.addEventListener('click', () => startCrawl('crawl-movies'));
  if (el.crawlResetBtn) el.crawlResetBtn.addEventListener('click', resetCrawlScope);

  // ---------- Tasks page ----------
  async function loadTasks() {
    try {
      const data = await api('/api/tasks');
      renderTasks(data.tasks||[]);
    } catch (e) { el.taskList.innerHTML = '<p class="status">加载失败：'+esc(e.message)+'</p>'; }
  }
  // Detail panels are rebuilt on every poll, so keep the payload and the
  // "which tasks are expanded" state outside the DOM.
  const taskDetailCache = new Map();
  const openTaskDetails = new Set();

  function renderTasks(tasks) {
    if (!tasks.length) { el.taskList.innerHTML = '<p class="muted">暂无任务</p>'; return; }
    const active = tasks.some(t => t.status==='running'||t.status==='queued');
    // The list is rebuilt on every poll, so scroll offsets of open detail
    // tables have to be captured before the old nodes are discarded; otherwise
    // reading a long magnet table snaps back to the top every 1.5 seconds.
    const scrollState = new Map();
    el.taskList.querySelectorAll('.task-card').forEach(c => {
      const table = c.querySelector('.task-detail-table');
      if (table) scrollState.set(c.dataset.id, {top: table.scrollTop, left: table.scrollLeft});
    });
    el.taskList.innerHTML = '';
    tasks.forEach(t => {
      const card = document.createElement('div');
      card.className = 'task-card';
      card.dataset.id = t.id;
      const statusText = ({queued:'排队中',running:'进行中',done:'已完成',error:'失败',canceled:'已取消'})[t.status]||t.status;
      const pct = Math.max(0, Math.min(100, t.progress||0));
      let progressInner = '';
      if (t.status === 'done') progressInner = '<div class="task-progress done"><div class="task-progress-fill" style="width:100%"></div></div>';
      else if (t.status === 'error') progressInner = '<div class="task-progress error"><div class="task-progress-fill" style="width:100%"></div></div>';
      else progressInner = '<div class="task-progress"><div class="task-progress-fill" style="width:'+pct+'%"></div></div>';
      const countText = t.total ? (' · '+t.current+'/'+t.total) : '';
      const queueText = (t.status === 'queued' && t.queue_pos) ? (' · 排队第 '+t.queue_pos+' 位') : '';
      card.innerHTML =
        '<div class="task-head"><div class="task-title">'+esc(t.title)+' <span class="task-status status-'+esc(t.status)+'">'+statusText+'</span></div>'+
        '<span class="task-time">'+esc((t.created_at||'').replace('T',' ').slice(0,19))+'</span></div>'+
        progressInner+
        '<div class="task-msg">'+esc(t.message||'')+countText+queueText+'</div>'+
        (t.error ? '<div class="task-error">'+esc(t.error)+'</div>' : '')+
        '<div class="task-actions"></div>';
      const acts = card.querySelector('.task-actions');
      // Finished tasks hand their files over here; a magnet task produces both
      // an Excel report and a plain TXT, and neither is saved automatically.
      if (t.status === 'done') {
        // The keep type is chosen here, not at task creation: the task stored
        // every edition it found, so switching never needs another crawl. It
        // drives both the TXT list and the workbook's trailing link column.
        let sel = null;
        if (t.has_txt) {
          const pick = document.createElement('span');
          pick.className = 'task-txt-pick';
          sel = document.createElement('select');
          sel.className = 'task-prefer';
          [['ltx','LTX 优先'],['cnsub','中字优先'],['ed2k','ED2K 优先'],['max','主磁力优先']].forEach(([v,l]) => {
            const o = document.createElement('option'); o.value = v; o.textContent = l; sel.appendChild(o);
          });
          const savedPrefer = localStorage.getItem(PREFER_KEY);
          sel.value = PREFER_VALUES.indexOf(savedPrefer) >= 0 ? savedPrefer : 'max';
          sel.addEventListener('change', () => localStorage.setItem(PREFER_KEY, sel.value));
          const goTxt = () => {
            localStorage.setItem(PREFER_KEY, sel.value);
            window.location.href = '/api/tasks/'+encodeURIComponent(t.id)+'/download?fmt=txt&prefer='+encodeURIComponent(sel.value);
          };
          pick.appendChild(sel);
          pick.appendChild(makeBtn('下载 TXT', goTxt, 'btn ghost small'));
          acts.appendChild(pick);
          const hint = document.createElement('div');
          hint.className = 'task-hint';
          hint.textContent = '每部影片只保留一条链接：优先所选类型（LTX / 中字 / ED2K / 主磁力），该类型没有时回退主磁力，TXT 行数不会超过清单条目数；Excel 最后一列“保留链接”同规则。换类型直接重新下载即可，不用重跑任务。';
          card.insertBefore(hint, acts);
        }
        acts.insertBefore(makeBtn('下载 Excel 报告', () => {
          let url = '/api/tasks/'+encodeURIComponent(t.id)+'/download';
          if (sel) {
            localStorage.setItem(PREFER_KEY, sel.value);
            url += '?prefer='+encodeURIComponent(sel.value);
          }
          window.location.href = url;
        }, 'btn primary small'), acts.firstChild);
      }
      if (t.has_detail) acts.appendChild(makeBtn(openTaskDetails.has(t.id) ? '收起详情' : '查看详情', () => toggleTaskDetail(card, t), 'btn ghost small'));
      if (t.status === 'running' || t.status === 'queued') acts.appendChild(makeBtn('取消', async () => { await post('/api/tasks/'+encodeURIComponent(t.id)+'/cancel', {}); loadTasks(); }, 'btn ghost small'));
      if (t.status === 'error' || t.status === 'canceled') acts.appendChild(makeBtn('重试', async () => {
        try {
          await post('/api/tasks/'+encodeURIComponent(t.id)+'/retry', {});
          toast('已重新排队：'+t.title);
          loadTasks();
        } catch (e) { toast('重试失败：'+e.message, true); }
      }, 'btn ghost small'));
      if (t.status !== 'running' && t.status !== 'queued') acts.appendChild(makeBtn('删除', () => deleteTask(t.id, t.title), 'btn ghost small'));
      el.taskList.appendChild(card);
      if (openTaskDetails.has(t.id)) showTaskDetail(card, t, false, scrollState.get(t.id));
    });
    if (active && !taskPollTimer) startTaskPolling();
    if (!active) stopTaskPolling();
  }

  async function toggleTaskDetail(card, t) {
    if (openTaskDetails.has(t.id)) {
      openTaskDetails.delete(t.id);
      const box = card.querySelector('.task-detail');
      if (box) box.remove();
      // Re-label only the toggle button; other buttons keep their text.
      card.querySelectorAll('.task-actions button').forEach(b => { if (b.textContent === '收起详情') b.textContent = '查看详情'; });
      return;
    }
    openTaskDetails.add(t.id);
    showTaskDetail(card, t, true);
  }

  async function showTaskDetail(card, t, force, scroll) {
    let box = card.querySelector('.task-detail');
    if (box && !force) return;
    if (!box) {
      box = document.createElement('div');
      box.className = 'task-detail';
      card.appendChild(box);
    }
    card.querySelectorAll('.task-actions button').forEach(b => { if (b.textContent === '查看详情') b.textContent = '收起详情'; });
    let detail = taskDetailCache.get(t.id);
    if (!detail) {
      box.innerHTML = '<p class="muted">加载中…</p>';
      try {
        const data = await api('/api/tasks/'+encodeURIComponent(t.id)+'/detail');
        detail = data.detail;
        taskDetailCache.set(t.id, detail);
      } catch (e) { box.innerHTML = '<p class="task-error">加载失败：'+esc(e.message)+'</p>'; return; }
    }
    if (!detail) { box.innerHTML = '<p class="muted">该任务没有可查看的明细</p>'; return; }
    let html = '';
    if (detail.note) html += '<div class="task-detail-note">'+esc(detail.note)+'</div>';
    const cols = detail.columns || [];
    const rows = detail.rows || [];
    if (!rows.length) html += '<p class="muted">没有明细数据</p>';
    else {
      html += '<div class="task-detail-table"><table><thead><tr>'+
        cols.map(c => '<th>'+esc(c)+'</th>').join('')+'</tr></thead><tbody>'+
        rows.map(r => '<tr>'+cols.map((_,i) => '<td>'+esc(r[i] === undefined || r[i] === null ? '' : r[i])+'</td>').join('')+'</tr>').join('')+
        '</tbody></table></div>';
    }
    box.innerHTML = html;
    if (scroll) {
      const table = box.querySelector('.task-detail-table');
      if (table) { table.scrollTop = scroll.top; table.scrollLeft = scroll.left; }
    }
  }

  async function deleteTask(id, title) {
    try {
      await post('/api/tasks/'+encodeURIComponent(id)+'/delete', {});
      openTaskDetails.delete(id + '');
      taskDetailCache.delete(id);
      toast('已删除任务：'+title);
      loadTasks();
    } catch (e) { toast('删除失败：'+e.message, true); }
  }

  function startTaskPolling() {
    if (taskPollTimer) return;
    taskPollTimer = setInterval(() => { if (state.view === 'tasks') loadTasks(); else stopTaskPolling(); }, 1500);
  }
  function stopTaskPolling() {
    if (taskPollTimer) { clearInterval(taskPollTimer); taskPollTimer = null; }
  }

  $('refreshTasks').addEventListener('click', loadTasks);
  $('clearDoneTasks').addEventListener('click', async () => {
    try {
      const data = await api('/api/tasks');
      const done = (data.tasks||[]).filter(t => ['done','error','canceled'].includes(t.status));
      for (const t of done) {
        await post('/api/tasks/'+encodeURIComponent(t.id)+'/delete', {});
        openTaskDetails.delete(t.id);
        taskDetailCache.delete(t.id);
      }
      toast('已清除 '+done.length+' 个已结束的任务');
      loadTasks();
    } catch (e) { toast('操作失败：'+e.message, true); }
  });

  function chunkRows(rows, size, prefix) {
    if (rows.length <= size+1) return [{name:prefix, rows}];
    const header = rows[0], body = rows.slice(1), sheets = [];
    for (let i=0; i<body.length; i+=size) sheets.push({name:prefix+(sheets.length+1), rows:[header].concat(body.slice(i,i+size))});
    return sheets;
  }
  function downloadWorkbook(sheets, filename) {
    const x=s=>String(s===null||s===undefined?'':s).replace(/&/g,'&amp;').replace(/</g,'&lt;').replace(/>/g,'&gt;').replace(/"/g,'&quot;');
    const worksheets = sheets.map(sh =>
      '<Worksheet ss:Name="'+x(sh.name)+'"><Table>\n'+
      sh.rows.map(r=>'<Row>'+r.map(c=>'<Cell><Data ss:Type="String">'+x(c)+'</Data></Cell>').join('')+'</Row>').join('\n')+
      '\n</Table></Worksheet>').join('\n');
    const xml='<?xml version="1.0" encoding="UTF-8"?>\n<?mso-application progid="Excel.Sheet"?>\n'+
      '<Workbook xmlns="urn:schemas-microsoft-com:office:spreadsheet" xmlns:ss="urn:schemas-microsoft-com:office:spreadsheet">\n'+
      worksheets+'\n</Workbook>';
    download(new Blob(['\ufeff'+xml],{type:'application/vnd.ms-excel;charset=utf-8'}),filename);
  }
  function safeName(s){ return String(s||'export').replace(/[\\/:*?"<>|\s]/g,'_').slice(0,60); }
  function download(blob,filename){ const u=URL.createObjectURL(blob); const a=document.createElement('a'); a.href=u; a.download=filename; document.body.appendChild(a); a.click(); a.remove(); setTimeout(()=>URL.revokeObjectURL(u),1000); }

  // ---------- Live logs (Server-Sent Events) ----------
  let logSource = null;
  let logAutoScroll = true;
  // Highest seq already rendered. Every (re)connect replays the server's
  // backlog, so without this the same lines would be appended again — and push
  // older history out of the 800-line window.
  let logLastSeq = 0;
  const LOG_MAX_LINES = 800;
  // Kept separately from the DOM so level/keyword filters can re-render history
  // without asking the server again.
  const logEntries = [];

  function logMatches(e) {
    const level = el.logLevel ? el.logLevel.value : '';
    if (level && e.level !== level) return false;
    const q = el.logSearch ? el.logSearch.value.trim().toLowerCase() : '';
    if (q && String(e.msg || '').toLowerCase().indexOf(q) < 0) return false;
    return true;
  }

  function renderLogs() {
    if (!el.logPanel) return;
    el.logPanel.innerHTML = '';
    const shown = logEntries.filter(logMatches);
    if (!shown.length) {
      const empty = document.createElement('div');
      empty.className = 'log-empty';
      empty.textContent = logEntries.length ? '没有符合过滤条件的日志' : '暂无日志';
      el.logPanel.appendChild(empty);
    } else {
      shown.forEach(e => el.logPanel.appendChild(logLineNode(e)));
    }
    if (el.logCount) {
      el.logCount.textContent = '显示 ' + shown.length + ' / 共 ' + logEntries.length + ' 条';
    }
    if (logAutoScroll) el.logPanel.scrollTop = el.logPanel.scrollHeight;
  }

  function logLineNode(e) {
    const line = document.createElement('div');
    line.className = 'log-line' + (e.level === 'error' ? ' is-error' : '');
    line.innerHTML = '<span class="log-ts">' + esc(e.time) + '</span>' +
      '<span class="log-lv ' + esc(e.level || 'info') + '">' + esc(e.level || 'info') + '</span>' +
      '<span class="log-msg">' + esc(e.msg) + '</span>';
    return line;
  }

  function pushLogEntry(e) {
    logEntries.push(e);
    while (logEntries.length > LOG_MAX_LINES) logEntries.shift();
    if (!el.logPanel || !logMatches(e)) return;
    const empty = el.logPanel.querySelector('.log-empty');
    if (empty) empty.remove();
    if (logEntries.length > LOG_MAX_LINES + 1) renderLogs();
    else {
      el.logPanel.appendChild(logLineNode(e));
      while (el.logPanel.childElementCount > LOG_MAX_LINES) el.logPanel.removeChild(el.logPanel.firstElementChild);
    }
    if (el.logCount) el.logCount.textContent = '显示 ' + logEntries.filter(logMatches).length + ' / 共 ' + logEntries.length + ' 条';
    if (logAutoScroll) el.logPanel.scrollTop = el.logPanel.scrollHeight;
  }

  function startLogStream() {
    if (logSource || !window.EventSource) return;
    logSource = new EventSource('/api/logs/stream?backlog=200');
    logSource.onmessage = ev => {
      let entry;
      try { entry = JSON.parse(ev.data); } catch (_) { return; /* ignore bad frame */ }
      // Skip anything already shown: a replayed backlog after reconnect, or a
      // second connection created by leaving and re-entering the Logs page.
      if (entry.seq && entry.seq <= logLastSeq) return;
      if (entry.seq) logLastSeq = entry.seq;
      pushLogEntry(entry);
    };
    // EventSource reconnects on its own; the backlog replay is deduplicated above.
  }
  function stopLogStream() {
    if (logSource) { logSource.close(); logSource = null; }
  }

  if (el.logClear) el.logClear.addEventListener('click', async () => {
    try {
      // Clear the server ring as well: only hiding lines locally meant a reload
      // brought the whole history back.
      await post('/api/logs/clear', {});
      logEntries.length = 0;
      logLastSeq = 0;
      renderLogs();
      toast('日志已清空');
    } catch (e) { toast('清空失败：' + e.message, true); }
  });
  if (el.logPause) el.logPause.addEventListener('click', () => {
    logAutoScroll = !logAutoScroll;
    el.logPause.textContent = logAutoScroll ? '暂停滚动' : '继续滚动';
    if (logAutoScroll) el.logPanel.scrollTop = el.logPanel.scrollHeight;
  });
  if (el.logCopy) el.logCopy.addEventListener('click', async () => {
    const text = logEntries.filter(logMatches).map(e => e.time + ' [' + (e.level || 'info') + '] ' + e.msg).join('\n');
    try {
      await navigator.clipboard.writeText(text);
      toast('已复制 ' + logEntries.filter(logMatches).length + ' 行日志');
    } catch (_) {
      // Clipboard permission can be denied; fall back to a selection the user
      // can copy by hand instead of failing silently.
      const ta = document.createElement('textarea');
      ta.value = text;
      document.body.appendChild(ta);
      ta.select();
      document.execCommand('copy');
      ta.remove();
      toast('已复制日志');
    }
  });
  if (el.logLevel) el.logLevel.addEventListener('change', renderLogs);
  if (el.logSearch) {
    let logSearchTimer = null;
    el.logSearch.addEventListener('input', () => {
      clearTimeout(logSearchTimer);
      logSearchTimer = setTimeout(renderLogs, 150);
    });
  }
  // Scrolling up pauses auto-follow so reading history is not yanked away.
  if (el.logPanel) el.logPanel.addEventListener('scroll', () => {
    const nearBottom = el.logPanel.scrollHeight - el.logPanel.scrollTop - el.logPanel.clientHeight < 40;
    if (!nearBottom && logAutoScroll) { logAutoScroll = false; el.logPause.textContent = '继续滚动'; }
  });

  // ---------- Boot ----------
  initDelay();
  loadCrawlDims();
  state.displayMode = localStorage.getItem('javdb_display_mode') === 'list' ? 'list' : 'wall';
  loadOptions().then(() => {
    const params = new URLSearchParams(location.search);
    // Support shareable search links: ?q=keyword auto-runs a search once.
    const q = params.get('q');
    if (q) { el.q.value = q; doSearch(1); }
    // Support shareable list links: ?list=<id or full URL>.
    const listParam = params.get('list');
    if (listParam) {
      const id = parseListId(listParam);
      if (id) { el.listId.value = id; openEntity('list', id, '清单 ' + id); }
    }
    // Support shareable view links: ?view=discover opens that section directly,
    // the same way ?q and ?list open a search or a playlist.
    const viewParam = (params.get('view') || '').toLowerCase();
    if (['search','catalog','discover','library','rankings','tasks','logs'].indexOf(viewParam) >= 0) switchView(viewParam);
  });
  refreshAuth();
})();
