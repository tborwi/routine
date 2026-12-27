// Routine web app. Plain JavaScript, no build step, no dependencies.
// Big = appointment, Small = task, Moment = an instant (a timestamp).

const PX = 2; // pixels per minute, same as --px in style.css
const SNAP = 5; // minutes a drag snaps to
const MIN_VIS = 14; // shortest drawn length (minutes) so tiny tasks stay tappable
const KIND = { big: 'Appointment', small: 'Task', moment: 'Moment' };
const SHORT = { big: 'Big', small: 'Small', moment: 'Moment' };
const HINT = {
  big: 'An appointment: a block of time with a start and an end.',
  small: 'A task: a short thing to do.',
  moment: 'A moment: one instant, like a timestamp.',
};
const DEFAULT_DUR = { big: 60, small: 15, moment: 0 };
const DURATIONS = [5, 10, 15, 20, 25, 30, 45, 60, 75, 90, 120, 150, 180, 240, 300, 360, 480, 600, 720];
const PLATFORM = { wearos: 'Wear OS', watchos: 'Apple Watch', garmin: 'Garmin', zepp: 'Amazfit / Zepp', pebble: 'Pebble',
  fitbit: 'Fitbit', tizen: 'Tizen', harmonyos: 'HarmonyOS', other: 'Watch' };
const REPO = 'https://github.com/tborwi/routine';

const ICON = {
  sliders: '<svg class="i" viewBox="0 0 24 24" aria-hidden="true"><path d="M4 6h9M17 6h3M4 12h3M11 12h9M4 18h11M19 18h1"/><circle cx="15" cy="6" r="2"/><circle cx="9" cy="12" r="2"/><circle cx="17" cy="18" r="2"/></svg>',
  back: '<svg class="i" viewBox="0 0 24 24" aria-hidden="true"><path d="M15 18l-6-6 6-6"/></svg>',
  belloff: '<svg class="i bell" viewBox="0 0 24 24" aria-hidden="true"><path d="M6 17v-6a6 6 0 0 1 9.6-4.8M18 11v6l1.5 1.5H9"/><path d="M10 21h4M3 3l18 18"/></svg>',
};

// ------------------------------------------------------------ small helpers

const $ = (sel, el = document) => el.querySelector(sel);
const clamp = (v, lo, hi) => Math.max(lo, Math.min(hi, v));
const snap = (m, step = SNAP) => Math.round(m / step) * step;
const pad = (n) => String(n).padStart(2, '0');
const cap = (s) => (s ? s[0].toUpperCase() + s.slice(1) : s);
const PROPS = new Set(['value', 'checked', 'selected', 'disabled', 'hidden', 'multiple']);

// h('div', {class: 'x', onclick: fn}, child, ...) builds DOM without innerHTML.
function h(tag, props, ...kids) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(props || {})) {
    if (v == null || v === false) continue;
    if (k === 'class') el.className = v;
    else if (k === 'style') el.style.cssText = v;
    else if (k === 'html') el.innerHTML = v; // only ever our own static SVG icons
    else if (k.startsWith('on') && typeof v === 'function') el.addEventListener(k.slice(2), v);
    else if (PROPS.has(k)) el[k] = v;
    else el.setAttribute(k, v === true ? '' : v);
  }
  for (const kid of kids.flat(Infinity)) {
    if (kid == null || kid === false) continue;
    el.append(kid instanceof Node ? kid : String(kid));
  }
  return el;
}

const api = {
  async req(method, path, body) {
    const opt = { method, credentials: 'same-origin', headers: {} };
    if (body !== undefined) {
      opt.headers['Content-Type'] = 'application/json';
      opt.body = JSON.stringify(body);
    }
    let res;
    try {
      res = await fetch(path, opt);
    } catch {
      throw Object.assign(new Error("Can't reach Routine: check your connection"), { status: 0 });
    }
    if (res.status === 204) return null;
    let data = null;
    try { data = await res.json(); } catch { /* not JSON */ }
    if (!res.ok) {
      if (res.status === 401 && S.me && !path.startsWith('/api/auth/')) {
        S.me = null;
        renderSignIn('You were signed out. Please sign in again.');
      }
      throw Object.assign(new Error(cap((data && data.error) || `HTTP ${res.status}`)), { status: res.status });
    }
    return data;
  },
  get: (p) => api.req('GET', p),
  post: (p, b = {}) => api.req('POST', p, b),
  patch: (p, b) => api.req('PATCH', p, b),
  put: (p, b) => api.req('PUT', p, b),
  del: (p, b) => api.req('DELETE', p, b),
};

let toastTimer;
function toast(msg, action, fn) {
  const t = $('#toast');
  t.replaceChildren(h('span', {}, msg));
  if (action) t.append(h('button', { onclick: () => { t.classList.remove('show'); fn(); } }, action));
  t.classList.add('show');
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => t.classList.remove('show'), action ? 6000 : 3500);
}

// ------------------------------------------------------------ time

const S = { config: null, me: null, blocks: [], day: 0, delivery: null, sheet: null, page: null, shownDay: -1, pendingHash: '' };

const browserTZ = () => Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';
function browserClock() {
  const hc = new Intl.DateTimeFormat(undefined, { hour: 'numeric' }).resolvedOptions().hourCycle;
  return hc === 'h11' || hc === 'h12' ? '12' : '24';
}

// "Now" in the account's time zone (what the watch follows), as weekday + minutes.
function zonedNow() {
  const tz = (S.me && S.me.timezone) || browserTZ();
  let parts;
  try {
    parts = new Intl.DateTimeFormat('en-US', { timeZone: tz, hourCycle: 'h23', weekday: 'short', hour: '2-digit',
      minute: '2-digit', second: '2-digit' }).formatToParts(new Date());
  } catch {
    parts = new Intl.DateTimeFormat('en-US', { hourCycle: 'h23', weekday: 'short', hour: '2-digit', minute: '2-digit',
      second: '2-digit' }).formatToParts(new Date());
  }
  const p = Object.fromEntries(parts.map((x) => [x.type, x.value]));
  const day = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'].indexOf(p.weekday);
  return { day, min: (+p.hour % 24) * 60 + +p.minute + +p.second / 60 };
}

const twelve = () => S.me && S.me.clock === '12';
function fmtTime(min) {
  min = ((Math.round(min) % 1440) + 1440) % 1440;
  const hr = Math.floor(min / 60);
  const m = min % 60;
  return twelve() ? `${hr % 12 || 12}:${pad(m)} ${hr < 12 ? 'AM' : 'PM'}` : `${pad(hr)}:${pad(m)}`;
}
function fmtRange(a, b) {
  if (!twelve()) return `${fmtTime(a)}–${fmtTime(b)}`;
  const same = (Math.floor((a % 1440) / 720)) === (Math.floor((b % 1440) / 720));
  if (same) {
    const hr = Math.floor((a % 1440) / 60);
    return `${hr % 12 || 12}:${pad(a % 60)}–${fmtTime(b)}`;
  }
  return `${fmtTime(a)}–${fmtTime(b)}`;
}
const fmtHour = (hr) => (twelve() ? `${hr % 12 || 12} ${hr < 12 ? 'AM' : 'PM'}` : `${pad(hr)}:00`);
function fmtDur(min) {
  if (min < 60) return `${min} min`;
  return min % 60 ? `${Math.floor(min / 60)} h ${min % 60} min` : `${min / 60} h`;
}
const hhmm = (min) => `${pad(Math.floor(min / 60))}:${pad(min % 60)}`;
function whenText(b) {
  if (b.kind === 'big') return fmtRange(b.start_min, b.start_min + b.duration_min);
  if (b.kind === 'small') return `${fmtTime(b.start_min)} · ${fmtDur(b.duration_min)}`;
  return fmtTime(b.start_min);
}

function weekStart() {
  try {
    const loc = new Intl.Locale(navigator.language);
    const wi = loc.getWeekInfo ? loc.getWeekInfo() : loc.weekInfo;
    if (wi && wi.firstDay) return wi.firstDay % 7;
  } catch { /* older browsers */ }
  return /^(en-US|en-CA|ja|ko|zh-TW|he|pt-BR)/.test(navigator.language) ? 0 : 1;
}
const WEEK = [...Array(7)].map((_, i) => (weekStart() + i) % 7);
const dayName = (d, style = 'narrow') =>
  new Intl.DateTimeFormat(undefined, { weekday: style, timeZone: 'UTC' }).format(new Date(Date.UTC(2023, 0, 1 + d)));

