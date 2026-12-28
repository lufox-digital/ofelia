/* ── Stored preferences ──
   A browser with site data blocked (privacy setting, hardened profile,
   some private windows) throws on the localStorage property itself, so
   even a read throws. These calls sit at the top level of the script:
   an unguarded throw would abort app.js before the first render and
   leave the dashboard blank, instead of costing only the remembered
   theme, density and timezone. Both helpers degrade to "nothing
   stored", which is the path a first-time visitor takes anyway. */
function storedPref(key) {
  try {
    return localStorage.getItem(key);
  } catch (e) {
    return null;
  }
}

function storePref(key, value) {
  try {
    localStorage.setItem(key, value);
  } catch (e) {
    /* preference stays for this page view only */
  }
}

/* ── Tabs ── */
/* ARIA tablist pattern: only the selected tab is in the Tab order
   (roving tabindex); Left/Right move between tabs and Home/End jump to
   the ends, selecting the tab they land on. */
const tabButtons = Array.from(document.querySelectorAll('.tabs button'));
tabButtons.forEach(btn => {
  btn.addEventListener('click', () => {
    tabButtons.forEach(b => {
      b.classList.remove('active');
      b.setAttribute('aria-selected', 'false');
      b.tabIndex = -1;
    });
    document.querySelectorAll('.tab-panel').forEach(p => p.classList.remove('active'));
    btn.classList.add('active');
    btn.setAttribute('aria-selected','true');
    btn.tabIndex = 0;
    document.getElementById('tab-' + btn.dataset.tab).classList.add('active');
  });
});
document.querySelector('.tabs').addEventListener('keydown', (e) => {
  const i = tabButtons.indexOf(e.target);
  // With Ctrl, Alt or Meta the keys are browser and screen-reader
  // shortcuts (Alt+ArrowLeft is Back), not tab navigation.
  if (i < 0 || e.altKey || e.ctrlKey || e.metaKey) return;
  const last = tabButtons.length - 1;
  const next = { ArrowRight: i === last ? 0 : i + 1, ArrowLeft: i === 0 ? last : i - 1, Home: 0, End: last }[e.key];
  if (next === undefined) return;
  e.preventDefault();
  tabButtons[next].click();
  tabButtons[next].focus();
});

function switchTab(name) {
  document.querySelector(`.tabs button[data-tab="${name}"]`).click();
}

/* ── Helpers ── */
function formatDuration(ns) {
  if (ns === null || ns === undefined || ns === '') return '';
  ns = Number(ns);
  if (ns >= 3600e9) { const h = Math.floor(ns / 3600e9); const m = Math.floor((ns % 3600e9) / 60e9); return `${h}:${String(m).padStart(2,'0')}h`; }
  if (ns >= 1e9) return `${(ns / 1e9).toFixed(1)}s`;
  if (ns >= 1e6) return `${(ns / 1e6).toFixed(1)}ms`;
  if (ns >= 1e3) return `${(ns / 1e3).toFixed(0)}µs`;
  return `${ns}ns`;
}

/* Timezone preference and date parse shared by every timestamp
   formatter, so the preference lookup and validity check live once.
   The preference is cached in a variable (updated by the select's
   change listener): tzParse runs per table cell per render, and a
   localStorage read on every call is a synchronous blocking API.
   The stored value is validated against the select's own options — the
   template is the single source of truth for the valid set, so adding
   or renaming an option there can never drift apart from a hand-written
   list here. A value written by another app version (or a manual edit)
   would otherwise leave the select blank (no matching option) while
   formatting silently fell back to local time. */
const tzSelect = document.getElementById('timezoneSelect');
const TZ_PREFS = Array.from(tzSelect.options, o => o.value);
// Single validate-or-fallback used by both the startup read and
// adoptTzPref, so startup and runtime adoption can never disagree
// about the same stored value. Unknown values fall back to the first
// option — the default choice, currently 'local'.
const validTzPref = (v) => TZ_PREFS.includes(v) ? v : TZ_PREFS[0];
let tzPref = validTzPref(storedPref('timezone'));

/* Epoch ms for sort keys and next-run comparisons — never the raw
   RFC3339 string: the server emits local-zone offsets, and
   lexicographic order breaks across offset changes (DST). Unparseable
   input maps to -Infinity, not NaN: a NaN key makes every comparison
   false, which is an inconsistent comparator — Array.prototype.sort can
   then leave unrelated rows out of order, not just the bad one. (The
   server emits nanosecond fractions; engines that parse only
   millisecond precision are exactly how NaN gets here.) Parsing and the
   validity check are delegated to tzParse so sorting and display can
   never disagree about which timestamps are valid. */
function epochMs(dateStr) {
  const { dt, valid } = tzParse(dateStr);
  return valid ? dt.getTime() : -Infinity;
}

function tzParse(dateStr) {
  const str = String(dateStr);
  const dt = new Date(str);
  return { pref: tzPref, str, dt, valid: !Number.isNaN(dt.getTime()) };
}

/* Single-line "date time", composed from formatTimeParts (hoisted, see
   the stat-card section) so the per-preference branching lives exactly
   once — the two formatters had already drifted apart once (milliseconds
   and offsets shown in one table but not the other). */
function formatTime(dateStr) {
  if (dateStr === null || dateStr === undefined) return '';
  const parts = formatTimeParts(dateStr);
  return parts ? `${parts.date} ${parts.time}` : '';
}

function stripControlChars(s) {
  if (!s) return '';
  // Strip stray ASCII control characters from log output. Docker's
  // stdout/stderr stream demuxing happens server-side; this only cleans
  // what remains (escape sequences, bells) so the modal stays readable.
  return s.replace(/[\x00-\x08\x0e-\x1f]/g, '');
}

function escapeHtml(str) {
  // Only null/undefined become '': false and 0 are real config values
  // and must render as "false"/"0", not as an empty cell.
  if (str === null || str === undefined) return '';
  return String(str).replaceAll('&', '&amp;').replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;').replaceAll('"', '&quot;').replaceAll("'", '&#39;');
}

/* Every status dot goes through this one helper so a markup change
   (class, attribute, aria) lands everywhere at once. The dot is a
   picture of the state; the state's word sits next to it as text that
   only assistive technology reads (WCAG 1.1.1, 1.4.1), because the
   tooltip on a span that cannot take focus reaches neither keyboard nor
   screen-reader users. */
function dotSpan(state, tip) {
  // tip is escaped here (not at call sites) so a future caller passing
  // server-derived text cannot become an injection point.
  const eTip = escapeHtml(tip);
  return `<span class="dot dot-${state}" aria-hidden="true" data-custom-tooltip="${eTip}"></span>` +
    `<span class="visually-hidden">${eTip}</span>`;
}
function statusDot(failed, skipped) {
  if (failed) return dotSpan('fail', 'Failed');
  if (skipped) return dotSpan('skip', 'Skipped');
  return dotSpan('ok', 'Success');
}

/* ── Tooltip ── */
/* Focus that the page puts back by itself (after a rebuild, after a dialog
   closed) is not the user arriving on the control. The bubble comes back
   then only for a keyboard user (:focus-visible), and not for the control
   whose bubble the user dismissed with Escape. */
let tooltipQuiet = false;
function focusQuietly(el, opts) {
  tooltipQuiet = true;
  try { el.focus(opts); } finally { tooltipQuiet = false; }
}
/* The open-popover selector, null where the Popover API is missing: there
   the pseudo-class would make closest() and matches() throw. */
const POPOVER_OPEN = CSS.supports('selector(:popover-open)') ? ':popover-open' : null;
/* One shared bubble for every [data-custom-tooltip] element, delegated so rows
   re-rendered by the 5s poll need no re-binding. position: fixed uses
   viewport coordinates, so the bubble is immune to overflow-clipping
   containers (the native title and CSS-only tooltips are not). While a
   <dialog> is open it sits in the browser's top layer above body
   children — the bubble is re-parented into the dialog when its anchor
   lives there. */
(() => {
  const el = document.createElement('div');
  el.id = 'custom-tooltip';
  // role + aria-describedby (set on the anchor while the bubble is up)
  // is what makes the text reachable at all: the reason an edit or
  // delete button is inert ("Managed by the INI config") lived only in
  // data-custom-tooltip, which no screen reader reads. Hidden while no
  // bubble shows: an empty, nameless role="tooltip" in the tree is an
  // error of its own (axe aria-tooltip-name).
  el.setAttribute('role', 'tooltip');
  el.hidden = true;
  document.body.appendChild(el);
  let anchor = null;

  function show(target) {
    if (anchor && anchor !== target) anchor.removeAttribute('aria-describedby');
    anchor = target;
    target.setAttribute('aria-describedby', el.id);
    // Watch for the anchor being destroyed only while a bubble is
    // visible — a permanent body-wide observer would run on every DOM
    // churn of the 5s poll for a tooltip that is rarely open. Calling
    // observe() again for the same node is a spec-guaranteed no-op
    // (the existing registration is reused), so no guard is needed.
    orphanWatch.observe(document.body, { childList: true, subtree: true });
    // Outside a dialog the bubble lives in <main>, so it sits inside a
    // landmark like the rest of the content (position: fixed makes the
    // parent irrelevant for placement).
    // In the open Menu (a popover, drawn above the page) it goes there too.
    const host = target.closest(POPOVER_OPEN ? `dialog[open], ${POPOVER_OPEN}` : 'dialog[open]') || document.querySelector('main');
    if (el.parentElement !== host) host.appendChild(el);
    el.textContent = target.dataset.customTooltip;
    el.hidden = false;
    el.classList.add('visible');
    const r = target.getBoundingClientRect();
    el.style.left = '0px';
    el.style.top = '0px';
    const w = el.offsetWidth;
    const h = el.offsetHeight;
    const x = Math.max(4, Math.min(r.left + r.width / 2 - w / 2, innerWidth - w - 4));
    // Above the anchor by default, below when the top has no room.
    let y = r.top - h - 6;
    if (y < 4) y = r.bottom + 6;
    el.style.left = `${x}px`;
    el.style.top = `${y}px`;
  }
  function hide() {
    if (anchor) anchor.removeAttribute('aria-describedby');
    anchor = null;
    el.classList.remove('visible');
    el.hidden = true;
    orphanWatch.disconnect();
  }
  // A closing popover (the Menu) takes its bubble with it, wherever focus
  // stays. toggle does not bubble, so it is caught on the way down.
  document.addEventListener('toggle', (e) => {
    if (e.newState === 'closed' && el.parentElement === e.target) hide();
  }, true);
  // The 5s poll rebuilds table rows via innerHTML; if that destroys the
  // current anchor the bubble would stay orphaned at its old position.
  const orphanWatch = new MutationObserver(() => {
    if (anchor && !anchor.isConnected) hide();
  });
  document.addEventListener('mouseover', (e) => {
    const t = e.target.closest('[data-custom-tooltip]');
    if (t) show(t);
    else if (anchor) hide();
  });
  // "job/action" of the control whose bubble Escape dismissed; a rebuild
  // replaces the node, so the node itself cannot be kept.
  let dismissed = null;
  const keyOf = (t) => (t.dataset.job ? t.dataset.job + '/' + t.dataset.action : null);
  document.addEventListener('focusin', (e) => {
    const t = e.target.closest('[data-custom-tooltip]');
    if (tooltipQuiet) {
      if (!t || !e.target.matches(':focus-visible') || (keyOf(t) !== null && keyOf(t) === dismissed)) return;
    } else {
      dismissed = null;
    }
    if (t) show(t);
  });
  document.addEventListener('focusout', hide);
  document.addEventListener('scroll', hide, true);
  // WCAG 2.2 SC 1.4.13 requires hover/focus content to be dismissable
  // without moving the pointer or the focus — the bubble is positioned
  // over the row beneath it. The event is neither stopped nor
  // default-prevented, so the history dialog still closes on the same
  // key press rather than needing a second one.
  document.addEventListener('keydown', (e) => {
    if (e.key !== 'Escape') return;
    if (anchor) dismissed = keyOf(anchor);
    hide();
  });
  // Pointer left the window entirely: no further mouseover will fire,
  // so hide explicitly (relatedTarget is null only on window exit).
  document.addEventListener('mouseout', (e) => {
    if (!e.relatedTarget) hide();
  });
})();

/* ── Icons ── */
/* Material Symbols Rounded, filled, weight 400 (Lufox rule): play_arrow,
   edit, pause, delete and play_circle from @material-symbols/svg-400
   0.50.0 (Apache-2.0, LICENSE-Material-Symbols.txt), painted in
   currentColor so the chip styling in styles.css owns the color. Static
   strings only — never interpolate data into these. */
