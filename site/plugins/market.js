/* SuperWork 插件市场 — 读取 ./index.json，渲染卡片、搜索、分类与详情弹层 */
(function () {
  'use strict';

  var CATS = { business: '业务场景', tool: '工具增强', data: '数据与知识', integration: '集成与连接', other: '其他' };
  var PERM_DESC = {
    'llm.chat': '调用模型对话（经内核 modelgw，计费与审计）',
    'doc.parse': '解析文档（PDF / DOCX / XLSX / PPTX 等）',
    'doc.render': '渲染 Word / Excel / PPT 报告',
    'storage': '读写对象存储（多租户前缀隔离）',
    'audit': '写审计日志'
  };

  var $ = function (s) { return document.querySelector(s); };
  var grid = $('#mk-grid'), stateEl = $('#mk-state'), countEl = $('#mk-count'), catsEl = $('#mk-cats');
  var statsEl = $('#mk-stats'), qInput = $('#mk-q'), toastEl = $('#mk-toast');
  var dlg = $('#mk-dialog'), dlgBody = $('#mk-dlg-body');
  var all = [], state = { q: '', cat: 'all' }, pubkey = '', meta = {}, toastTimer = 0;

  function esc(s) {
    return String(s == null ? '' : s).replace(/[&<>"']/g, function (c) {
      return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c];
    });
  }
  function safeUrl(u) {
    u = String(u || '');
    return /^https?:\/\//i.test(u) ? u : '';
  }
  function fmtSize(n) {
    if (!n || n < 1024) return (n || 0) + ' B';
    if (n < 1048576) return (n / 1024).toFixed(0) + ' KB';
    return (n / 1048576).toFixed(1) + ' MB';
  }
  function fmtDate(iso) {
    return iso ? String(iso).slice(0, 10) : '';
  }
  function catLabel(id) { return CATS[id] || id || '其他'; }

  function toast(msg) {
    toastEl.textContent = msg;
    toastEl.classList.add('is-on');
    clearTimeout(toastTimer);
    toastTimer = setTimeout(function () { toastEl.classList.remove('is-on'); }, 1800);
  }

  function showState(kind, html) {
    stateEl.hidden = false;
    stateEl.innerHTML = html;
    stateEl.dataset.kind = kind;
  }
  function clearState() { stateEl.hidden = true; stateEl.innerHTML = ''; }

  function matches(p) {
    if (state.cat !== 'all' && p.category !== state.cat) return false;
    var q = state.q.trim().toLowerCase();
    if (!q) return true;
    var hay = [p.title, p.description, p.author, p.key, catLabel(p.category)]
      .concat(p.tags || [], p.features || []).join(' ').toLowerCase();
    return q.split(/\s+/).every(function (t) { return hay.indexOf(t) !== -1; });
  }

  function cardHtml(p) {
    var pk = p.package || {};
    var shots = p.screenshots || [];
    var media = shots.length && safeUrl(shots[0])
      ? '<img src="' + esc(safeUrl(shots[0])) + '" alt="' + esc(p.title) + ' 界面截图" loading="lazy" width="1600" height="1000">'
      : '<div class="mk-media-ph" aria-hidden="true">' + esc(String(p.title || p.key || '?').slice(0, 1)) + '</div>';
    var perms = (p.permissions || []).map(function (x) { return '<li title="' + esc(PERM_DESC[x] || '插件声明的权限点') + '">' + esc(x) + '</li>'; }).join('');
    var dl = safeUrl(pk.mirror_url) || safeUrl(pk.url);
    var isMirror = !!safeUrl(pk.mirror_url);
    var metaBits = [esc(p.author || ''), esc(fmtSize(pk.size)), esc(fmtDate(pk.released_at)), esc(p.license || '')].filter(Boolean);
    return '' +
      '<article class="mk-card">' +
        '<div class="mk-media">' + media +
          (p.official ? '<span class="mk-badge">官方</span>' : '') +
          '<span class="mk-ver">v' + esc(p.version || '') + '</span>' +
        '</div>' +
        '<div class="mk-body">' +
          '<div class="mk-title-row"><h3>' + esc(p.title) + '</h3><span class="mk-cat-tag">' + esc(catLabel(p.category)) + '</span></div>' +
          '<p class="mk-desc">' + esc(p.description) + '</p>' +
          (perms ? '<ul class="mk-perms" aria-label="申请权限">' + perms + '</ul>' : '') +
          '<div class="mk-meta">' + metaBits.map(function (x) { return '<span>' + x + '</span>'; }).join('') + '</div>' +
          '<div class="mk-actions">' +
            (dl ? '<a class="mk-btn mk-btn-primary" href="' + esc(dl) + '"' + (isMirror ? ' download' : ' target="_blank" rel="noopener"') + '>' +
                  '<svg class="mk-ico" aria-hidden="true"><use href="#i-download"/></svg>下载 .swpkg</a>'
                : '<span class="mk-btn mk-btn-ghost">暂无安装包</span>') +
            '<button class="mk-btn mk-btn-ghost" type="button" data-detail="' + esc(p.key) + '">详情</button>' +
          '</div>' +
        '</div>' +
      '</article>';
  }

  function renderCats() {
    var counts = {};
    all.forEach(function (p) { counts[p.category] = (counts[p.category] || 0) + 1; });
    var ids = ['all'].concat(Object.keys(CATS).filter(function (k) { return counts[k]; }));
    if (ids.indexOf(state.cat) === -1) state.cat = 'all';
    catsEl.innerHTML = ids.map(function (id) {
      var n = id === 'all' ? all.length : counts[id];
      return '<button type="button" class="mk-cat-btn' + (state.cat === id ? ' is-on' : '') + '" data-cat="' + esc(id) + '" aria-pressed="' + (state.cat === id) + '">' +
        esc(id === 'all' ? '全部' : catLabel(id)) + '<em>' + n + '</em></button>';
    }).join('');
  }

  function renderList() {
    var list = all.filter(matches);
    if (!all.length) {
      grid.innerHTML = '';
      countEl.textContent = '';
      showState('empty', '<b>还没有已发布的插件</b>索引里暂时没有条目，稍后再来看看，或到 GitHub Releases 查看安装包。');
      return;
    }
    if (!list.length) {
      grid.innerHTML = '';
      countEl.textContent = '找到 0 个插件';
      showState('nomatch', '<b>没有匹配的插件</b>换个关键词，或者切回「全部」。<br><button class="mk-btn mk-btn-ghost mk-btn-sm" type="button" data-reset="1">清空筛选</button>');
      return;
    }
    clearState();
    grid.innerHTML = list.map(cardHtml).join('');
    countEl.textContent = (state.q.trim() || state.cat !== 'all')
      ? '找到 ' + list.length + ' 个插件（共 ' + all.length + ' 个）'
      : '共 ' + all.length + ' 个插件';
  }

  function renderStats() {
    var official = all.filter(function (p) { return p.official; }).length;
    var bits = [];
    if (official) bits.push('<span class="is-brand"><svg class="mk-ico" aria-hidden="true"><use href="#i-shield"/></svg>' + official + ' 个官方插件</span>');
    var community = all.length - official;
    if (community) bits.push('<span>' + community + ' 个社区插件</span>');
    if (official + community) bits.push('<span>共 ' + (official + community) + ' 个插件</span>');
    if (meta.updated_at) bits.push('<span>索引更新于 ' + esc(fmtDate(meta.updated_at)) + '</span>');
    if (pubkey) bits.push('<span>全部 ed25519 签名</span>');
    statsEl.innerHTML = bits.join('');
  }

  function detailHtml(p) {
    var pk = p.package || {};
    var shots = (p.screenshots || []).map(safeUrl).filter(Boolean);
    var feats = (p.features || []).map(function (f) {
      return '<li><svg class="mk-ico" aria-hidden="true"><use href="#i-check"/></svg><span>' + esc(f) + '</span></li>';
    }).join('');
    var perms = (p.permissions || []).map(function (x) {
      return '<li><code>' + esc(x) + '</code><span>' + esc(PERM_DESC[x] || '插件声明的权限点') + '</span></li>';
    }).join('');
    var url = safeUrl(pk.url), mirror = safeUrl(pk.mirror_url), src = safeUrl(p.source), home = safeUrl(p.homepage), authorUrl = safeUrl(p.author_url);
    var rows = [
      ['安装包', '<code>' + esc(pk.filename || '') + '</code>'],
      ['大小', esc(fmtSize(pk.size))],
      ['发布时间', esc(fmtDate(pk.released_at))],
      ['SHA-256', '<code class="mk-d-sha">' + esc(pk.sha256 || '') + '</code>' +
        (pk.sha256 ? '<button class="mk-d-copy" type="button" data-copy="' + esc(pk.sha256) + '"><svg class="mk-ico" aria-hidden="true"><use href="#i-copy"/></svg>复制</button>' : '')],
      ['许可证', esc(p.license || '')],
      ['作者', authorUrl ? '<a href="' + esc(authorUrl) + '" target="_blank" rel="noopener">' + esc(p.author) + '</a>' : esc(p.author || '')],
      ['内核版本', p.kernel_min ? '建议 ≥ ' + esc(p.kernel_min) + '（仅作提示，daemon 暂不强制校验）' : '未声明'],
      ['标签', (p.tags || []).map(function (t) { return '<span class="mk-cat-tag">' + esc(t) + '</span>'; }).join(' ') || '—']
    ].map(function (r) { return '<dt>' + r[0] + '</dt><dd>' + r[1] + '</dd>'; }).join('');
    var links = [];
    if (url) links.push('<a class="mk-btn mk-btn-ghost" href="' + esc(url) + '" target="_blank" rel="noopener"><svg class="mk-ico" aria-hidden="true"><use href="#i-github"/></svg>GitHub Release</a>');
    if (src) links.push('<a class="mk-btn mk-btn-ghost" href="' + esc(src) + '" target="_blank" rel="noopener"><svg class="mk-ico" aria-hidden="true"><use href="#i-external"/></svg>源码</a>');
    if (home) links.push('<a class="mk-btn mk-btn-ghost" href="' + esc(home) + '" target="_blank" rel="noopener"><svg class="mk-ico" aria-hidden="true"><use href="#i-external"/></svg>主页</a>');
    var dl = mirror || url;
    return '' +
      '<div class="mk-d-head">' +
        '<h2 id="mk-d-title">' + esc(p.title) + (p.official ? ' <span class="mk-badge" style="position:static;vertical-align:middle">官方</span>' : '') + '</h2>' +
        '<p class="mk-d-sub"><b>' + esc(p.key) + '</b> · v' + esc(p.version || '') + ' · ' + esc(catLabel(p.category)) + '</p>' +
      '</div>' +
      '<p class="mk-d-desc">' + esc(p.description) + '</p>' +
      (shots.length ? '<figure class="mk-d-shot"><img src="' + esc(shots[0]) + '" alt="' + esc(p.title) + ' 界面截图" loading="lazy"></figure>' : '') +
      (feats ? '<h3 class="mk-d-h">能做什么</h3><ul class="mk-d-feats">' + feats + '</ul>' : '') +
      (perms ? '<h3 class="mk-d-h">申请的权限</h3><ul class="mk-d-perms">' + perms + '</ul>' : '') +
      '<h3 class="mk-d-h">安装包</h3><dl class="mk-d-kv">' + rows + '</dl>' +
      '<div class="mk-d-note">安装方式：下载 <code>.swpkg</code> 后，由管理员在控制台「插件管理 → 安装插件」上传。部署端需先在 <code>PLUGIN_SIGNING_PUBKEY</code> 里追加市场公钥，否则 daemon 会拒绝该包。</div>' +
      '<div class="mk-d-actions">' +
        (dl ? '<a class="mk-btn mk-btn-primary" href="' + esc(dl) + '"' + (mirror ? ' download' : ' target="_blank" rel="noopener"') + '><svg class="mk-ico" aria-hidden="true"><use href="#i-download"/></svg>下载 .swpkg</a>' : '') +
        links.join('') +
      '</div>';
  }

  function openDetail(key) {
    var p = all.filter(function (x) { return x.key === key; })[0];
    if (!p) return;
    dlgBody.innerHTML = detailHtml(p);
    if (typeof dlg.showModal === 'function') dlg.showModal();
    else dlg.setAttribute('open', '');
  }
  function closeDetail() {
    if (dlg.open) { if (typeof dlg.close === 'function') dlg.close(); else dlg.removeAttribute('open'); }
  }

  function copyText(text) {
    text = String(text || '');
    if (navigator.clipboard && window.isSecureContext) {
      return navigator.clipboard.writeText(text).then(function () { return true; }, function () { return legacyCopy(text); });
    }
    return Promise.resolve(legacyCopy(text));
  }
  function legacyCopy(text) {
    var ta = document.createElement('textarea');
    ta.value = text; ta.setAttribute('readonly', ''); ta.style.position = 'fixed'; ta.style.opacity = '0';
    document.body.appendChild(ta); ta.select();
    var ok = false;
    try { ok = document.execCommand('copy'); } catch (e) { ok = false; }
    document.body.removeChild(ta);
    return ok;
  }

  /* events */
  qInput.addEventListener('input', function () { state.q = qInput.value; renderList(); });
  catsEl.addEventListener('click', function (e) {
    var btn = e.target.closest('[data-cat]');
    if (!btn) return;
    state.cat = btn.dataset.cat; renderCats(); renderList();
  });
  grid.addEventListener('click', function (e) {
    var btn = e.target.closest('[data-detail]');
    if (btn) openDetail(btn.dataset.detail);
  });
  stateEl.addEventListener('click', function (e) {
    if (e.target.closest('[data-reset]')) { state.q = ''; state.cat = 'all'; qInput.value = ''; renderCats(); renderList(); }
    if (e.target.closest('[data-retry]')) load();
  });
  document.addEventListener('click', function (e) {
    var c = e.target.closest('[data-copy]');
    if (!c) return;
    copyText(c.dataset.copy).then(function (ok) { toast(ok ? '已复制到剪贴板' : '复制失败，请手动选择文本复制'); });
  });
  $('#mk-copy-pub').addEventListener('click', function () {
    if (!pubkey) { toast('索引尚未加载，公钥暂不可用'); return; }
    copyText(pubkey).then(function (ok) { toast(ok ? '已复制市场公钥' : '复制失败，请手动选择文本复制'); });
  });
  $('#mk-dlg-close').addEventListener('click', closeDetail);
  dlg.addEventListener('click', function (e) { if (e.target === dlg) closeDetail(); });
  document.addEventListener('keydown', function (e) { if (e.key === 'Escape' && dlg.open) closeDetail(); });

  /* boot */
  function load() {
    showState('loading', '<b>正在加载市场索引…</b>');
    countEl.textContent = '';
    fetch('./index.json', { cache: 'no-cache' })
      .then(function (res) { if (!res.ok) throw new Error('HTTP ' + res.status); return res.json(); })
      .then(function (data) {
        all = Array.isArray(data.plugins) ? data.plugins : [];
        meta = data || {};
        pubkey = (data.signing && data.signing.pubkey) || '';
        if (pubkey) $('#mk-pubkey').textContent = pubkey;
        clearState();
        renderCats(); renderStats(); renderList();
      })
      .catch(function (err) {
        clearState();
        showState('error', '<b>市场索引加载失败</b>' + esc(err && err.message ? err.message : '网络错误') +
          '。可以刷新重试，或直接到 <a href="https://github.com/DionysusLabs-AI/superwork-plugins/releases" target="_blank" rel="noopener">GitHub Releases</a> 下载安装包。' +
          '<br><button class="mk-btn mk-btn-ghost mk-btn-sm" type="button" data-retry="1">重新加载</button>');
      });
  }
  load();
})();
