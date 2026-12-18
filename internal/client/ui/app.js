/* The window of the client of MailLens. The program decides and checks everything; this page asks it (/api/...) and
   shows what it says. Every change carries the header X-MailLens-Client. */
(function () {
  'use strict';

  var TEXT = {
    en: {
      hide: 'Hide', quit: 'Quit MailLens', server_title: 'Connect to MailLens',
      server_text: 'The address of the MailLens page that keeps your mail. Your administrator gives it to you.',
      server_label: 'Address of the page', connect: 'Connect', login_title: 'Sign in', login_text: 'MailLens at',
      change: 'change', user: 'Account', password: 'Password', sign_in: 'Sign in', or: 'or', sso: 'Sign in with Windows',
      sso_wait: 'Finish the Windows sign-in in your browser…', cancel: 'Cancel', sign_out: 'Sign out',
      setup_title: 'Sync your mailbox',
      setup_text: 'MailLens reads your Outlook on this computer and keeps a searchable copy on the page. Nothing is changed in Outlook.',
      mailbox_name: 'Name of the mailbox on the page', who_sees: 'Who sees it',
      mode_private: 'Only me (you can share mail, or the whole mailbox, later on the page)',
      mode_shared: 'Everybody who signs in: the mail they are part of', attachments: 'Attachments',
      att_server: 'Keep them on the page (recommended)', att_server_off: 'Keep them on the page (this page does not keep attachments)',
      att_folder: 'Keep them in a folder', att_none: 'Do not keep them (the names are still listed)', browse: 'Browse…',
      folder_shared: 'How the page reaches this folder (a share; empty: the folder above)',
      folder_hint: 'The page can hand attachments out only from a folder it can reach: a share such as \\\\server\\share\\…, not a disk of this computer.',
      att_move_hint: 'Changing the place later does not move the attachments that are kept already.',
      pst: 'Also the data files (.pst) that are open in Outlook', autostart: 'Start MailLens when I sign in to Windows',
      start: 'Start the sync', save: 'Save', settings: 'Settings', open_page: 'Open the page', sync_now: 'Sync now',
      tray_hint: 'Closing this window keeps MailLens syncing in the notification area (next to the clock).',
      mailbox_line: 'Mailbox {n} on {server}', mode_is_private: 'only you see it', mode_is_shared: 'shared',
      st_starting: 'Starting…', st_syncing: 'Syncing with Outlook…', st_idle: 'Up to date', st_waiting_outlook: 'Waiting for Outlook',
      st_locked: 'Another sync of this mailbox is running (another computer?)', st_mismatch: 'The mailbox on the page belongs to another Outlook mailbox',
      st_error: 'The sync failed: it tries again soon', st_not_allowed: 'This account may not sync a mailbox: ask the administrator of the page',
      st_signed_out: 'Signed out', st_stopped: 'Stopped',
      last_finished: 'Last sync', next_run: 'Next sync', last_result: 'Last run', last_counts: '{a} new, {u} updated, {d} deleted, {f} unreadable, {at} new attachment(s)',
      left: 'still to do', took: 'took {t}',
      upd_available: 'A new version {v} of MailLens is being downloaded…', upd_ready: 'Version {v} is ready.', upd_now: 'Restart now',
      upd_error: 'Version {v} could not be installed: {e}', pst_none: 'No data file is open in Outlook.', pst_some: 'Open in Outlook: {list}',
      outlook_unknown: 'Outlook could not be asked: {e}',
      err_not_allowed: 'This account may not sync a mailbox with MailLens: ask the administrator of the page.',
      err_signed_out: 'The sign-in of this computer ended: sign in again.', err_clients_off: 'This page accepts no clients: ask its administrator.',
      err_no_page: 'This address does not answer as a MailLens page.', err_no_server: 'Give the address of the page first.',
      err_unreachable: 'The page cannot be reached: is the network there?', err_browser: 'The browser cannot be opened.',
      err_folder_make: 'The folder of the attachments cannot be made.', err_choose_mode: 'Choose who sees the mailbox.',
      err_choose_attachments: 'Choose where the attachments are kept.', err_choose_folder: 'Choose the folder of the attachments (a whole path, such as D:\\MailLens).',
      err_no_server_attachments: 'This page keeps no attachments: choose a folder, or none.',
      err_folder_share: 'The path for the page must be a share, such as \\\\server\\share\\MailLens.'
    },
    zh: {
      hide: '隐藏', quit: '退出 MailLens', server_title: '连接 MailLens',
      server_text: '保存你邮件的 MailLens 网页地址，向管理员索取。',
      server_label: '网页地址', connect: '连接', login_title: '登录', login_text: 'MailLens 网页：',
      change: '更换', user: '账号', password: '密码', sign_in: '登录', or: '或', sso: '使用 Windows 登录',
      sso_wait: '请在浏览器中完成 Windows 登录…', cancel: '取消', sign_out: '退出登录',
      setup_title: '同步你的邮箱',
      setup_text: 'MailLens 读取这台电脑上的 Outlook，在网页上保存一份可以搜索的副本。不会改动 Outlook 里的任何东西。',
      mailbox_name: '邮箱在网页上的名称', who_sees: '谁能看到',
      mode_private: '只有我（以后可以在网页上分享单封邮件或整个邮箱）',
      mode_shared: '所有登录的人：与自己相关的邮件', attachments: '附件',
      att_server: '保存到服务器（推荐）', att_server_off: '保存到服务器（这个网页不保存附件）',
      att_folder: '保存到文件夹', att_none: '不保存（仍然列出附件名称）', browse: '浏览…',
      folder_shared: '网页访问这个文件夹的路径（共享路径；空着就用上面的文件夹）',
      folder_hint: '网页只能从它访问得到的文件夹提供附件下载：像 \\\\server\\share\\… 这样的共享路径，而不是这台电脑的本地磁盘。',
      att_move_hint: '以后更改位置，已经保存的附件不会被搬过去。',
      pst: '同时同步 Outlook 中打开的数据文件 (.pst)', autostart: '登录 Windows 时自动启动 MailLens',
      start: '开始同步', save: '保存', settings: '设置', open_page: '打开网页', sync_now: '立即同步',
      tray_hint: '关闭这个窗口后，MailLens 会在右下角的通知区域（时钟旁边）继续同步。',
      mailbox_line: '{server} 上的第 {n} 号邮箱', mode_is_private: '只有你能看到', mode_is_shared: '共享',
      st_starting: '正在启动…', st_syncing: '正在与 Outlook 同步…', st_idle: '已是最新', st_waiting_outlook: '等待 Outlook',
      st_locked: '这个邮箱的另一个同步正在运行（另一台电脑？）', st_mismatch: '网页上的这个邮箱属于另一个 Outlook 邮箱',
      st_error: '同步失败，稍后会再试', st_not_allowed: '这个账号不能同步邮箱，请联系网页管理员',
      st_signed_out: '已退出登录', st_stopped: '已停止',
      last_finished: '上次同步', next_run: '下次同步', last_result: '上次结果', last_counts: '新增 {a}，更新 {u}，删除 {d}，无法读取 {f}，新附件 {at} 个',
      left: '尚未完成', took: '用时 {t}',
      upd_available: '正在下载 MailLens 新版本 {v}…', upd_ready: '新版本 {v} 已准备好。', upd_now: '立即重启',
      upd_error: '新版本 {v} 无法安装：{e}', pst_none: 'Outlook 中没有打开数据文件。', pst_some: 'Outlook 中打开的：{list}',
      outlook_unknown: '无法读取 Outlook：{e}',
      err_not_allowed: '这个账号不能用 MailLens 同步邮箱，请联系网页管理员。',
      err_signed_out: '这台电脑的登录已失效，请重新登录。', err_clients_off: '这个网页不接受客户端，请联系管理员。',
      err_no_page: '这个地址不是 MailLens 网页。', err_no_server: '请先填写网页地址。',
      err_unreachable: '连不上网页：网络通吗？', err_browser: '无法打开浏览器。',
      err_folder_make: '无法创建附件文件夹。', err_choose_mode: '请选择谁能看到这个邮箱。',
      err_choose_attachments: '请选择附件保存在哪里。', err_choose_folder: '请选择附件文件夹（完整路径，例如 D:\\MailLens）。',
      err_no_server_attachments: '这个网页不保存附件：请选择文件夹，或者不保存。',
      err_folder_share: '网页访问的路径必须是共享路径，例如 \\\\server\\share\\MailLens。'
    }
  };

  var $ = function (id) { return document.getElementById(id); };
  var lang = 'zh';
  var state = null;
  var editing = false; // the set up is open while the sync runs
  var filled = false;  // the form of the set up holds the choices already
  var polling = null;

  function t(key, p) {
    var s = (TEXT[lang] && TEXT[lang][key]) || TEXT.en[key] || key;
    if (p) { Object.keys(p).forEach(function (k) { s = s.split('{' + k + '}').join(p[k]); }); }
    return s;
  }

  function call(method, path, body) {
    var opt = { method: method, headers: { 'X-MailLens-Client': '1', 'Accept': 'application/json' }, credentials: 'same-origin' };
    if (body !== undefined) { opt.headers['Content-Type'] = 'application/json'; opt.body = JSON.stringify(body); }
    return fetch(path, opt).then(function (r) {
      return r.json().catch(function () { return {}; }).then(function (d) {
        if (!r.ok) { throw new Error(errText(d.code, d.error || ('HTTP ' + r.status))); }
        return d;
      });
    });
  }

  // errText is the text of an error in the language of the window, when its code has one.
  function errText(code, text) {
    var k = code ? 'err_' + code : '';
    return (k && TEXT[lang] && TEXT[lang][k]) || text;
  }

  function showError(msg) {
    $('error').textContent = msg || '';
    $('error').hidden = !msg;
  }

  function fmt(iso) {
    if (!iso) { return ''; }
    var d = new Date(iso);
    return isNaN(d) ? '' : d.toLocaleString(lang === 'zh' ? 'zh-CN' : 'en-GB', { dateStyle: 'medium', timeStyle: 'short' });
  }

  function translate() {
    document.documentElement.lang = lang;
    document.querySelectorAll('[data-t]').forEach(function (el) { el.textContent = t(el.getAttribute('data-t')); });
    document.querySelectorAll('.lang button').forEach(function (b) { b.classList.toggle('on', b.getAttribute('data-lang') === lang); });
  }

  function view(name) {
    ['server', 'login', 'setup', 'running'].forEach(function (v) { $('v-' + v).hidden = v !== name; });
  }

  function busy(btn, on) { if (btn) { btn.disabled = on; } }

  // ---- what the program says ----

  function render(s) {
    var first = state === null;
    state = s;
    if (first) { lang = s.lang || lang; translate(); } // later the choice of the person counts (it is saved by /api/lang)
    $('version').textContent = 'MailLens ' + s.version;
    var phase = s.phase;
    if (phase === 'running' && editing) { phase = 'setup'; }
    view(phase);
    if (phase === 'server') {
      if (!$('server').value) { $('server').value = s.server || ''; }
    } else if (phase === 'login') {
      $('login-server').textContent = s.server;
      $('change-server').hidden = !!s.preset;
      $('sso-box').hidden = !(s.hello && s.hello.sso);
      $('sso-wait').hidden = !s.sso_wait;
      $('sso').disabled = !!s.sso_wait;
      $('f-login').hidden = s.hello ? !s.hello.password : false;
    } else if (phase === 'setup') {
      renderSetup(s);
    } else {
      renderRunning(s);
    }
    renderUpdate(s.update || {});
    if (s.error) { showError(errText(s.code, s.error)); }
  }

  function who(s) {
    var a = s.account || {};
    return [a.name, a.ee, a.email].filter(Boolean).join('  ·  ');
  }

  function renderSetup(s) {
    $('who').textContent = who(s);
    var server = !!(s.hello && s.hello.server);
    var radio = document.querySelector('input[name=att][value=server]');
    radio.disabled = !server;
    radio.nextElementSibling.textContent = server ? t('att_server') : t('att_server_off');
    $('setup-cancel').hidden = s.phase !== 'running';
    $('start').textContent = s.phase === 'running' ? t('save') : t('start');
    if (filled) { return; }
    filled = true;
    var c = s.settings || {};
    $('mailbox-name').value = c.mailbox_name || (s.account && s.account.name) || '';
    var mode = c.mode || 'private';
    document.querySelectorAll('input[name=mode]').forEach(function (r) { r.checked = r.value === mode; });
    var att = c.attachments || (server ? 'server' : 'folder');
    document.querySelectorAll('input[name=att]').forEach(function (r) { r.checked = r.value === att; });
    $('folder').value = c.folder || '';
    $('folder-shared').value = c.folder_shared || '';
    $('pst').checked = c.pst !== false;
    $('autostart').checked = s.phase === 'running' ? !!c.autostart : true;
    folderBox();
    askOutlook();
  }

  function folderBox() {
    var on = document.querySelector('input[name=att]:checked');
    $('folder-box').classList.toggle('off', !on || on.value !== 'folder');
  }

  function askOutlook() {
    call('POST', '/api/outlook').then(function (o) {
      if (o.mailbox && !(state.settings && state.settings.mailbox_name) && $('mailbox-name').value === ((state.account && state.account.name) || '')) {
        $('mailbox-name').value = o.mailbox;
      }
      var files = o.data_files || [];
      $('pst-list').textContent = files.length ? t('pst_some', { list: files.join(', ') }) : t('pst_none');
    }, function (e) {
      $('pst-list').textContent = t('outlook_unknown', { e: e.message });
    });
  }

  var STATE_CLASS = { idle: 'ok', syncing: 'busy', starting: 'busy', waiting_outlook: 'warn', locked: 'warn', error: 'bad', mismatch: 'bad', not_allowed: 'bad', signed_out: 'bad' };

  function renderRunning(s) {
    $('who2').textContent = who(s);
    var box = s.mailbox;
    $('box-title').textContent = (box && box.name) || (s.settings && s.settings.mailbox_name) || '';
    $('box-line').textContent = box ? t('mailbox_line', { n: box.number, server: s.server }) + '  ·  ' + (box.mode === 'shared' ? t('mode_is_shared') : t('mode_is_private')) : s.server;
    var st = s.status || { state: 'starting' };
    var el = $('state');
    el.className = 'state ' + (STATE_CLASS[st.state] || '');
    el.replaceChildren();
    var text = document.createElement('span');
    text.textContent = t('st_' + st.state);
    if (st.detail) {
      var d = document.createElement('span');
      d.className = 'detail';
      d.textContent = st.detail;
      text.append(d);
    }
    el.append(text);
    var dl = $('last');
    dl.replaceChildren();
    var add = function (k, v) {
      if (!v) { return; }
      var dt = document.createElement('dt'); dt.textContent = k;
      var dd = document.createElement('dd'); dd.textContent = v;
      dl.append(dt, dd);
    };
    add(t('last_finished'), fmt(st.last_finished));
    if (st.last) {
      var l = st.last;
      var line = t('last_counts', { a: l.added, u: l.updated, d: l.deleted, f: l.failed, at: l.attachments }) + '  ·  ' + t('took', { t: l.took });
      if (l.left) { line += '  ·  ' + t('left') + ' ' + l.left; }
      add(t('last_result'), line);
    }
    add(t('next_run'), st.state === 'syncing' ? '' : fmt(st.next));
    $('sync-now').disabled = st.state === 'syncing';
  }

  function renderUpdate(u) {
    var box = $('update');
    box.replaceChildren();
    if (!u.available) { box.hidden = true; return; }
    box.hidden = false;
    var msg = document.createElement('span');
    if (u.error) { msg.textContent = t('upd_error', { v: u.available, e: u.error }); }
    else if (u.ready) { msg.textContent = t('upd_ready', { v: u.available }); }
    else { msg.textContent = t('upd_available', { v: u.available }); }
    box.append(msg);
    if (u.ready && !u.error) {
      var b = document.createElement('button');
      b.type = 'button';
      b.className = 'primary';
      b.textContent = t('upd_now');
      b.addEventListener('click', function () { call('POST', '/api/update').catch(function (e) { showError(e.message); }); });
      box.append(b);
    }
  }

  function refresh() {
    return call('GET', '/api/state').then(render, function (e) { showError(e.message); });
  }

  // ---- what the person does ----

  function act(btn, method, path, body, then) {
    busy(btn, true);
    showError('');
    return call(method, path, body).then(function (r) {
      if (then) { then(r); }
      return refresh();
    }, function (e) { showError(e.message); }).then(function () { busy(btn, false); });
  }

  document.querySelectorAll('.lang button').forEach(function (b) {
    b.addEventListener('click', function () {
      lang = b.getAttribute('data-lang');
      translate();
      if (state) { render(state); }
      call('POST', '/api/lang', { lang: lang }).catch(function () {});
    });
  });
  $('hide').addEventListener('click', function () { call('POST', '/api/hide').catch(function () {}); });
  $('quit').addEventListener('click', function () { call('POST', '/api/quit').catch(function () {}); });
  $('f-server').addEventListener('submit', function (ev) {
    ev.preventDefault();
    act(ev.submitter, 'POST', '/api/server', { server: $('server').value });
  });
  $('change-server').addEventListener('click', function () { view('server'); $('server').value = state ? state.server : ''; $('server').focus(); });
  $('f-login').addEventListener('submit', function (ev) {
    ev.preventDefault();
    act($('login-btn'), 'POST', '/api/login', { user: $('user').value, password: $('password').value }, function () {
      $('password').value = '';
      filled = false;
    });
  });
  $('sso').addEventListener('click', function () {
    act($('sso'), 'POST', '/api/sso/start', {}, function () { pollSSO(); });
  });
  $('sso-cancel').addEventListener('click', function () { act(null, 'POST', '/api/sso/cancel', {}); });
  document.querySelectorAll('.signout').forEach(function (b) {
    b.addEventListener('click', function () { editing = false; filled = false; act(b, 'POST', '/api/signout', {}); });
  });
  document.querySelectorAll('input[name=att]').forEach(function (r) { r.addEventListener('change', folderBox); });
  $('pick').addEventListener('click', function () {
    call('POST', '/api/folder', {}).then(function (r) { if (r.path) { $('folder').value = r.path; } }, function (e) { showError(e.message); });
  });
  $('f-setup').addEventListener('submit', function (ev) {
    ev.preventDefault();
    var mode = document.querySelector('input[name=mode]:checked');
    var att = document.querySelector('input[name=att]:checked');
    act($('start'), 'POST', '/api/start', {
      mailbox_name: $('mailbox-name').value, mode: mode ? mode.value : '', attachments: att ? att.value : '',
      folder: $('folder').value, folder_shared: $('folder-shared').value, pst: $('pst').checked, autostart: $('autostart').checked
    }, function () { editing = false; });
  });
  $('setup-cancel').addEventListener('click', function () { editing = false; filled = false; render(state); });
  $('settings').addEventListener('click', function () { editing = true; filled = false; render(state); });
  $('open-page').addEventListener('click', function () { call('POST', '/api/open-page', {}).catch(function (e) { showError(e.message); }); });
  $('sync-now').addEventListener('click', function () { act($('sync-now'), 'POST', '/api/sync', {}); });

  function pollSSO() {
    var tries = 0;
    var step = function () {
      call('POST', '/api/sso/poll', {}).then(function (r) {
        if (r.status === 'pending' && tries++ < 150) { setTimeout(step, 2000); return; }
        if (r.status !== 'ok' && r.status !== 'none') { showError(t('sso') + ': ' + r.status); }
        filled = false;
        refresh();
      }, function (e) { showError(e.message); refresh(); });
    };
    setTimeout(step, 1500);
  }

  translate();
  refresh();
  polling = setInterval(function () { if (!document.hidden) { refresh(); } }, 2000);
})();