const ICONS = {
  run: '<svg viewBox="0 -960 960 960" fill="currentColor" aria-hidden="true"><path d="M320-258v-450q0-14 9-22t21-8q4 0 8 1t8 3l354 226q7 5 10.5 11t3.5 14q0 8-3.5 14T720-458L366-232q-4 2-8 3t-8 1q-12 0-21-8t-9-22Z"/></svg>',
  edit: '<svg viewBox="0 -960 960 960" fill="currentColor" aria-hidden="true"><path d="M150-120q-13 0-21.5-8.5T120-150v-73q0-12 5-23.5t13-19.5l557-556q8-8 19-12.5t23-4.5q11 0 22 4.5t20 12.5l44 44q9 9 13 20t4 22q0 11-4.5 22.5T823-694L266-138q-8 8-19.5 13t-23.5 5h-73Zm589-577 40-40-41-41-40 40 41 41Z"/></svg>',
  pause: '<svg viewBox="0 -960 960 960" fill="currentColor" aria-hidden="true"><path d="M615-200q-24.75 0-42.37-17.63Q555-235.25 555-260v-440q0-24.75 17.63-42.38Q590.25-760 615-760h55q24.75 0 42.38 17.62Q730-724.75 730-700v440q0 24.75-17.62 42.37Q694.75-200 670-200h-55Zm-325 0q-24.75 0-42.37-17.63Q230-235.25 230-260v-440q0-24.75 17.63-42.38Q265.25-760 290-760h55q24.75 0 42.38 17.62Q405-724.75 405-700v440q0 24.75-17.62 42.37Q369.75-200 345-200h-55Z"/></svg>',
  trash: '<svg viewBox="0 -960 960 960" fill="currentColor" aria-hidden="true"><path d="M261-120q-24.75 0-42.37-17.63Q201-155.25 201-180v-570h-11q-12.75 0-21.37-8.68-8.63-8.67-8.63-21.5 0-12.82 8.63-21.32 8.62-8.5 21.37-8.5h158q0-13 8.63-21.5 8.62-8.5 21.37-8.5h204q12.75 0 21.38 8.62Q612-822.75 612-810h158q12.75 0 21.38 8.68 8.62 8.67 8.62 21.5 0 12.82-8.62 21.32-8.63 8.5-21.38 8.5h-11v570q0 24.75-17.62 42.37Q723.75-120 699-120H261Zm157.5-154.63q8.5-8.62 8.5-21.37v-339q0-12.75-8.68-21.38-8.67-8.62-21.5-8.62-12.82 0-21.32 8.62-8.5 8.63-8.5 21.38v339q0 12.75 8.68 21.37 8.67 8.63 21.5 8.63 12.82 0 21.32-8.63Zm166 0q8.5-8.62 8.5-21.37v-339q0-12.75-8.68-21.38-8.67-8.62-21.5-8.62-12.82 0-21.32 8.62-8.5 8.63-8.5 21.38v339q0 12.75 8.68 21.37 8.67 8.63 21.5 8.63 12.82 0 21.32-8.63Z"/></svg>',
  enable: '<svg viewBox="0 -960 960 960" fill="currentColor" aria-hidden="true"><path d="m418-332 202-129q11-7 11-19t-11-19L418-628q-11-8-23-1.5T383-609v258q0 14 12 20.5t23-1.5Zm62 252q-82 0-155-31.5t-127.5-86Q143-252 111.5-325T80-480q0-83 31.5-156t86-127Q252-817 325-848.5T480-880q83 0 156 31.5T763-763q54 54 85.5 127T880-480q0 82-31.5 155T763-197.5q-54 54.5-127 86T480-80Z"/></svg>'
};

/* ── State ── */
let editing = null;
let selectedJob = null;
tzSelect.value = tzPref;
/* Timezone is display-only state: repaint every timestamp-bearing
   section from the data already in memory. Never refetch — render-only
   interactions must not spend the request budget (the rate limiter
   counts every request), and a repaint that depends on a network round
   trip looks dead exactly when the daemon is unreachable and the cached
   data is all the user has. The config table shows no timestamps, so it
   is left alone. */
function repaintTimestamps() {
  // Every section repaints through its guard: the guards' identity keys
  // fold in tzPref, so the changed key both forces this repaint and is
  // recorded by it — the next poll tick with unchanged data is then a
  // no-op instead of a redundant rebuild (which would also destroy any
  // text selection in an open history output block).
  if (dashboardCache) {
    jobsGuard.apply(dashboardCache);
    removedGuard.apply(dashboardCache.removed);
  }
  if (historyCache) historyGuard.apply(historyCache);
}
/* Single adoption path for a preference change, wherever it came from
   (the select, or another tab via the storage event): validate, sync
   tzPref and the select, and repaint — so the pieces can never disagree.
   Unknown values (other app version, manual edit) fall back to 'local';
   both localStorage.clear() and removeItem deliver a null newValue,
   which falls back the same way. */
function adoptTzPref(value, persist) {
  const next = validTzPref(value);
  if (persist) storePref('timezone', next);
  if (next === tzPref) return; // no repaint when nothing changed
  tzPref = next;
  tzSelect.value = next;
  repaintTimestamps();
}
tzSelect.addEventListener('change', () => adoptTzPref(tzSelect.value, true));
// Another tab changed the persisted preference: adopt it here too, or
// this tab's cached tzPref would keep formatting timestamps in the old
// zone forever while both tabs share the same stored setting. e.key is
// null when another tab called localStorage.clear().
globalThis.addEventListener('storage', (e) => {
  // The storage event also fires for sessionStorage changes made by a
  // same-origin document in the same tab (e.g. this dashboard embedded
  // in an iframe): a host page's sessionStorage.clear() must not reset
  // the preference — only localStorage carries it.
  if (e.storageArea !== localStorage) return;
  if (e.key !== 'timezone' && e.key !== null) return;
  adoptTzPref(e.newValue, false);
});

/* ── Nav menu ── */
/* Below 481px the nav controls are a popover under the Menu button. It
   closes on Escape and outside clicks by itself; these close it when
   focus moves anywhere else, which it would cover, and when the window
   widens, where the controls belong in the bar again. A focus move the
   page makes itself (focusQuietly, as for the row the poll restores)
   leaves it open. */
const navControls = document.getElementById('navControls');
const navMenuBtn = document.getElementById('navMenuBtn');
const menuOpen = () => POPOVER_OPEN !== null && navControls.matches(POPOVER_OPEN);
document.addEventListener('focusin', (e) => {
  if (menuOpen() && !tooltipQuiet && !navControls.contains(e.target) && e.target !== navMenuBtn) navControls.hidePopover();
});
matchMedia('(width > 480px)').addEventListener('change', (e) => {
  if (e.matches && menuOpen()) navControls.hidePopover();
});
// A control that loses focus because it was hidden (the window narrowed,
// or the menu closed under it) hands focus to Menu, not to <body>.
navControls.addEventListener('focusout', (e) => {
  if (!e.relatedTarget && e.target.offsetParent === null && !menuOpen()) navMenuBtn.focus();
});

/* ── Theme: auto / light / dark ── */
const themeCycle = ['auto', 'light', 'dark'];
const themeText = { auto: 'Auto', light: 'Light', dark: 'Dark' };
// Validated like the timezone preference: an unknown stored value
// (another app version, a manual edit) must not leak into the button
// label as the literal string "undefined".
let currentTheme = storedPref('theme');
if (!themeCycle.includes(currentTheme)) currentTheme = 'auto';
const themeBtn = document.getElementById('themeBtn');

function applyTheme(t) {
  currentTheme = t;
  storePref('theme', t);
  if (t === 'auto') {
    delete document.documentElement.dataset.theme;
  } else {
    document.documentElement.dataset.theme = t;
  }
  themeBtn.textContent = themeText[t];
  // The accessible name contains the visible word (WCAG 2.5.3), so a
  // speech user saying "click Light" reaches the button.
  themeBtn.setAttribute('aria-label', 'Theme: ' + themeText[t]);
  themeBtn.dataset.customTooltip = 'Theme: ' + themeText[t];
}
themeBtn.addEventListener('click', () => {
  applyTheme(themeCycle[(themeCycle.indexOf(currentTheme) + 1) % themeCycle.length]);
});
applyTheme(currentTheme);

/* ── Density: auto / compact / comfortable ── */
const densityCycle = ['auto', 'compact', 'comfortable'];
const densityText = { auto: 'Auto', compact: 'Compact', comfortable: 'Comfy' };
// Validated like theme above: garbage here would additionally skip
// compact resolution entirely (effectiveDensity passes unknown values
// through and they match neither 'compact' nor 'comfortable').
let currentDensity = storedPref('density');
if (!densityCycle.includes(currentDensity)) currentDensity = 'auto';
const densityBtn = document.getElementById('densityBtn');

/* Effective density for a preference: auto resolves via the device
   heuristic (touch screen, narrow viewport, or prefers-reduced-motion),
   defined ONCE by the pre-paint script in layout.html so first paint
   and later toggles agree. The fallback runs only when the inline
   script never executed (a reverse proxy hardening CSP to drop
   'unsafe-inline', template/script version skew) and is a deliberate
   stub, not a second copy of the heuristic — a copy would drift, and
   the accepted worst case on that degraded path is a density mismatch,
   not a top-level TypeError that would kill the whole dashboard. */
const effectiveDensity = globalThis.ofeliaEffectiveDensity ||
  ((pref) => pref === 'auto' ? 'compact' : pref);

function applyDensity(d) {
  currentDensity = d;
  storePref('density', d);
  const effective = effectiveDensity(d);
  document.body.classList.toggle('compact', effective === 'compact');
  document.documentElement.classList.remove('compact-early');
  densityBtn.textContent = densityText[d];
  densityBtn.setAttribute('aria-label', 'Density: ' + densityText[d]);
  densityBtn.dataset.customTooltip = 'Density: ' + densityText[d] + (d === 'auto' ? ' (' + effective + ')' : '');
}
densityBtn.addEventListener('click', () => {
  applyDensity(densityCycle[(densityCycle.indexOf(currentDensity) + 1) % densityCycle.length]);
});
applyDensity(currentDensity);
/* Re-evaluate auto density on resize */
globalThis.matchMedia('(max-width: 600px)').addEventListener('change', () => {
  if (currentDensity === 'auto') applyDensity('auto');
});

/* ── Table search ── */
/* Reusable: bind an input to a re-render callback and get a matcher.
   The consuming render loop skips rows the matcher rejects — filtering
   at render time keeps nth-child striping correct (hidden rows would
   still count). Reuse for another table by creating a second instance. */
function createTableSearch(inputId, onChange) {
  const input = document.getElementById(inputId);
  let query = '';
  input.addEventListener('input', () => {
    query = input.value.trim().toLowerCase();
    onChange();
  });
  return {
    // matches(...fields): true when every rendered row field set contains
    // the query (empty query matches everything).
    matches: (...fields) => !query || fields.join(' ').toLowerCase().includes(query),
    // active(): lets render loops skip building the field strings
    // entirely when no query is set (the common case on every poll).
    active: () => query !== ''
  };
}
/* ── Table sort ── */
/* Reusable column sorting: a table opts in by putting data-sort="key"
   on its th elements; keys maps each key to a comparable value. Like
   the search, sorting only re-renders from cached data — no API call. */
function createTableSort(tableId, keys, onChange) {
  const thead = document.querySelector(`#${tableId} thead`);
  let col = null;
  let dir = 1;
  thead.addEventListener('click', (e) => {
    const th = e.target.closest('th[data-sort]');
    if (!th) return;
    const key = th.dataset.sort;
    if (col === key) { dir = -dir; } else { col = key; dir = 1; }
    thead.querySelectorAll('th[data-sort]').forEach(h => {
      const asc = h === th && dir === 1;
      const desc = h === th && dir === -1;
      h.classList.toggle('sort-asc', asc);
      h.classList.toggle('sort-desc', desc);
      // The classes only paint the chevron; aria-sort is what screen
      // readers announce, so it has to track the same state.
      let ariaSort = 'none';
      if (asc) ariaSort = 'ascending';
      else if (desc) ariaSort = 'descending';
      h.setAttribute('aria-sort', ariaSort);
    });
    onChange();
  });
  return {
    apply(rows) {
      if (!col) return rows;
      const key = keys[col];
      // Decorate–sort–undecorate: one key evaluation per row instead of
      // two per comparison — the date keys parse timestamps, and an
      // active sort re-runs on every changed poll tick. sort() is
      // stable, so ordering is identical to sorting rows directly.
      return rows
        .map(row => [key(row), row])
        .sort((a, b) => {
          if (a[0] < b[0]) return -dir;
          if (a[0] > b[0]) return dir;
          return 0;
        })
        .map(pair => pair[1]);
    }
  };
}