// Same pulses as the server: low intensity switches the motor on and off quickly.
function pattern(intensity, ms) {
  if (intensity <= 0 || ms <= 0) return [];
  if (intensity >= 90) return [ms];
  const period = Math.max(50, Math.floor(ms / 40));
  const on = Math.max(8, Math.floor((period * intensity) / 100));
  const off = period - on;
  const out = [];
  for (let t = 0; t < ms; t += period) {
    if (out.length) out.push(off);
    out.push(Math.min(on, ms - t));
  }
  return out;
}

// ------------------------------------------------------------ boot and routing

async function boot() {
  if ('serviceWorker' in navigator) navigator.serviceWorker.register('/sw.js').catch(() => {});
  try {
    S.config = await api.get('/api/config');
  } catch (e) {
    $('#app').replaceChildren(h('main', { class: 'signin' }, h('h1', { class: 'wordmark' }, 'Routine'), h('p', { class: 'error' }, e.message),
      h('button', { class: 'btn', onclick: () => location.reload() }, 'Try again')));
    return;
  }
  try {
    S.me = await api.get('/api/me');
  } catch (e) {
    if (e.status === 401) return signedOutRoute(takeAuthError());
    $('#app').replaceChildren(h('main', { class: 'signin' }, h('p', { class: 'error' }, e.message)));
    return;
  }
  await afterSignIn();
}

function takeAuthError() {
  if (!location.hash.startsWith('#auth-error=')) return '';
  const msg = decodeURIComponent(location.hash.slice(12).replace(/\+/g, ' '));
  history.replaceState(null, '', location.pathname);
  return msg;
}

async function afterSignIn() {
  document.title = 'Routine';
  await syncLocale();
  S.blocks = (await api.get('/api/blocks')).blocks;
  S.day = zonedNow().day;
  renderMain();
  scrollToStart();
  refreshPush();
  route();
}

window.addEventListener('hashchange', () => {
  if (S.me) route();
  else if (S.config) signedOutRoute();
});
function route() {
  const hash = location.hash;
  if (hash.startsWith('#auth-error=')) toast(takeAuthError());
  else if (hash === '#settings') openSettings();
  else if (hash.startsWith('#pair=')) openSettings({ pair: hash.slice(6) });
  else if (hash === '#create-account') history.replaceState(null, '', location.pathname);
  else if (S.page) closeSettings(false);
}

// Signed out, the front page is sign-in and #create-account is its own page.
function signedOutRoute(err = '') {
  if (location.hash === '#create-account') renderCreateAccount();
  else renderSignIn(err);
}

// Keep the account's time zone and clock style in step with this phone,
// unless the user picked them by hand.
async function syncLocale() {
  const patch = {};
  if (S.me.tz_auto && S.me.timezone !== browserTZ()) patch.timezone = browserTZ();
  if (!localStorage.getItem('routine.clock') && S.me.clock !== browserClock()) patch.clock = browserClock();
  if (Object.keys(patch).length) {
    try { S.me = await api.patch('/api/me', patch); } catch { /* offline: try next time */ }
  }
}

// ------------------------------------------------------------ sign in

// The username and password form of both pages: path is /api/auth/login or /api/auth/signup.
function accountForm(path, newPassword, label, errEl) {
  const user = h('input', { class: 'field', name: 'username', autocomplete: 'username', placeholder: 'Username',
    autocapitalize: 'none', spellcheck: 'false', required: true, maxlength: '40', 'aria-label': 'Username' });
  const pass = h('input', { class: 'field', type: 'password', name: 'password', required: true,
    autocomplete: newPassword ? 'new-password' : 'current-password',
    placeholder: newPassword ? 'Password (8+ characters)' : 'Password', 'aria-label': 'Password' });
  if (newPassword) { user.minLength = 3; pass.minLength = 8; }
  const submit = h('button', { class: 'btn primary wide', type: 'submit' }, label);
  return h('form', { onsubmit: async (e) => {
    e.preventDefault();
    errEl.textContent = '';
    submit.disabled = true;
    try {
      S.me = await api.post(path, { username: user.value.trim(), password: pass.value,
        timezone: browserTZ(), clock: browserClock() });
      // Leaving Create account: back to the front page, with a watch pairing link the person came in with.
      if (location.hash === '#create-account') history.replaceState(null, '', location.pathname + (S.pendingHash || ''));
      await afterSignIn();
    } catch (ex) {
      errEl.textContent = ex.message;
    } finally {
      submit.disabled = false;
    }
  } }, user, pass, submit);
}

// The buttons of the identity providers; the first sign-in with one also creates the account.
function providerButtons(c) {
  if (!c.providers.length) return [];
  const list = c.providers.map((p) => h('a', { class: 'btn wide', href: `/auth/${encodeURIComponent(p.id)}` },
    `Continue with ${p.label}`));
  return [h('div', { class: 'providers' }, list), c.local_login ? h('div', { class: 'or' }, 'or') : null];
}

// The logo (the word Routine) on top; on other pages the page's own title under it.
function signedOutPage(title, ...children) {
  closeEditor(true);
  if (S.page) { S.page.remove(); S.page = null; }
  const front = title === 'Routine';
  document.title = front ? 'Routine' : `${title} · Routine`;
  $('#app').replaceChildren(h('main', { class: 'signin' },
    front ? h('h1', { class: 'wordmark' }, 'Routine') : [h('div', { class: 'wordmark' }, 'Routine'), h('h1', {}, title)],
    ...children));
}

function renderSignIn(err = '') {
  const c = S.config;
  const errEl = h('p', { class: 'error', role: 'alert' }, err);
  signedOutPage('Routine',
    ...providerButtons(c),
    c.local_login ? accountForm('/api/auth/login', false, 'Sign in', errEl) : null,
    errEl,
    c.signup ? h('a', { class: 'linkish', href: '#create-account', onclick: (e) => {
      e.preventDefault();
      S.pendingHash = location.hash.startsWith('#pair=') ? location.hash : '';
      history.pushState({ from: 'signin' }, '', '#create-account');
      renderCreateAccount();
    } }, 'Create an account') : null,
    !c.providers.length && !c.local_login ? h('p', {}, 'No sign-in method is set up on this server yet.') : null);
}

// Create account: its own page (#create-account), linked from the sign-in page when sign-up is open.
function renderCreateAccount() {
  const c = S.config;
  if (!c.signup) { // closed, or only through identity providers: those are on the sign-in page
    history.replaceState(null, '', location.pathname);
    renderSignIn();
    return;
  }
  const errEl = h('p', { class: 'error', role: 'alert' });
  signedOutPage('Create account',
    ...providerButtons(c),
    accountForm('/api/auth/signup', true, 'Create account', errEl),
    errEl,
    h('a', { class: 'linkish', href: '/', onclick: (e) => {
      e.preventDefault();
      if (history.state && history.state.from === 'signin') history.back(); // the hash change shows sign-in
      else { history.replaceState(null, '', location.pathname); renderSignIn(); }
    } }, 'I already have an account'));
}

// ------------------------------------------------------------ day view

function renderMain() {
  const today = zonedNow().day;
  S.shownDay = today;
  $('#app').replaceChildren(
    h('header', { class: 'top' },
      h('div', { class: 'bar' },
        h('h1', { class: 'wordmark' }, 'Routine'),
        h('button', { class: 'icon-btn', 'aria-label': 'Settings', html: ICON.sliders,
          onclick: () => { history.pushState(null, '', '#settings'); S.pushed = true; openSettings(); } })),
      h('nav', { class: 'days', 'aria-label': 'Day of the week' }, WEEK.map((d) => h('button', {
        class: `day${d === today ? ' today' : ''}${d === S.day ? ' sel' : ''}`,
        'aria-label': dayName(d, 'long') + (d === today ? ' (today)' : ''),
        'aria-pressed': d === S.day ? 'true' : 'false',
        onclick: () => { S.day = d; renderMain(); },
      }, dayName(d))))),
    h('div', { class: 'scroller' }, h('div', { class: 'timeline', id: 'timeline' })),
    trayEl());
  drawTimeline();
}

