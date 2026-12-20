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
      upd_available: 'A new version {v} of MailLens is being downloaded…', upd_ready: 'Version {v} is ready: "Restart now" puts it in place.', upd_now: 'Restart now',
      upd_ready_auto: 'Version {v} is ready: MailLens restarts with it after the next sync.',
      upd_title: 'Updates', upd_minutes: 'Minutes between two looks for a new version (0: no automatic update)', upd_check: 'Check now',
      upd_hint: 'The program comes from the page: when the page runs a newer version, MailLens downloads it and restarts with it after a sync. With 0 it looks only when you press "Check now", and changes only when you press "Restart now".',
      upd_this: 'This is version {v}.', upd_checking: 'Looking…', upd_never: 'Not looked yet since MailLens started.',
      upd_none: 'Last looked {time}: no newer version (the page runs {v}).', upd_failed: 'Last looked {time}: {e}',
      err_update_minutes: 'The minutes between two looks for a new version must be between 1 and 1440, or 0 for no automatic update.',
      upd_error: 'Version {v} could not be installed: {e}', pst_none: 'No data file is open in Outlook.', pst_some: 'Open in Outlook: {list}',
      outlook_unknown: 'Outlook could not be asked: {e}',
      err_not_allowed: 'This account may not sync a mailbox with MailLens: ask the administrator of the page.',
      err_signed_out: 'The sign-in of this computer ended: sign in again.', err_clients_off: 'This page accepts no clients: ask its administrator.',
      err_no_page: 'This address does not answer as a MailLens page.', err_no_server: 'Give the address of the page first.',
      err_unreachable: 'The page cannot be reached: is the network there?', err_browser: 'The browser cannot be opened.',
      err_folder_make: 'The folder of the attachments cannot be made.', err_choose_mode: 'Choose who sees the mailbox.',
      err_choose_attachments: 'Choose where the attachments are kept.', err_choose_folder: 'Choose the folder of the attachments (a whole path, such as D:\\MailLens).',
      err_no_server_attachments: 'This page keeps no attachments: choose a folder, or none.',
      err_folder_share: 'The path for the page must be a share, such as \\\\server\\share\\MailLens.',
      text_size: 'Size of the text', smaller: 'Smaller text', larger: 'Larger text', theme: 'Dark or light',
      notice: 'Notice of unread mail', notice_on: 'When mail of the Inbox stays unread for a while, send a notice to another mailbox',
      notice_to: 'Send the notice to (an e-mail address)', notice_after: 'Minutes unread before the notice',
      notice_max_age: 'Only mail received within (minutes)', notice_body: 'Characters of the text (0: none)',
      notice_via: 'Who sends the notice', via_server: 'The MailLens server, with its own mail settings (nothing to fill in)',
      via_server_off: 'The MailLens server (this server sends no notices)', via_client: 'This computer, through a mail server (fill it in)',
      smtp_host: 'Mail server', smtp_port: 'Port', smtp_security: 'Security', sec_none: 'None (own network)',
      smtp_user: 'User (empty: no login)', smtp_password: 'Password', smtp_from: 'From address', pass_kept: 'kept: leave empty to keep it',
      notice_test: 'Send a test mail', test_sending: 'Sending…', test_sent: 'The test mail was sent: look in {to} (and in its spam folder).',
      notice_hint: 'A notice lists only the sender, the time, the subject and the start of the text, never an attachment. Each mail is told about once, and at most 30 notices go out an hour.',
      notice_by_server: 'On, sent by the server', notice_by_client: 'On, sent by this computer', notice_last: 'last notice {time} ({n} mail(s) since MailLens started)',
      notice_waiting: 'waiting for Outlook', notice_braked: 'the limit of notices of this hour is reached',
      err_no_server_notices: 'This server sends no notices: have this computer send them.', err_choose_via: 'Choose who sends the notice.',
      err_notice_to: 'Give the e-mail address the notice goes to.', err_notice_after: 'The minutes unread must be between 1 and 720.',
      err_notice_max_age: 'The minutes of the oldest mail must be more than the minutes unread, and at most 4320 (three days).',
      err_notice_body: 'The characters of the text must be between 0 and 2000.', err_smtp_host: 'Give the mail server (a name or an address, without a port).',
      err_smtp_port: 'The port must be between 1 and 65535.', err_smtp_security: 'Choose the security of the mail server.',
      err_smtp_from: 'Give the address the notice comes from.', err_smtp_login: 'A user needs its password; leave the user empty for no login.',
      err_mail_failed: 'The mail server did not take the mail:', err_too_many: 'Too many mails in a short time: try again later.',
      err_no_notices: 'This server sends no notices.'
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
      upd_available: '正在下载 MailLens 新版本 {v}…', upd_ready: '新版本 {v} 已准备好，按“立即重启”换上。', upd_now: '立即重启',
      upd_ready_auto: '新版本 {v} 已准备好，下次同步后自动重启换上。',
      upd_title: '更新', upd_minutes: '每隔多少分钟检查新版本（0 = 关闭自动更新）', upd_check: '立即检查',
      upd_hint: '程序来自网页：网页换了新版本后，MailLens 会下载它，在一次同步结束后自动重启换上。设为 0 后，只有按“立即检查”才会查找，按“立即重启”才会换上。',
      upd_this: '当前版本 {v}。', upd_checking: '正在检查…', upd_never: '本次启动后还没有检查过。',
      upd_none: '上次检查 {time}：没有更新的版本（网页是 {v}）。', upd_failed: '上次检查 {time}：{e}',
      err_update_minutes: '检查新版本的间隔必须在 1 到 1440 分钟之间，或者填 0 关闭自动更新。',
      upd_error: '新版本 {v} 无法安装：{e}', pst_none: 'Outlook 中没有打开数据文件。', pst_some: 'Outlook 中打开的：{list}',
      outlook_unknown: '无法读取 Outlook：{e}',
      err_not_allowed: '这个账号不能用 MailLens 同步邮箱，请联系网页管理员。',
      err_signed_out: '这台电脑的登录已失效，请重新登录。', err_clients_off: '这个网页不接受客户端，请联系管理员。',
      err_no_page: '这个地址不是 MailLens 网页。', err_no_server: '请先填写网页地址。',
      err_unreachable: '连不上网页：网络通吗？', err_browser: '无法打开浏览器。',
      err_folder_make: '无法创建附件文件夹。', err_choose_mode: '请选择谁能看到这个邮箱。',
      err_choose_attachments: '请选择附件保存在哪里。', err_choose_folder: '请选择附件文件夹（完整路径，例如 D:\\MailLens）。',
      err_no_server_attachments: '这个网页不保存附件：请选择文件夹，或者不保存。',
      err_folder_share: '网页访问的路径必须是共享路径，例如 \\\\server\\share\\MailLens。',
      text_size: '文字大小', smaller: '缩小文字', larger: '放大文字', theme: '切换深色 / 浅色',
      notice: '未读邮件提醒', notice_on: '收件箱的邮件一段时间后仍未读时，发一封提醒邮件到另一个邮箱',
      notice_to: '提醒发到（邮箱地址）', notice_after: '未读多少分钟后提醒',
      notice_max_age: '只提醒多少分钟内收到的', notice_body: '显示正文字数（0 = 不显示）',
      notice_via: '由谁发送提醒', via_server: '由 MailLens 服务器发送（用服务器的邮件设置，不用填写）',
      via_server_off: '由 MailLens 服务器发送（这个服务器不发送提醒）', via_client: '由这台电脑发送（需要填写邮件服务器）',
      smtp_host: '邮件服务器', smtp_port: '端口', smtp_security: '加密', sec_none: '不加密（内网）',
      smtp_user: '账号（不需要登录就空着）', smtp_password: '密码', smtp_from: '发件人地址', pass_kept: '已保存，留空不变',
      notice_test: '发送测试邮件', test_sending: '正在发送…', test_sent: '测试邮件已发出，请查看 {to}（也看看垃圾邮件）。',
      notice_hint: '提醒只列出发件人、时间、主题和正文开头，不带附件。每封邮件只提醒一次，每小时最多发 30 封提醒。',
      notice_by_server: '已开启，由服务器发送', notice_by_client: '已开启，由这台电脑发送', notice_last: '上次提醒 {time}（本次启动后共 {n} 封邮件）',
      notice_waiting: '等待 Outlook', notice_braked: '本小时的提醒已达上限',
      err_no_server_notices: '这个服务器不发送提醒：请改为由这台电脑发送。', err_choose_via: '请选择由谁发送提醒。',
      err_notice_to: '请填写提醒发往的邮箱地址。', err_notice_after: '未读分钟数必须在 1 到 720 之间。',
      err_notice_max_age: '"只提醒多少分钟内收到的"必须大于未读分钟数，且不超过 4320（三天）。',
      err_notice_body: '正文字数必须在 0 到 2000 之间。', err_smtp_host: '请填写邮件服务器（名称或地址，不带端口）。',
      err_smtp_port: '端口必须在 1 到 65535 之间。', err_smtp_security: '请选择邮件服务器的加密方式。',
      err_smtp_from: '请填写发件人地址。', err_smtp_login: '填了账号就要填密码；不需要登录就把账号空着。',
      err_mail_failed: '邮件服务器没有接受这封邮件：', err_too_many: '发送太频繁，请稍后再试。',
      err_no_notices: '这个服务器不发送提醒。'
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

  // errText is the text of an error in the language of the window, when its code has one. A mail server that refused a mail
  // keeps its own words (the phase and the answer of the server) after the text of the window.
  function errText(code, text) {
    var k = code ? 'err_' + code : '';
    var own = (k && TEXT[lang] && TEXT[lang][k]) || '';
    if (code === 'mail_failed' && own) { return own + ' ' + (text || ''); }
    return own || text;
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
    document.querySelectorAll('[data-t-title]').forEach(function (el) {
      var s = t(el.getAttribute('data-t-title'));
      el.title = s;
      el.setAttribute('aria-label', s);
    });
    document.querySelectorAll('[data-t-label]').forEach(function (el) { el.setAttribute('aria-label', t(el.getAttribute('data-t-label'))); });
    document.querySelectorAll('.lang button').forEach(function (b) { b.classList.toggle('on', b.getAttribute('data-lang') === lang); });
  }

  function view(name) {
    ['server', 'login', 'setup', 'running'].forEach(function (v) { $('v-' + v).hidden = v !== name; });
  }

  function busy(btn, on) { if (btn) { btn.disabled = on; } }

  // ---- the look: theme and size of the text (the program keeps them; the page arrives with them on <html>) ----

  var root = document.documentElement;
  var look = { theme: root.getAttribute('data-theme') || '', size: parseInt(root.getAttribute('data-size'), 10) || 4 };
  var darkQuery = window.matchMedia ? window.matchMedia('(prefers-color-scheme: dark)') : null;

  function shownTheme() { return look.theme || (darkQuery && darkQuery.matches ? 'dark' : 'light'); }

  function applyLook() {
    if (look.theme) { root.setAttribute('data-theme', look.theme); } else { root.removeAttribute('data-theme'); }
    root.setAttribute('data-size', String(look.size));
    $('smaller').disabled = look.size <= 1;
    $('larger').disabled = look.size >= 7;
  }

  function saveLook(body) { call('POST', '/api/look', body).catch(function () {}); }

  // ---- what the program says ----

  function render(s) {
    var first = state === null;
    state = s;
    if (first) { // later the choices of the person count (they are saved by /api/lang and /api/look)
      lang = s.lang || lang;
      translate();
      look.theme = s.theme || '';
      look.size = s.text_size || look.size;
      applyLook();
    }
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
    viaServer(!!(s.hello && s.hello.notices));
    var radio = document.querySelector('input[name=att][value=server]');
    radio.disabled = !server;
    radio.nextElementSibling.textContent = server ? t('att_server') : t('att_server_off');
    $('setup-cancel').hidden = s.phase !== 'running';
    $('start').textContent = s.phase === 'running' ? t('save') : t('start');
    renderUpdateLine(s);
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
    fillNotice(c.notice || {}, !!(s.hello && s.hello.notices));
    $('u-min').value = c.update_minutes !== undefined && c.update_minutes !== null ? c.update_minutes : 10;
    folderBox();
    askOutlook();
  }

  function folderBox() {
    var on = document.querySelector('input[name=att]:checked');
    $('folder-box').classList.toggle('off', !on || on.value !== 'folder');
  }

  // renderUpdateLine says in the set up what came of the last look for a new version.
  function renderUpdateLine(s) {
    var u = s.update || {};
    var line = '', cls = 'hint';
    if (u.checking) { line = u.available && !u.ready && !u.error ? t('upd_available', { v: u.available }) : t('upd_checking'); }
    else if (u.check_error) { line = t('upd_failed', { time: fmt(u.checked), e: errText(u.check_code, u.check_error) }); cls = 'hint bad'; }
    else if (u.error) { line = t('upd_failed', { time: fmt(u.checked), e: t('upd_error', { v: u.available, e: u.error }) }); cls = 'hint bad'; }
    else if (u.ready) { line = readyText(u); cls = 'hint ok'; }
    else if (u.checked) { line = t('upd_none', { time: fmt(u.checked), v: u.page }); }
    else { line = t('upd_never'); }
    $('u-line').className = cls;
    $('u-line').textContent = t('upd_this', { v: s.version }) + ' ' + line;
    $('u-check').disabled = !!u.checking;
    $('u-now').hidden = !u.ready || !!u.error; // the one on top is out of sight down here
  }

  function readyText(u) { return t(u.auto ? 'upd_ready_auto' : 'upd_ready', { v: u.available }); }

  // ---- the notice of unread mail ----

  function num(id, def) {
    var v = parseInt($(id).value, 10);
    return isNaN(v) ? def : v;
  }

  function fillNotice(n, serverNotices) {
    $('n-on').checked = !!n.enabled;
    $('n-to').value = n.to || '';
    $('n-after').value = n.after_minutes || 10;
    $('n-max').value = n.max_age_minutes || 60;
    $('n-body').value = n.body_chars !== undefined && n.body_chars !== null ? n.body_chars : 300;
    var via = n.via || (serverNotices ? 'server' : 'client');
    document.querySelectorAll('input[name=via]').forEach(function (r) { r.checked = r.value === via; });
    $('s-host').value = n.smtp_host || '';
    $('s-port').value = n.smtp_port || 587;
    $('s-sec').value = n.smtp_security || 'starttls';
    $('s-user').value = n.smtp_user || '';
    $('s-pass').value = '';
    $('s-pass').placeholder = n.smtp_password_set ? t('pass_kept') : '';
    $('s-from').value = n.smtp_from || '';
    $('n-test-result').textContent = '';
    noticeBox();
  }

  function viaServer(serverNotices) {
    var radio = document.querySelector('input[name=via][value=server]');
    radio.disabled = !serverNotices;
    $('via-server-text').textContent = serverNotices ? t('via_server') : t('via_server_off');
  }

  function noticeBox() {
    $('n-box').classList.toggle('off', !$('n-on').checked);
    var via = document.querySelector('input[name=via]:checked');
    $('smtp-box').classList.toggle('gone', !via || via.value !== 'client');
  }

  function noticeForm() {
    var via = document.querySelector('input[name=via]:checked');
    return {
      enabled: $('n-on').checked, via: via ? via.value : '', to: $('n-to').value,
      after_minutes: num('n-after', 0), max_age_minutes: num('n-max', 0), body_chars: num('n-body', -1),
      smtp_host: $('s-host').value, smtp_port: num('s-port', 0), smtp_security: $('s-sec').value,
      smtp_user: $('s-user').value, smtp_password: $('s-pass').value, smtp_from: $('s-from').value
    };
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
    if (s.notice && s.notice.on) {
      var n = s.notice;
      var nl = n.via === 'server' ? t('notice_by_server') : t('notice_by_client');
      if (n.last_sent) { nl += '  ·  ' + t('notice_last', { time: fmt(n.last_sent), n: n.sent }); }
      if (n.braked) { nl += '  ·  ' + t('notice_braked'); } else if (n.waiting) { nl += '  ·  ' + t('notice_waiting'); }
      if (n.problem) { nl += '  ·  ' + n.problem; }
      add(t('notice'), nl);
    }
    $('sync-now').disabled = st.state === 'syncing';
  }

  function renderUpdate(u) {
    var box = $('update');
    box.replaceChildren();
    if (!u.available) { box.hidden = true; return; }
    box.hidden = false;
    var msg = document.createElement('span');
    if (u.error) { msg.textContent = t('upd_error', { v: u.available, e: u.error }); }
    else if (u.ready) { msg.textContent = readyText(u); }
    else { msg.textContent = t('upd_available', { v: u.available }); }
    box.append(msg);
    if (u.ready && !u.error) {
      var b = document.createElement('button');
      b.type = 'button';
      b.className = 'primary';
      b.textContent = t('upd_now');
      b.addEventListener('click', restartNow);
      box.append(b);
    }
  }

  function restartNow() { call('POST', '/api/update').catch(function (e) { showError(e.message); }); }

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
  $('theme').addEventListener('click', function () {
    look.theme = shownTheme() === 'dark' ? 'light' : 'dark';
    applyLook();
    saveLook({ theme: look.theme });
  });
  $('smaller').addEventListener('click', function () {
    look.size = Math.max(1, look.size - 1);
    applyLook();
    saveLook({ text_size: look.size });
  });
  $('larger').addEventListener('click', function () {
    look.size = Math.min(7, look.size + 1);
    applyLook();
    saveLook({ text_size: look.size });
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
  $('n-on').addEventListener('change', noticeBox);
  document.querySelectorAll('input[name=via]').forEach(function (r) { r.addEventListener('change', noticeBox); });
  $('n-test').addEventListener('click', function () {
    var out = $('n-test-result');
    var to = $('n-to').value;
    out.className = 'hint';
    out.textContent = t('test_sending');
    busy($('n-test'), true);
    call('POST', '/api/notice/test', noticeForm()).then(function () {
      out.className = 'hint ok';
      out.textContent = t('test_sent', { to: to });
    }, function (e) {
      out.className = 'hint bad';
      out.textContent = e.message;
    }).then(function () { busy($('n-test'), false); showError(''); });
  });
  $('u-check').addEventListener('click', function () { // the state says when it ended, and frees the button then
    showError('');
    busy($('u-check'), true);
    call('POST', '/api/update/check', {}).then(refresh, function (e) { busy($('u-check'), false); showError(e.message); });
  });
  $('u-now').addEventListener('click', restartNow);
  $('pick').addEventListener('click', function () {
    call('POST', '/api/folder', {}).then(function (r) { if (r.path) { $('folder').value = r.path; } }, function (e) { showError(e.message); });
  });
  $('f-setup').addEventListener('submit', function (ev) {
    ev.preventDefault();
    var mode = document.querySelector('input[name=mode]:checked');
    var att = document.querySelector('input[name=att]:checked');
    act($('start'), 'POST', '/api/start', {
      mailbox_name: $('mailbox-name').value, mode: mode ? mode.value : '', attachments: att ? att.value : '',
      folder: $('folder').value, folder_shared: $('folder-shared').value, pst: $('pst').checked, autostart: $('autostart').checked,
      notice: noticeForm(), update_minutes: num('u-min', -1)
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
  applyLook();
  refresh();
  polling = setInterval(function () { if (!document.hidden) { refresh(); } }, 2000);
})();