const jobSearch = createTableSearch('jobSearch', () => renderJobs());
const jobSort = createTableSort('jobs', {
  name: j => j.name.toLowerCase(),
  schedule: j => j.schedule || '',
  command: j => j.command || '',
  lastRun: j => j.lastRun ? epochMs(j.lastRun.date) : -Infinity,
  duration: j => j.lastRun?.duration ?? -1
}, () => renderJobs());

/* One outcome word per run, and the sparkline class that goes with it.
   Kept as a lookup rather than a chain of ternaries so the two can never
   describe different states. */
function runState(r) {
  if (r.failed) return 'failed';
  if (r.skipped) return 'skipped';
  return 'ok';
}
const SPARK_CLASS = { failed: 'fail', skipped: 'skip', ok: 'ok' };

/* Where a job came from, phrased for the tooltip on its name. Empty when
   the origin is unknown — an empty tooltip is omitted by the caller. */
function originTooltip(origin, configOwned) {
  if (configOwned) {
    const source = origin === 'ini' ? 'INI config file' : 'Docker labels';
    return `Defined in the ${source} — edit or delete it at the source`;
  }
  if (!origin) return '';
  return `Created via the ${origin === 'web' ? 'web UI' : 'API'}`;
}

/* The show/hide control for a run's output subrow. The visible word
   stays short; the hidden rest of the name says which run it belongs to,
   and aria-expanded/aria-controls expose the state and the subrow it
   opens. when is already escaped by the caller. */
function outputToggle(key, isOpen, subrowId, when) {
  return `<button type="button" class="toggle-output" data-action="toggle-output" data-key="${key}"` +
    ` aria-expanded="${isOpen}" aria-controls="${subrowId}">` +
    `<span class="toggle-label">${isOpen ? 'hide' : 'view'}</span>` +
    `<span class="visually-hidden"> output of run ${when}</span></button>`;
}

/* ── Jobs table (merged: active + disabled) ── */
/* The 5s poll fetches everything through the aggregate /api/dashboard
   (one request instead of five — five per tick used to exhaust the
   server's 100/min rate limit with two tabs open). setJobs caches and
   renders; search and sort re-render from the cache without any API
   call. */
/* ── Stat cards ── */
/* Quiet number+label tiles above the jobs table, recomputed from the
   same dashboard payload every tick — no extra API calls. */
/* The zone an RFC3339 timestamp carries, as a display suffix. Read off
   the end of the string rather than matched: the server emits either a
   trailing Z or a six-character offset, and both are fixed-width. Z is
   spelled out — a bare letter reads as part of the time. */
function zoneSuffix(str) {
  if (str.endsWith('Z')) return ' UTC';
  const tail = str.slice(-6);
  const sign = tail.charAt(0);
  if ((sign === '+' || sign === '-') && tail.charAt(3) === ':') return ' ' + tail;
  return '';
}

/* Date and time as separate strings (for two-line table cells),
   honoring the timezone preference like formatTime. */
function formatTimeParts(dateStr) {
  const { pref, str, dt, valid } = tzParse(dateStr);
  if (!valid) return null;
  if (pref === 'utc') {
    // One serialization, two slices; slicing to :19 drops the fractional
    // seconds so UTC cells read "2026-08-18 07:30:00" everywhere.
    const iso = dt.toISOString();
    return { date: iso.slice(0, 10), time: iso.slice(11, 19) };
  }
  if (pref === 'server') {
    // Keep the server's zone offset on the time. Slicing it away left
    // nothing in the UI that reveals which zone the server is in, so a
    // user correlating a timestamp against the server's own logs read it
    // as local time and was wrong by the offset.
    return { date: str.slice(0, 10), time: str.slice(11, 19) + zoneSuffix(str) };
  }
  return { date: dt.toLocaleDateString(), time: dt.toLocaleTimeString() };
}

/* Time-of-day in the user's timezone preference — a wall-clock time
   stays truthful between polls, unlike a countdown that never ticks. */
function formatTimeOnly(dateStr) {
  return formatTimeParts(dateStr)?.time ?? '';
}
function setStat(id, value, label, alert, tooltip) {
  const card = document.getElementById(id);
  card.querySelector('.stat-value').textContent = value;
  card.querySelector('.stat-label').textContent = label;
  card.classList.toggle('alert', Boolean(alert));
  if (tooltip) {
    card.dataset.customTooltip = tooltip;
  } else {
    delete card.dataset.customTooltip;
  }
}
function updateStats(active, disabled) {
  setStat('statActive', String(active.length),
    'Active' + (disabled.length ? ` · ${disabled.length} paused` : ''), false);

  const failing = active.filter(j => j.lastRun?.failed);
  // The tooltip must be re-passed on every tick: setStat removes the
  // attribute when none is given, which would strip the one the template
  // sets after the first poll.
  setStat('statFailing', String(failing.length),
    'Failing', failing.length > 0, 'Show only failing jobs');

  const now = Date.now();
  let nextJobs = [];
  let nextAt = Infinity;
  let nextAtStr = '';
  active.forEach(j => {
    // The job's earliest future run, tracked together with its original
    // string so no second parse is needed to recover it.
    let at = Infinity;
    let atStr = '';
    (j.nextRuns || []).forEach(t => {
      const ms = epochMs(t);
      if (ms > now && ms < at) { at = ms; atStr = t; }
    });
    if (at === Infinity) return;
    if (at < nextAt) {
      nextAt = at;
      nextAtStr = atStr;
      nextJobs = [j.name];
    } else if (at === nextAt) {
      nextJobs.push(j.name); // several jobs share the same next slot
    }
  });
  if (nextJobs.length > 0) {
    // Every job sharing the next run is named on the card, in full: the
    // card cannot take focus, so a tooltip would reach the pointer only.
    // The list wraps and the card grows; the text is read once as it is
    // shown.
    setStat('statNext', formatTimeOnly(nextAtStr), '', false);
    // Job names keep their case (names are case-sensitive); only the
    // "Next" label is set in capitals.
    const lbl = document.querySelector('#statNext .stat-label');
    // Each name with its comma wraps as one unit, so a line breaks
    // between names, not at a hyphen inside one.
    // Sorted by name: the daemon's job order changes from start to start.
    nextJobs.sort((a, b) => a.localeCompare(b));
    lbl.replaceChildren('Next · ');
    nextJobs.forEach((name, i) => {
      const item = document.createElement('span');
      item.className = 'stat-job-item';
      const job = document.createElement('span');
      job.className = 'stat-job';
      job.textContent = name;
      item.append(job);
      if (i < nextJobs.length - 1) item.append(',');
      lbl.append(item, i < nextJobs.length - 1 ? ' ' : '');
    });
  } else {
    setStat('statNext', '–', 'Next run', false);
  }
}

let jobsCache = null;
function jobByName(name) {
  return (jobsCache || []).find(j => j.name === name);
}
function setJobs(active, disabled) {
  updateStats(active, disabled);
  jobsCache = [
    ...active.map(j => ({...j, _disabled: false})),
    ...disabled.map(j => ({...j, _disabled: true}))
  ];
  document.getElementById('badgeJobs').textContent = jobsCache.length;
  document.getElementById('jobCount').textContent = `${active.length} active` + (disabled.length ? ` · ${disabled.length} paused` : '');
  renderJobs();
}

/* Keyboard focus inside the jobs table survives the rebuild below. The
   5s poll replaces every row whenever the data changed (any job that
   runs), and focus on a removed node falls back to <body>: a keyboard
   user lost their place every few seconds, and after a delete or a
   closed history dialog focus had nowhere to go. The focused control is
   remembered by job name and action (data attributes, never an
   interpolated selector) and by row index, so a vanished job hands
   focus to the row that took its place. */
let pendingJobFocus = null; // job name to focus once its row exists (after create/update)
function captureJobsFocus(tbody) {
  const a = document.activeElement;
  if (!a || !tbody.contains(a)) return null;
  const btn = a.closest('button[data-job]');
  if (!btn) return null;
  const tr = btn.closest('tr');
  return { job: btn.dataset.job, action: btn.dataset.action, index: Array.prototype.indexOf.call(tbody.rows, tr) };
}
function jobButtons(tbody, job) {
  return Array.from(tbody.querySelectorAll('button[data-job]')).filter(b => b.dataset.job === job);
}
function focusJobName(job, scroll) {
  const tbody = document.querySelector('#jobs tbody');
  const btn = jobButtons(tbody, job).find(b => b.dataset.action === 'history');
  if (!btn) return false;
  focusQuietly(btn, { preventScroll: !scroll });
  if (scroll) btn.closest('tr').scrollIntoView({ block: 'nearest' });
  return true;
}
function restoreJobsFocus(tbody, f) {
  const at = document.activeElement;
  // Only while focus is still where the save left it: a search keystroke
  // or a sort click during the save's refresh renders too.
  if (pendingJobFocus !== null && (at === document.body || at?.id === 'btn-jobs')) {
    const found = focusJobName(pendingJobFocus, true);
    // Rendered, or in the data but hidden by the search or the failing
    // filter: either way the wait is over.
    if (found || jobByName(pendingJobFocus)) pendingJobFocus = null;
    if (found) return;
  }
  if (!f) return;
  const same = jobButtons(tbody, f.job);
  if (same.length) {
    // Pause turns into Resume and back: fall back to the job's name.
    focusQuietly(same.find(b => b.dataset.action === f.action) || same.find(b => b.dataset.action === 'history') || same[0],
      { preventScroll: true });
    return;
  }
  const rows = Array.from(tbody.rows).filter(r => r.dataset.jobName);
  if (rows.length === 0) { document.getElementById('btn-jobs').focus(); return; }
  const next = rows[Math.min(f.index, rows.length - 1)].querySelector('button.job-name');
  if (next) focusQuietly(next, { preventScroll: true });
}

function renderJobs() {
  if (jobsCache === null) return;
  const tbody = document.querySelector('#jobs tbody');
  const focus = captureJobsFocus(tbody);
  renderJobRows(tbody);
  restoreJobsFocus(tbody, focus);
}

function renderJobRows(tbody) {
  tbody.innerHTML = '';

  if (jobsCache.length === 0) {
    tbody.innerHTML = '<tr><td colspan="8" class="empty">No jobs configured.</td></tr>';
    return;
  }

  // Search matches what the user actually sees, so Last Run and
  // Duration are matched in their displayed formats — but only built
  // when a query is active, so the every-5s no-query render skips the
  // date parsing and formatting entirely. The failing filter (toggled
  // by the Failing stat card) narrows further; it matches active jobs
  // only, mirroring how the Failing stat itself is counted.
  const searchActive = jobSearch.active(); // once per render, not per row
  const visible = jobSort.apply(jobsCache.filter(j =>
    (!failingOnly || (!j._disabled && j.lastRun?.failed)) &&
    (!searchActive ||
      jobSearch.matches(
        j.name, j.command || '', j.schedule || '',
        j.lastRun ? formatTime(j.lastRun.date) : '',
        j.lastRun ? formatDuration(j.lastRun.duration) : ''
      ))));
  if (visible.length === 0) {
    tbody.innerHTML = `<tr><td colspan="8" class="empty">${failingOnly ? 'No failing jobs.' : 'No jobs match the search.'}</td></tr>`;
    return;
  }

  // Rows collect in a fragment and land in the live table once, so the
  // browser lays the table out a single time per render.
  const frag = document.createDocumentFragment();
  visible.forEach(j => {
    const tr = document.createElement('tr');
    tr.dataset.jobName = j.name;
    if (j.name === selectedJob) tr.classList.add('selected');
    if (justSaved?.name === j.name && Date.now() < justSaved.until) tr.classList.add('just-saved');

    const eName = escapeHtml(j.name);
    const configOwned = j.origin === 'ini' || j.origin === 'label';
    const { lastRun, dur } = lastRunCells(j);
    const eSched = escapeHtml(j.schedule);
    const sched = j._disabled ? `<s class="disabled-text">${eSched}</s>` : eSched;

    tr.innerHTML =
      `<td>${jobStatusDot(j)}</td><td>${jobNameCell(j, eName, configOwned)}</td>` +
      `<td class="mono">${sched}</td><td class="mono wrap">${escapeHtml(j.command)}</td>` +
      `<td>${lastRun}</td><td class="dur-cell">${durationCell(j, dur)}</td>` +
      `<td>${sparkCell(j)}</td><td>${actionsCell(j, eName, configOwned)}</td>`;
    frag.appendChild(tr);
  });
  tbody.appendChild(frag);
}

/* ── Job row cells ──
   One function per cell, so renderJobs stays a loop that assembles a row
   rather than a loop that also decides what every cell contains. Each
   returns ready-to-insert HTML with its dynamic parts already escaped. */

/* Status dot. Running beats disabled beats the last run's outcome. */
function jobStatusDot(j) {
  if (j.running) return dotSpan('running', 'Running now');
  if (j._disabled) return dotSpan('disabled', 'Paused');
  if (j.lastRun) return statusDot(j.lastRun.failed, j.lastRun.skipped);
  return dotSpan('none', 'Never run');
}