// Lay out overlapping blocks side by side, like a calendar does.
function columns(items) {
  const out = new Map();
  const sorted = [...items].sort((a, b) => a.start_min - b.start_min || b.duration_min - a.duration_min);
  let cluster = [];
  let ends = [];
  let clusterEnd = -1;
  const flush = () => {
    for (const it of cluster) out.get(it.id).cols = ends.length;
    cluster = [];
    ends = [];
    clusterEnd = -1;
  };
  for (const it of sorted) {
    const s = it.start_min;
    const e = s + Math.max(it.duration_min, MIN_VIS);
    if (cluster.length && s >= clusterEnd) flush();
    let col = ends.findIndex((end) => end <= s);
    if (col < 0) { col = ends.length; ends.push(e); } else ends[col] = e;
    out.set(it.id, { col, cols: 1 });
    cluster.push(it);
    clusterEnd = Math.max(clusterEnd, e);
  }
  flush();
  return out;
}

function drawTimeline() {
  const tl = $('#timeline');
  if (!tl) return;
  const kids = [];
  for (let hr = 0; hr < 24; hr++) kids.push(h('div', { class: 'hour', style: `top:${hr * 60 * PX}px` }, h('span', {}, fmtHour(hr))));
  const lane = h('div', { class: 'lane' });
  const todays = S.blocks.filter((b) => b.days & (1 << S.day));
  const spans = todays.filter((b) => b.kind !== 'moment');
  const cols = columns(spans);
  for (const b of spans) lane.append(blockEl(b, cols.get(b.id)));
  for (const b of todays.filter((x) => x.kind === 'moment')) lane.append(momentEl(b));
  const now = zonedNow();
  if (!todays.length) {
    const at = now.day === S.day ? now.min + 30 : 8 * 60;
    kids.push(h('div', { class: 'empty', style: `top:${clamp(at, 0, 1300) * PX}px` },
      h('p', { style: 'margin:0 0 10px' }, `Nothing on ${dayName(S.day, 'long')} yet. Tap Big, Small or Moment below, or drag one onto the day.`),
      S.blocks.length ? null : h('button', { class: 'btn small', style: 'pointer-events:auto', onclick: addSampleDay }, 'Start with a sample day')));
  }
  if (now.day === S.day) kids.push(h('div', { class: 'now', id: 'now', style: `top:${now.min * PX}px` }));
  kids.push(lane);
  tl.replaceChildren(...kids);
}

function blockEl(b, pos) {
  const height = Math.max(b.duration_min, MIN_VIS) * PX - 2;
  const short = height < 46;
  const el = h('div', {
    class: `block ${b.kind}${short ? ' short' : ''}${b.notify ? '' : ' muted'}`,
    role: 'button', tabindex: '0', 'data-id': b.id,
    'aria-label': `${b.title || KIND[b.kind]}, ${KIND[b.kind].toLowerCase()}, ${whenText(b)}${b.notify ? '' : ', no buzz'}. Press and hold to move.`,
    style: `top:${b.start_min * PX + 1}px;height:${height}px;left:calc(${(pos.col / pos.cols) * 100}% + 2px);width:calc(${100 / pos.cols}% - 4px)`,
  },
  h('div', { class: 't' }, b.title || KIND[b.kind]),
  h('div', { class: 'w' }, whenText(b)),
  b.notify ? null : h('span', { html: ICON.belloff }),
  h('div', { class: 'grip', 'aria-hidden': 'true' }));
  draggable(el, b, 'move');
  draggable($('.grip', el), b, 'resize');
  el.addEventListener('keydown', (e) => keyMove(e, b));
  return el;
}

function momentEl(b) {
  const el = h('div', {
    class: `moment${b.notify ? '' : ' muted'}`, role: 'button', tabindex: '0', 'data-id': b.id,
    'aria-label': `${b.title || KIND.moment}, moment, ${fmtTime(b.start_min)}${b.notify ? '' : ', no buzz'}. Press and hold to move.`,
    style: `top:${b.start_min * PX}px`,
  }, h('span', { class: 'dot' }), h('span', { class: 'pill' }, `${b.title || KIND.moment} · ${fmtTime(b.start_min)}`));
  draggable(el, b, 'move');
  el.addEventListener('keydown', (e) => keyMove(e, b));
  return el;
}

function yToMin(clientY) {
  return (clientY - $('#timeline').getBoundingClientRect().top) / PX;
}
function edges() {
  const top = $('.top') ? $('.top').getBoundingClientRect().bottom : 0;
  const tray = $('.tray') ? $('.tray').getBoundingClientRect().top : window.innerHeight;
  return { top, bottom: tray };
}

// Scroll the page while something is dragged near the top or bottom edge.
// A drag that starts in the tray only scrolls once it has been over the day,
// or the day would run away under the finger as it leaves the tray.
function autoScroll(st, onScroll) {
  const step = () => {
    if (!st.active) return;
    const { top, bottom } = edges();
    if (st.lastY > top + 48 && st.lastY < bottom - 48) st.armed = true;
    let dy = 0;
    if (st.armed === false) dy = 0;
    else if (st.lastY < top + 48) dy = -Math.min(18, (top + 48 - st.lastY) / 3 + 2);
    else if (st.lastY > bottom - 48) dy = Math.min(18, (st.lastY - bottom + 48) / 3 + 2);
    if (dy) {
      window.scrollBy(0, dy);
      onScroll(st.lastY);
    }
    st.raf = requestAnimationFrame(step);
  };
  st.raf = requestAnimationFrame(step);
}

// draggable lets a block (or its bottom grip) be dragged up and down.
// Touch: press and hold, then drag (a quick swipe still scrolls the page);
// the grip drags at once. Mouse: drag right away. A tap opens the editor.
function draggable(el, b, mode) {
  let st = null;
  const grip = mode === 'resize';

  const begin = () => {
    st.active = true;
    // where the finger is on the block (or on its bottom edge, for the grip)
    st.grab = yToMin(st.y) - b.start_min - (grip ? b.duration_min : 0);
    (grip ? el.parentElement : el).classList.add('lifted');
    if (navigator.vibrate) navigator.vibrate(8);
    st.label = h('div', { class: 'dragtime' }, h('span'));
    $('#timeline').append(st.label);
    autoScroll(st, move);
    show(b.start_min, b.duration_min);
  };
  const show = (start, dur) => {
    st.start = start;
    st.dur = dur;
    const target = grip ? el.parentElement : el;
    if (grip) target.style.height = `${Math.max(dur, MIN_VIS) * PX - 2}px`;
    else target.style.top = `${start * PX + (b.kind === 'moment' ? 0 : 1)}px`;
    const at = grip ? start + dur : start;
    st.label.style.top = `${at * PX}px`;
    st.label.firstChild.textContent = fmtTime(at);
    const shown = { ...b, start_min: start, duration_min: dur };
    const w = $('.w', target) || $('.pill', target);
    if (w) w.textContent = b.kind === 'moment' ? `${b.title || KIND.moment} · ${fmtTime(start)}` : whenText(shown);
  };
  const move = (y) => {
    const m = yToMin(y);
    if (grip) show(b.start_min, clamp(snap(m - st.grab - b.start_min), SNAP, 1440 - b.start_min));
    else show(clamp(snap(m - st.grab), 0, b.kind === 'moment' ? 1439 : 1440 - b.duration_min), b.duration_min);
  };
  const end = () => {
    cancelAnimationFrame(st.raf);
    const s = st;
    s.active = false;
    s.label.remove();
    const target = grip ? el.parentElement : el;
    target.classList.remove('lifted');
    const patch = {};
    if (!grip && s.start !== b.start_min) patch.start_min = s.start;
    if (grip && s.dur !== b.duration_min) patch.duration_min = s.dur;
    if (Object.keys(patch).length) saveBlock(b.id, patch);
    else drawTimeline();
  };

  el.addEventListener('touchstart', (e) => {
    if (e.touches.length !== 1) return;
    if (grip) e.stopPropagation();
    const t = e.touches[0];
    st = { x: t.clientX, y: t.clientY, lastY: t.clientY, active: false, moved: false };
    if (grip) begin();
    else st.timer = setTimeout(() => { if (st && !st.moved) begin(); }, 250);
  }, { passive: true });
  el.addEventListener('touchmove', (e) => {
    if (!st) return;
    if (grip) e.stopPropagation();
    const t = e.touches[0];
    st.lastY = t.clientY;
    if (st.active) {
      e.preventDefault();
      move(t.clientY);
    } else if (Math.abs(t.clientY - st.y) > 8 || Math.abs(t.clientX - st.x) > 8) {
      st.moved = true; // it's a scroll
      clearTimeout(st.timer);
    }
  }, { passive: false });
  const touchEnd = (e) => {
    if (!st) return;
    if (grip) e.stopPropagation();
    clearTimeout(st.timer);
    if (st.active) {
      if (e.cancelable) e.preventDefault();
      end();
    } else if (!st.moved && e.type === 'touchend') {
      if (e.cancelable) e.preventDefault();
      openEditor(b.id);
    }
    st = null;
  };
  el.addEventListener('touchend', touchEnd);
  el.addEventListener('touchcancel', touchEnd);
  el.addEventListener('contextmenu', (e) => e.preventDefault());

  el.addEventListener('pointerdown', (e) => {
    if (e.pointerType === 'touch' || e.button !== 0) return;
    if (grip) e.stopPropagation();
    e.preventDefault();
    st = { x: e.clientX, y: e.clientY, lastY: e.clientY, active: false };
    const onMove = (ev) => {
      st.lastY = ev.clientY;
      if (!st.active && Math.abs(ev.clientY - st.y) > 3) begin();
      if (st.active) move(ev.clientY);
    };
    const onUp = () => {
      window.removeEventListener('pointermove', onMove);
      window.removeEventListener('pointerup', onUp);
      if (st.active) end();
      else openEditor(b.id);
      st = null;
    };
    window.addEventListener('pointermove', onMove);
    window.addEventListener('pointerup', onUp);
  });
}

