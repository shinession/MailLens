/* MailLens shell script: what every page needs. It reads the catalog the server put into the page (#ml-i18n), offers the
   helpers the other scripts use (window.mailLens) and wires the header and the footer: the theme button, the sign-out
   button, the picture of the person, the full-screen toggle and the scroll shortcuts. */
(function () {
  'use strict';

  var doc = document;
  var META = function (name) { var m = doc.querySelector('meta[name="' + name + '"]'); return m ? (m.getAttribute('content') || '') : ''; };
  var BASE = META('ml-base');
  var PHOTO = META('ml-photo');
  var catalog = {};
  try { catalog = JSON.parse(doc.getElementById('ml-i18n').textContent) || {}; } catch (e) { /* a page without texts shows the keys */ }

  // ---- texts ---------------------------------------------------------------------------------------------------

  // t returns the text of a key in the language of the page; {name} placeholders are filled from params.
  function t(key, params) {
    var s = catalog[key];
    if (s == null) { return key; }
    if (!params) { return s; }
    return s.replace(/\{([a-z][a-z0-9_]*)\}/g, function (m, k) { return params[k] != null ? String(params[k]) : m; });
  }

  // ---- calls to the server -------------------------------------------------------------------------------------

  // call sends a request the way the server expects it from this page (the header a cross-site form post cannot add)
  // and returns the JSON answer. A failure is an Error with status, code and data; its message is the text the
  // server wrote in the language of the page.
  function call(method, url, body) {
    var opt = { method: method, credentials: 'same-origin', headers: { 'X-Requested-With': 'maillens', 'Accept': 'application/json' } };
    if (body !== undefined) {
      opt.headers['Content-Type'] = 'application/json';
      opt.body = JSON.stringify(body);
    }
    return fetch(url, opt).then(function (res) {
      return res.text().then(function (text) {
        var data = null;
        try { data = text ? JSON.parse(text) : null; } catch (e) { /* not JSON */ }
        if (!res.ok) {
          var err = new Error((data && data.error) || t('ui.request_failed', { status: res.status }));
          err.status = res.status;
          err.code = data && data.code;
          err.data = data;
          throw err;
        }
        return data;
      });
    }, function () {
      var err = new Error(t('ui.network_error'));
      err.status = 0;
      throw err;
    });
  }

  // ---- toast ---------------------------------------------------------------------------------------------------

  var toastTimer = null;
  function toast(text, kind) {
    var el = doc.getElementById('toast');
    if (!el) {
      el = doc.createElement('div');
      el.id = 'toast';
      el.setAttribute('role', 'status');
      doc.body.appendChild(el);
    }
    el.className = 'toast ' + (kind || '');
    el.textContent = text;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(function () { el.classList.add('hidden'); }, kind === 'err' ? 12000 : 7000);
  }

  // ---- pictures of people --------------------------------------------------------------------------------------

  function photoURL(ee) {
    return PHOTO && ee ? PHOTO.replace('{ee_code}', encodeURIComponent(ee)) : '';
  }

  function initials(name) {
    return (name || '?').split(/\s+/).filter(Boolean).slice(0, 2).map(function (w) { return Array.from(w)[0]; }).join('').toUpperCase();
  }

  // The pictures of the employees are served by the Dash application below the same address. It answers a missing file
  // with a picture of 480 x 320 pixels (status 202), never with "not found", so an image that size is "no picture".
  var PLACEHOLDER = { w: 480, h: 320 };
  var MISSING_FOR = 10 * 60 * 1000;
  var missing = {};

  // avatar returns the initials in a circle, and swaps in the picture when it is found. size is "sm", "xs" or "".
  function avatar(name, url, size) {
    var cls = 'avatar' + (size ? ' ' + size : '');
    var holder = doc.createElement('span');
    holder.className = cls;
    holder.textContent = initials(name);
    if (!url || (missing[url] && Date.now() - missing[url] < MISSING_FOR)) { return holder; }
    var img = new Image();
    img.className = cls;
    img.alt = '';
    img.onload = function () {
      if (img.naturalWidth === PLACEHOLDER.w && img.naturalHeight === PLACEHOLDER.h) { missing[url] = Date.now(); return; }
      if (holder.parentNode) { holder.replaceWith(img); }
    };
    img.onerror = function () { missing[url] = Date.now(); };
    img.src = url;
    return holder;
  }

  // ---- icons ---------------------------------------------------------------------------------------------------

  // icon returns an icon of the sprite (static/icons.svg), drawn in the colour of the text around it. The templates draw the
  // same icons with the "icon" template.
  function icon(name) {
    var ns = 'http://www.w3.org/2000/svg';
    var svg = doc.createElementNS(ns, 'svg');
    svg.setAttribute('class', 'ml-icon');
    svg.setAttribute('aria-hidden', 'true');
    svg.setAttribute('focusable', 'false');
    var use = doc.createElementNS(ns, 'use');
    use.setAttribute('href', BASE + '/static/icons.svg#' + name);
    svg.appendChild(use);
    return svg;
  }

  // ---- sign-in -------------------------------------------------------------------------------------------------

  // loginURL is the address of the login page that comes back to next (this page by default). extra is one more query
  // parameter that says why the person is sent there, for example "expired=1" for a session that ended while the page was
  // open.
  function loginURL(next, extra) {
    var url = BASE + '/login?next=' + encodeURIComponent(next || (window.location.pathname + window.location.search));
    return extra ? url + '&' + extra : url;
  }

  function logout() {
    return call('POST', BASE + '/auth/logout').then(function () {
      window.location.assign(BASE + '/login?signed_out=1');
    }, function (err) { toast(err.message, 'err'); });
  }

  // ---- theme ---------------------------------------------------------------------------------------------------

  function toggleTheme() {
    var root = doc.documentElement;
    var next = root.getAttribute('data-theme') === 'dark' ? 'light' : 'dark';
    root.setAttribute('data-theme', next);
    var key = window.mailLensTheme ? window.mailLensTheme.key : 'maillens.theme'; // the key is defined by theme-init.js
    try { window.localStorage.setItem(key, next); } catch (e) { /* the choice just does not survive a reload */ }
  }

  // ---- header and footer ---------------------------------------------------------------------------------------

  // The pages below the header stick to its bottom edge, so they need its height.
  function trackBar(id, prop) {
    var el = doc.getElementById(id);
    if (!el) { return; }
    var set = function () { doc.documentElement.style.setProperty(prop, el.offsetHeight + 'px'); };
    set();
    if (window.ResizeObserver) { new ResizeObserver(set).observe(el); } else { window.addEventListener('resize', set); }
  }

  function scrollBehavior() {
    return window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth';
  }

  function scrollToTop() {
    window.scrollTo({ top: 0, behavior: scrollBehavior() });
  }

  function scrollToBottom() {
    var bottom = Math.max(doc.documentElement.scrollHeight, doc.body ? doc.body.scrollHeight : 0);
    window.scrollTo({ top: bottom, behavior: scrollBehavior() });
  }

  function syncFullscreen() {
    var active = !!doc.fullscreenElement;
    doc.querySelectorAll('[data-fullscreen-toggle]').forEach(function (btn) {
      btn.setAttribute('aria-pressed', active ? 'true' : 'false');
    });
  }

  function toggleFullscreen() {
    if (!doc.fullscreenEnabled) { return; }
    var p = doc.fullscreenElement ? doc.exitFullscreen() : doc.documentElement.requestFullscreen();
    if (p && p.catch) { p.catch(function () { /* gesture or permission refused */ }); }
  }

  function initHeader() {
    doc.querySelectorAll('[data-photo-for]').forEach(function (el) {
      var ee = el.getAttribute('data-photo-for');
      el.replaceWith(avatar(el.getAttribute('data-name') || ee, photoURL(ee), ''));
    });
    trackBar('ml-header', '--ml-header-h');
    trackBar('ml-footer', '--ml-footer-h');
    if (!doc.fullscreenEnabled) {
      doc.querySelectorAll('[data-fullscreen-toggle]').forEach(function (btn) { btn.classList.add('hidden'); });
    }
    syncFullscreen();
  }

  doc.addEventListener('fullscreenchange', syncFullscreen);

  doc.addEventListener('click', function (e) {
    var target = e.target && e.target.closest ? e.target : null;
    if (!target) { return; }
    if (target.closest('[data-theme-toggle]')) { toggleTheme(); return; }
    if (target.closest('[data-logout]')) { e.preventDefault(); logout(); return; }
    if (target.closest('[data-fullscreen-toggle]')) { toggleFullscreen(); return; }
    if (target.closest('[data-scroll-top]')) { scrollToTop(); return; }
    if (target.closest('[data-scroll-bottom]')) { scrollToBottom(); }
  });

  window.mailLens = {
    t: t, call: call, toast: toast, avatar: avatar, photoURL: photoURL, initials: initials, icon: icon,
    loginURL: loginURL, logout: logout, base: BASE, lang: doc.documentElement.lang
  };

  if (doc.readyState === 'loading') { doc.addEventListener('DOMContentLoaded', initHeader); } else { initHeader(); }
})();