/* The Last Run cell and the raw duration the Duration cell builds on. A
   disabled job shows neither: its last run says nothing about what it
   will do next. */
function lastRunCells(j) {
  if (j._disabled || !j.lastRun) return { lastRun: '', dur: '' };
  const parts = formatTimeParts(j.lastRun.date);
  const lastRun = parts
    ? `<span class="lr-date">${escapeHtml(parts.date)}</span><span class="lr-time">${escapeHtml(parts.time)}</span>`
    : '';
  return { lastRun, dur: formatDuration(j.lastRun.duration) };
}

/* The job name. A real button, not just a clickable row, so keyboard
   users can Tab to it and open the history with Enter. Its tooltip names
   the job's origin — and for config-owned jobs (which have no delete
   button) where deletion actually happens. */
function jobNameCell(j, eName, configOwned) {
  const originTitle = originTooltip(j.origin, configOwned);
  const tooltipAttr = originTitle ? ` data-custom-tooltip="${escapeHtml(originTitle)}"` : '';
  if (!j._disabled) {
    return `<button type="button" class="job-name" data-action="history" data-job="${eName}"${tooltipAttr}>${eName}</button>`;
  }
  // Paused: strikethrough plus a text badge, so the state is not carried
  // by styling alone.
  return `<button type="button" class="job-name" data-action="history" data-job="${eName}"${tooltipAttr}>` +
    `<s class="disabled-text">${eName}</s></button><span class="state-badge">Paused</span>`;
}

/* Result sparkline: one bar per recent run, oldest first. The bars are
   one image to assistive technology, named with the counts the colours
   and heights show. */
function sparkCell(j) {
  const runs = j.recentRuns || [];
  if (runs.length === 0) return '';
  const counts = { ok: 0, failed: 0, skipped: 0 };
  const spark = runs.map(r => {
    const state = runState(r);
    counts[state]++;
    return `<i class="${SPARK_CLASS[state]}" data-custom-tooltip="${escapeHtml(formatTime(r.date))} · ${state}"></i>`;
  }).join('');
  return `<span class="spark" role="img" aria-label="${sparkLabel(runs.length, counts)}">${spark}</span>`;
}
function sparkLabel(total, counts) {
  const parts = [`${counts.ok} succeeded`, `${counts.failed} failed`];
  if (counts.skipped) parts.push(`${counts.skipped} skipped`);
  return `Last ${total} ${total === 1 ? 'run' : 'runs'}: ${parts.join(', ')}`;
}

/* Last / avg / max over the recent completed runs (skipped excluded) — a
   slowing job shows up at a glance. Falls back to the bare last duration
   when there is not enough history to average. */
function durationCell(j, dur) {
  const durs = (j.recentRuns || []).filter(r => !r.skipped).map(r => r.duration);
  if (!dur || durs.length <= 1) return dur;
  const avg = formatDuration(durs.reduce((a, b) => a + b, 0) / durs.length);
  const max = formatDuration(Math.max(...durs));
  return `<span class="dur-line"><small>last</small>${dur}</span>` +
    `<span class="dur-line"><small>avg</small>${avg}</span>` +
    `<span class="dur-line"><small>max</small>${max}</span>`;
}

/* Row actions. Config-owned (ini/label) jobs keep edit and delete visible
   but inert via aria-disabled — a truly `disabled` control swallows hover
   events, so its tooltip would never show, and the API refuses both
   anyway (403; the update gate mirrors delete). Tooltips are kept short:
   the bubble near the table's right edge must not clip. */
function actionsCell(j, eName, configOwned) {
  const ownedTitle = j.origin === 'ini' ? 'Managed by the INI config' : 'Managed by Docker labels';
  const btn = (action, label, icon, inert) =>
    `<button data-action="${action}" data-job="${eName}" aria-label="${label} ${eName}"` +
    ` data-custom-tooltip="${escapeHtml(inert ? ownedTitle : label)}"` +
    (inert ? ' aria-disabled="true"' : '') + `>${icon}</button>`;
  const buttons = j._disabled
    ? [btn('enable', 'Resume', ICONS.enable, false),
       btn('edit', 'Edit', ICONS.edit, configOwned)]
    : [btn('run', 'Run', ICONS.run, false),
       btn('edit', 'Edit', ICONS.edit, configOwned),
       btn('disable', 'Pause', ICONS.pause, false),
       btn('delete', 'Delete', ICONS.trash, configOwned)];
  return `<div class="actions">${buttons.join('')}</div>`;
}

/* Failing filter, toggled by the Failing stat card — a real button in
   the markup, so keyboard activation and focus come for free. */
let failingOnly = false;
document.getElementById('statFailing').addEventListener('click', (e) => {
  const card = e.currentTarget;
  failingOnly = !failingOnly;
  card.classList.toggle('pressed', failingOnly);
  card.setAttribute('aria-pressed', String(failingOnly));
  renderJobs();
});

/* ── History ── */
/* Like the jobs table: loadHistory fetches and caches, renderHistory is
   a pure render — the sort re-renders without touching the API. */
let historyCache = null;
// One sequence domain for every history-bearing response — direct
// loadHistory fetches AND the 5s poll's ?history= rider (see refresh):
// each request takes a seq at fetch start, and a response applies only
// while nothing at least as new has been ADOPTED. Request-start
// ordering makes a stale response harmless in both directions — a slow
// poll response cannot repaint over a fresher direct load that already
// landed (an in-flight yield would only cover the overlap while the
// direct fetch is still pending), and a slow direct response cannot
// repaint over a fresher rider. Comparing against the newest adopted
// (not newest started) response avoids starving the modal when every
// response is slower than the poll interval — same rationale as
// refreshSeq/adoptedSeq below.
let historyReqSeq = 0;
let historyAdoptedSeq = 0;
// Server-issued identity of the runs currently held, echoed back on the
// next poll as ?historyFp=. On a match the server omits the history from
// the response instead of re-serializing (and re-compressing) the full
// stdout/stderr of every run of the open job on every 5s tick — which
// the guard below would discard anyway. Bound to the job it came from,
// so it can never elide the history of a different job.
let historyFp = null;
let historyFpJob = null;
function forgetHistoryFingerprint() {
  historyFp = null;
  historyFpJob = null;
}
/* The fingerprint is server-issued and goes back out in a request URL, so
   it is accepted only in the shape the server produces: base-36 digits,
   which a 64-bit hash never spends more than 13 of (the bound below
   leaves slack rather than tracking that arithmetic). Anything else — a
   proxy rewriting the body, a version skew — is dropped rather than
   echoed, which costs one full history payload and nothing else. */
function adoptHistoryFingerprint(job, value) {
  if (typeof value === 'string' && /^[0-9a-z]{1,16}$/.test(value)) {
    historyFp = value;
    historyFpJob = job;
    return;
  }
  // Absent means the job has no history or vanished; a stale fingerprint
  // must never elide a payload the modal still needs.
  forgetHistoryFingerprint();
}
/* The poll URL. The open job's history rides along, and the fingerprint
   of the runs already held rides with it so the server can omit them. */
// Relative, as every request URL here: a reverse proxy can serve the page
// below a path, and a URL with a slash at the start would leave that path.
function dashboardURL(historyFor) {
  if (!historyFor) return 'api/dashboard';
  let url = `api/dashboard?history=${encodeURIComponent(historyFor)}`;
  // Only for the job the fingerprint was issued for — see historyFp.
  if (historyFp !== null && historyFpJob === historyFor) {
    url += `&historyFp=${encodeURIComponent(historyFp)}`;
  }
  return url;
}
const historySort = createTableSort('history', {
  date: e => epochMs(e.date),
  duration: e => e.duration,
  error: e => e.error || ''
}, () => renderHistory());

async function loadHistory(name) {
  selectedJob = name;
  // The direct endpoint issues no fingerprint, so the one held (if any)
  // describes runs this load is about to replace.
  forgetHistoryFingerprint();
  const seq = ++historyReqSeq;
  document.getElementById('historyJob').textContent = name;
  const modal = document.getElementById('historyModal');
  // Guard: loadHistory also runs from the 5s refresh while the modal is
  // already open, and showModal() on an open dialog throws.
  if (!modal.open) modal.showModal();
  // Highlight selected row
  document.querySelectorAll('#jobs tbody tr').forEach(r => {
    r.classList.toggle('selected', r.dataset.jobName === name);
  });

  // Opening a different job: drop the stale rows and show a loader
  // (Pico renders a spinner for aria-busy) until the fetch lands.
  const tbody = document.querySelector('#history tbody');
  if (tbody.dataset.job !== name) {
    historyCache = null;
    historyGuard.reset(); // the loader wipe destroys rows the guard has recorded as painted
    tbody.innerHTML = '<tr><td colspan="5" class="empty" aria-busy="true">Loading…</td></tr>';
  }

  let runs;
  try {
    const resp = await fetch(`api/jobs/${encodeURIComponent(name)}/history`);
    if (!resp.ok) throw new Error(`HTTP ${resp.status}`);
    runs = await resp.json();
  } catch {
    // An outdated request's failure must not paint an error state on
    // top of history a newer response (direct or rider) has already
    // painted — mirror the success path's staleness check below.
    if (seq <= historyAdoptedSeq) return;
    // Replace the loader with an error state, but only while this job is
    // still the selected one and nothing has been rendered for it yet —
    // a failed background refresh must not wipe rows already on screen.
    if (selectedJob === name && tbody.dataset.job !== name) {
      tbody.innerHTML = '<tr><td colspan="5" class="empty">Failed to load history.</td></tr>';
    }
    return;
  }
  // The user may have switched jobs while the fetch was in flight; a
  // late response must not fill another job's modal.
  if (selectedJob !== name) return;
  // A poll rider (or a newer direct load) already adopted history at
  // least as fresh — older rows must not repaint over it.
  if (seq <= historyAdoptedSeq) return;
  historyAdoptedSeq = seq;
  // Apply through the shared guard: when the 5s poll already painted
  // identical data, the redundant rebuild is skipped (it would destroy
  // any text selection in an open output block); the guard also primes
  // itself so the next identical poll tick skips too.
  historyGuard.apply(runs);
}

function renderHistory() {
  if (historyCache === null || selectedJob === null) return;
  const name = selectedJob;
  const tbody = document.querySelector('#history tbody');
  // Preserve which outputs the user has expanded so the periodic refresh
  // does not collapse them (keyed by run timestamp, unique per execution).
  // Scoped to the job the table currently shows: on a job switch these rows
  // still belong to the previously selected job, and its keys must not
  // decide what is expanded in another job's history.
  const openOutputs = new Set(
    tbody.dataset.job === name
      ? Array.from(tbody.querySelectorAll('tr.output-row.open')).map(r => r.dataset.key)
      : []
  );
  // Preserve where the user had scrolled inside each expanded output. The
  // rebuild below replaces every <pre>, and a fresh element starts at
  // scrollTop 0 — so a job that keeps producing runs yanked the reader
  // back to the top of the log on every 5s tick, which made a long log
  // impossible to read (#808). Same keying as openOutputs, plus which
  // stream the block shows, because stdout and stderr each get their own
  // scroller.
  const openScroll = tbody.dataset.job === name ? captureOutputScroll(tbody) : new Map();
  // Keyboard focus on a run's output toggle survives the rebuild: the
  // toggle is found again by its run key, not by its position or subrow
  // id, which shift when a new run arrives.
  // A run that has dropped out of the kept history hands focus to the
  // toggle now at its position.
  const toggles = () => Array.from(tbody.querySelectorAll('button[data-action="toggle-output"]'));
  const focusedEl = tbody.contains(document.activeElement)
    ? document.activeElement.closest('button[data-action="toggle-output"]')
    : null;
  const focusedToggle = focusedEl?.dataset.key;
  const focusedIndex = focusedEl ? toggles().indexOf(focusedEl) : -1;
  tbody.dataset.job = name;
  tbody.innerHTML = '';
  if (historyCache.length === 0) {
    tbody.innerHTML = '<tr><td colspan="5" class="empty">No history yet.</td></tr>';
    return;
  }
  const frag = document.createDocumentFragment();
  historySort.apply(historyCache).forEach((e, i) => {
    const row = document.createElement('tr');
    const dot = statusDot(e.failed, e.skipped);
    const err = escapeHtml(e.error || '');
    const stdout = escapeHtml(stripControlChars(e.stdout));
    const stderr = escapeHtml(stripControlChars(e.stderr));
    const hasOut = stdout || stderr;
    const key = escapeHtml(String(e.date));
    const isOpen = openOutputs.has(String(e.date));
    const when = escapeHtml(formatTime(e.date));
    const subrowId = `history-output-${i}`;
    const output = hasOut ? outputToggle(key, isOpen, subrowId, when) : '';
    if (isOpen) row.classList.add('selected');
    row.innerHTML = `<td>${dot}</td><td>${when}</td><td>${formatDuration(e.duration)}</td>` +
      `<td class="wrap">${err}</td><td>${output}</td>`;
    frag.appendChild(row);
    // Output lives in a full-width subrow so expanding it never changes the
    // column widths above. The subrow is rendered for EVERY run (empty when
    // the run has no output) so the table is strictly run/subrow pairs —
    // the pure-CSS pair striping in styles.css depends on that regularity.
    // Toggled via the `open` class — the DOM is the single source of the
    // expanded state.
    const stdoutBlock = stdout ? `<pre>${stdout}</pre>` : '';
    const stderrBlock = stderr ? `<pre class="stderr">${stderr}</pre>` : '';
    const sub = document.createElement('tr');
    sub.className = 'output-row' + (isOpen ? ' open' : '');
    sub.id = subrowId;
    sub.dataset.key = String(e.date);
    // Empty first cell keeps the output aligned with the Date column.
    sub.innerHTML = `<td></td><td colspan="4">${stdoutBlock}${stderrBlock}</td>`;
    frag.appendChild(sub);
  });
  tbody.appendChild(frag);
  restoreOutputScroll(tbody, openScroll);
  if (focusedToggle !== undefined) {
    const all = toggles();
    const again = all.find(b => b.dataset.key === focusedToggle) ?? all[Math.min(focusedIndex, all.length - 1)];
    again?.focus({ preventScroll: true });
  }
}