function keyMove(e, b) {
  if (e.key === 'Enter' || e.key === ' ') {
    e.preventDefault();
    openEditor(b.id);
    return;
  }
  if (e.key !== 'ArrowUp' && e.key !== 'ArrowDown') return;
  e.preventDefault();
  const step = (e.shiftKey ? 60 : SNAP) * (e.key === 'ArrowUp' ? -1 : 1);
  const start = clamp(b.start_min + step, 0, b.kind === 'moment' ? 1439 : 1440 - b.duration_min);
  if (start !== b.start_min) saveBlock(b.id, { start_min: start }, true);
}

// saveBlock updates the screen at once and the server behind it.
async function saveBlock(id, patch, keepFocus) {
  const i = S.blocks.findIndex((b) => b.id === id);
  if (i < 0) return;
  const prev = S.blocks[i];
  const next = { ...prev, ...patch };
  if (patch.kind && patch.kind !== prev.kind && patch.duration_min == null) next.duration_min = DEFAULT_DUR[patch.kind];
  S.blocks[i] = next;
  redraw(id, keepFocus);
  try {
    const saved = await api.patch(`/api/blocks/${id}`, patch);
    const j = S.blocks.findIndex((b) => b.id === id);
    if (j >= 0) S.blocks[j] = saved;
  } catch (e) {
    const j = S.blocks.findIndex((b) => b.id === id);
    if (j >= 0) S.blocks[j] = prev;
    toast(e.message);
  }
  redraw(id, keepFocus);
}

function redraw(id, keepFocus) {
  drawTimeline();
  refreshEditor();
  if (keepFocus) { const el = document.querySelector(`[data-id="${id}"]`); if (el) el.focus(); }
}

async function addBlock(kind, start, extra = {}) {
  try {
    const b = await api.post('/api/blocks', { kind, start_min: start, ...extra });
    S.blocks.push(b);
    drawTimeline();
    return b;
  } catch (e) {
    toast(e.message);
    return null;
  }
}

async function addSampleDay() {
  const sample = [
    ['moment', 'Wake up', 390], ['small', 'Stretch', 405, 15], ['big', 'Focus time', 540, 120],
    ['small', 'Lunch', 720, 30], ['moment', 'Drink water', 900], ['big', 'Exercise', 1080, 60], ['moment', 'Wind down', 1320],
  ];
  for (const [kind, title, start, dur] of sample) await addBlock(kind, start, { title, duration_min: dur || 0 });
  toast('Sample day added: drag things around, tap to edit');
}

// ------------------------------------------------------------ tray: add blocks

function trayEl() {
  return h('div', { class: 'tray', role: 'toolbar', 'aria-label': 'Add to your day' },
    ['big', 'small', 'moment'].map((kind) => {
      const chip = h('button', { class: `chip ${kind}`, 'aria-label': `Add ${KIND[kind].toLowerCase()} (${SHORT[kind]})` },
        h('i'), SHORT[kind]);
      trayDrag(chip, kind);
      return chip;
    }));
}

// Where a tapped chip puts its block: the middle of what's on screen.
function visibleStart(kind) {
  const { top, bottom } = edges();
  const mid = yToMin((top + bottom) / 2) - DEFAULT_DUR[kind] / 2;
  return clamp(snap(mid, 15), 0, 1440 - Math.max(DEFAULT_DUR[kind], SNAP));
}

// A chip is tapped (add in view) or dragged onto the day (add there).
function trayDrag(chip, kind) {
  let st = null;
  const dur = DEFAULT_DUR[kind];
  const lift = 26; // keep the block above the finger
  const place = (y) => {
    const { top, bottom } = edges();
    const over = y > top && y < bottom;
    const m = clamp(snap(yToMin(y - lift)), 0, kind === 'moment' ? 1435 : 1440 - dur);
    st.min = over ? m : null;
    const g = st.ghost;
    g.style.top = `${y - lift - (kind === 'moment' ? 14 : 0)}px`;
    if (kind !== 'moment') g.style.height = `${Math.max(dur, MIN_VIS) * PX - 2}px`;
    g.style.opacity = over ? '0.95' : '0.45';
    g.replaceChildren(over ? `${SHORT[kind]} · ${fmtTime(m)}` : 'Drop it on the day');
  };
  const start = (x, y) => { st = { x, y, lastY: y, active: false, armed: false }; };
  const moveTo = (x, y) => {
    if (!st) return;
    st.lastY = y;
    if (!st.active && (Math.abs(y - st.y) > 8 || Math.abs(x - st.x) > 8)) {
      st.active = true;
      st.ghost = h('div', { class: `ghost ${kind}` });
      document.body.append(st.ghost);
      if (navigator.vibrate) navigator.vibrate(8);
      autoScroll(st, place);
    }
    if (st.active) place(y);
  };
  const finish = async (cancel) => {
    if (!st) return;
    const s = st;
    st = null;
    if (!s.active) {
      if (cancel) return;
      const b = await addBlock(kind, visibleStart(kind));
      if (b) openEditor(b.id, { fresh: true });
      return;
    }
    s.active = false;
    cancelAnimationFrame(s.raf);
    s.ghost.remove();
    if (!cancel && s.min != null) {
      const b = await addBlock(kind, s.min);
      if (b) openEditor(b.id, { fresh: true });
    }
  };
  chip.addEventListener('touchstart', (e) => { const t = e.touches[0]; start(t.clientX, t.clientY); }, { passive: true });
  chip.addEventListener('touchmove', (e) => { if (st) { e.preventDefault(); const t = e.touches[0]; moveTo(t.clientX, t.clientY); } }, { passive: false });
  chip.addEventListener('touchend', (e) => { if (st) { if (e.cancelable) e.preventDefault(); finish(false); } });
  chip.addEventListener('touchcancel', () => finish(true));
  chip.addEventListener('contextmenu', (e) => e.preventDefault());
  chip.addEventListener('pointerdown', (e) => {
    if (e.pointerType === 'touch' || e.button !== 0) return;
    e.preventDefault();
    start(e.clientX, e.clientY);
    const onMove = (ev) => moveTo(ev.clientX, ev.clientY);
    const onUp = () => {
      window.removeEventListener('pointermove', onMove);
      window.removeEventListener('pointerup', onUp);
      finish(false);
    };
    window.addEventListener('pointermove', onMove);
    window.addEventListener('pointerup', onUp);
  });
  chip.addEventListener('keydown', (e) => {
    if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault();
      start(0, 0);
      finish(false);
    }
  });
}

// ------------------------------------------------------------ editor sheet

