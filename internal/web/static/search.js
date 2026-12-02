/* The search page. The server decides what a person may see; this script asks for it and shows it. Everything that comes
   from mail is put into the page as text. The only markup is the snippet of a hit, which the server has escaped except for
   the <mark> tags around the words that were found. */
(function () {
  'use strict';

  var d = window.mailLens;
  if (!d) { return; }
  var t = d.t;
  var $ = function (id) { return document.getElementById(id); };
  var locale = d.lang === 'zh' ? 'zh-CN' : undefined; // undefined: the language of the browser
  var owner = $('search-form').getAttribute('data-role') === 'owner';
  var form = $('search-form');
  var fields = {
    q: $('q'), from: $('from'), since: $('since'), until: $('until'),
    folder: $('folder'), sort: $('sort'), attach: $('attach')
  };
  var page = 1;
  var searchToken = 0; // a slow answer must not overwrite a newer one

  // ---- helpers -------------------------------------------------------------------------------------------------

  // api asks for a JSON answer. A session that ended (or an account that was switched off) sends the person to the
  // login page, which brings them back here.
  function api(path) {
    return d.call('GET', d.base + path).catch(function (e) {
      if (e.status === 401) {
        window.location.assign(d.loginURL(null, e.code === 'no_access' ? 'error=no_access' : 'expired=1'));
      }
      throw e;
    });
  }

  function el(tag, className, text) {
    var e = document.createElement(tag);
    if (className) { e.className = className; }
    if (text !== undefined) { e.textContent = text; }
    return e;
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

  function fmtSize(n) {
    if (n < 1024) { return n + ' B'; }
    if (n < 1024 * 1024) { return (n / 1024).toFixed(0) + ' KB'; }
    if (n < 1024 * 1024 * 1024) { return (n / 1024 / 1024).toFixed(1) + ' MB'; }
    return (n / 1024 / 1024 / 1024).toFixed(2) + ' GB';
  }

  // ---- the form and the address bar ----------------------------------------------------------------------------

  function readForm(pg) {
    var p = new URLSearchParams();
    var set = function (k, v) { if (v) { p.set(k, v); } };
    set('q', fields.q.value.trim());
    set('from', fields.from.value.trim());
    set('since', fields.since.value);
    set('until', fields.until.value);
    set('folder', fields.folder.value);
    if (fields.attach.checked) { p.set('attach', '1'); }
    if (fields.sort.value === 'date') { p.set('sort', 'date'); }
    if (pg > 1) { p.set('page', String(pg)); }
    return p;
  }

  function applyParams(p) {
    fields.q.value = p.get('q') || '';
    fields.from.value = p.get('from') || '';
    fields.since.value = p.get('since') || '';
    fields.until.value = p.get('until') || '';
    fields.attach.checked = p.get('attach') === '1';
    fields.sort.value = p.get('sort') === 'date' ? 'date' : 'relevance';
    page = Math.max(1, parseInt(p.get('page') || '1', 10) || 1);
    return p.get('folder') || '';
  }

  // ---- search --------------------------------------------------------------------------------------------------

  function runSearch(pg) {
    page = pg;
    var params = readForm(pg);
    var token = ++searchToken;
    history.replaceState(null, '', '?' + params.toString());
    $('summary').textContent = t('search.searching');
    return api('/api/search?' + params.toString()).then(function (data) {
      if (token !== searchToken) { return; }
      render(data, params.get('q'));
    }, function (e) {
      if (token !== searchToken) { return; }
      $('results').replaceChildren();
      $('pager').hidden = true;
      $('summary').textContent = t('search.error', { message: e.message });
    });
  }

  function render(data, query) {
    var list = $('results');
    list.replaceChildren();
    data.hits.forEach(function (h) {
      var li = el('li', 'ml-result');
      var a = el('a', 'subject', h.subject || t('search.no_subject'));
      a.href = '#m' + h.id;
      a.addEventListener('click', function (ev) { ev.preventDefault(); openMessage(h.id); });
      li.append(a);

      var who = h.sender_name || h.sender_email || t('search.unknown_sender');
      var parts = [who, fmtDate(h.received_at), h.folder];
      if (h.has_attachments) { parts.push(t('search.has_attachment')); }
      li.append(el('div', 'line', parts.filter(Boolean).join('  ·  ')));

      var snip = el('p', 'snippet');
      snip.innerHTML = h.snippet_html; // escaped by the server; only <mark> is added
      li.append(snip);
      list.append(li);
    });

    var n = data.hits.length;
    var text;
    if (n === 0) {
      text = query ? t('search.none_query') : t(owner ? 'search.none_owner' : 'search.none_person');
    } else {
      text = t(n === 1 ? 'search.count_one' : 'search.count', { n: n, page: data.page, ms: data.took_ms });
      if (data.truncated) { text += '  ·  ' + t('search.truncated'); }
    }
    $('summary').textContent = text;

    $('pager').hidden = !(data.page > 1 || data.has_more);
    $('prev').disabled = data.page <= 1;
    $('next').disabled = !data.has_more;
    $('pageno').textContent = t('search.page', { n: data.page });
  }

  // ---- one message ---------------------------------------------------------------------------------------------

  function openMessage(id) {
    return api('/api/message/' + id).then(function (m) {
      $('v-subject').textContent = m.subject || t('search.no_subject');
      var meta = $('v-meta');
      meta.replaceChildren();
      var add = function (k, v) { if (v) { meta.append(el('dt', '', k), el('dd', '', v)); } };
      var sender = m.sender_name && m.sender_email ? m.sender_name + ' <' + m.sender_email + '>' : (m.sender_name || m.sender_email);
      add(t('msg.from'), sender);
      add(t('msg.to'), m.to);
      add(t('msg.cc'), m.cc);
      add(t('msg.bcc'), m.bcc);
      add(t('msg.date'), fmtDate(m.received_at));
      add(t('msg.folder'), m.folder);
      renderAttachments(meta, m);
      add(t('msg.size'), fmtSize(m.size_bytes));
      var note = $('v-note');
      note.hidden = true;
      if (m.fetch_failed) {
        note.textContent = owner && m.fetch_error ? t('msg.fetch_error_owner', { error: m.fetch_error }) : t('msg.fetch_error');
        note.hidden = false;
      } else if (m.body_cut) {
        note.textContent = t('msg.body_cut');
        note.hidden = false;
      }
      $('v-body').textContent = m.body;
      var open = $('open-outlook');
      open.hidden = !m.outlook_url;
      if (m.outlook_url) { open.href = m.outlook_url; }
      var v = $('viewer');
      v.hidden = false;
      v.scrollTop = 0;
      $('close-viewer').focus();
    }, function (e) {
      $('summary').textContent = t('search.error', { message: e.message });
    });
  }

  // What became of an attachment, in words.
  var attachmentStates = {
    skipped_type: 'msg.att_skipped_type',
    skipped_size: 'msg.att_skipped_size',
    link: 'msg.att_link',
    error: 'msg.att_error'
  };

  // The attachments of a message: a link for a file that can be downloaded here, the name and the reason for the rest.
  function renderAttachments(meta, m) {
    var files = m.attachment_files || [];
    if (files.length === 0) {
      var names = m.attachments || (m.has_attachments ? t('msg.names_unavailable') : '');
      if (names) {
        meta.append(el('dt', '', t('msg.attachments')), el('dd', '', names + (m.has_attachments ? '  ' + t('msg.not_saved_yet') : '')));
      }
      return;
    }
    var list = el('ul', 'ml-attachments');
    files.forEach(function (a) {
      var li = el('li');
      if (a.url) {
        var link = el('a', '', a.name);
        link.href = a.url;
        link.setAttribute('download', '');
        li.append(link);
      } else {
        li.append(el('span', '', a.name));
      }
      var why = '';
      if (!a.url) {
        why = attachmentStates[a.state] ? t(attachmentStates[a.state]) : (a.state === 'saved' ? t('msg.att_elsewhere') : '');
      }
      li.append(el('span', 'muted', '  ' + fmtSize(a.size_bytes) + (why ? '  ·  ' + why : '')));
      list.append(li);
    });
    var dd = el('dd');
    dd.append(list);
    meta.append(el('dt', '', t('msg.attachments')), dd);
  }

  function closeViewer() { $('viewer').hidden = true; }

  // ---- the footer and the details of the index -----------------------------------------------------------------

  // What the background sync of the program that serves this page is doing, in words.
  function describeSync(sy) {
    if (!sy.enabled) { return t('status.sync_off'); }
    switch (sy.state) {
      case 'syncing': return t('status.sync_now');
      case 'idle': return sy.last_finished ? t('status.sync_idle_at', { when: fmtDate(sy.last_finished) }) : t('status.sync_idle');
      case 'waiting for Outlook': return sy.detail ? t('status.sync_waiting_detail', { detail: sy.detail }) : t('status.sync_waiting');
      case 'stopped': return t('status.sync_stopped');
      default: return sy.detail ? t('status.sync_other_detail', { state: sy.state, detail: sy.detail }) : t('status.sync_other', { state: sy.state });
    }
  }

  function describeRun(r) {
    var text = t('status.last_sync', { when: fmtDate(r.finished_at), added: r.added, deleted: r.deleted });
    if (r.failed) { text += ', ' + t('status.unreadable', { n: r.failed }); }
    if (r.note) { text += ' - ' + r.note; }
    return text;
  }

  function describeAttachments(a) {
    var text = t('status.attachments', { files: fmtNum(a.files), size: fmtSize(a.bytes) });
    if (a.pending > 0) { text += ', ' + t('status.attachments_pending', { n: fmtNum(a.pending) }); }
    return text;
  }

  function loadStatus() {
    var line = $('status-line');
    return api('/api/status').then(function (s) {
      if (!s.admin) {
        line.textContent = t(s.visible === 1 ? 'status.visible_one' : 'status.visible', { n: fmtNum(s.visible) });
        return;
      }
      var parts = [t('status.messages', { n: fmtNum(s.messages) })];
      if (s.sync) { parts.push(describeSync(s.sync)); }
      line.textContent = parts.join('  ·  ');

      var rows = [];
      if (s.mailbox) { rows.push([t('status.k_mailbox'), s.mailbox]); }
      rows.push([t('status.k_messages'), t('status.messages', { n: fmtNum(s.messages) })]);
      if (s.oldest && s.newest) { rows.push([t('status.k_period'), t('status.range', { from: fmtDay(s.oldest), to: fmtDay(s.newest) })]); }
      rows.push([t('status.k_database'), t('status.db', { size: fmtSize(s.db_size_bytes) }) + (s.server_version ? '  ·  PostgreSQL ' + s.server_version : '')]);
      rows.push([t('status.k_sync'), s.last_run ? describeRun(s.last_run) : t('status.no_sync')]);
      if (s.attachments && (s.attachments.files > 0 || s.attachments.pending > 0)) {
        rows.push([t('status.k_attachments'), describeAttachments(s.attachments)]);
      }
      if (s.recipients_pending > 0) {
        rows.push([t('status.k_recipients'), t('status.recipients_pending', { n: fmtNum(s.recipients_pending) })]);
      }
      if (s.sync) { rows.push([t('status.k_process'), describeSync(s.sync)]); }
      var dl = $('status-list');
      dl.replaceChildren();
      rows.forEach(function (r) { dl.append(el('dt', '', r[0]), el('dd', '', r[1])); });
    }, function (e) {
      line.textContent = t('status.unavailable', { message: e.message });
    });
  }

  function loadFolders(selected) {
    return api('/api/folders').then(function (folders) {
      var sel = fields.folder;
      folders.forEach(function (f) {
        var o = document.createElement('option');
        o.value = f.path;
        o.textContent = f.path + ' (' + fmtNum(f.count) + ')';
        sel.append(o);
      });
      sel.value = selected;
      if (sel.value !== selected) { sel.value = ''; }
    }, function () { /* the folder list is a convenience */ });
  }

  // ---- wiring --------------------------------------------------------------------------------------------------

  form.addEventListener('submit', function (ev) { ev.preventDefault(); runSearch(1); });
  $('prev').addEventListener('click', function () { runSearch(page - 1); window.scrollTo(0, 0); });
  $('next').addEventListener('click', function () { runSearch(page + 1); window.scrollTo(0, 0); });
  $('close-viewer').addEventListener('click', closeViewer);
  ['folder', 'sort', 'attach', 'since', 'until'].forEach(function (k) {
    fields[k].addEventListener('change', function () { runSearch(1); });
  });
  var details = $('open-status');
  if (details) {
    details.addEventListener('click', function () {
      var dlg = $('status-dialog');
      if (dlg && dlg.showModal) { loadStatus().then(function () { dlg.showModal(); }); }
    });
  }
  var closeStatus = $('close-status');
  if (closeStatus) { closeStatus.addEventListener('click', function () { $('status-dialog').close(); }); }
  document.addEventListener('keydown', function (ev) {
    if (ev.key === 'Escape' && !document.querySelector('dialog[open]')) { closeViewer(); }
    var typing = /^(INPUT|SELECT|TEXTAREA)$/.test(document.activeElement.tagName);
    if (ev.key === '/' && !typing && !document.querySelector('dialog[open]')) { ev.preventDefault(); fields.q.focus(); }
  });

  var initial = new URLSearchParams(location.search);
  var folder = applyParams(initial);
  if (['from', 'since', 'until', 'folder', 'attach'].some(function (k) { return initial.get(k); })) { $('filters').open = true; }
  loadFolders(folder).then(function () { return runSearch(page); });
  loadStatus();
})();
