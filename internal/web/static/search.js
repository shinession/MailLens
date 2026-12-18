/* The search page. The server decides what a person may see; this script asks for it and shows it. Everything that comes
   from mail is put into the page as text. The only markup is the snippet of a hit, which the server has escaped except for
   the <mark> tags around the words that were found, and the message as it looked in Outlook, which is a document of its
   own in a frame that the browser keeps apart from this page (the sandbox attribute and the policy of that document). */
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
    sort: $('sort'), attach: $('attach'), unread: $('unread') // the button for unread mail is the owner's: others have none
  };
  var page = 1;
  var pages = 0; // how many pages the last answer fills: the last page there is
  var pagers = []; // the pager above the results and the one below them
  var unreadOnly = false;
  var searchToken = 0; // a slow answer must not overwrite a newer one
  var viewing = null; // the message in the viewer: { id, role, htmlURL (null when it is shown as text), original (its own colours) }
  var PEOPLE_SHOWN = 6; // a list of recipients shows this many people, and a button for the rest
  // shares (a page of a register): the person may share mail when the page has the bar of the selection
  var canShare = !!$('select-bar');
  var picked = {}; // the selected messages by id: they stay selected from page to page until they are shared or the selection is cleared
  var pageShareable = []; // the ids of the results of this page that can be selected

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

  // post sends a change (a JSON body) the same way.
  function post(path, body) {
    return d.call('POST', d.base + path, body).catch(function (e) {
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

  // A person: the photo (or the initials) on the left, the name above the address on the right.
  function person(p) {
    var shown = p.name || p.email || t('search.unknown_sender');
    var showEmail = p.email && p.name && p.email !== p.name;
    var box = el('span', 'ml-person' + (showEmail ? '' : ' no-email'));
    box.append(d.avatar(shown, d.photoURL(p.ee), 'sm'));
    var name = el('span', 'name', shown);
    if (showEmail) {
      box.title = shown + ' <' + p.email + '>';
      box.append(name, el('span', 'email', p.email));
    } else {
      box.title = shown;
      box.append(name);
    }
    return box;
  }

  // A list of people. A long one shows the first few and a button for the rest.
  function people(list) {
    var box = el('div', 'ml-people');
    var rest = [];
    list.forEach(function (p, i) {
      var chip = person(p);
      if (i >= PEOPLE_SHOWN) { chip.hidden = true; rest.push(chip); }
      box.append(chip);
    });
    if (rest.length > 0) {
      var more = el('button', 'ml-btn ml-btn-small ml-btn-ghost', t('msg.more', { n: rest.length }));
      more.type = 'button';
      var open = false;
      more.addEventListener('click', function () {
        open = !open;
        rest.forEach(function (chip) { chip.hidden = !open; });
        more.textContent = open ? t('msg.less') : t('msg.more', { n: rest.length });
      });
      box.append(more);
    }
    return box;
  }

  // What the person is in a message, as a round mark that is seen at a glance: an arrow that leaves for the mail they sent, an
  // arrow that arrives for the mail that was sent to them, and the word Cc or Bcc for those lists. The server says which (the
  // role of a hit); a message that is none of these has no mark. The same mark is in the list and above the message.
  function hasRole(role) { return role === 'sender' || role === 'to' || role === 'cc' || role === 'bcc' || role === 'named'; }

  function roleMark(role) {
    if (!hasRole(role)) { return null; }
    var mark = el('span', 'ml-role ' + role);
    var label = t('msg.role_' + role);
    mark.setAttribute('role', 'img');
    mark.setAttribute('aria-label', label);
    mark.title = label;
    if (role === 'cc') { mark.append(el('b', '', t('msg.cc'))); }
    else if (role === 'bcc') { mark.append(el('b', '', t('msg.bcc'))); }
    else { mark.append(d.icon(role === 'sender' ? 'arrow-out' : 'arrow-in')); }
    return mark;
  }

  // ---- the form and the address bar ----------------------------------------------------------------------------

  function setUnread(on) {
    unreadOnly = on && !!fields.unread; // a person who is not the owner has no such filter
    if (fields.unread) { fields.unread.setAttribute('aria-pressed', unreadOnly ? 'true' : 'false'); }
  }

  function readForm(pg) {
    var p = new URLSearchParams();
    var set = function (k, v) { if (v) { p.set(k, v); } };
    set('q', fields.q.value.trim());
    set('from', fields.from.value.trim());
    set('since', fields.since.value);
    set('until', fields.until.value);
    if (fields.attach.checked) { p.set('attach', '1'); }
    if (unreadOnly) { p.set('unread', '1'); }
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
    setUnread(p.get('unread') === '1');
    page = Math.max(1, parseInt(p.get('page') || '1', 10) || 1);
  }

  // Clear all: the words and every filter go, and the newest mail is shown again, from the first page.
  function clearAll() {
    applyParams(new URLSearchParams());
    runSearch(1);
    window.scrollTo(0, 0);
    fields.q.focus();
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
      if (data.hits.length === 0 && data.page > 1) {
        // the page is past the end (an old address, or mail that was removed since): the last page there is is shown instead
        return runSearch(Math.max(1, Math.min(data.pages, data.page - 1)));
      }
      render(data, params.get('q'));
    }, function (e) {
      if (token !== searchToken) { return; }
      $('results').replaceChildren();
      pages = 0;
      showPagers();
      $('summary').textContent = t('search.error', { message: e.message });
    });
  }

  function render(data, query) {
    var list = $('results');
    list.replaceChildren();
    // the column of the marks is there when at least one of the results has one: for a page that knows nobody's address
    // (no sign-in) it would be an empty column
    list.classList.toggle('has-roles', data.hits.some(function (h) { return hasRole(h.role); }));
    pageShareable = [];
    data.hits.forEach(function (h) {
      var li = el('li', 'ml-result' + (h.unread ? ' is-unread' : ''));
      li.append(roleMark(h.role) || el('span', 'ml-role-gap'));
      li.append(person({ name: h.sender_name, email: h.sender_email, ee: h.sender_ee }));

      var what = el('div', 'what');
      var head = el('div', 'head');
      var a = el('a', 'subject', h.subject || t('search.no_subject'));
      a.href = '#m' + h.id;
      a.addEventListener('click', function (ev) { ev.preventDefault(); openMessage(h.id, h.role); });
      var when = [fmtDate(h.received_at)];
      if (h.has_attachments) { when.push(t('search.has_attachment')); }
      if (h.unread) { when.unshift(t('search.unread_mark')); }
      var main = el('span', 'ml-head-main');
      if (canShare && h.shareable) { main.append(pickBox(h, li)); }
      main.append(a);
      // beside the subject: a mail somebody shared with the person says who did; a page that shows several mailboxes says which
      // one a message of somebody else's mailbox comes from; the owner sees which of their mail is shared
      if (h.shared_by) { main.append(el('span', 'ml-from-box is-shared', t('share.shared_by', { name: h.shared_by }))); }
      else if (h.mailbox) { main.append(el('span', 'ml-from-box', t('search.from_mailbox', { name: h.mailbox }))); }
      if (h.shared && h.shareable) {
        var mark = el('span', 'ml-shared-mark', t('share.shared_mark'));
        mark.title = t('share.shared_mark_title');
        main.append(mark);
      }
      head.append(main);
      head.append(el('span', 'when', when.filter(Boolean).join('  ·  ')));
      what.append(head);

      var snip = el('p', 'snippet');
      snip.innerHTML = h.snippet_html; // escaped by the server; only <mark> is added
      what.append(snip);
      li.append(what);
      list.append(li);
    });

    var n = data.hits.length;
    var text;
    if (n === 0) {
      if (unreadOnly && !query) { text = t('search.none_unread'); }
      else { text = query ? t('search.none_query') : t(owner ? 'search.none_owner' : 'search.none_person'); }
    } else {
      // a search by relevance ranks the newest matches only: the number is what can be paged through, and says "or more"
      var found = fmtNum(data.total) + (data.truncated ? '+' : '');
      text = t(data.total === 1 ? 'search.count_one' : 'search.count', { n: found, ms: data.took_ms });
      if (data.truncated) { text += '  ·  ' + t('search.truncated'); }
    }
    $('summary').textContent = text;

    page = data.page;
    pages = data.pages;
    showPagers();
    showSelection();
  }

  // ---- the pager -----------------------------------------------------------------------------------------------

  // A pager: First and Previous, "Page [number] of N" with a button that goes to the number that was typed, Next and Last.
  // There are two of them, above the results (so that nobody has to scroll to turn the page) and below them.
  function buildPager(nav) {
    var button = function (label, onClick) {
      var b = el('button', 'ml-btn ml-btn-small', label);
      b.type = 'button';
      b.addEventListener('click', onClick);
      return b;
    };
    var p = { nav: nav };
    p.first = button(t('search.first'), function () { goToPage(1); });
    p.prev = button(t('search.prev'), function () { goToPage(page - 1); });
    p.next = button(t('search.next'), function () { goToPage(page + 1); });
    p.last = button(t('search.last'), function () { goToPage(pages); });
    p.input = el('input', 'ml-pager-input');
    p.input.type = 'number';
    p.input.min = '1';
    p.input.step = '1';
    p.input.inputMode = 'numeric';
    p.input.setAttribute('aria-label', t('search.page_number'));
    p.input.addEventListener('keydown', function (ev) {
      if (ev.key === 'Enter') { ev.preventDefault(); jumpTo(p); }
    });
    p.of = el('span', 'ml-pager-of');
    p.go = button(t('search.go'), function () { jumpTo(p); });
    var jump = el('span', 'ml-pager-jump');
    jump.append(el('span', '', t('search.page_before')), p.input, p.of, p.go);
    nav.append(p.first, p.prev, jump, p.next, p.last);
    return p;
  }

  // The pagers show the page that is open and how many pages there are. With one page (or none) there is nothing to turn.
  function showPagers() {
    pagers.forEach(function (p) {
      p.nav.hidden = pages <= 1;
      p.first.disabled = p.prev.disabled = page <= 1;
      p.next.disabled = p.last.disabled = page >= pages;
      p.input.max = String(pages);
      p.input.value = String(page);
      p.of.textContent = t('search.page_after', { n: fmtNum(pages) });
    });
  }

  // goToPage opens page n, or the nearest page there is: not before the first and not after the last.
  function goToPage(n) {
    n = Math.max(1, Math.min(n, pages));
    if (n === page) { showPagers(); return; }
    runSearch(n);
    window.scrollTo(0, 0);
  }

  // jumpTo goes to the page number that was typed in a pager. Whole numbers only; what is not a number (nothing, or
  // something the box did not accept) goes nowhere, and the box shows the page that is open again.
  function jumpTo(p) {
    var raw = p.input.value.trim();
    var n = raw === '' ? NaN : Math.floor(Number(raw));
    if (!isFinite(n)) { showPagers(); return; }
    goToPage(n);
  }

  // ---- one message ---------------------------------------------------------------------------------------------

  // role is what the person is in the message, from the result that was clicked (the list and the message say the same).
  function openMessage(id, role) {
    return api('/api/message/' + id).then(function (m) {
      $('v-subject').textContent = m.subject || t('search.no_subject');
      var line = $('v-role');
      var mark = roleMark(role);
      line.replaceChildren();
      line.hidden = !mark;
      if (mark) { line.append(mark, el('span', '', t('msg.role_' + role))); }
      var meta = $('v-meta');
      meta.replaceChildren();
      var addPeople = function (k, list) {
        if (!list || list.length === 0) { return; }
        var dd = el('dd');
        dd.append(people(list));
        meta.append(el('dt', '', k), dd);
      };
      var add = function (k, v) { if (v) { meta.append(el('dt', '', k), el('dd', '', v)); } };
      addPeople(t('msg.from'), [m.sender]);
      addPeople(t('msg.to'), m.to_list);
      addPeople(t('msg.cc'), m.cc_list);
      addPeople(t('msg.bcc'), m.bcc_list);
      add(t('msg.date'), fmtDate(m.received_at));
      add(t('msg.mailbox'), m.mailbox);
      add(t('msg.shared_by'), m.shared_by);
      if (m.shareable && m.shares && m.shares.length > 0) {
        var shared = el('dd');
        shared.append(shareChips(m.shares, function (sh) { unshare([m.id], sh); }));
        meta.append(el('dt', '', t('msg.shared_with')), shared);
      }
      renderAttachments(meta, m);
      add(t('msg.size'), fmtSize(m.size_bytes));
      var note = $('v-note');
      note.hidden = true;
      if (m.fetch_failed) {
        note.textContent = owner && m.fetch_error ? t('msg.fetch_error_owner', { error: m.fetch_error }) : t('msg.fetch_error');
        note.hidden = false;
      } else if (m.body_cut && !m.html_url) {
        note.textContent = t('msg.body_cut');
        note.hidden = false;
      }
      viewing = { id: m.id, role: role, htmlURL: m.html_url && !m.fetch_failed ? m.html_url : null, original: false };
      showBody(m);
      var open = $('open-outlook');
      open.hidden = !m.open_outlook; // the owner, on the computer that runs the program, for a message that has an Outlook item
      open.disabled = false;
      if ($('v-share')) { $('v-share').hidden = !m.shareable; }
      var v = $('viewer');
      v.hidden = false;
      v.scrollTop = 0;
      document.body.classList.add('has-viewer'); // the search and the list make room for it (search.css)
      $('close-viewer').focus();
    }, function (e) {
      $('summary').textContent = t('search.error', { message: e.message });
    });
  }

  // The message as it looked in Outlook goes in the frame; a message that has no layout in the index, or whose text could
  // not be read, is shown as text.
  function showBody(m) {
    var frame = $('v-frame');
    var pre = $('v-body');
    if (viewing && viewing.htmlURL) {
      pre.hidden = true;
      pre.textContent = '';
      frame.hidden = false;
      loadFrame();
    } else {
      frame.hidden = true;
      frame.src = 'about:blank';
      pre.hidden = false;
      pre.textContent = m.body;
      updateColorsButton();
    }
  }

  // The page is dark when the person (or the system) says so; the mail is written for a white page, so on a dark page the
  // server changes its colours to fit, unless the person asked for the mail as it was written.
  function pageTheme() { return document.documentElement.getAttribute('data-theme') === 'dark' ? 'dark' : 'light'; }

  function loadFrame() {
    var theme = viewing.original ? 'light' : pageTheme();
    var frame = $('v-frame');
    frame.classList.toggle('dark', theme === 'dark'); // the colour behind the frame while the document loads
    frame.src = viewing.htmlURL + (viewing.htmlURL.indexOf('?') < 0 ? '?' : '&') + 'theme=' + theme;
    updateColorsButton();
  }

  // The button that switches between the colours of the dark theme and the ones the mail was written with. It is there for a
  // mail that is shown as a document, on a dark page: nowhere else is there a choice.
  function updateColorsButton() {
    var btn = $('v-colors');
    btn.hidden = !(viewing && viewing.htmlURL && pageTheme() === 'dark');
    if (btn.hidden) { return; }
    btn.textContent = t(viewing.original ? 'msg.colors_dark' : 'msg.colors_original');
    btn.title = t(viewing.original ? 'msg.colors_dark_title' : 'msg.colors_original_title');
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
        link.href = a.url; // without a script a click is the download
        if (a.open === 'pdf') {
          link.href = a.open_url;
          link.target = '_blank';
          link.rel = 'noopener noreferrer';
          link.title = t('msg.att_open_pdf');
        } else if (a.open) {
          link.title = t('msg.att_open_in', { app: t('msg.app_' + a.open) });
          link.addEventListener('click', function (ev) { ev.preventDefault(); openInOffice(a); });
        } else {
          link.setAttribute('download', '');
        }
        li.append(link);
        if (a.open) { // a file that a click opens can still be saved
          var save = el('a', 'ml-att-save', '↓');
          save.href = a.url;
          save.setAttribute('download', '');
          save.title = t('msg.att_download');
          save.setAttribute('aria-label', t('msg.att_download') + ': ' + a.name);
          li.append(' ', save);
        }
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

  // A click on an Excel, Word or PowerPoint attachment: the server makes a link that is good for ten minutes, and the address
  // scheme of the program hands it over (ms-excel:ofv|u|<address of the file>). The browser may ask whether to open the
  // program. Where nothing opens (the program is not installed), the arrow next to the name is the download.
  function openInOffice(a) {
    d.toast(t('msg.att_office_opening', { app: t('msg.app_' + a.open) }), 'ok');
    d.call('POST', a.open_url).then(function (r) {
      var go = document.createElement('a'); // a click on a link leaves this page where it is, whatever the browser does with the address
      go.href = r.launch + new URL(r.path, window.location.href).href;
      document.body.append(go);
      go.click();
      go.remove();
    }, function (e) {
      if (e.status === 401) { window.location.assign(d.loginURL(null, e.code === 'no_access' ? 'error=no_access' : 'expired=1')); return; }
      d.toast(e.message, 'err');
    });
  }

  // "Open in Outlook": the program opens the message in a window of the Outlook of the computer it runs on.
  function openInOutlook() {
    if (!viewing) { return; }
    var btn = $('open-outlook');
    btn.disabled = true;
    d.call('POST', d.base + '/api/message/' + viewing.id + '/open').then(function () {
      d.toast(t('msg.outlook_opened'), 'ok');
    }, function (e) {
      if (e.status === 401) { window.location.assign(d.loginURL(null, e.code === 'no_access' ? 'error=no_access' : 'expired=1')); return; }
      d.toast(e.message, 'err');
    }).then(function () { btn.disabled = false; });
  }

  function closeViewer() {
    $('viewer').hidden = true;
    document.body.classList.remove('has-viewer');
    $('v-frame').src = 'about:blank'; // nothing of the mail stays loaded behind the closed panel
    viewing = null;
    updateColorsButton();
  }

  // ---- shares ---------------------------------------------------------------------------------------------------
  // The owner of a mailbox of a register shares single messages of it with named people or with everybody who signs in: from
  // the list (the selected results) or from the message. The server checks everything again; the page only asks.

  function pickedIDs() { return Object.keys(picked).map(Number); }

  // pickBox is the box that selects a result.
  function pickBox(h, li) {
    var box = el('input', 'ml-pick');
    box.type = 'checkbox';
    box.checked = !!picked[h.id];
    box.setAttribute('aria-label', t('share.pick') + ': ' + (h.subject || t('search.no_subject')));
    li.classList.toggle('is-picked', box.checked);
    pageShareable.push(h.id);
    box.addEventListener('change', function () {
      if (box.checked) { picked[h.id] = true; } else { delete picked[h.id]; }
      li.classList.toggle('is-picked', box.checked);
      showSelection();
    });
    return box;
  }

  // showSelection shows the bar of the selection when the page has a result that can be selected, or something is selected.
  function showSelection() {
    if (!canShare) { return; }
    var n = pickedIDs().length;
    var onPage = pageShareable.filter(function (id) { return picked[id]; }).length;
    $('select-bar').hidden = pageShareable.length === 0 && n === 0;
    var all = $('select-page');
    all.disabled = pageShareable.length === 0;
    all.checked = pageShareable.length > 0 && onPage === pageShareable.length;
    all.indeterminate = onPage > 0 && onPage < pageShareable.length;
    $('select-count').textContent = n > 0 ? t('share.selected', { n: fmtNum(n) }) : '';
    $('share-selected').disabled = n === 0;
    $('clear-selection').disabled = n === 0;
  }

  function selectPage(on) {
    pageShareable.forEach(function (id) { if (on) { picked[id] = true; } else { delete picked[id]; } });
    document.querySelectorAll('#results .ml-pick').forEach(function (box) {
      box.checked = on;
      box.closest('.ml-result').classList.toggle('is-picked', on);
    });
    showSelection();
  }

  function clearSelection() {
    picked = {};
    selectPage(false);
  }

  // shareChip is a person (or everybody) a message is shared with, or is about to be, with a button that removes them.
  function shareChip(sh, onRemove) {
    var chip = el('span', 'ml-chip' + (sh.everyone ? ' everyone' : ''));
    var label = sh.everyone ? t('share.everyone') : (sh.name || sh.email);
    if (!sh.everyone) { chip.append(d.avatar(label, d.photoURL(sh.ee), 'xs')); }
    var txt = el('span', 'txt', label);
    chip.title = sh.everyone ? label : (sh.name ? sh.name + ' <' + sh.email + '>' : sh.email);
    chip.append(txt);
    if (onRemove) {
      var x = el('button', '', '×');
      x.type = 'button';
      x.title = t('share.remove', { name: label });
      x.setAttribute('aria-label', x.title);
      x.addEventListener('click', function () { onRemove(sh, chip); });
      chip.append(x);
    }
    return chip;
  }

  function shareChips(list, onRemove) {
    var box = el('div', 'ml-chips');
    list.forEach(function (sh) { box.append(shareChip(sh, onRemove)); });
    return box;
  }

  // what changed is shown: the marks of the results, the message in the viewer, the list of the shares when it is open
  function sharesChanged(ids) {
    runSearch(page);
    if (viewing && ids.indexOf(viewing.id) >= 0) { openMessage(viewing.id, viewing.role); }
    if ($('shares-dialog').open) { loadShares(); }
  }

  // unshare takes a share back: of the people (or everybody) of sh, or every share of the messages when sh is null.
  function unshare(ids, sh) {
    var body = { ids: ids };
    if (sh && sh.everyone) { body.everyone = true; } else if (sh) { body.to = [sh.email]; }
    return post('/api/shares/remove', body).then(function () {
      d.toast(t('share.removed'), 'ok');
      sharesChanged(ids);
    }, function (e) { d.toast(e.message, 'err'); });
  }

  // the dialog of a share: whom the messages go to, either the people that are chosen or everybody who signs in
  var dialog = { ids: [], fromSelection: false, people: [], found: [], active: -1, timer: null, token: 0 };

  // openShareDialog asks whom to share the messages with; fromSelection: they are the selected results, which are no longer
  // selected once they are shared.
  function openShareDialog(ids, fromSelection) {
    if (ids.length === 0) { return; }
    dialog.ids = ids.slice();
    dialog.fromSelection = !!fromSelection;
    dialog.people = [];
    $('share-title').textContent = ids.length === 1 ? t('share.title_one') : t('share.title', { n: fmtNum(ids.length) });
    $('share-to-people').checked = true;
    $('share-find').value = '';
    showChosen();
    showFound([], '');
    choiceChanged();
    $('share-dialog').showModal();
    $('share-find').focus();
  }

  function choiceChanged() {
    var people = $('share-to-people').checked;
    $('share-people').classList.toggle('is-off', !people);
    $('share-find').disabled = !people;
    if (!people) { showFound([], ''); }
  }

  function showChosen() {
    var box = $('share-chips');
    box.replaceChildren();
    dialog.people.forEach(function (p) {
      box.append(shareChip(p, function () {
        dialog.people = dialog.people.filter(function (q) { return q.email !== p.email; });
        showChosen();
        $('share-find').focus();
      }));
    });
  }

  function choose(p) {
    if (!dialog.people.some(function (q) { return q.email === p.email; })) { dialog.people.push(p); }
    $('share-find').value = '';
    showChosen();
    showFound([], '');
    $('share-find').focus();
  }

  // showFound lists the people found for what was typed; note is said instead when there are none.
  function showFound(list, note) {
    var ul = $('share-found');
    var input = $('share-find');
    dialog.found = list;
    dialog.active = list.length > 0 ? 0 : -1;
    ul.replaceChildren();
    list.forEach(function (p, i) {
      var li = el('li');
      li.id = 'share-found-' + i;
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
    var items = $('share-found').querySelectorAll('li[role="option"]');
    items.forEach(function (li, i) { li.setAttribute('aria-selected', i === dialog.active ? 'true' : 'false'); });
    var input = $('share-find');
    if (dialog.active >= 0 && items[dialog.active]) {
      input.setAttribute('aria-activedescendant', items[dialog.active].id);
      items[dialog.active].scrollIntoView({ block: 'nearest' });
    } else {
      input.removeAttribute('aria-activedescendant');
    }
  }

  function findPeople() {
    var text = $('share-find').value.trim();
    clearTimeout(dialog.timer);
    if (text.length < 2) { showFound([], text ? t('share.find_more') : ''); return; }
    dialog.timer = setTimeout(function () {
      var token = ++dialog.token;
      api('/api/people?q=' + encodeURIComponent(text)).then(function (list) {
        if (token !== dialog.token) { return; }
        var fresh = (list || []).filter(function (p) { return !dialog.people.some(function (q) { return q.email === p.email; }); });
        showFound(fresh, t('share.find_none'));
      }, function (e) {
        if (token === dialog.token) { showFound([], e.message); }
      });
    }, 250);
  }

  // looksLikeAddress: a whole address that was typed can be taken as it is (the server checks that it has an account)
  function looksLikeAddress(s) { return /^[^\s@,;<>"]+@[^\s@,;<>"]+$/.test(s); }

  function findKey(ev) {
    var n = dialog.found.length;
    if (ev.key === 'ArrowDown' && n > 0) { ev.preventDefault(); dialog.active = (dialog.active + 1) % n; markActive(); }
    else if (ev.key === 'ArrowUp' && n > 0) { ev.preventDefault(); dialog.active = (dialog.active - 1 + n) % n; markActive(); }
    else if (ev.key === 'Enter') {
      ev.preventDefault();
      var typed = $('share-find').value.trim();
      if (dialog.active >= 0 && dialog.found[dialog.active]) { choose(dialog.found[dialog.active]); }
      else if (looksLikeAddress(typed)) { choose({ email: typed.toLowerCase(), name: '' }); }
    } else if (ev.key === 'Escape' && !$('share-found').hidden) {
      ev.preventDefault(); // the list closes, not the dialog
      showFound([], '');
    }
  }

  function share() {
    var everyone = $('share-to-everyone').checked;
    var typed = $('share-find').value.trim();
    if (!everyone && typed && looksLikeAddress(typed)) { choose({ email: typed.toLowerCase(), name: '' }); }
    if (!everyone && dialog.people.length === 0) { d.toast(t('share.need_people'), 'err'); return; }
    var body = { ids: dialog.ids };
    if (everyone) { body.everyone = true; } else { body.to = dialog.people.map(function (p) { return p.email; }); }
    var ok = $('share-ok');
    ok.disabled = true;
    post('/api/shares', body).then(function (r) {
      $('share-dialog').close();
      d.toast(t('share.done', { n: fmtNum(r.messages) }), 'ok');
      if (dialog.fromSelection) { picked = {}; }
      sharesChanged(dialog.ids);
    }, function (e) { d.toast(e.message, 'err'); }).then(function () { ok.disabled = false; });
  }

  // the list of the shares of the owner: every shared message with the people it is shared with
  function loadShares() {
    var list = $('shares-list');
    return api('/api/shares').then(function (r) {
      var mails = r.mails || [];
      var summary = mails.length === 0 ? t('share.mine_none') : t('share.mine_count', { n: fmtNum(mails.length) });
      if (mails.length >= r.limit) { summary += '  ' + t('share.mine_limit', { n: fmtNum(r.limit) }); }
      $('shares-summary').textContent = summary;
      list.replaceChildren();
      mails.forEach(function (m) {
        var li = el('li');
        var head = el('div', 'head');
        var a = el('a', 'subject', m.subject || t('search.no_subject'));
        a.href = '#m' + m.id;
        a.addEventListener('click', function (ev) { ev.preventDefault(); $('shares-dialog').close(); openMessage(m.id, ''); });
        head.append(a, el('span', 'when', [fmtDate(m.received_at), m.sender_name || m.sender_email].filter(Boolean).join('  ·  ')));
        if (m.mailbox) { head.append(el('span', 'ml-from-box', t('search.from_mailbox', { name: m.mailbox }))); }
        var chips = shareChips(m.shares, function (sh) { unshare([m.id], sh); });
        var all = el('button', 'ml-btn ml-btn-small ml-btn-ghost', t('share.unshare_all'));
        all.type = 'button';
        all.addEventListener('click', function () { unshare([m.id], null); });
        chips.append(all);
        li.append(head, chips);
        list.append(li);
      });
    }, function (e) {
      $('shares-summary').textContent = t('search.error', { message: e.message });
    });
  }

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

  // modeChoice is the choice of the owner of a mailbox of the register: who besides them sees its mail.
  function modeChoice(b) {
    var sel = el('select', 'ml-mode');
    sel.setAttribute('aria-label', t('status.k_visibility_of', { name: b.name }));
    [['shared', 'status.mode_shared'], ['private', 'status.mode_private']].forEach(function (o) {
      var opt = el('option', '', t(o[1]));
      opt.value = o[0];
      opt.selected = b.mode === o[0];
      sel.append(opt);
    });
    sel.addEventListener('change', function () {
      var wanted = sel.value;
      sel.disabled = true;
      d.call('POST', d.base + '/api/mailbox/' + b.number + '/mode', { mode: wanted }).then(function () {
        b.mode = wanted;
        d.toast(t('status.mode_saved'), 'ok');
      }, function (e) {
        if (e.status === 401) { window.location.assign(d.loginURL(null, e.code === 'no_access' ? 'error=no_access' : 'expired=1')); return; }
        sel.value = b.mode;
        d.toast(e.message, 'err');
      }).then(function () { sel.disabled = false; });
    });
    return sel;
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
      if (s.content_pending > 0) {
        rows.push([t('status.k_content'), t('status.content_pending', { n: fmtNum(s.content_pending) })]);
      }
      if (s.sync) { rows.push([t('status.k_process'), describeSync(s.sync)]); }
      (s.mailboxes || []).forEach(function (b) {
        var label = s.mailboxes.length > 1 ? t('status.k_visibility_of', { name: b.name }) : t('status.k_visibility');
        rows.push([label, modeChoice(b)]);
      });
      var dl = $('status-list');
      dl.replaceChildren();
      rows.forEach(function (r) {
        var dd = el('dd');
        if (typeof r[1] === 'string') { dd.textContent = r[1]; } else { dd.append(r[1]); }
        dl.append(el('dt', '', r[0]), dd);
      });
    }, function (e) {
      line.textContent = t('status.unavailable', { message: e.message });
    });
  }

  // ---- wiring --------------------------------------------------------------------------------------------------

  form.addEventListener('submit', function (ev) { ev.preventDefault(); runSearch(1); });
  pagers = [buildPager($('pager-top')), buildPager($('pager'))];
  $('close-viewer').addEventListener('click', closeViewer);
  $('open-outlook').addEventListener('click', openInOutlook);
  $('v-colors').addEventListener('click', function () {
    if (viewing && viewing.htmlURL) { viewing.original = !viewing.original; loadFrame(); }
  });
  // a message that is open follows the theme when the person switches it
  new MutationObserver(function () {
    if (viewing && viewing.htmlURL) { viewing.original = false; loadFrame(); }
  }).observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] });
  $('clear').addEventListener('click', clearAll);
  if (fields.unread) {
    fields.unread.addEventListener('click', function () { setUnread(!unreadOnly); runSearch(1); });
  }
  ['sort', 'attach', 'since', 'until'].forEach(function (k) {
    fields[k].addEventListener('change', function () { runSearch(1); });
  });
  var details = $('open-status');
  if (details) {
    details.addEventListener('click', function () {
      var dlg = $('status-dialog');
      if (dlg && dlg.showModal) { loadStatus().then(function () { dlg.showModal(); }); }
    });
  }
  if (canShare) {
    $('select-page').addEventListener('change', function () { selectPage($('select-page').checked); });
    $('clear-selection').addEventListener('click', clearSelection);
    $('share-selected').addEventListener('click', function () { openShareDialog(pickedIDs(), true); });
    $('v-share').addEventListener('click', function () { if (viewing) { openShareDialog([viewing.id]); } });
    $('share-to-people').addEventListener('change', choiceChanged);
    $('share-to-everyone').addEventListener('change', choiceChanged);
    $('share-find').addEventListener('input', findPeople);
    $('share-find').addEventListener('keydown', findKey);
    $('share-find').addEventListener('blur', function () { setTimeout(function () { showFound([], ''); }, 150); });
    $('share-ok').addEventListener('click', share);
    $('share-cancel').addEventListener('click', function () { $('share-dialog').close(); });
    $('open-shares').addEventListener('click', function () { loadShares().then(function () { $('shares-dialog').showModal(); }); });
    $('close-shares').addEventListener('click', function () { $('shares-dialog').close(); });
  }
  var closeStatus = $('close-status');
  if (closeStatus) { closeStatus.addEventListener('click', function () { $('status-dialog').close(); }); }
  document.addEventListener('keydown', function (ev) {
    if (ev.key === 'Escape' && !document.querySelector('dialog[open]')) { closeViewer(); }
    var typing = /^(INPUT|SELECT|TEXTAREA)$/.test(document.activeElement.tagName);
    if (ev.key === '/' && !typing && !document.querySelector('dialog[open]')) { ev.preventDefault(); fields.q.focus(); }
  });

  applyParams(new URLSearchParams(location.search));
  runSearch(page);
  loadStatus();
})();