function openEditor(id, opts = {}) {
  closeEditor();
  const b0 = S.blocks.find((b) => b.id === id);
  if (!b0) return;
  const get = () => S.blocks.find((b) => b.id === id);
  let titleTimer = null;
  const saveTitle = () => {
    clearTimeout(titleTimer);
    titleTimer = null;
    const b = get();
    if (b && title.value.trim() !== b.title) saveBlock(id, { title: title.value });
  };
  const title = h('input', { class: 'title', value: b0.title, maxlength: '120', placeholder: KIND[b0.kind],
    'aria-label': 'Name', enterkeyhint: 'done', autocomplete: 'off',
    oninput: () => { clearTimeout(titleTimer); titleTimer = setTimeout(saveTitle, 600); },
    onkeydown: (e) => { if (e.key === 'Enter') { e.preventDefault(); saveTitle(); title.blur(); } } });
  const seg = h('div', { class: 'seg', role: 'group', 'aria-label': 'Size' }, ['big', 'small', 'moment'].map((k) =>
    h('button', { type: 'button', 'data-k': k, onclick: () => saveBlock(id, { kind: k }) }, SHORT[k])));
  const kindHint = h('p', { class: 'help', style: 'margin:0 0 6px;color:var(--muted);font-size:13px' });
  const time = h('input', { type: 'time', step: '60', 'aria-label': 'Start time', onchange: () => {
    const [hh, mm] = time.value.split(':').map(Number);
    if (Number.isFinite(hh) && Number.isFinite(mm)) saveBlock(id, { start_min: hh * 60 + mm });
  } });
  const dur = h('select', { class: 'pick', 'aria-label': 'Length', onchange: () => saveBlock(id, { duration_min: +dur.value }) });
  const durRow = h('div', { class: 'row' }, h('label', {}, 'Lasts'), dur);
  const days = h('div', { class: 'dayset', role: 'group', 'aria-label': 'Days' }, WEEK.map((d) => h('button', {
    type: 'button', 'data-d': d, 'aria-label': dayName(d, 'long'),
    onclick: () => {
      const m = get().days ^ (1 << d);
      if (!m) { toast('Pick at least one day'); return; }
      saveBlock(id, { days: m });
    },
  }, dayName(d))));
  const presets = h('div', { class: 'presets' },
    [['Every day', 127], ['Weekdays', 62], ['Weekends', 65], [`${dayName(S.day, 'short')} only`, 1 << S.day]]
      .map(([label, m]) => h('button', { type: 'button', onclick: () => saveBlock(id, { days: m }) }, label)));
  const notify = h('input', { type: 'checkbox', role: 'switch', 'aria-label': 'Buzz my watch',
    onchange: () => saveBlock(id, { notify: notify.checked }) });
  const sheet = h('div', { class: 'sheet', role: 'dialog', 'aria-modal': 'true', 'aria-label': 'Edit' },
    h('div', { class: 'grabber' }),
    title, seg, kindHint,
    h('div', { class: 'row' }, h('label', {}, 'Starts'), time),
    durRow,
    h('div', { class: 'row', style: 'flex-wrap:wrap' }, h('span', { class: 'lbl' }, 'Days'), days),
    presets,
    h('div', { class: 'row' }, h('label', {}, 'Buzz my watch'), h('label', { class: 'switch' }, notify, h('span'))),
    h('div', { class: 'actions' },
      h('button', { class: 'btn danger', type: 'button', onclick: () => deleteBlock(id) }, 'Delete'),
      h('button', { class: 'btn primary', type: 'button', onclick: () => closeEditor() }, 'Done')));
  const backdrop = h('div', { class: 'backdrop', onclick: () => closeEditor() });
  document.body.append(backdrop, sheet);
  S.sheet = { id, sheet, backdrop, title, seg, kindHint, time, dur, durRow, days, notify,
    flush: () => { if (titleTimer) saveTitle(); } };
  document.addEventListener('keydown', escClose);
  refreshEditor();
  if (opts.fresh) {
    title.focus();
    title.select();
  }
}

function escClose(e) { if (e.key === 'Escape') closeEditor(); }

function refreshEditor() {
  const e = S.sheet;
  if (!e) return;
  const b = S.blocks.find((x) => x.id === e.id);
  if (!b) { closeEditor(true); return; }
  e.seg.querySelectorAll('button').forEach((x) => x.classList.toggle('on', x.dataset.k === b.kind));
  e.kindHint.textContent = HINT[b.kind];
  e.title.placeholder = KIND[b.kind];
  if (document.activeElement !== e.time) e.time.value = hhmm(b.start_min);
  e.durRow.hidden = b.kind === 'moment';
  if (b.kind !== 'moment') {
    const opts = [...new Set([...DURATIONS, b.duration_min])].filter((m) => m <= 1440 - b.start_min).sort((x, y) => x - y);
    e.dur.replaceChildren(...opts.map((m) => h('option', { value: String(m) }, fmtDur(m))));
    e.dur.value = String(b.duration_min);
  }
  e.days.querySelectorAll('button').forEach((x) => {
    const on = !!(b.days & (1 << +x.dataset.d));
    x.classList.toggle('on', on);
    x.setAttribute('aria-pressed', on ? 'true' : 'false');
  });
  e.notify.checked = b.notify;
}

function closeEditor(discard) {
  const e = S.sheet;
  if (!e) return;
  if (!discard) e.flush();
  e.sheet.remove();
  e.backdrop.remove();
  S.sheet = null;
  document.removeEventListener('keydown', escClose);
}

async function deleteBlock(id) {
  const b = S.blocks.find((x) => x.id === id);
  if (!b) return;
  closeEditor(true);
  S.blocks = S.blocks.filter((x) => x.id !== id);
  drawTimeline();
  try {
    await api.del(`/api/blocks/${id}`);
  } catch (e) {
    S.blocks.push(b);
    drawTimeline();
    toast(e.message);
    return;
  }
  toast(`Deleted “${b.title || KIND[b.kind]}”`, 'Undo', () => addBlock(b.kind, b.start_min,
    { title: b.title, duration_min: b.duration_min, days: b.days, notify: b.notify }));
}

// ------------------------------------------------------------ phone notifications (Web Push)

function b64uToBytes(s) {
  const b = atob(s.replace(/-/g, '+').replace(/_/g, '/') + '==='.slice((s.length + 3) % 4));
  return Uint8Array.from(b, (c) => c.charCodeAt(0));
}
async function endpointHash(endpoint) {
  const d = new Uint8Array(await crypto.subtle.digest('SHA-256', new TextEncoder().encode(endpoint)));
  return btoa(String.fromCharCode(...d.slice(0, 12))).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
}
const isIOS = () => /iP(hone|ad|od)/.test(navigator.userAgent) || (navigator.platform === 'MacIntel' && navigator.maxTouchPoints > 1);
const standalone = () => matchMedia('(display-mode: standalone)').matches || navigator.standalone === true;
const swReady = () => Promise.race([navigator.serviceWorker.ready, new Promise((r) => setTimeout(() => r(null), 4000))]);

async function phoneStatus() {
  if (!window.isSecureContext || !('serviceWorker' in navigator)) return { state: 'insecure' };
  if (isIOS() && !standalone()) return { state: 'ios-install' };
  if (!('PushManager' in window) || !('Notification' in window)) return { state: 'unsupported' };
  if (Notification.permission === 'denied') return { state: 'denied' };
  const reg = await swReady();
  if (!reg) return { state: 'unsupported' };
  const sub = await reg.pushManager.getSubscription();
  if (!sub) return { state: 'off' };
  const hash = await endpointHash(sub.endpoint);
  const mine = S.delivery && S.delivery.push.find((p) => p.endpoint_hash === hash);
  return mine ? { state: 'on', sub, mine } : { state: 'off', sub };
}

function sameKey(sub) {
  const k = sub.options && sub.options.applicationServerKey;
  if (!k) return true;
  const a = new Uint8Array(k);
  const b = b64uToBytes(S.config.vapid_public_key);
  return a.length === b.length && a.every((v, i) => v === b[i]);
}

const within = (p, ms, msg) => Promise.race([p, new Promise((_, rej) => setTimeout(() => rej(new Error(msg)), ms))]);

async function subscribe() {
  const reg = await swReady();
  if (!reg) throw new Error('The app could not start its background helper. Reload and try again.');
  let sub = await reg.pushManager.getSubscription();
  if (sub && !sameKey(sub)) { await sub.unsubscribe(); sub = null; }
  if (!sub) {
    sub = await within(reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: b64uToBytes(S.config.vapid_public_key) }),
      60000, 'This browser’s push service did not answer. Check the connection and try again.');
  }
  await api.post('/api/push', sub.toJSON());
}