/* Which stream an output block shows. Used as part of the scroll key so
   the saved position follows the stream rather than its position in the
   subrow: a run that has only stderr renders one block at index 0, and
   keying by index would hand that offset to stdout if the same key ever
   rendered both. */
function outputStream(pre) {
  return pre.classList.contains('stderr') ? 'stderr' : 'stdout';
}
function outputScrollKey(row, pre) {
  return `${row.dataset.key}\u0000${outputStream(pre)}`;
}

/* Where each expanded output block is scrolled to.
   The offset is enough — no separate "was at the bottom" state. The table
   only ever shows COMPLETED runs (SetLastRun runs in jobWrapper.stop,
   after ctx.Stop), so an expanded run's output is immutable: its
   scrollHeight after a rebuild is the height it had before, and the saved
   offset still means the same place. An earlier version carried a
   'bottom' sentinel for runs that keep growing; no such run is ever in
   this table, so it could not differ from the offset it replaced. */
function captureOutputScroll(tbody) {
  const scroll = new Map();
  tbody.querySelectorAll('tr.output-row.open').forEach(row => {
    row.querySelectorAll('pre').forEach(pre => {
      if (pre.scrollTop > 0) scroll.set(outputScrollKey(row, pre), pre.scrollTop);
    });
  });
  return scroll;
}

function restoreOutputScroll(tbody, scroll) {
  if (scroll.size === 0) return;
  tbody.querySelectorAll('tr.output-row.open').forEach(row => {
    row.querySelectorAll('pre').forEach(pre => {
      const at = scroll.get(outputScrollKey(row, pre));
      if (at !== undefined) pre.scrollTop = at;
    });
  });
}

/* Toggle an output subrow open/closed; the run's own row is highlighted
   while its output is open. */
document.querySelector('#history tbody').addEventListener('click', (e) => {
  const btn = e.target.closest('button[data-action="toggle-output"]');
  if (!btn) return;
  const row = btn.closest('tr');
  const sub = row.nextElementSibling;
  if (!sub?.classList.contains('output-row')) return;
  const open = sub.classList.toggle('open');
  row.classList.toggle('selected', open);
  btn.querySelector('.toggle-label').textContent = open ? 'hide' : 'view';
  btn.setAttribute('aria-expanded', String(open));
});

function closeHistory() {
  const modal = document.getElementById('historyModal');
  if (modal.open) modal.close();
}

/* All close paths (button, Esc, backdrop click) end in the dialog's close
   event, so the state cleanup lives there once. */
const historyModal = document.getElementById('historyModal');
historyModal.addEventListener('close', () => {
  const closedJob = selectedJob;
  selectedJob = null;
  // Release the run payloads: a chatty job's history holds megabytes of
  // stdout/stderr, and reopening always refetches — keeping the cache
  // (and the guard identity derived from it) would pin that heap for
  // the lifetime of the tab.
  historyCache = null;
  historyGuard.reset();
  forgetHistoryFingerprint();
  // The rows just wiped (and any loader/error state a reopen paints)
  // live OUTSIDE the guards, but the identical-payload short-circuit in
  // refresh() only knows the raw payload text: left in place, a
  // byte-identical tick after a close-and-reopen would return before
  // the history rider and a failed refetch's error state could never be
  // repaired while the dashboard payload stays byte-identical. Forget
  // the payload so the first tick after a reopen reaches the renderers
  // (the per-section guards still absorb the redundant rebuilds).
  lastDashboardPayload = null;
  // Also drop the rendered rows and the table's job identity. Leaving
  // them meant reopening the same job skipped the loader wipe and, when
  // the refetch failed, suppressed the error state — a modal showing
  // stale rows with sorting and timezone repaints silently dead (both
  // no-op while historyCache is null). Wiping here also releases the
  // row DOM, completing the memory reclaim above.
  const historyTbody = document.querySelector('#history tbody');
  historyTbody.innerHTML = '';
  delete historyTbody.dataset.job;
  document.querySelectorAll('#jobs tbody tr').forEach(r => r.classList.remove('selected'));
  // The browser returns focus to the element that opened the dialog, but
  // the poll has usually rebuilt the rows by now, so that button is gone
  // and focus would land on <body>. Hand it to the job's current name
  // button instead (also when the dialog was opened by a mouse click on
  // the row), or to the Jobs tab when the job's row is not shown: it left
  // the table, or the search or the Failing filter hides it.
  if (closedJob !== null && !focusJobName(closedJob, false)) document.getElementById('btn-jobs').focus();
});
historyModal.addEventListener('click', (e) => {
  // A click on the dialog element itself is the backdrop; clicks inside
  // the article land on descendants.
  if (e.target === historyModal) historyModal.close();
});

/* ── Removed ── */
function renderRemoved(jobs) {
  const tbody = document.querySelector('#removedJobs tbody');
  const badge = document.getElementById('badgeRemoved');
  const empty = document.getElementById('removedEmpty');
  const wrap = document.getElementById('removedTableWrap');
  tbody.innerHTML = '';

  // The empty state replaces the table: a header row above "No removed
  // jobs." read as a table with nothing in it.
  wrap.hidden = jobs.length === 0;
  empty.hidden = jobs.length !== 0;
  if (jobs.length === 0) {
    badge.style.display = 'none';
    return;
  }
  badge.textContent = jobs.length;
  badge.style.display = '';

  const frag = document.createDocumentFragment();
  jobs.forEach(j => {
    const tr = document.createElement('tr');
    let dot, lastRun, dur;
    // running on a removed job is the canceled run that is still stopping.
    const stopping = j.running ? dotSpan('running', 'Stopping') : null;
    if (j.lastRun) {
      dot = stopping || statusDot(j.lastRun.failed, j.lastRun.skipped);
      lastRun = escapeHtml(formatTime(j.lastRun.date));
      dur = formatDuration(j.lastRun.duration);
    } else {
      dot = stopping || dotSpan('none', 'Never run');
      lastRun = ''; dur = '';
    }
    tr.innerHTML = `<td>${dot}</td><td>${escapeHtml(j.name)}</td><td class="mono">${escapeHtml(j.schedule)}</td><td class="mono wrap">${escapeHtml(j.command)}</td><td>${lastRun}</td><td>${dur}</td>`;
    frag.appendChild(tr);
  });
  tbody.appendChild(frag);
}

/* ── Config ── */
/* Go durations arrive as nanoseconds; the server lists their paths
   (configDurations) and they are shown the way Go prints them. */
function formatGoDuration(ns) {
  if (ns === 0) return '0s';
  const sign = ns < 0 ? '-' : '';
  let n = Math.abs(ns);
  if (n < 1e3) return `${sign}${n}ns`;
  // Go prints all significant digits of the unit: 1.234567ms, 1.5µs.
  // Trimmed as text: a number below 1e-6 would print as 5e-7.
  // Trailing zeros are cut by a loop: a regex like /\.?0+$/ backtracks.
  const digits = (x, places) => {
    const s = x.toFixed(places);
    let end = s.length;
    while (s[end - 1] === '0') end--;
    if (s[end - 1] === '.') end--;
    return s.slice(0, end);
  };
  if (n < 1e6) return `${sign}${digits(n / 1e3, 3)}µs`;
  if (n < 1e9) return `${sign}${digits(n / 1e6, 6)}ms`;
  const h = Math.floor(n / 3.6e12); n -= h * 3.6e12;
  const m = Math.floor(n / 6e10); n -= m * 6e10;
  const s = `${digits(n / 1e9, 9)}s`;
  if (h) return `${sign}${h}h${m}m${s}`;
  if (m) return `${sign}${m}m${s}`;
  return sign + s;
}
function renderConfigTable({config: cfg, durations}) {
  const durationPaths = new Set(durations);
  const tbody = document.querySelector('#configTable tbody');
  tbody.innerHTML = '';
  // The server can legally send "config": null (stripJobs of a nil
  // config) — Object.entries(null) would throw and abort the refresh.
  if (cfg === null || typeof cfg !== 'object') return;
  const frag = document.createDocumentFragment();
  function addRow(k, v) {
    const tr = document.createElement('tr');
    if (durationPaths.has(k) && typeof v === 'number') v = formatGoDuration(v);
    // An empty value or list reads as "not set", not as a blank cell.
    const cell = v === null || v === '' || (Array.isArray(v) && v.every(x => x === ''))
      ? '<span aria-hidden="true">—</span><span class="visually-hidden">not set</span>'
      : escapeHtml(v);
    tr.innerHTML = `<td class="mono">${escapeHtml(k)}</td><td>${cell}</td>`;
    frag.appendChild(tr);
  }
  // Job collections are shown in their own tabs, not as config rows.
  // stripJobs in web/server.go already nulls these fields server-side;
  // this is the client-side backstop, matched structurally (a MAP under
  // a *Jobs key: ExecJobs, RunJobs, ServiceJobs, LocalJobs, ComposeJobs,
  // ...) rather than by a hand-written name list — a list is inert in
  // the one case a backstop exists for: a NEW collection from a newer
  // server is, by definition, not on it. Arrays are excluded from the
  // match: every job collection is a map (cli/config.go), so an array
  // under a *Jobs key is ordinary config (e.g. a list of job names) and
  // must stay visible rather than vanish from the tab with no error.
  function traverse(o, prefix) {
    for (const [k, v] of Object.entries(o)) {
      if (k.endsWith('Jobs') && v !== null && typeof v === 'object' && !Array.isArray(v)) continue;
      // null is an unset option (a nil list, an unset *bool): it gets a
      // "not set" row like an empty value. Two kinds of null are no
      // option: a job collection stripJobs has nulled, and the webhook
      // manager, a runtime object (empty when set, null when not).
      if (v === null && (k.endsWith('Jobs') || prefix + k === 'WebhookConfigs.Manager')) continue;
      if (typeof v === 'object' && v !== null && !Array.isArray(v) && Object.keys(v).length === 0) continue;
      if (v !== null && typeof v === 'object' && !Array.isArray(v)) { traverse(v, prefix + k + '.'); }
      else { addRow(prefix + k, v); }
    }
  }
  traverse(cfg, '');
  tbody.appendChild(frag);
}


/* ── Toast ── */
/* Reusable bottom-right notice: toast.success(msg), toast.error(msg),
   toast.info(msg), or toast.show(msg, {kind, duration}). One element,
   the latest message wins. Success and info fade after a few seconds;
   an error stays until it is dismissed or replaced, so nobody has to
   read it against a timer. The message is also written to one of the
   two live regions in layout.html (polite status, assertive alert):
   those exist from page load, which is what makes screen readers
   announce a change in them (WCAG 4.1.3). */
