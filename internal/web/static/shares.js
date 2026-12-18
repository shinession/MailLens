/* The page of the shares: what the person shares (whole mailboxes and single messages), where it is taken back, and what
   others share with them. The server decides and checks everything; this script asks for it and shows it. Everything that
   comes from mail or from the account table is put into the page as text. */
(function () {
  'use strict';

  var d = window.mailLens;
  if (!d) { return; }
  var t = d.t;
  var $ = function (id) { return document.getElementById(id); };
  var root = $('shares-page');
  if (!root) { return; }
  var owner = root.getAttribute('data-owner') === '1';
  var canShare = root.getAttribute('data-share') === '1';
  var locale = d.lang === 'zh' ? 'zh-CN' : undefined; // undefined: the language of the browser
  var PART = 25; // messages a part of a list shows

  // the list of the single messages the person shares: the person it is filtered by ('' nobody, '*' everybody, else an
  // address), the text, the part, and the selected messages of the part
  var mine = { key: '', keyName: '', q: '', offset: 0, total: 0, picked: {}, ids: [], timer: null, token: 0 };
  // the list of what others share with the person
  var withMe = { q: '', offset: 0, total: 0, timer: null, token: 0 };

  // ---- helpers -------------------------------------------------------------------------------------------------

  function signInAgain(e) {
    if (e.status === 401) {
      window.location.assign(d.loginURL(null, e.code === 'no_access' ? 'error=no_access' : 'expired=1'));
    }
    throw e;
  }
  function api(path) { return d.call('GET', d.base + path).catch(signInAgain); }
  function post(path, body) { return d.call('POST', d.base + path, body).catch(signInAgain); }

  function el(tag, className, text) {
    var e = document.createElement(tag);
    if (className) { e.className = className; }
    if (text !== undefined) { e.textContent = text; }
    return e;
  }

  function button(label, className, onClick) {
    var b = el('button', 'ml-btn ml-btn-small' + (className ? ' ' + className : ''), label);
    b.type = 'button';
    b.addEventListener('click', onClick);
    return b;
  }

  function fmtDate(iso) {
    if (!iso) { return ''; }
    var v = new Date(iso);
    return isNaN(v) ? '' : v.toLocaleString(locale, { dateStyle: 'medium', timeStyle: 'short' });
  }

  function fmtDay(iso) {
    if (!iso) { return ''; }
    var v = new Date(iso);
    return isNaN(v) ? '' : v.toLocaleDateString(locale, { dateStyle: 'medium' });
  }

  function fmtNum(n) { return Number(n).toLocaleString(locale); }

  function nameOf(p) { return p.everyone ? t('share.everyone') : (p.name || p.email); }

  // chip is a person (or everybody), with a button that takes the share back when onRemove is given.
  function chip(p, onRemove) {
    var label = nameOf(p);
    var c = el('span', 'ml-chip' + (p.everyone ? ' everyone' : ''));
    if (!p.everyone) { c.append(d.avatar(label, d.photoURL(p.ee), 'xs')); }
    c.title = p.everyone ? label : (p.name ? p.name + ' <' + p.email + '>' : p.email);
    c.append(el('span', 'txt', label));
    if (onRemove) {
      var x = el('button', '', '×');
      x.type = 'button';
      x.title = t('share.remove', { name: label });
      x.setAttribute('aria-label', x.title);
      x.addEventListener('click', function () { onRemove(p); });
      c.append(x);
    }
    return c;
  }

  // subjectLink opens the message on the search page.
  function subjectLink(m) {
    var a = el('a', 'subject', m.subject || t('search.no_subject'));
    a.href = d.base + '/?open=' + encodeURIComponent(m.id);
    return a;
  }

  function when(m) {
    return [fmtDate(m.received_at), m.sender_name || m.sender_email].filter(Boolean).join('  ·  ');
  }

  // pager fills the pager of a list: where the part is, and the buttons to the part before and after it.
  function pager(nav, offset, shown, total, go) {
    nav.replaceChildren();
    nav.hidden = total <= PART;
    if (nav.hidden) { return; }
    var prev = button(t('share.prev'), '', function () { go(Math.max(0, offset - PART)); });
    prev.disabled = offset === 0;
    var next = button(t('share.next'), '', function () { go(offset + PART); });
    next.disabled = offset + shown >= total;
    nav.append(prev, el('span', 'muted', t('share.part', { from: fmtNum(offset + 1), to: fmtNum(offset + shown), n: fmtNum(total) })), next);
  }

  // change sends a change and shows the outcome; done runs after a change that went through.
  function change(path, body, okText, done) {
    return post(path, body).then(function (r) {
      d.toast(okText, 'ok');
      if (done) { done(r); }
      return r;
    }, function (e) {
      d.toast(e.message, 'err');
      throw e;
    });
  }

  // ---- what the person shares: the whole mailboxes -------------------------------------------------------------

  function modeChoice(b) {
    var sel = el('select', 'ml-mode');
    sel.setAttribute('aria-label', t('share.mode_label') + ': ' + b.name);
    [['private', 'status.mode_private'], ['shared', 'status.mode_shared']].forEach(function (o) {
      var opt = el('option', '', t(o[1]));
      opt.value = o[0];
      opt.selected = b.mode === o[0];
      sel.append(opt);
    });
    sel.addEventListener('change', function () {
      var wanted = sel.value;
      sel.disabled = true;
      post('/api/mailbox/' + b.number + '/mode', { mode: wanted }).then(function () {
        b.mode = wanted;
        d.toast(t('status.mode_saved'), 'ok');
      }, function (e) {
        sel.value = b.mode;
        d.toast(e.message, 'err');
      }).then(function () { sel.disabled = false; });
    });
    return sel;
  }

  function renderBoxes(boxes) {
    var box = $('boxes');
    if (!box) { return; }
    box.replaceChildren();
    if (boxes.length === 0) { box.append(el('p', 'muted', t('share.no_boxes'))); return; }
    boxes.forEach(function (b) {
      var card = el('div', 'ml-sh-box');
      var head = el('div', 'ml-sh-box-head');
      head.append(el('h3', '', b.name));
      var mode = el('label', 'ml-sh-mode');
      mode.append(el('span', 'muted', t('share.mode_label')), modeChoice(b));
      head.append(mode);
      card.append(head);

      var row = el('div', 'ml-sh-readers');
      row.append(el('span', 'ml-sh-label', t('share.readers_label')));
      var chips = el('div', 'ml-chips');
      (b.readers || []).forEach(function (p) {
        var c = chip(p, function () {
          if (!window.confirm(t('share.confirm_reader', { name: nameOf(p), box: b.name }))) { return; }
          change('/api/mailbox/' + b.number + '/readers/remove', { to: [p.email] }, t('share.reader_removed'), loadOverview);
        });
        if (p.at) { c.title += '  ·  ' + t('share.since', { when: fmtDay(p.at) }); }
        chips.append(c);
      });
      if ((b.readers || []).length === 0) { chips.append(el('span', 'muted', t('share.readers_none'))); }
      row.append(chips);
      var tools = el('div', 'ml-sh-box-tools');
      tools.append(button(t('share.add_readers'), 'ml-btn-primary', function () { openReaders(b); }));
      if ((b.readers || []).length > 0) {
        tools.append(button(t('share.readers_remove_all'), 'ml-btn-ghost', function () {
          if (!window.confirm(t('share.confirm_readers_all', { box: b.name, n: b.readers.length }))) { return; }
          change('/api/mailbox/' + b.number + '/readers/remove', { all: true }, t('share.reader_removed'), loadOverview);
        }));
      }
      card.append(row, tools);
      box.append(card);
    });
  }

  // ---- what the person shares: the single messages -------------------------------------------------------------

  function renderPeople(list, total) {
    var nav = $('people');
    if (!nav) { return; }
    nav.replaceChildren();
    var entry = function (key, label, n, p) {
      var item = el('div', 'ml-sh-person' + (mine.key === key ? ' is-active' : ''));
      var pick = el('button', 'ml-sh-person-pick');
      pick.type = 'button';
      pick.setAttribute('aria-pressed', mine.key === key ? 'true' : 'false');
      if (p && !p.everyone) { pick.append(d.avatar(label, d.photoURL(p.ee), 'xs')); }
      pick.append(el('span', 'txt', label), el('span', 'n', fmtNum(n)));
      if (p && !p.everyone && p.name) { pick.title = p.name + ' <' + p.email + '>'; }
      pick.addEventListener('click', function () {
        mine.key = key;
        mine.keyName = key ? label : '';
        mine.offset = 0;
        mine.picked = {};
        renderPeople(list, total);
        loadMails();
      });
      item.append(pick);
      if (p) {
        var all = el('button', 'ml-sh-person-off', '×');
        all.type = 'button';
        all.title = t('share.unshare_person', { name: label });
        all.setAttribute('aria-label', all.title);
        all.addEventListener('click', function () {
          if (!window.confirm(t('share.confirm_person', { name: label, n: fmtNum(n) }))) { return; }
          var body = p.everyone ? { everyone: true } : { to: [p.email] };
          change('/api/shares/remove-all', body, t('share.removed'), function () {
            if (mine.key === key) { mine.key = ''; mine.keyName = ''; mine.offset = 0; }
            refreshMine();
          });
        });
        item.append(all);
      }
      nav.append(item);
    };
    entry('', t('share.people_all'), total, null);
    list.forEach(function (p) { entry(p.everyone ? '*' : p.email, nameOf(p), p.mails, p); });
    if (mine.key && !list.some(function (p) { return (p.everyone ? '*' : p.email) === mine.key; })) {
      // the person has nothing shared any more: the list shows everything again
      mine.key = '';
      mine.keyName = '';
      mine.offset = 0;
      renderPeople(list, total);
      loadMails();
    }
  }

  function pickedIDs() { return Object.keys(mine.picked).map(Number); }

  function showPicked() {
    var n = pickedIDs().length;
    var onPage = mine.ids.filter(function (id) { return mine.picked[id]; }).length;
    var all = $('mails-all');
    all.disabled = mine.ids.length === 0;
    all.checked = mine.ids.length > 0 && onPage === mine.ids.length;
    all.indeterminate = onPage > 0 && onPage < mine.ids.length;
    var btn = $('mails-unshare');
    btn.disabled = n === 0;
    btn.textContent = (mine.key ? t('share.unshare_selected_from', { name: mine.keyName }) : t('share.unshare_selected')) + (n > 0 ? ' (' + fmtNum(n) + ')' : '');
  }

  function loadMails() {
    var list = $('mails');
    if (!list) { return Promise.resolve(); }
    var token = ++mine.token;
    var qs = '?limit=' + PART + '&offset=' + mine.offset;
    if (mine.key) { qs += '&key=' + encodeURIComponent(mine.key); }
    if (mine.q) { qs += '&q=' + encodeURIComponent(mine.q); }
    return api('/api/shares' + qs).then(function (r) {
      if (token !== mine.token) { return; }
      var mails = r.mails || [];
      if (mails.length === 0 && r.total > 0 && mine.offset > 0) { // the part is gone (shares were taken back): the last one
        mine.offset = Math.max(0, Math.floor((r.total - 1) / PART) * PART);
        loadMails();
        return;
      }
      mine.total = r.total;
      mine.ids = mails.map(function (m) { return m.id; });
      list.replaceChildren();
      var summary;
      if (r.total === 0) { summary = mine.q || mine.key ? t('share.mine_none_found') : t('share.mine_none'); }
      else { summary = t('share.mine_count', { n: fmtNum(r.total) }); }
      $('mails-summary').textContent = summary;
      mails.forEach(function (m) {
        var li = el('li', mine.picked[m.id] ? 'is-picked' : '');
        var head = el('div', 'head');
        var box = el('input', 'ml-pick');
        box.type = 'checkbox';
        box.checked = !!mine.picked[m.id];
        box.setAttribute('aria-label', t('share.pick') + ': ' + (m.subject || t('search.no_subject')));
        box.addEventListener('change', function () {
          if (box.checked) { mine.picked[m.id] = true; } else { delete mine.picked[m.id]; }
          li.classList.toggle('is-picked', box.checked);
          showPicked();
        });
        head.append(box, subjectLink(m), el('span', 'when', when(m)));
        if (m.mailbox) { head.append(el('span', 'ml-from-box', t('share.in_mailbox', { name: m.mailbox }))); }
        var chips = el('div', 'ml-chips');
        m.shares.forEach(function (sh) {
          chips.append(chip(sh, function () {
            change('/api/shares/remove', sh.everyone ? { ids: [m.id], everyone: true } : { ids: [m.id], to: [sh.email] }, t('share.removed'), refreshMine);
          }));
        });
        chips.append(button(t('share.unshare_all'), 'ml-btn-ghost', function () {
          change('/api/shares/remove', { ids: [m.id] }, t('share.removed'), refreshMine);
        }));
        li.append(head, chips);
        list.append(li);
      });
      pager($('mails-pager'), mine.offset, mails.length, r.total, function (o) { mine.offset = o; loadMails(); });
      showPicked();
    }, function (e) {
      if (token === mine.token) { $('mails-summary').textContent = t('search.error', { message: e.message }); }
    });
  }

  function unsharePicked() {
    var ids = pickedIDs();
    if (ids.length === 0) { return; }
    var body = { ids: ids };
    var question = t('share.confirm_selected', { n: fmtNum(ids.length) });
    if (mine.key === '*') { body.everyone = true; question = t('share.confirm_selected_from', { n: fmtNum(ids.length), name: mine.keyName }); }
    else if (mine.key) { body.to = [mine.key]; question = t('share.confirm_selected_from', { n: fmtNum(ids.length), name: mine.keyName }); }
    if (!window.confirm(question)) { return; }
    change('/api/shares/remove', body, t('share.removed'), function () { mine.picked = {}; refreshMine(); });
  }

  // refreshMine shows again what the person shares, after a change.
  function refreshMine() {
    loadOverview();
    loadMails();
  }

  // ---- what others share with the person ------------------------------------------------------------------------

  function renderSharedBoxes(boxes) {
    var box = $('withme-boxes');
    box.replaceChildren();
    if (boxes.length === 0) { return; }
    box.append(el('h3', 'ml-sh-sub', t('share.with_me_boxes')));
    var ul = el('ul', 'ml-sh-boxlist');
    boxes.forEach(function (b) {
      var li = el('li');
      li.append(el('strong', '', b.name));
      var by = [b.owner && b.owner !== b.name ? t('share.box_owner', { name: b.owner }) : '', b.at ? t('share.since', { when: fmtDay(b.at) }) : ''].filter(Boolean).join('  ·  ');
      if (by) { li.append(el('span', 'muted', by)); }
      ul.append(li);
    });
    box.append(ul, el('p', 'ml-hint', t('share.with_me_boxes_hint')));
  }

  function loadWithMe() {
    var token = ++withMe.token;
    var qs = '?limit=' + PART + '&offset=' + withMe.offset;
    if (withMe.q) { qs += '&q=' + encodeURIComponent(withMe.q); }
    return api('/api/shares/with-me' + qs).then(function (r) {
      if (token !== withMe.token) { return; }
      var mails = r.mails || [];
      withMe.total = r.total;
      var list = $('withme');
      list.replaceChildren();
      $('withme-summary').textContent = r.total === 0 ? (withMe.q ? t('share.mine_none_found') : t('share.with_me_none')) : t('share.with_me_count', { n: fmtNum(r.total) });
      // a filter is only offered when there is something to filter
      $('withme-q').closest('.ml-sh-tools').hidden = r.total === 0 && !withMe.q;
      mails.forEach(function (m) {
        var li = el('li');
        var head = el('div', 'head');
        head.append(subjectLink(m), el('span', 'when', when(m)));
        if (m.shared_by) { head.append(el('span', 'ml-from-box is-shared', t('share.shared_by', { name: m.shared_by }))); }
        var note = el('div', 'muted ml-sh-note', [m.everyone ? t('share.to_everyone_mark') : t('share.to_you_mark'), m.shared_at ? t('share.shared_on', { when: fmtDay(m.shared_at) }) : ''].filter(Boolean).join('  ·  '));
        li.append(head, note);
        list.append(li);
      });
      pager($('withme-pager'), withMe.offset, mails.length, r.total, function (o) { withMe.offset = o; loadWithMe(); });
    }, function (e) {
      if (token === withMe.token) { $('withme-summary').textContent = t('search.error', { message: e.message }); }
    });
  }

  // ---- the head of the page ---------------------------------------------------------------------------------------

  function loadOverview() {
    return api('/api/shares/overview').then(function (r) {
      if (owner) {
        renderBoxes(r.mailboxes || []);
        if (canShare) { renderPeople(r.people || [], r.mails || 0); }
      }
      renderSharedBoxes(r.shared_mailboxes || []);
    }, function (e) {
      var box = $('boxes');
      if (box) { box.replaceChildren(el('p', 'muted', t('search.error', { message: e.message }))); }
      d.toast(e.message, 'err');
    });
  }

  // ---- the dialog that shares a whole mailbox ---------------------------------------------------------------------

  var dlg = { box: null, people: [], found: [], active: -1, timer: null, token: 0 };

  function openReaders(b) {
    dlg.box = b;
    dlg.people = [];
    $('readers-title').textContent = t('share.readers_title', { box: b.name });
    $('readers-find').value = '';
    showChosen();
    showFound([], '');
    $('readers-dialog').showModal();
    $('readers-find').focus();
  }

  function showChosen() {
    var box = $('readers-chips');
    box.replaceChildren();
    dlg.people.forEach(function (p) {
      box.append(chip(p, function () {
        dlg.people = dlg.people.filter(function (q) { return q.email !== p.email; });
        showChosen();
        $('readers-find').focus();
      }));
    });
  }

  function choose(p) {
    if (!dlg.people.some(function (q) { return q.email === p.email; })) { dlg.people.push(p); }
    $('readers-find').value = '';
    showChosen();
    showFound([], '');
    $('readers-find').focus();
  }

  function person(p) {
    var shown = p.name || p.email;
    var box = el('span', 'ml-person' + (p.name ? '' : ' no-email'));
    box.append(d.avatar(shown, d.photoURL(p.ee), 'sm'), el('span', 'name', shown));
    if (p.name) { box.append(el('span', 'email', p.email)); }
    return box;
  }

  function showFound(list, note) {
    var ul = $('readers-found');
    var input = $('readers-find');
    dlg.found = list;
    dlg.active = list.length > 0 ? 0 : -1;
    ul.replaceChildren();
    list.forEach(function (p, i) {
      var li = el('li');
      li.id = 'readers-found-' + i;
      li.setAttribute('role', 'option');
      li.append(person(p));
      li.addEventListener('mousedown', function (ev) { ev.preventDefault(); choose(p); });
      ul.append(li);
    });
    if (list.length === 0 && note) { ul.append(el('li', 'muted', note)); }
    ul.hidden = ul.children.length === 0;
    input.setAttribute('aria-expanded', ul.hidden ? 'false' : 'true');
    markActive();
  }

  function markActive() {
    var items = $('readers-found').querySelectorAll('li[role="option"]');
    items.forEach(function (li, i) { li.setAttribute('aria-selected', i === dlg.active ? 'true' : 'false'); });
    var input = $('readers-find');
    if (dlg.active >= 0 && items[dlg.active]) {
      input.setAttribute('aria-activedescendant', items[dlg.active].id);
      items[dlg.active].scrollIntoView({ block: 'nearest' });
    } else {
      input.removeAttribute('aria-activedescendant');
    }
  }

  function findPeople() {
    var text = $('readers-find').value.trim();
    clearTimeout(dlg.timer);
    if (text.length < 2) { showFound([], text ? t('share.find_more') : ''); return; }
    dlg.timer = setTimeout(function () {
      var token = ++dlg.token;
      api('/api/people?q=' + encodeURIComponent(text)).then(function (list) {
        if (token !== dlg.token) { return; }
        var taken = (dlg.box.readers || []).map(function (p) { return p.email; });
        var fresh = (list || []).filter(function (p) {
          return taken.indexOf(p.email) < 0 && !dlg.people.some(function (q) { return q.email === p.email; });
        });
        showFound(fresh, t('share.find_none'));
      }, function (e) {
        if (token === dlg.token) { showFound([], e.message); }
      });
    }, 250);
  }

  function looksLikeAddress(s) { return /^[^\s@,;<>"]+@[^\s@,;<>"]+$/.test(s); }

  function findKey(ev) {
    var n = dlg.found.length;
    if (ev.key === 'ArrowDown' && n > 0) { ev.preventDefault(); dlg.active = (dlg.active + 1) % n; markActive(); }
    else if (ev.key === 'ArrowUp' && n > 0) { ev.preventDefault(); dlg.active = (dlg.active - 1 + n) % n; markActive(); }
    else if (ev.key === 'Enter') {
      ev.preventDefault();
      var typed = $('readers-find').value.trim();
      if (dlg.active >= 0 && dlg.found[dlg.active]) { choose(dlg.found[dlg.active]); }
      else if (looksLikeAddress(typed)) { choose({ email: typed.toLowerCase(), name: '' }); }
    } else if (ev.key === 'Escape' && !$('readers-found').hidden) {
      ev.preventDefault(); // the list closes, not the dialog
      showFound([], '');
    }
  }

  function shareBox() {
    var typed = $('readers-find').value.trim();
    if (typed && looksLikeAddress(typed)) { choose({ email: typed.toLowerCase(), name: '' }); }
    if (dlg.people.length === 0) { d.toast(t('share.need_readers'), 'err'); return; }
    var ok = $('readers-ok');
    ok.disabled = true;
    post('/api/mailbox/' + dlg.box.number + '/readers', { to: dlg.people.map(function (p) { return p.email; }) }).then(function () {
      $('readers-dialog').close();
      d.toast(t('share.readers_added', { box: dlg.box.name }), 'ok');
      loadOverview();
    }, function (e) { d.toast(e.message, 'err'); }).then(function () { ok.disabled = false; });
  }

  // ---- wiring --------------------------------------------------------------------------------------------------

  function typed(input, state, load) {
    input.addEventListener('input', function () {
      clearTimeout(state.timer);
      state.timer = setTimeout(function () {
        var v = input.value.trim();
        if (v === state.q) { return; }
        state.q = v;
        state.offset = 0;
        if (state.picked) { state.picked = {}; }
        load();
      }, 300);
    });
  }

  if (owner) {
    $('readers-find').addEventListener('input', findPeople);
    $('readers-find').addEventListener('keydown', findKey);
    $('readers-find').addEventListener('blur', function () { setTimeout(function () { showFound([], ''); }, 150); });
    $('readers-ok').addEventListener('click', shareBox);
    $('readers-cancel').addEventListener('click', function () { $('readers-dialog').close(); });
  }
  if (owner && canShare) {
    typed($('mails-q'), mine, loadMails);
    $('mails-all').addEventListener('change', function () {
      var on = $('mails-all').checked;
      mine.ids.forEach(function (id) { if (on) { mine.picked[id] = true; } else { delete mine.picked[id]; } });
      document.querySelectorAll('#mails .ml-pick').forEach(function (box) {
        box.checked = on;
        box.closest('li').classList.toggle('is-picked', on);
      });
      showPicked();
    });
    $('mails-unshare').addEventListener('click', unsharePicked);
    loadMails();
  }
  typed($('withme-q'), withMe, loadWithMe);
  loadOverview();
  loadWithMe();
})();