async function enablePush() {
  // Only ask when we have to: some browsers never settle the request when the
  // answer is already known.
  const perm = Notification.permission === 'granted' ? 'granted' : await Notification.requestPermission();
  if (perm !== 'granted') {
    toast('Notifications are blocked for Routine in this browser');
    return;
  }
  await subscribe();
  localStorage.setItem('routine.push', 'on');
  toast('Done: this phone will buzz your watch');
}

// Re-send this phone's subscription on every start: push services rotate them.
async function refreshPush() {
  try {
    if (localStorage.getItem('routine.push') !== 'on' || !('Notification' in window) || Notification.permission !== 'granted') return;
    await subscribe();
  } catch { /* quiet: settings shows the state */ }
}

// ------------------------------------------------------------ settings

async function openSettings(opts = {}) {
  closeEditor();
  if (!S.page) {
    const body = h('div', { class: 'body' });
    S.page = h('div', { class: 'page', role: 'dialog', 'aria-label': 'Settings' },
      h('div', { class: 'bar' },
        h('button', { class: 'icon-btn', 'aria-label': 'Back', html: ICON.back, onclick: () => closeSettings(true) }),
        h('h1', {}, 'Settings')),
      body);
    document.body.append(S.page);
    document.body.style.overflow = 'hidden';
  }
  S.pageOpts = opts;
  await renderSettings();
}

// Back (button or the phone's back gesture) closes settings without ever
// leaving the app, however settings was opened.
function closeSettings(viaButton) {
  if (!S.page) return;
  S.page.remove();
  S.page = null;
  document.body.style.overflow = '';
  if (viaButton) {
    if (S.pushed) history.back();
    else if (location.hash) history.replaceState(null, '', location.pathname);
  }
  S.pushed = false;
  renderMain();
}

async function loadDelivery() {
  try { S.delivery = await api.get('/api/delivery'); } catch (e) { toast(e.message); }
}

async function renderSettings() {
  if (!S.page) return;
  await loadDelivery();
  const phone = S.page && S.me ? await phoneCard() : null;
  if (!S.page || !S.me) return; // closed, or signed out, while loading
  const keep = S.page.scrollTop;
  $('.body', S.page).replaceChildren(
    h('h2', {}, 'Watch'), watchCard(),
    h('h2', {}, 'Buzz through'), phone, watchAppCard(), channelsCard(),
    h('h2', {}, 'Account'), accountCard(),
    h('p', { class: 'about' }, `Routine ${S.config.version} · free and open source · `,
      h('a', { href: REPO, target: '_blank', rel: 'noopener' }, 'source code')));
  S.page.scrollTop = keep;
}

async function saveMe(patch) {
  try {
    S.me = await api.patch('/api/me', patch);
  } catch (e) {
    toast(e.message);
  }
}

function switchEl(checked, onchange, label) {
  const input = h('input', { type: 'checkbox', role: 'switch', checked, 'aria-label': label, onchange: () => onchange(input.checked) });
  return h('label', { class: 'switch' }, input, h('span'));
}

function watchCard() {
  const s = S.me.settings;
  const intensityWord = (v) => (v <= 0 ? 'Off' : v < 34 ? 'Gentle' : v < 67 ? 'Medium' : 'Strong');
  const ival = h('span', { class: 'val' });
  const dval = h('span', { class: 'val' });
  const showI = (v) => { ival.textContent = v <= 0 ? 'Off' : `${intensityWord(v)} · ${v}%`; };
  const showD = (v) => { dval.textContent = `${(v / 1000).toFixed(1)} s`; };
  const inten = h('input', { type: 'range', min: '0', max: '100', step: '5', value: String(s.vibe_intensity),
    'aria-label': 'Vibration intensity', oninput: () => showI(+inten.value),
    onchange: async () => { await saveMe({ vibe_intensity: +inten.value }); buzz(); } });
  const dur = h('input', { type: 'range', min: String(S.config.min_duration_ms), max: String(S.config.max_duration_ms),
    step: '100', value: String(s.vibe_duration_ms), 'aria-label': 'Vibration duration', oninput: () => showD(+dur.value),
    onchange: async () => { await saveMe({ vibe_duration_ms: +dur.value }); buzz(); } });
  showI(s.vibe_intensity);
  showD(s.vibe_duration_ms);

  const sample = S.blocks.filter((b) => b.notify).sort((a, b) => a.start_min - b.start_min)[0] ||
    { kind: 'big', title: 'Morning run', start_min: 420, duration_min: 30 };
  const ft = h('div', { class: 'ft' });
  const fb = h('div', { class: 'fb' }, whenText(sample));
  const face = h('div', { class: 'face', 'aria-hidden': 'true' }, h('div', { class: 'app' }, 'Routine'), ft, fb);
  const showFace = () => { ft.textContent = S.me.settings.show_name ? (sample.title || KIND[sample.kind]) : KIND[sample.kind]; };
  showFace();
  const buzz = () => {
    const p = pattern(+inten.value, +dur.value);
    if (navigator.vibrate && p.length) navigator.vibrate(p);
    face.classList.add('buzz');
    setTimeout(() => face.classList.remove('buzz'), p.length ? +dur.value : 200);
  };

  const results = h('ul', { class: 'results' });
  const test = h('button', { class: 'btn primary wide', type: 'button', onclick: async () => {
    test.disabled = true;
    results.replaceChildren(h('li', {}, 'Sending…'));
    try {
      const r = await api.post('/api/test', {});
      results.replaceChildren(...(r.results.length ? r.results.map((x) => h('li', { class: x.ok ? 'ok' : 'bad' },
        `${x.ok ? '✓' : '✗'} ${x.label}${x.ok ? '' : `: ${x.error}`}`)) :
        [h('li', {}, 'Nothing to send to yet: turn on this phone or add an app below.')]));
      loadDelivery();
    } catch (e) {
      results.replaceChildren(h('li', { class: 'bad' }, e.message));
    } finally {
      test.disabled = false;
    }
  } }, 'Send a test buzz');

  return h('div', { class: 'card' },
    h('div', { class: 'watch' }, face),
    h('label', { class: 'slider' }, h('div', { class: 'head' }, h('span', {}, 'Vibration intensity'), ival), inten,
      h('div', { class: 'scale' }, h('span', {}, 'Off'), h('span', {}, 'Strong'))),
    h('label', { class: 'slider' }, h('div', { class: 'head' }, h('span', {}, 'Vibration duration'), dval), dur,
      h('div', { class: 'scale' }, h('span', {}, `${S.config.min_duration_ms / 1000} s`), h('span', {}, `${S.config.max_duration_ms / 1000} s`))),
    h('div', { class: 'row' }, h('label', {}, 'Show activity name'),
      switchEl(s.show_name, async (v) => { await saveMe({ show_name: v }); showFace(); }, 'Show activity name')),
    h('div', { style: 'padding:8px 0 14px' }, test, results),
    h('p', { class: 'note' }, 'The Routine watch app plays exactly this strength and length. Watches that mirror phone notifications use their own buzz; Routine picks the closest priority.'));
}