const toast = (() => {
  const liveStatus = document.getElementById('liveStatus');
  const liveAlert = document.getElementById('liveAlert');
  let el = null;
  let text = null;
  let closeBtn = null;
  let timer = null;
  let announceTimer = null;
  // Where focus was before the user moved to Dismiss; it goes back there
  // when the button leaves view, not to <body>.
  let returnTo = null;
  // Moves the toast to the other edge while it would cover the control
  // that has focus.
  function stepAside(target) {
    if (!target || target === document.body || el.contains(target)) return;
    const a = target.getBoundingClientRect(), b = el.getBoundingClientRect();
    // While it fades in, the box still sits lower by its transform; compare
    // the place where it settles.
    const lift = new DOMMatrix(getComputedStyle(el).transform).m42;
    if (a.left < b.right && b.left < a.right && a.top < b.bottom - lift && b.top - lift < a.bottom) el.classList.toggle('top');
  }
  function returnFocus() {
    // Scroll back to the origin only for a keyboard user; a mouse user may
    // have scrolled away from it on purpose.
    const opts = { preventScroll: !closeBtn.matches(':focus-visible') };
    if (returnTo?.isConnected) { focusQuietly(returnTo, opts); return; }
    // A row button the poll rebuilt meanwhile: its successor, if the job is
    // still there; otherwise the selected tab.
    if (returnTo?.dataset?.job) {
      const tbody = document.querySelector('#jobs tbody');
      const same = jobButtons(tbody, returnTo.dataset.job);
      // Pause turns into Resume and back: fall back to the job's name.
      const next = same.find(b => b.dataset.action === returnTo.dataset.action) || same.find(b => b.dataset.action === 'history');
      if (next) { focusQuietly(next, opts); return; }
    }
    document.querySelector('.tabs [aria-selected="true"]').focus(opts);
  }
  function hide() {
    clearTimeout(timer);
    el?.classList.remove('visible');
  }
  function build() {
    el = document.createElement('div');
    el.id = 'notice';
    text = document.createElement('span');
    closeBtn = document.createElement('button');
    closeBtn.type = 'button';
    closeBtn.className = 'notice-close';
    closeBtn.textContent = 'Dismiss';
    // Focus coming back from another window has no relatedTarget: keep
    // the origin recorded when the user first moved here.
    closeBtn.addEventListener('focus', (e) => { if (e.relatedTarget) returnTo = e.relatedTarget; });
    closeBtn.addEventListener('click', () => {
      // A click that did not focus the button (Safari, Firefox on macOS)
      // leaves focus where the user is working.
      const hadFocus = document.activeElement === closeBtn;
      hide();
      if (hadFocus) returnFocus();
    });
    el.append(text, closeBtn);
    // The toast steps aside from a control it would hide: it sits fixed
    // over the last rows (SC 2.4.11).
    document.addEventListener('focusin', (e) => {
      if (el.classList.contains('visible')) stepAside(e.target);
    });
    // Inside <main> for the landmark structure; fixed positioning places it.
    document.querySelector('main').appendChild(el);
  }
  function announce(region, message) {
    // Emptied first and refilled on the next task, so the same message
    // twice in a row is announced twice.
    // A refill still pending from the previous toast is cancelled, or it
    // would write the older message after this one was cleared.
    clearTimeout(announceTimer);
    liveStatus.textContent = '';
    liveAlert.textContent = '';
    announceTimer = setTimeout(() => { region.textContent = message; }, 50);
  }
  function show(message, {kind = 'info', duration} = {}) {
    if (!el) build();
    text.textContent = message;
    // A new toast starts without the origin of an earlier one.
    if (!el.classList.contains('visible')) returnTo = null;
    el.className = `visible ${kind}`;
    const sticky = kind === 'error' && duration === undefined;
    if (!sticky && document.activeElement === closeBtn) returnFocus();
    closeBtn.hidden = !sticky;
    // Measured with Dismiss in place: it widens the box.
    stepAside(document.activeElement);
    announce(kind === 'error' ? liveAlert : liveStatus, message);
    clearTimeout(timer);
    if (!sticky) timer = setTimeout(hide, duration ?? 3500);
  }
  return {
    show,
    info: (m) => show(m, {kind: 'info'}),
    success: (m) => show(m, {kind: 'success'}),
    error: (m) => show(m, {kind: 'error'}),
    // Takes the toast away if it still shows this message, and only then.
    dismiss: (m) => { if (el?.classList.contains('visible') && text.textContent === m) hide(); }
  };
})();

/* ── Authentication ── */
/* With web-auth-enabled, every /api/ route except login, auth/status and
   csrf-token answers 401 without a session. The login dialog is the way
   in: it fetches a one-time CSRF token, posts the credentials with it,
   and the server sets the HttpOnly auth_token cookie that every later
   same-origin fetch carries. With auth disabled none of this shows. */
const loginDialog = document.getElementById('loginDialog');
const loginForm = document.getElementById('loginForm');
const loginError = document.getElementById('loginError');
const loginSubmit = document.getElementById('loginSubmit');
const logoutBtn = document.getElementById('logoutBtn');

/* A call without a message (the auth check at load, and a 401 from a
   request sent before the dialog opened) only makes sure the dialog is
   open. With the dialog already open it keeps the error the user is
   reading; it used to blank "Invalid username or password.". */
function showLogin(message) {
  if (message !== undefined || !loginDialog.open) setLoginError(message || '');
  // Idempotent: every poll and action that hits a 401 lands here.
  if (!loginDialog.open) {
    loginDialog.showModal();
    loginForm.username.focus();
  }
}
/* The error is emptied first and refilled on the next task, as the toast's
   announce() does: a repeated failure writes the same text, and an
   unchanged alert is not announced again. Hidden and empty go together,
   so #loginPass (aria-describedby) has no stale description. */
let loginErrorTimer = 0;
function setLoginError(message) {
  clearTimeout(loginErrorTimer);
  // A shown error keeps its height while it is empty, however many lines
  // it has, so the button below does not jump on a repeated failure.
  loginError.style.minHeight = loginError.hidden ? '' : `${loginError.getBoundingClientRect().height}px`;
  loginError.textContent = '';
  loginError.hidden = !message;
  if (message) {
    loginErrorTimer = setTimeout(() => {
      loginError.textContent = message;
      loginError.style.minHeight = '';
    }, 50);
  }
}
// Esc must not dismiss the dialog: behind it every API request fails.
loginDialog.addEventListener('cancel', (e) => e.preventDefault());

function setSignedIn(username) {
  logoutBtn.hidden = !username;
  logoutBtn.dataset.customTooltip = username ? `Signed in as ${username}` : '';
}

// A plain promise chain, not an async function: app.js is a classic
// script, so its top-level call cannot await, and the chain handles its
// own rejection.
function checkAuth() {
  fetch('api/auth/status')
    .then((resp) => (resp.ok ? resp.json() : null))
    .then((s) => {
      if (!s?.authEnabled) return;
      if (s.authenticated) setSignedIn(s.username);
      else showLogin();
    })
    .catch(() => {
      // Network drop: the next poll runs into the same state and reports it.
    });
}

const loginFailures = {
  401: 'Invalid username or password.',
  429: 'Too many sign-in attempts. Wait a minute, then try again.'
};

// A failed attempt in the open dialog: the password is what to fix next,
// and the submit button that had focus was disabled meanwhile. Only this
// form's own failures move focus; a late 401 from another request must
// not pull it out of the field the user is typing in.
function loginFailed(message) {
  showLogin(message);
  loginForm.password.focus();
  loginForm.password.select();
}
loginForm.addEventListener('submit', async (e) => {
  e.preventDefault();
  loginSubmit.disabled = true;
  loginSubmit.setAttribute('aria-busy', 'true');
  try {
    // The CSRF token is single-use, so every attempt fetches a new one.
    const tokenResp = await fetch('api/csrf-token');
    if (!tokenResp.ok) {
      loginFailed(`Sign-in failed (${tokenResp.status}).`);
      return;
    }
    const {csrf_token: csrfToken} = await tokenResp.json();
    const username = loginForm.username.value;
    const resp = await fetch('api/login', {
      method: 'POST',
      headers: {'Content-Type': 'application/json', 'X-CSRF-Token': csrfToken},
      body: JSON.stringify({username, password: loginForm.password.value})
    });
    if (!resp.ok) {
      loginFailed(loginFailures[resp.status] || `Sign-in failed (${resp.status}).`);
      return;
    }
    loginForm.password.value = '';
    loginDialog.close();
    setSignedIn(username);
    // Fire and forget, like the poll timer's calls: refresh() handles
    // network and HTTP failures itself.
    void refresh();
  } catch {
    loginFailed('Network error. Sign-in failed.');
  } finally {
    loginSubmit.disabled = false;
    loginSubmit.removeAttribute('aria-busy');
  }
});

logoutBtn.addEventListener('click', async () => {
  try {
    await fetch('api/logout', {method: 'POST'});
  } catch {
    // Reload regardless: the page then asks the server whether a session remains.
  }
  // A reload drops the rendered job data, so nothing of the previous
  // session stays on screen behind the login dialog.
  location.reload();
});

/* ── Actions ── */
/* onError(message, field) is offered every failure but a 401 (which
   opens the sign-in): a refusal, with the request field it names
   (X-Error-Field) or null, and a network error, with null. When it
   returns true it has shown the message itself, and apiPost shows no
   toast. */
async function apiPost(url, body, {onError, timeoutMs} = {}) {
  let resp;
  try {
    resp = await fetch(url, {
      method: 'POST',
      body: JSON.stringify(body),
      headers: {'Content-Type': 'application/json', 'X-Origin': 'web'},
      signal: timeoutMs ? AbortSignal.timeout(timeoutMs) : undefined
    });
  } catch (err) {
    // No answer in time: the request may still have reached the server
    // and taken effect, so the message must not say it failed.
    if (err?.name === 'TimeoutError') {
      const message = `No answer from the server within ${timeoutMs / 1000} seconds. ` +
        'The request may still have taken effect; the next refresh shows whether it did.';
      if (!onError?.(message, null, {timedOut: true})) toast.error(message);
      return false;
    }
    // fetch itself rejected (network drop, daemon restarting): without
    // this the rejection escapes every caller unhandled and the user
    // gets no feedback at all.
    const message = 'Network error — request failed.';
    if (!onError?.(message, null)) toast.error(message);
    return false;
  }
  if (resp.status === 401) {
    // A late 401 must not replace the error of an attempt the user is
    // reading; a dialog without one gets the reason.
    showLogin(loginDialog.open && !loginError.hidden ? undefined : 'Your session has expired. Sign in again.');
    return false;
  }
  // The body read can also reject (connection dropped mid-response) —
  // fall back to the status line rather than escaping the caller.
  if (!resp.ok) {
    const message = (await resp.text().catch(() => '')).trim() || `Request failed (${resp.status})`;
    const field = resp.headers.get('X-Error-Field');
    if (!onError?.(message, field)) toast.error(message);
  }
  return resp.ok;
}
/* One factory for the four row actions: endpoint + success wording is
   all that differs, so the post → toast → refresh sequence lives once.
   The confirmation gate lives inside the action (not a wrapper), so
   there is no unconfirmed delete entry point to call by mistake. */
function jobAction(endpoint, past, confirmMsg, onDone) {
  return async (name) => {
    if (confirmMsg && !(await confirmDialog(confirmMsg(name)))) return;
    if (await apiPost(endpoint, {name})) {
      onDone?.(name);
      toast.success(`Job "${name}" ${past}.`);
    }
    void refresh();
  };
}
const runJob = jobAction('api/jobs/run', 'started');
const disableJob = jobAction('api/jobs/disable', 'paused');
const enableJob = jobAction('api/jobs/enable', 'resumed');
const deleteJob = jobAction('api/jobs/delete', 'deleted',
  n => `Job "${n}" will be deleted. This cannot be undone.`,
  n => {
    rememberChange(n, null);
    // The server creates a job that an update names and that does not
    // exist: a form left open on this one would bring it back.
    if (editing === n) resetForm();
  });

/* The delete confirmation, in the page's own styles. Resolves true for
   Delete, false for Cancel, Escape or a click on the backdrop. Cancel
   has focus when it opens, so Enter alone never deletes; when it closes,
   the browser returns focus to the button that opened it (or the jobs
   table's focus restore finds the next row). */
const confirmDialogEl = document.getElementById('confirmDialog');
function confirmDialog(message) {
  document.getElementById('confirmText').textContent = message;
  confirmDialogEl.returnValue = '';
  // The poll keeps running while the dialog is open and may rebuild the
  // row of the button that opened it: remember that button by job.
  const tbody = document.querySelector('#jobs tbody');
  const origin = captureJobsFocus(tbody);
  confirmDialogEl.showModal();
  document.getElementById('confirmCancel').focus();
  return new Promise((resolve) => {
    confirmDialogEl.addEventListener('close', () => {
      if (origin && !tbody.contains(document.activeElement)) restoreJobsFocus(tbody, origin);
      resolve(confirmDialogEl.returnValue === 'ok');
    }, {once: true});
  });
}
document.getElementById('confirmOk').addEventListener('click', () => confirmDialogEl.close('ok'));
document.getElementById('confirmCancel').addEventListener('click', () => confirmDialogEl.close('cancel'));
// A click on the backdrop cancels, but not the second click of a double
// click on Delete, nor a text selection dragged out of the dialog.
let pressedOnBackdrop = false;
confirmDialogEl.addEventListener('pointerdown', (e) => { pressedOnBackdrop = e.target === confirmDialogEl; });
confirmDialogEl.addEventListener('click', (e) => {
  if (e.target === confirmDialogEl && pressedOnBackdrop && e.detail < 2) confirmDialogEl.close('cancel');
});

