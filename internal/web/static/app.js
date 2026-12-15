/* 双人观影 — small progressive-enhancement script (no dependencies). */
(function () {
  'use strict';

  var body = document.body;
  var meta = document.querySelector('meta[name="csrf-token"]');
  var csrf = meta ? meta.getAttribute('content') : '';
  var tmdbKey = body.getAttribute('data-tmdb-key') || '';
  var mockMode = body.getAttribute('data-mock') === '1';

  var TMDB_API = 'https://api.themoviedb.org/3';
  var TMDB_IMG = 'https://image.tmdb.org/t/p/';

  /* Offline candidates: used when no TMDB key is configured or the API is
     unreachable, so the flow stays testable without outbound access. */
  var MOCK_MOVIES = [
    { id: 129, title: '千与千寻', original: '千と千尋の神隠し', year: '2001', director: '宫崎骏', poster: '/static/demo/poster-1.jpg' },
    { id: 496243, title: '寄生虫', original: '기생충', year: '2019', director: '奉俊昊', poster: '/static/demo/poster-2.jpg' },
    { id: 155, title: '蝙蝠侠：黑暗骑士', original: 'The Dark Knight', year: '2008', director: '克里斯托弗·诺兰', poster: '/static/demo/poster-3.jpg' },
    { id: 372058, title: '你的名字。', original: '君の名は。', year: '2016', director: '新海诚', poster: '/static/demo/poster-4.jpg' },
    { id: 120467, title: '布达佩斯大饭店', original: 'The Grand Budapest Hotel', year: '2014', director: '韦斯·安德森', poster: '/static/demo/poster-1.jpg' },
    { id: 641, title: '这个杀手不太冷', original: 'Léon', year: '1994', director: '吕克·贝松', poster: '/static/demo/poster-2.jpg' },
    { id: 274, title: '沉默的羔羊', original: 'The Silence of the Lambs', year: '1991', director: '乔纳森·戴米', poster: '/static/demo/poster-3.jpg' },
    { id: 680, title: '低俗小说', original: 'Pulp Fiction', year: '1994', director: '昆汀·塔伦蒂诺', poster: '/static/demo/poster-4.jpg' }
  ];

  function el(tag, className, text) {
    var node = document.createElement(tag);
    if (className) node.className = className;
    if (text != null) node.textContent = text;
    return node;
  }

  /* ---- bottom bar tabs ---- */
  var tabs = document.querySelectorAll('.tab');
  var panes = document.querySelectorAll('[data-pane]');

  function showTab(name, focus) {
    tabs.forEach(function (tab) {
      var on = tab.getAttribute('data-tab') === name;
      tab.classList.toggle('is-active', on);
      tab.setAttribute('aria-selected', on ? 'true' : 'false');
    });
    panes.forEach(function (pane) {
      pane.hidden = pane.getAttribute('data-pane') !== name;
    });
    if (focus && name === 'comment') {
      var ta = document.querySelector('.comment-form textarea');
      if (ta && window.matchMedia('(min-width: 861px)').matches) ta.focus();
    }
  }

  tabs.forEach(function (tab) {
    tab.addEventListener('click', function () {
      var name = tab.getAttribute('data-tab');
      if (name === 'add') {
        openDialog();
      }
      showTab(name, true);
    });
  });

  /* ---- add-movie sheet ---- */
  var dialog = document.getElementById('add-movie');
  var query = document.getElementById('movie-query');
  var hint = document.getElementById('search-hint');
  var list = document.getElementById('candidates');
  var form = document.getElementById('add-form');
  var preview = document.getElementById('selected-preview');
  var status = document.getElementById('add-status');
  var fileInput = document.getElementById('f-poster');
  var remoteInput = document.getElementById('f-remote');
  var dateInput = document.getElementById('f-date');
  var submitBtn = document.getElementById('confirm-add');

  var state = { selected: null, searchSeq: 0, posterFile: null, remoteURL: '' };
  var directorCache = {};

  function openDialog() {
    if (!dialog) return;
    if (typeof dialog.showModal === 'function') {
      if (!dialog.open) dialog.showModal();
    } else {
      dialog.setAttribute('open', '');
    }
    if (query) {
      window.setTimeout(function () { query.focus(); }, 60);
    }
  }

  document.querySelectorAll('[data-open-add]').forEach(function (btn) {
    btn.addEventListener('click', openDialog);
  });
  if (body.classList.contains('page-add') && dialog) {
    openDialog();
  }
  if (dialog) {
    dialog.addEventListener('close', function () {
      showTab('comment', false);
      if (state.selected) setStatus('');
    });
  }

  function setHint(text) {
    if (hint) hint.textContent = text || '';
  }

  function setStatus(text) {
    if (status) status.textContent = text || '';
  }

  function clearSelection() {
    state.selected = null;
    state.posterFile = null;
    state.remoteURL = '';
    if (form) form.hidden = true;
    if (preview) preview.textContent = '';
    if (fileInput) fileInput.value = '';
    if (remoteInput) remoteInput.value = '';
    setStatus('');
  }

  function renderCandidates(items) {
    if (!list) return;
    list.textContent = '';
    items.forEach(function (item) {
      var li = el('li');
      var btn = el('button', 'candidate');
      btn.type = 'button';

      var thumb;
      if (item.poster) {
        thumb = el('img');
        thumb.src = item.poster;
        thumb.alt = '';
        thumb.loading = 'lazy';
        thumb.width = 46;
        thumb.height = 69;
      } else {
        thumb = el('span', 'thumb-empty', (item.title || '?').slice(0, 1));
      }
      btn.appendChild(thumb);

      var text = el('span', 'candidate-text');
      text.appendChild(el('b', null, item.title + (item.year ? '（' + item.year + '）' : '')));
      var sub = el('small', null, item.director ? '导演 ' + item.director : (item.original || '导演信息获取中…'));
      sub.setAttribute('data-director-for', String(item.id));
      text.appendChild(sub);
      btn.appendChild(text);

      btn.addEventListener('click', function () {
        list.querySelectorAll('.candidate').forEach(function (n) { n.classList.remove('is-selected'); });
        btn.classList.add('is-selected');
        choose(item);
      });
      li.appendChild(btn);
      list.appendChild(li);
    });
    if (!items.length) {
      setHint('没有找到匹配的条目，换个写法试试。');
    } else {
      setHint('共 ' + items.length + ' 个候选，点一条以确认。');
    }
  }

  function choose(item) {
    state.selected = item;
    state.posterFile = null;
    state.remoteURL = '';
    if (fileInput) fileInput.value = '';
    if (remoteInput) remoteInput.value = '';

    document.getElementById('f-title').value = item.title || '';
    document.getElementById('f-year').value = item.year || '';
    document.getElementById('f-director').value = item.director || '';
    document.getElementById('f-tmdb').value = item.id ? String(item.id) : '';

    if (preview) {
      preview.textContent = '';
      if (item.poster) {
        var img = el('img');
        img.src = item.poster;
        img.alt = item.title + ' 海报';
        preview.appendChild(img);
      }
      var meta = el('span', 'meta');
      meta.appendChild(el('b', null, item.title));
      meta.appendChild(el('small', null, [item.year, item.director].filter(Boolean).join(' · ')));
      meta.appendChild(el('small', null, '正在准备海报…'));
      preview.appendChild(meta);
    }
    if (form) form.hidden = false;
    setStatus('');
    preparePoster(item);
  }

  function updatePreviewNote(text) {
    if (!preview) return;
    var metas = preview.querySelectorAll('.meta small');
    if (metas.length) {
      metas[metas.length - 1].textContent = text;
    }
  }

  /* Fetch the poster in the browser (server never talks to the internet).
     On failure we keep the remote URL, which the <img> loads directly. */
  function preparePoster(item) {
    if (!item.poster) {
      updatePreviewNote('无海报，将使用占位图');
      return;
    }
    var url = item.local ? item.poster : TMDB_IMG + 'w780' + item.posterPath;
    fetch(url, { mode: 'cors', credentials: 'omit' })
      .then(function (res) {
        if (!res.ok) throw new Error('HTTP ' + res.status);
        return res.blob();
      })
      .then(function (blob) {
        if (!/^image\//.test(blob.type)) throw new Error('not an image');
        var ext = blob.type === 'image/png' ? 'png' : blob.type === 'image/webp' ? 'webp' : 'jpg';
        var file = new File([blob], 'poster.' + ext, { type: blob.type });
        state.posterFile = file;
        try {
          var dt = new DataTransfer();
          dt.items.add(file);
          fileInput.files = dt.files;
        } catch (e) {
          /* older browsers: fall back to the remote reference below */
          state.posterFile = null;
        }
        updatePreviewNote('海报已就绪，保存时转换为 WebP');
        setStatus('');
      })
      .catch(function () {
        if (item.local) {
          updatePreviewNote('本地海报抓取失败，将使用占位图');
          return;
        }
        state.remoteURL = TMDB_IMG + 'w500' + item.posterPath;
        if (remoteInput) remoteInput.value = state.remoteURL;
        updatePreviewNote('抓图受 CORS/网络限制，改为直接引用远程海报');
        setStatus('海报未能上传，将保存远程图片地址。');
      });
  }

  /* ---- TMDB search ---- */
  function mockSearch(term) {
    var q = term.toLowerCase();
    return MOCK_MOVIES.filter(function (m) {
      return (m.title + ' ' + (m.original || '')).toLowerCase().indexOf(q) >= 0;
    }).slice(0, 8).map(function (m) {
      return {
        id: m.id, title: m.title, original: m.original, year: m.year,
        director: m.director, poster: m.poster, local: true
      };
    });
  }

  var inflight = null;

  function search(term) {
    if (mockMode) {
      renderCandidates(mockSearch(term));
      return;
    }
    if (inflight) inflight.abort();
    var controller = new AbortController();
    inflight = controller;

    var url = TMDB_API + '/search/movie?api_key=' + encodeURIComponent(tmdbKey) +
      '&language=zh-CN&include_adult=false&query=' + encodeURIComponent(term);

    setHint('搜索中…');
    fetch(url, { signal: controller.signal, headers: { Accept: 'application/json' } })
      .then(function (res) {
        if (!res.ok) throw new Error('HTTP ' + res.status);
        return res.json();
      })
      .then(function (data) {
        var items = (data.results || []).slice(0, 8).map(function (r) {
          return {
            id: r.id,
            title: r.title || r.original_title || '未命名',
            original: r.original_title || '',
            year: r.release_date ? r.release_date.slice(0, 4) : '',
            director: '',
            posterPath: r.poster_path || '',
            poster: r.poster_path ? TMDB_IMG + 'w500' + r.poster_path : '',
            local: false
          };
        });
        renderCandidates(items);
        loadDirectors(items);
      })
      .catch(function (err) {
        if (err && err.name === 'AbortError') return;
        setHint('联网搜索失败，已切换到离线示例数据。');
        renderCandidates(mockSearch(term));
      });
  }

  /* search/movie has no director field: fetch credits for the visible few. */
  function loadDirectors(items) {
    items.slice(0, 6).forEach(function (item) {
      if (!item.posterPath && !item.id) return;
      var cached = directorCache[item.id];
      if (cached) {
        applyDirector(item.id, cached);
        return;
      }
      var url = TMDB_API + '/movie/' + item.id + '/credits?api_key=' + encodeURIComponent(tmdbKey);
      fetch(url, { headers: { Accept: 'application/json' } })
        .then(function (res) { return res.ok ? res.json() : null; })
        .then(function (data) {
          if (!data || !data.crew) return;
          var names = data.crew.filter(function (c) { return c.job === 'Director'; })
            .map(function (c) { return c.name; });
          if (!names.length) return;
          var joined = names.join('、');
          directorCache[item.id] = joined;
          applyDirector(item.id, joined);
        })
        .catch(function () { /* keep the placeholder text */ });
    });
  }

  function applyDirector(id, name) {
    var node = document.querySelector('[data-director-for="' + id + '"]');
    if (node) node.textContent = '导演 ' + name;
    if (state.selected && state.selected.id === id) {
      state.selected.director = name;
      var input = document.getElementById('f-director');
      if (input) input.value = name;
    }
  }

  var debounce = 0;
  if (query) {
    query.addEventListener('input', function () {
      window.clearTimeout(debounce);
      var term = query.value.trim();
      if (!term) {
        if (list) list.textContent = '';
        setHint('');
        return;
      }
      debounce = window.setTimeout(function () { search(term); }, 320);
    });
    query.addEventListener('keydown', function (e) {
      if (e.key === 'Enter') {
        e.preventDefault();
        window.clearTimeout(debounce);
        var term = query.value.trim();
        if (term) search(term);
      }
    });
  }

  /* ---- create submit (fetch keeps the sheet open on errors) ---- */
  if (form) {
    form.addEventListener('submit', function (e) {
      if (!state.selected) {
        e.preventDefault();
        setStatus('请先选择一个候选条目。');
        return;
      }
      e.preventDefault();
      submitBtn.disabled = true;
      setStatus('正在保存…');
      fetch(form.action, {
        method: 'POST',
        body: new FormData(form),
        headers: { 'X-CSRF-Token': csrf },
        credentials: 'same-origin',
        redirect: 'follow'
      }).then(function (res) {
        if (res.ok || res.redirected) {
          window.location.href = res.url || '/';
          return;
        }
        return res.text().then(function (text) {
          setStatus((text || '保存失败，请重试。').trim());
          submitBtn.disabled = false;
        });
      }).catch(function () {
        setStatus('网络异常，保存失败。');
        submitBtn.disabled = false;
      });
    });
  }

  /* ---- comment composer ---- */
  var commentForm = document.querySelector('.comment-form');
  var commentArea = commentForm ? commentForm.querySelector('textarea') : null;

  function autosize() {
    if (!commentArea) return;
    commentArea.style.height = 'auto';
    commentArea.style.height = Math.min(commentArea.scrollHeight, 120) + 'px';
  }

  if (commentArea) {
    commentArea.addEventListener('input', autosize);
    commentArea.addEventListener('keydown', function (e) {
      if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) {
        e.preventDefault();
        if (commentArea.value.trim()) commentForm.submit();
      }
    });
    autosize();
  }

  /* Keep the active tab visible when the page is restored from bfcache. */
  window.addEventListener('pageshow', function () {
    if (dialog && dialog.open) dialog.close();
  });
})();