async function phoneCard() {
  const st = await phoneStatus();
  const others = (S.delivery ? S.delivery.push : []).filter((p) => !st.mine || p.id !== st.mine.id);
  let main;
  switch (st.state) {
    case 'on':
      main = h('div', { class: 'item' },
        h('div', { class: 'grow' }, h('div', { class: 'name' }, 'This phone'),
          h('div', { class: `sub${st.mine.last_error ? ' bad' : ''}` }, st.mine.last_error || (S.delivery && S.delivery.devices.length
            ? 'On. Your Routine watch app buzzes by itself: turn this off if the watch buzzes twice.'
            : 'Notifications on: they show on your paired watch'))),
        h('span', { class: 'badge on' }, 'On'),
        h('button', { class: 'btn small', onclick: async () => {
          try { await api.del(`/api/push/${st.mine.id}`); } catch { /* gone already */ }
          await st.sub.unsubscribe().catch(() => {});
          localStorage.removeItem('routine.push');
          renderSettings();
        } }, 'Turn off'));
      break;
    case 'off':
      main = h('div', { class: 'item' },
        h('div', { class: 'grow' }, h('div', { class: 'name' }, 'This phone'),
          h('div', { class: 'sub' }, 'Your watch mirrors this phone’s notifications')),
        h('button', { class: 'btn primary small', onclick: async (ev) => {
          const btn = ev.currentTarget;
          btn.disabled = true;
          btn.textContent = 'Turning on…';
          try { await enablePush(); } catch (e) { toast(e.message); }
          renderSettings();
        } }, 'Turn on'));
      break;
    case 'ios-install':
      main = h('div', {}, h('div', { class: 'item' }, h('div', { class: 'grow' }, h('div', { class: 'name' }, 'This iPhone'))),
        h('p', { class: 'note' }, 'iPhone shows notifications for web apps on the Home Screen only: tap Share, then “Add to Home Screen”, and open Routine from there. Your Apple Watch then gets them too.'));
      break;
    case 'denied':
      main = h('p', { class: 'note' }, 'Notifications are blocked for Routine. Allow them in your browser’s site settings, then come back.');
      break;
    case 'insecure':
      main = h('p', { class: 'note' }, 'Phones only allow notifications on secure (https) addresses. Ask whoever runs this Routine server to put it behind HTTPS.');
      break;
    default:
      main = h('p', { class: 'note' }, 'This browser can’t receive notifications. Try Chrome, Edge, Firefox or Samsung Internet, or Safari from the Home Screen on iPhone.');
  }
  return h('div', { class: 'card list', style: 'margin-bottom:12px' }, main,
    others.map((p) => h('div', { class: 'item' },
      h('div', { class: 'grow' }, h('div', { class: 'name' }, p.label || 'Phone'),
        h('div', { class: `sub${p.last_error ? ' bad' : ''}` }, p.last_error || (p.last_ok_at ? `Last buzz ${ago(p.last_ok_at)}` : 'Added ' + ago(p.created_at)))),
      h('button', { class: 'btn small quiet', onclick: async () => {
        try { await api.del(`/api/push/${p.id}`); } catch (e) { toast(e.message); }
        renderSettings();
      } }, 'Remove'))));
}

function ago(ts) {
  const s = Math.max(0, Date.now() / 1000 - ts);
  if (s < 90) return 'just now';
  if (s < 3600) return `${Math.round(s / 60)} min ago`;
  if (s < 86400 * 2) return `${Math.round(s / 3600)} h ago`;
  return `${Math.round(s / 86400)} days ago`;
}

function watchAppCard() {
  const devices = S.delivery ? S.delivery.devices : [];
  const code = h('input', { class: 'field code', maxlength: '7', placeholder: 'ABC-123', autocapitalize: 'characters',
    autocomplete: 'off', spellcheck: 'false', 'aria-label': 'Code shown on the watch', value: (S.pageOpts && S.pageOpts.pair) || '' });
  const pair = h('button', { class: 'btn primary', type: 'button', onclick: async () => {
    pair.disabled = true;
    try {
      const r = await api.post('/api/pair/approve', { code: code.value });
      toast(`${r.name} is paired. It syncs in a few seconds.`);
      S.pageOpts = {};
      if (location.hash.startsWith('#pair=')) history.replaceState(null, '', '#settings');
      renderSettings();
    } catch (e) {
      toast(e.message);
    } finally {
      pair.disabled = false;
    }
  } }, 'Pair');
  return h('div', { class: 'card list', style: 'margin-bottom:12px' },
    h('div', { class: 'item' }, h('div', { class: 'grow' }, h('div', { class: 'name' }, 'Routine watch app'),
      h('div', { class: 'sub' }, 'Exact buzz, works without the phone'))),
    devices.map((d) => h('div', { class: 'item' },
      h('div', { class: 'grow' }, h('div', { class: 'name' }, d.name),
        h('div', { class: 'sub' }, `${PLATFORM[d.platform] || 'Watch'} · synced ${ago(d.last_seen_at)}`)),
      h('button', { class: 'btn small quiet', onclick: async () => {
        try { await api.del(`/api/devices/${d.id}`); } catch (e) { toast(e.message); }
        renderSettings();
      } }, 'Remove'))),
    h('div', { class: 'form' },
      h('p', { class: 'help' }, 'Open Routine on the watch and type the code it shows. ',
        h('a', { href: `${REPO}/releases/latest`, target: '_blank', rel: 'noopener' }, 'Get the Wear OS app'),
        '. Any other watch: turn on “This phone” above; Apple Watch, Galaxy Watch, Pixel Watch, Garmin, Fitbit, Amazfit, Huawei and others show its notifications.'),
      h('div', { class: 'inline' }, code, pair),
      devices.length ? h('p', { class: 'help' }, 'Paired watches check for changes every 15 minutes and after each buzz. To send a change right away, open Routine on the watch.') : null));
}

function channelsCard() {
  const chans = S.delivery ? S.delivery.channels : [];
  const types = S.config.channel_types;
  const typeLabel = (id) => (types.find((t) => t.id === id) || { label: id }).label;
  const card = h('div', { class: 'card list' });
  const editor = h('div');
  const showForm = (type, existing) => {
    const ct = types.find((t) => t.id === type);
    const inputs = {};
    const label = h('input', { class: 'field', placeholder: ct.label, value: existing ? existing.label : '', 'aria-label': 'Name' });
    const fields = ct.fields.map((f) => {
      const i = h('input', { class: 'field', type: f.secret ? 'password' : f.url ? 'url' : 'text', placeholder: f.placeholder || '',
        value: existing ? existing.config[f.key] || '' : '', autocomplete: 'off', spellcheck: 'false', autocapitalize: 'none' });
      inputs[f.key] = i;
      return h('label', {}, f.label, i);
    });
    const save = h('button', { class: 'btn primary', type: 'button', onclick: async () => {
      const config = Object.fromEntries(Object.entries(inputs).map(([k, i]) => [k, i.value]));
      save.disabled = true;
      try {
        if (existing) await api.patch(`/api/channels/${existing.id}`, { label: label.value, config });
        else await api.post('/api/channels', { type, label: label.value, config });
        renderSettings();
      } catch (e) {
        toast(e.message);
        save.disabled = false;
      }
    } }, existing ? 'Save' : 'Add');
    editor.replaceChildren(h('div', { class: 'form' }, h('p', { class: 'help' }, ct.help), h('label', {}, 'Name', label), fields,
      h('div', { class: 'inline', style: 'justify-content:flex-end' },
        h('button', { class: 'btn quiet', type: 'button', onclick: () => editor.replaceChildren() }, 'Cancel'), save)));
  };
  card.append(h('div', { class: 'item' }, h('div', { class: 'grow' }, h('div', { class: 'name' }, 'Other apps'),
    h('div', { class: 'sub' }, 'ntfy, Pushover, Gotify or a webhook'))));
  for (const c of chans) {
    const summary = c.last_error ? c.last_error : c.config.url ? new URL(c.config.url).host : typeLabel(c.type);
    const name = c.label || typeLabel(c.type);
    card.append(h('div', { class: 'item' },
      h('div', { class: 'grow' }, h('div', { class: 'name' }, name),
        h('div', { class: `sub${c.last_error ? ' bad' : ''}` }, `${typeLabel(c.type)} · ${summary}`),
        h('div', { class: 'acts' },
          h('button', { class: 'btn small quiet', type: 'button', onclick: async () => {
            try {
              const r = await api.post('/api/test', { target: `channel:${c.id}` });
              const x = r.results[0];
              toast(x && x.ok ? `Sent to ${x.label}` : `Failed: ${x ? x.error : 'no answer'}`);
            } catch (e) { toast(e.message); }
            renderSettings();
          } }, 'Test'),
          h('button', { class: 'btn small quiet', type: 'button', onclick: () => showForm(c.type, c) }, 'Edit'),
          h('button', { class: 'btn small quiet danger', type: 'button', 'aria-label': `Remove ${name}`, onclick: async () => {
            try { await api.del(`/api/channels/${c.id}`); } catch (e) { toast(e.message); }
            renderSettings();
          } }, 'Remove'))),
      switchEl(c.enabled, async (v) => {
        try { await api.patch(`/api/channels/${c.id}`, { enabled: v }); } catch (e) { toast(e.message); }
      }, `${name} on`)));
  }
  card.append(h('div', { class: 'inline', style: 'flex-wrap:wrap;padding:12px 0' },
    types.map((t) => h('button', { class: 'btn small', type: 'button', onclick: () => showForm(t.id) }, `+ ${t.label}`))), editor);
  return card;
}