/* ── Form: type descriptions ── */
const typeDescriptions = {
  local: 'Runs a command directly on the Ofelia host machine.',
  run: 'Creates a new Docker container from an image, runs the command, then removes the container.',
  exec: 'Runs the command inside an already running Docker container.',
  compose: 'Runs the command via Docker Compose against a service defined in a compose file.'
};

/* ── Form: type-specific field visibility ── */
function updateTypeFields() {
  const type = document.getElementById('jobType').value;
  document.querySelectorAll('.type-fields').forEach(el => el.classList.remove('visible'));
  const panel = document.getElementById('fields-' + type);
  if (panel) panel.classList.add('visible');
  // run and exec jobs run in a container, as a user.
  if (type === 'run' || type === 'exec') document.getElementById('fields-user').classList.add('visible');
  document.getElementById('typeDesc').textContent = typeDescriptions[type] || '';
}
document.getElementById('jobType').addEventListener('change', updateTypeFields);
updateTypeFields();

/* ── Form: update title/button for create vs edit ── */
function updateFormChrome() {
  const title = document.getElementById('formTitle');
  const badge = document.getElementById('editBadge');
  const btn = document.getElementById('formSubmitBtn');
  if (editing) {
    title.textContent = 'Edit Job';
    badge.textContent = editing;
    badge.style.display = '';
    btn.textContent = 'Update Job';
  } else {
    title.textContent = 'Create Job';
    badge.style.display = 'none';
    btn.textContent = 'Create Job';
  }
}

/* ── Form: field errors ──
   A 400 that names a field (X-Error-Field) is shown under that field:
   aria-invalid marks it, aria-describedby points at the message before
   the hint, and focus moves there so the message is read out at once. */
const FIELD_INPUTS = { name: 'jobName', schedule: 'jobSchedule' };
function showFieldError(field, message) {
  const id = FIELD_INPUTS[field];
  if (!id) return false;
  const input = document.getElementById(id);
  // The name is read-only while editing, so it cannot be the field to fix.
  if (input.readOnly) return false;
  const err = document.getElementById(id + 'Error');
  err.textContent = message;
  err.hidden = false;
  input.setAttribute('aria-invalid', 'true');
  input.setAttribute('aria-describedby', `${id}Error ${id}Hint`);
  input.focus();
  return true;
}
function clearFieldError(id) {
  const input = document.getElementById(id);
  const err = document.getElementById(id + 'Error');
  err.hidden = true;
  err.textContent = '';
  input.removeAttribute('aria-invalid');
  input.setAttribute('aria-describedby', id + 'Hint');
}
// Counts changes to the form: each submit, edit, reset and user input
// starts a new state of it, and an answer for an older one must not mark
// fields that now show something else.
let formState = 0;
function clearFieldErrors() {
  formState++;
  Object.values(FIELD_INPUTS).forEach(clearFieldError);
}
// Any change to the form makes an answer still in flight one for an older
// state of it.
document.getElementById('jobForm').addEventListener('input', () => { formState++; });
// Editing a marked field takes the mark away; the server checks again on submit.
Object.values(FIELD_INPUTS).forEach((id) => {
  document.getElementById(id).addEventListener('input', () => clearFieldError(id));
});

/* A job just created or updated: its row is marked and scrolled into
   view so the result of the submit is visible, and the mark is dropped
   by the first render after JUST_SAVED_MS. */
const JUST_SAVED_MS = 6000;
let justSaved = null;

/* ── Form: submit ── */
/* One save at a time: a double click or Enter during a save used to send
   a second request, refused because the first had created the job. The
   button shows the save as busy (aria-busy, Pico's spinner) and stays
   focusable (aria-disabled, not disabled, which would drop its focus).
   The wait is bounded, so a request that hangs cannot block every later
   save without a word. */
const SAVE_TIMEOUT_MS = 30000;
let saving = false;
// The form state the running save started from: a submit from a form
// changed since (another job opened, more typed) is not a double click
// and is told why nothing happens.
let savingState = 0;
function setSaving(on) {
  saving = on;
  const btn = document.getElementById('formSubmitBtn');
  if (on) {
    btn.setAttribute('aria-busy', 'true');
    btn.setAttribute('aria-disabled', 'true');
  } else {
    btn.removeAttribute('aria-busy');
    btn.removeAttribute('aria-disabled');
  }
}
document.getElementById('jobForm').addEventListener('submit', async e => {
  e.preventDefault();
  if (saving) {
    if (formState !== savingState) toast.info('A save is still in progress. Submit again when it has finished.');
    return;
  }
  setSaving(true);
  try {
    await saveJob();
  } finally {
    setSaving(false);
  }
});
async function saveJob() {
  // While editing, the name field is read-only and the job keeps its
  // identity — the API has no rename, and posting a changed name to
  // /create would silently fork a duplicate job.
  const name = editing || document.getElementById('jobName').value;
  const type = document.getElementById('jobType').value;
  const schedule = document.getElementById('jobSchedule').value;
  const command = document.getElementById('jobCommand').value;
  const image = document.getElementById('jobImage').value;
  const container = document.getElementById('jobContainer').value;
  const file = document.getElementById('jobFile').value;
  const service = document.getElementById('jobService').value;
  const execEl = document.getElementById('jobExec');
  const exec = execEl ? execEl.checked : false;
  const user = document.getElementById('jobUser').value;
  const url = editing ? 'api/jobs/update' : 'api/jobs/create';
  // Read before the request: the user may open another job meanwhile.
  const done = editing ? 'updated' : 'created';
  // A paused job stays paused across an update: the scheduler updates
  // disabled entries in place. Restoring the pause from here would take a
  // second, non-atomic request and would re-pause a job another tab had
  // deliberately resumed mid-edit.
  clearFieldErrors();
  const state = formState;
  savingState = state; // after clearFieldErrors(), which counts as a change
  const form = document.getElementById('jobForm');
  // The form has been left, changed, cleared or filled with another job
  // since the submit (a left panel is hidden, so it has no offsetParent).
  const stale = () => state !== formState || form.offsetParent === null;
  const ok = await apiPost(url, {name,type,schedule,command,image,container,file,service,exec,user},
    {timeoutMs: SAVE_TIMEOUT_MS, onError: (message, field, {timedOut} = {}) => {
      // A create may have gone through: a second one would be refused.
      if (timedOut) message += ' Check the Jobs list before you save again.';
      // Not shown at a field: shown as a toast here, since apiPost's own
      // toast would lose the sentence added above.
      if (!stale()) {
        if (!showFieldError(field, message)) toast.error(message);
        return true;
      }
      // A refusal for a form the user has moved on from comes as a toast
      // that names the job it is about. A name of any length can reach
      // here (the server refuses one over 256 bytes); cut by code points,
      // so no surrogate pair is split.
      const chars = [...name];
      const shown = chars.length > 60 ? chars.slice(0, 59).join('') + '…' : name;
      toast.error(timedOut ? `Job "${shown}": ${message}` : `Job "${shown}" was not ${done}: ${message}`);
      return true;
    }});
  if (!ok) return; // keep the form as-is so the user can correct and retry
  // Until a dashboard request sent after this point is adopted, the job
  // list still holds the values from before the save, or those of a deleted
  // job with this name; Edit takes them from here instead.
  rememberChange(name, {type, schedule, command, image, container, file, service, exec, user});
  toast.success(`Job "${name}" ${done}.`);
  // The user changed the form or opened another job meanwhile: the form
  // and the tab are theirs now, so only the job list is refreshed. A form
  // that still creates the job just created now edits it, or its next
  // submit would be refused as a duplicate.
  if (state !== formState) {
    if (!editing && document.getElementById('jobName').value === name) editAsSaved(name);
    settleReopenedForm(name, done, state);
    void refresh();
    return;
  }
  const saved = justSaved = {name, until: Date.now() + JUST_SAVED_MS};
  // Also unmarked when no refresh re-renders the table in that time; a
  // later save keeps its own mark.
  setTimeout(() => {
    if (justSaved !== saved) return;
    document.querySelectorAll('#jobs tbody tr.just-saved').forEach(r => r.classList.remove('just-saved'));
  }, JUST_SAVED_MS);
  editing = null;
  resetForm();
  // The user left the form for another tab: the form is cleared for the
  // next job, and the user stays where they went.
  if (form.offsetParent === null) {
    void refresh();
    return;
  }
  switchTab('jobs');
  // The submit button is hidden with its tab: focus goes to the Jobs tab
  // now and to the job's row once the refresh has rendered it.
  document.getElementById('btn-jobs').focus();
  pendingJobFocus = name;
  // Not awaited: the save is over once the server has confirmed it, and the
  // next save must not wait for the refresh.
  void refresh().finally(() => {
    // That refresh did not render the jobs (identical payload, network
    // error, sign-in needed): focus the row if it is there and focus is
    // still where the save left it, and let the request expire, so a
    // later poll cannot pull focus out of whatever the user does next.
    // Only this save's own request: a later save may have replaced it.
    if (pendingJobFocus === name) {
      const at = document.activeElement;
      if (at === document.body || at?.id === 'btn-jobs') focusJobName(name, true);
      pendingJobFocus = null;
    }
  });
}

/* role="switch" overrides the input's implicit checkbox role, and with it
   the state the browser would have exposed on its own — so aria-checked
   has to be maintained by hand or assistive technology reads the switch
   as permanently off. Every write to .checked goes through here, and the
   listener below covers the user's own toggles. */
function setExecSwitch(checked) {
  const el = document.getElementById('jobExec');
  if (!el) return;
  el.checked = checked;
  el.setAttribute('aria-checked', String(checked));
}
document.getElementById('jobExec')?.addEventListener('change', (e) => {
  e.target.setAttribute('aria-checked', String(e.target.checked));
});

// The job Edit last filled the form with, and the form state right after:
// a save of that job still in flight finds out from it whether the form
// was filled from the job list during the save, and whether it has been
// changed since.
let reopened = null;
// The notice that the form holds values from before an update: wrong once
// the form is filled again or cleared, so Edit and Clear take it away.
let staleNotice = null;
function dropStaleNotice() {
  if (staleNotice) { toast.dismiss(staleNotice); staleNotice = null; }
}
// Per job, the values of its last successful save, or null after it was
// deleted, and the last dashboard request sent before that succeeded (see
// saveJob).
const jobChanges = new Map();
function rememberChange(name, fields) {
  jobChanges.set(name, {fields, seq: refreshSeq});
}
/* The user opened this job again while its update was in flight: Edit
   filled the form from the job list, which still held the values from
   before the update, and a submit of them would undo it (#1015). Called
   for a save whose form has changed since its submit. */
function settleReopenedForm(name, done, state) {
  if (done !== 'updated' || editing !== name || reopened?.name !== name || reopened.state <= state) return;
  if (reopened.state === formState) {
    // Nothing typed since: the form shows what was saved.
    fillForm(jobChanges.get(name).fields);
    return;
  }
  // Typed since: the input stays, and the user is told what the rest of
  // the form holds.
  staleNotice = `Job "${name}" updated. The form still shows its values from before this update: submitting it brings them back. Open the job again to edit the saved values.`;
  toast.error(staleNotice);
}
/* Sets the fields a save sends, as they were sent; the name and the
   editing state stay. Setting them fires no input event, so the form
   state does not change. */
function fillForm({type, schedule, command, image, container, file, service, exec, user}) {
  document.getElementById('jobType').value = type;
  document.getElementById('jobSchedule').value = schedule;
  document.getElementById('jobCommand').value = command;
  document.getElementById('jobImage').value = image;
  document.getElementById('jobContainer').value = container;
  document.getElementById('jobFile').value = file;
  document.getElementById('jobService').value = service;
  document.getElementById('jobUser').value = user;
  setExecSwitch(exec);
  updateTypeFields();
}

function editJob(name) {
  const j = jobByName(name);
  if (!j) return;
  // Saved or deleted, and the job list is not yet from after that.
  let change = jobChanges.get(name);
  if (change && adoptedSeq > change.seq) {
    jobChanges.delete(name);
    change = undefined;
  }
  if (change && !change.fields) {
    toast.info(`Job "${name}" was deleted. The job list is not up to date yet.`);
    return;
  }
  dropStaleNotice();
  clearFieldErrors();
  const nameEl = document.getElementById('jobName');
  nameEl.value = j.name;
  // The API cannot rename a job; an editable name would silently create
  // a duplicate on submit.
  nameEl.readOnly = true;
  nameEl.dataset.customTooltip = 'Job name cannot be changed';
  const typeSel = document.getElementById('jobType');
  typeSel.value = Array.from(typeSel.options).map(o=>o.value).includes(j.type) ? j.type : 'local';
  document.getElementById('jobSchedule').value = j.schedule;
  document.getElementById('jobCommand').value = j.command;
  document.getElementById('jobImage').value = j.config.Image || '';
  document.getElementById('jobContainer').value = j.config.Container || '';
  document.getElementById('jobFile').value = j.config.File || '';
  document.getElementById('jobService').value = j.config.Service || '';
  // j.user is the user the job's definition names ("" inherits [global]
  // default-user), so an edit keeps exactly what was stored. Without it,
  // config.User is the user the job runs as, where an empty one means the
  // container's own user, which the request spells "default".
  const runsInContainer = j.type === 'run' || j.type === 'exec';
  let user = j.config.User || '';
  if (typeof j.user === 'string') {
    user = j.user;
  } else if (runsInContainer && j.config.User === '') {
    user = 'default';
  }
  document.getElementById('jobUser').value = user;
  setExecSwitch(j.config.Exec || false);
  if (change) fillForm(change.fields);
  editing = name;
  reopened = {name, state: formState};
  updateFormChrome();
  updateTypeFields();
  switchTab('form');
  // The name is read-only while editing; the schedule is the first field
  // an edit changes.
  document.getElementById('jobSchedule').focus();
}

/* The form keeps what the user typed but switches to editing the job it
   just created: a read-only name and Update. */
function editAsSaved(name) {
  editing = name;
  const nameEl = document.getElementById('jobName');
  nameEl.readOnly = true;
  nameEl.dataset.customTooltip = 'Job name cannot be changed';
  updateFormChrome();
}
function resetForm() {
  dropStaleNotice();
  document.getElementById('jobForm').reset();
  // form.reset() restores .checked but not the ARIA mirror below.
  setExecSwitch(false);
  const nameEl = document.getElementById('jobName');
  nameEl.readOnly = false;
  delete nameEl.dataset.customTooltip;
  editing = null;
  // A later Edit records a fresh reopen; this form no longer is one.
  reopened = null;
  clearFieldErrors();
  updateFormChrome();
  updateTypeFields();
}

/* ── Event delegation for jobs table ── */
document.querySelector('#jobs tbody').addEventListener('click', (e) => {
  const btn = e.target.closest('button[data-action]');
  if (btn) {
    if (btn.getAttribute('aria-disabled') === 'true') return;
    const action = btn.dataset.action;
    const name = btn.dataset.job;
    if (action === 'run') void runJob(name);
    else if (action === 'edit') editJob(name);
    else if (action === 'disable') void disableJob(name);
    else if (action === 'delete') void deleteJob(name);
    else if (action === 'enable') void enableJob(name);
    else if (action === 'history') void loadHistory(name);
    return;
  }
  const tr = e.target.closest('tr[data-job-name]');
  if (tr) void loadHistory(tr.dataset.jobName);
});
document.getElementById('closeHistoryBtn').addEventListener('click', closeHistory);
document.getElementById('formClearBtn').addEventListener('click', resetForm);

/* ── Refresh ── */
/* One aggregate request per tick; the open job's history rides along
   via the ?history= parameter instead of its own request. */
let lastDashboardPayload = null;
/* One serialize-compare-render-record guard per section, written once:
   render only when the identity key of the data differs from what this
   guard last rendered (key defaults to JSON.stringify; pass a custom
   key when the rendered output depends on more than the data itself,
   or when full serialization is too expensive). Recording happens only
   AFTER the render returns, so a render that throws is retried on the
   next application instead of being marked as painted. reset() forces
   the next apply to render (used when the rendered rows were destroyed
   outside the guard — loader wipe on job switch, modal close). */
function jsonGuard(render, key = JSON.stringify) {
  let last = null;
  return {
    apply(data) {
      const k = key(data);
      if (k === last) return;
      render(data);
      last = k;
    },
    reset() { last = null; }
  };
}
// Every section renders through a guard, so a poll tick only rebuilds
// the sections whose data actually changed — with the history modal
// open the payload changes every tick the open job runs, and an
// unguarded section would be torn down and rebuilt each time for a
// pixel-identical result. tzPref is folded into the identity key of
// every timestamp-bearing section so a timezone change invalidates by
// construction (repaintTimestamps re-applies through these same
// guards, recording the new-tz key as it repaints).
const jobsGuard = jsonGuard(
  (d) => setJobs(d.jobs, d.disabled),
  (d) => JSON.stringify([tzPref, d.jobs, d.disabled])
);
const removedGuard = jsonGuard(renderRemoved,
  (jobs) => JSON.stringify([tzPref, jobs]));
const configGuard = jsonGuard(renderConfigTable);
// History is the heaviest render (escapes every run's full stdout and
// stderr): guard it so an unrelated job finishing a run does not tear
// down the open modal — which would also destroy any text selection
// inside an open output block. The identity key folds in the job name
// and timezone (both change what the same runs LOOK like, so their
// transitions invalidate by construction instead of by remembering to
// reset), and fingerprints each run instead of serializing it whole: a
// completed run's output is immutable, so date/duration/status/error
// plus output lengths detect every real change without re-stringifying
// megabytes of stdout on every changed poll tick.
const historyGuard = jsonGuard(
  (runs) => { historyCache = runs; renderHistory(); },
  (runs) => JSON.stringify([tzPref, selectedJob, runs.map(r => [
    r.date, r.duration, r.failed, r.skipped, r.error,
    r.stdout ? r.stdout.length : 0, r.stderr ? r.stderr.length : 0
  ])])
);
// Timestamp-bearing sections of the last adopted payload, kept so
// display-only changes (timezone) can repaint without another network
// round trip. history is deliberately NOT retained (see refresh).
let dashboardCache = null;
// Response ordering: a response is discarded once a response at least
// as new has been ADOPTED, so a slow older response can never repaint
// state on top of a newer one (e.g. the pre-action state after a job
// action). The comparison is against the newest adopted response, not
// the newest started request: the 5s interval fires unconditionally,
// so on a link where every response takes longer than 5s the newest
// started request would supersede ALL responses and the dashboard
// would starve forever — blank on first load, frozen afterwards.
let refreshSeq = 0;
let adoptedSeq = 0;

/* Connection banner: the poll keeps the last good state on a failed
   refresh, so without a notice a stopped daemon looked like a quiet one
   (next-run times in the past, running dots that never stop). Two
   failures in a row show the banner; the first refresh that succeeds,
   with new data or the same, removes it. The wording holds for every
   cause: no connection, 429 from the rate limiter, 5xx, a broken body. */
const connection = (() => {
  const banner = document.getElementById('connBanner');
  let failures = 0;
  let lastOk = null;
  let lastReason = '';
  return {
    ok() {
      failures = 0;
      lastOk = new Date();
      if (!banner.hidden) banner.hidden = true;
    },
    failed(reason) {
      failures++;
      lastReason = reason;
      if (failures < 2) return;
      const asOf = lastOk ? ` Showing data as of ${formatTimeOnly(lastOk.toISOString())}.` : '';
      // No running count in the text: the banner sits in a live region,
      // and a text that changed every tick would be read out every 5s.
      // Written when the banner appears: the reason can alternate between
      // ticks (a refused connection, then a 502 from a proxy).
      if (!banner.hidden) return;
      banner.textContent = `The dashboard is not updating: refreshes are failing (${lastReason}).${asOf} Retrying every 5 seconds.`;
      banner.hidden = false;
    },
  };
})();

// A request without an answer keeps one of the connections to the server,
// and a browser opens only six. With a request every 5 seconds, four wait at
// the same time, which leaves connections for a save.
const REFRESH_TIMEOUT_MS = 20000;
// Not AbortSignal.timeout, which would also cut an answer that has begun: on
// a slow connection, a long job list takes its time.
function fetchDashboard(url) {
  const giveUp = new AbortController();
  const timer = setTimeout(() => giveUp.abort(new DOMException('', 'TimeoutError')), REFRESH_TIMEOUT_MS);
  return fetch(url, {signal: giveUp.signal}).finally(() => clearTimeout(timer));
}
function dashboardFailure(err) {
  return err?.name === 'TimeoutError'
    ? `no answer within ${REFRESH_TIMEOUT_MS / 1000} seconds`
    : 'no connection to the daemon';
}
async function refresh() {
  // No session: every poll would answer 401 until the user signs in, and
  // each one would count against the per-IP rate limit. A successful
  // sign-in calls refresh() itself.
  if (loginDialog.open) return;
  // Bind the history parameter to this request: a slow response must
  // only ever fill the modal of the job it was asked about.
  const historyFor = selectedJob;
  const seq = ++refreshSeq;
  // The rider participates in the history sequence domain (see
  // historyReqSeq): its response must not repaint over a fresher
  // direct load adopted while this poll was in flight.
  const historySeq = historyFor ? ++historyReqSeq : 0;
  const url = dashboardURL(historyFor);
  let text;
  try {
    const resp = await fetchDashboard(url);
    // Ordering check sits before ANY state change: a slow, already-outpaced
    // response (e.g. a 401 from before the user signed in) must not reopen
    // the login dialog.
    if (seq <= adoptedSeq) return;
    if (resp.status === 401) {
      // Not transient: without a valid session every poll fails the
      // same way and the dashboard would silently freeze on stale data.
      showLogin();
      return;
    }
    if (!resp.ok) { // transient failure: keep showing the last state
      connection.failed(`HTTP ${resp.status}`);
      return;
    }
    text = await resp.text();
  } catch (err) {
    // Network drop (daemon restart, offline) or no answer in time: keep the
    // last state. A newer request that already succeeded makes this one no
    // failure to report.
    if (seq <= adoptedSeq) return;
    connection.failed(dashboardFailure(err));
    return;
  }
  if (seq <= adoptedSeq) return; // outpaced while the body streamed
  // Identical payload: nothing changed server-side, skip the DOM rebuild.
  // Still adopted: an older in-flight response must not later repaint a
  // transient state on top of this confirmation.
  if (text === lastDashboardPayload) { adoptedSeq = seq; connection.ok(); return; }
  let d;
  try {
    d = JSON.parse(text);
  } catch (err) {
    connection.failed('unreadable response');
    return; // 200 with a non-JSON body (misbehaving proxy): keep the last state
  }
  // A 200 with JSON of the wrong shape (same misbehaving-proxy class as
  // above, or server/client version skew) must not reach the renderers
  // half-applied: nothing is cached or painted from it, so a good
  // payload next tick renders normally.
  if (!Array.isArray(d.jobs) || !Array.isArray(d.disabled) || !Array.isArray(d.removed)) {
    connection.failed('unexpected response');
    return;
  }
  adoptedSeq = seq;
  connection.ok();
  jobsGuard.apply(d);
  // Cached only after the jobs render returned: cached before, a
  // payload whose render throws would poison every later timezone
  // repaint (which re-renders from this cache) on top of the failing
  // poll. Only the sections the repaint reads are kept — retaining
  // d.history here would pin a chatty job's multi-megabyte runs array
  // long after the modal-close cleanup released historyCache.
  dashboardCache = { jobs: d.jobs, disabled: d.disabled, removed: d.removed };
  removedGuard.apply(d.removed);
  configGuard.apply({config: d.config, durations: d.configDurations || []});
  // history is null when not requested (or the job vanished) and an
  // array — possibly empty, meaning "render the empty state" — when the
  // job exists. Adopt through the history sequence domain so a stale
  // rider can never repaint over a fresher direct load, and vice versa
  // (see historyReqSeq).
  if (historyFor && historyFor === selectedJob &&
      historySeq > historyAdoptedSeq && Array.isArray(d.history)) {
    historyAdoptedSeq = historySeq;
    historyGuard.apply(d.history);
  }
  if (historyFor === selectedJob) adoptHistoryFingerprint(historyFor, d.historyFingerprint);
  // Recorded last, after every section render returned: recorded any
  // earlier, a section render that throws would mark the payload as
  // painted and the identical-payload short-circuit above would pin
  // that section stale for every future identical tick.
  lastDashboardPayload = text;
}
checkAuth();
void refresh();
/* A hidden tab stops polling entirely; coming back refreshes at once
   and resumes the interval, so returning users never see stale data. */
let pollTimer = setInterval(refresh, 5000);
document.addEventListener('visibilitychange', () => {
  if (document.hidden) {
    clearInterval(pollTimer);
    pollTimer = null;
  } else if (!pollTimer) {
    void refresh();
    pollTimer = setInterval(refresh, 5000);
  }
});

// Build version in the footer; fetched once, /health is auth-exempt.
fetch('health').then(r => r.json()).then(d => {
  if (d?.version) document.getElementById('footer-version').textContent = d.version;
}).catch((err) => {console.error('Failed to fetch health:', err);});