function accountCard() {
  const me = S.me;
  const card = h('div', { class: 'card list' });
  const name = h('input', { class: 'field', value: me.name, maxlength: '80', 'aria-label': 'Name',
    onchange: () => saveMe({ name: name.value }) });
  const zones = (Intl.supportedValuesOf ? Intl.supportedValuesOf('timeZone') : [me.timezone]);
  if (!zones.includes(me.timezone)) zones.unshift(me.timezone);
  const tz = h('select', { class: 'pick', 'aria-label': 'Time zone', style: 'max-width:60%', onchange: async () => {
    if (tz.value === '') await saveMe({ tz_auto: true, timezone: browserTZ() });
    else await saveMe({ tz_auto: false, timezone: tz.value });
  } }, h('option', { value: '', selected: me.tz_auto }, `Automatic (${browserTZ()})`),
  zones.map((z) => h('option', { value: z }, z.replace(/_/g, ' '))));
  tz.value = me.tz_auto ? '' : me.timezone;
  const clock = h('div', { class: 'seg', role: 'group', 'aria-label': 'Clock' }, ['12', '24'].map((c) => h('button', {
    type: 'button', class: me.clock === c ? 'on' : '',
    onclick: async () => { localStorage.setItem('routine.clock', c); await saveMe({ clock: c }); renderSettings(); },
  }, `${c} h`)));

  card.append(
    h('div', { class: 'row' }, h('label', {}, 'Name'), h('div', { style: 'flex:1;max-width:60%' }, name)),
    h('div', { class: 'row' }, h('label', {}, 'Time zone'), tz),
    h('div', { class: 'row' }, h('label', {}, 'Clock'), clock));

  // sign-in methods
  const linked = new Set(me.identities.map((i) => i.provider));
  card.append(h('div', { class: 'item' }, h('div', { class: 'grow' }, h('div', { class: 'name' }, 'Sign-in'))));
  for (const i of me.identities) {
    card.append(h('div', { class: 'item' },
      h('div', { class: 'grow' }, h('div', { class: 'name' }, i.label), h('div', { class: 'sub' }, i.email || i.name)),
      h('button', { class: 'btn small quiet', type: 'button', onclick: async () => {
        try { S.me = await api.del(`/api/me/identities/${encodeURIComponent(i.provider)}/${encodeURIComponent(i.subject)}`); renderSettings(); } catch (e) { toast(e.message); }
      } }, 'Unlink')));
  }
  if (S.config.local_login) card.append(passwordItem());
  const linkable = S.config.providers.filter((p) => !linked.has(p.id));
  if (linkable.length) {
    card.append(h('div', { class: 'inline', style: 'flex-wrap:wrap;padding:12px 0' },
      linkable.map((p) => h('a', { class: 'btn small', href: `/auth/${encodeURIComponent(p.id)}?link=1` }, `Link ${p.label}`))));
  }

  // your data
  const file = h('input', { type: 'file', accept: 'application/json,.json', hidden: true, onchange: () => importFile(file) });
  card.append(
    h('div', { class: 'item' }, h('div', { class: 'grow' }, h('div', { class: 'name' }, 'Your data'),
      h('div', { class: 'sub' }, 'Download your routine, or load one'))),
    h('div', { class: 'inline', style: 'flex-wrap:wrap;padding-bottom:12px' },
      h('a', { class: 'btn small', href: '/api/export', download: '' }, 'Export'),
      h('button', { class: 'btn small', type: 'button', onclick: () => file.click() }, 'Import'), file),
    h('div', { class: 'inline', style: 'flex-wrap:wrap;padding:12px 0;border-top:1px solid var(--line)' },
      h('button', { class: 'btn small', type: 'button', onclick: signOut }, 'Sign out'),
      h('button', { class: 'btn small danger', type: 'button', onclick: deleteAccount }, 'Delete account')));
  return card;
}

function passwordItem() {
  const me = S.me;
  const wrap = h('div');
  const show = () => {
    const user = h('input', { class: 'field', value: me.username, placeholder: 'Username', autocapitalize: 'none',
      autocomplete: 'username', spellcheck: 'false', 'aria-label': 'Username' });
    const cur = me.has_password ? h('input', { class: 'field', type: 'password', placeholder: 'Current password',
      autocomplete: 'current-password', 'aria-label': 'Current password' }) : null;
    const pw = h('input', { class: 'field', type: 'password', placeholder: 'New password (8+ characters)',
      autocomplete: 'new-password', 'aria-label': 'New password' });
    wrap.replaceChildren(h('div', { class: 'form' }, user, cur, pw, h('div', { class: 'inline', style: 'justify-content:flex-end' },
      h('button', { class: 'btn quiet', type: 'button', onclick: () => wrap.replaceChildren(row()) }, 'Cancel'),
      h('button', { class: 'btn primary', type: 'button', onclick: async () => {
        try {
          S.me = await api.put('/api/me/password', { username: user.value, password: pw.value, current_password: cur ? cur.value : '' });
          toast('Password saved');
          renderSettings();
        } catch (e) { toast(e.message); }
      } }, 'Save'))));
  };
  const row = () => h('div', { class: 'item' },
    h('div', { class: 'grow' }, h('div', { class: 'name' }, 'Username and password'),
      h('div', { class: 'sub' }, me.has_password ? me.username : 'Not set')),
    h('button', { class: 'btn small quiet', type: 'button', onclick: show }, me.has_password ? 'Change' : 'Set'));
  wrap.append(row());
  return wrap;
}

async function importFile(input) {
  const f = input.files && input.files[0];
  input.value = '';
  if (!f) return;
  let doc;
  try {
    doc = JSON.parse(await f.text());
  } catch {
    toast('That file is not a Routine export');
    return;
  }
  const n = (doc.blocks || []).length;
  const replace = confirm(`Replace your routine with the ${n} blocks in this file?\n\nOK = replace, Cancel = add them to what you have.`);
  try {
    const r = await api.post('/api/import', { ...doc, mode: replace ? 'replace' : 'merge' });
    S.me = await api.get('/api/me');
    S.blocks = (await api.get('/api/blocks')).blocks;
    toast(`Imported ${r.imported} blocks${r.skipped ? `, skipped ${r.skipped}` : ''}`);
    renderSettings();
  } catch (e) {
    toast(e.message);
  }
}

async function signOut() {
  try { await api.post('/api/auth/logout'); } catch { /* signed out anyway */ }
  S.me = null;
  S.blocks = [];
  localStorage.removeItem('routine.push');
  document.body.style.overflow = '';
  history.replaceState(null, '', location.pathname);
  renderSignIn();
}

async function deleteAccount() {
  const typed = prompt('This deletes your account, your routine and your paired watches for good.\n\nType delete to confirm.');
  if (typed === null) return;
  if (typed.trim().toLowerCase() !== 'delete') {
    toast('Not deleted');
    return;
  }
  try {
    await api.del('/api/me', { confirm: 'delete' });
  } catch (e) {
    toast(e.message);
    return;
  }
  S.me = null;
  localStorage.removeItem('routine.push');
  document.body.style.overflow = '';
  history.replaceState(null, '', location.pathname);
  renderSignIn('Your account was deleted.');
}

// ------------------------------------------------------------ the clock keeps moving

function scrollToStart() {
  const now = zonedNow();
  const sorted = S.blocks.filter((b) => b.days & (1 << S.day)).sort((a, b) => a.start_min - b.start_min);
  const target = now.day === S.day ? now.min - 90 : sorted.length ? sorted[0].start_min - 30 : 7 * 60;
  const tl = $('#timeline');
  if (tl) window.scrollTo(0, Math.max(0, tl.getBoundingClientRect().top + window.scrollY + target * PX - 140));
}

setInterval(() => {
  if (!S.me || !$('#timeline')) return;
  const now = zonedNow();
  if (now.day !== S.shownDay) { // midnight: follow today if we were showing it
    if (S.day === S.shownDay) S.day = now.day;
    if (!S.sheet && !document.querySelector('.lifted')) renderMain();
    return;
  }
  const line = $('#now');
  if (line) line.style.top = `${now.min * PX}px`;
}, 30000);

document.addEventListener('visibilitychange', async () => {
  if (document.visibilityState !== 'visible' || !S.me || S.sheet || document.querySelector('.lifted')) return;
  try {
    S.blocks = (await api.get('/api/blocks')).blocks; // changed on another device?
    drawTimeline();
  } catch { /* offline */ }
});

boot();
