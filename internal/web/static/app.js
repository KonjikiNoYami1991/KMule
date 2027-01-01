"use strict";
// KMule web interface. Plain JavaScript, no build step. Everything that
// comes from the network (file names, server messages) is inserted as text,
// never as HTML.

// desk is set only inside the desktop client, by its own script: the page
// is the same one, with what a program in a window adds to it.
const desk = window.kmuleDesk || null;

function h(tag, attrs, ...kids) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (k === "class") el.className = v;
    else if (k.startsWith("on")) el.addEventListener(k.slice(2), v);
    else if (v === true) el.setAttribute(k, "");
    else if (v !== false && v != null) el.setAttribute(k, v);
  }
  for (const kid of kids.flat(Infinity)) if (kid != null && kid !== false) el.append(kid.nodeType ? kid : String(kid));
  return el;
}

async function api(method, path, body) {
  const res = await fetch("/api/" + path, {
    method, headers: Object.assign({ "Content-Type": "application/json", "X-KMule": "1" }, desk ? desk.headers() : null),
    body: body === undefined ? undefined : JSON.stringify(body),
  }).catch((e) => { e.lost = true; throw e; });
  const data = await res.json().catch(() => ({}));
  if (res.status === 401 && state.view === "app") { state.view = "login"; render(); }
  if (!res.ok) throw Object.assign(new Error(told(data.error || res.statusText)), { lost: !!data.lost, code: data.code });
  return data;
}
// copyText also works where the page is not a secure context, such as HTTP
// from another computer, where browsers hide the clipboard from scripts.
async function copyText(text) {
  if (navigator.clipboard && window.isSecureContext) { try { return await navigator.clipboard.writeText(text); } catch (_) { /* the old way, below */ } }
  const box = h("textarea", { class: "offscreen", readonly: true }); box.value = text;
  document.body.append(box); box.select();
  const done = document.execCommand("copy"); box.remove();
  if (!done) throw new Error("copy failed");
}
// ask shows a question in the page. It gives true or false, or the text
// typed (null when cancelled) if a value is passed.
function ask(text, opts) {
  opts = opts || {};
  return new Promise((resolve) => {
    const input = opts.value === undefined ? null : h("input", { type: "text", "aria-label": text, spellcheck: "false" });
    if (input) input.value = opts.value || "";
    const dlg = h("dialog", { class: "ask" }, h("form", { method: "dialog", onsubmit: (ev) => { ev.preventDefault(); end(input ? input.value : true); } },
      opts.body || h("div", { class: "asktext" }, text), input,
      h("div", { class: "askrow" }, h("button", { type: "button", class: "btn", onclick: () => end(input ? null : false) }, opts.no || t("cancel")),
        h("button", { class: "btn " + (opts.danger ? "danger" : "primary") }, opts.ok || t("ok")))));
    const end = (v) => { dlg.close(); dlg.remove(); resolve(v); };
    dlg.addEventListener("cancel", (ev) => { ev.preventDefault(); end(input ? null : false); });
    document.body.append(dlg); dlg.showModal();
    (input || dlg.querySelector(opts.danger ? ".askrow .btn" : ".askrow .btn:last-child")).focus();
    if (input) input.select();
  });
}

function toast(msg, bad) {
  const el = h("div", { class: "toast" + (bad ? " bad" : "") }, bad ? told(msg) : msg);
  document.getElementById("toasts").append(el);
  setTimeout(() => el.remove(), bad ? 7000 : 3500);
}
const guard = (fn) => async (...a) => { try { await fn(...a); } catch (e) { toast(e.message, true); } };

function bytes(n) {
  if (n < 0) return "?";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let i = 0;
  while (n >= 1024 && i < units.length - 1) { n /= 1024; i++; }
  return (i === 0 ? n : n.toFixed(n < 10 ? 2 : 1)) + " " + units[i];
}
const rate = (n) => bytes(n) + "/s";
function dur(s) {
  if (s < 60) return s + " s";
  if (s < 3600) return Math.floor(s / 60) + " min";
  if (s < 86400) return Math.floor(s / 3600) + " h " + Math.floor(s % 3600 / 60) + " min";
  return Math.floor(s / 86400) + " d " + Math.floor(s % 86400 / 3600) + " h";
}
// partBar draws a file as its parts: done, in progress, and how many sources
// have each missing one. The thin line on top is the overall progress.
const PART_COLORS = { d: "var(--pb-done)", p: "var(--warn)", 0: "var(--bad)", 1: "var(--pb-1)", 2: "var(--pb-2)", 3: "var(--pb-3)" };
function partBar(map, pct) {
  const el = h("div", { class: "pbar", role: "img", "aria-label": pct.toFixed(1) + "%" }), line = h("i");
  line.style.width = pct.toFixed(1) + "%";
  const stops = [];
  for (let i = 0; i < map.length;) {
    let j = i; while (j < map.length && map[j] === map[i]) j++;
    stops.push(PART_COLORS[map[i]] + " " + (100 * i / map.length).toFixed(2) + "% " + (100 * j / map.length).toFixed(2) + "%");
    i = j;
  }
  if (stops.length) el.style.background = "linear-gradient(to right," + stops.join(",") + ")";
  el.append(line);
  return el;
}

const state = { view: "loading", tab: location.hash.slice(1) || "overview", ov: null, data: {}, draft: {} };
const TABS = ["overview", "downloads", "search", "sharing", "vpn", "settings", "log"].concat(desk ? ["desk"] : []);

async function boot() {
  await initLang();
  if (desk && !await desk.start()) return; // it shows its own page: nothing chosen yet, or no answer
  const s = await api("GET", "state");
  state.about = s;
  state.view = s.setup_needed ? "setup" : s.logged_in ? "app" : "login";
  render();
  if (state.view === "app") refresh();
}

// ---------- sign in ----------
function authView(setup) {
  const code = h("input", { type: "text", autocomplete: "one-time-code", id: "code" });
  const pass = h("input", { type: "password", autocomplete: setup ? "new-password" : "current-password", id: "pass" });
  const submit = guard(async (ev) => {
    ev.preventDefault();
    const more = desk ? desk.remember() : null;
    if (setup) await api("POST", "setup", Object.assign({ code: code.value, password: pass.value }, more));
    else await api("POST", "login", Object.assign({ password: pass.value }, more));
    state.about = null; state.view = "app"; render(); refresh();
  });
  setTimeout(() => { if (document.activeElement === document.body) (setup ? code : pass).focus(); });
  return h("div", { class: "center" }, h("form", { class: "auth", onsubmit: submit },
    h("div", { class: "brand" }, h("img", { src: "icon.svg", alt: "" }), "KMule"),
    desk ? desk.authHead() : null,
    setup ? h("p", {}, t("setup_text")) : null,
    setup ? [h("label", { for: "code" }, t("setup_code")), code] : null,
    h("label", { for: "pass" }, setup ? t("password_new") : t("password")), pass,
    desk ? desk.authRemember() : null,
    h("button", { class: "btn primary" }, setup ? t("start") : t("login"))));
}

// ---------- shell ----------
function render() {
  const app = document.getElementById("app");
  if (state.view === "loading") return app.replaceChildren();
  if (state.view === "desk") return app.replaceChildren(desk.page());
  if (state.view !== "app") return app.replaceChildren(authView(state.view === "setup"));
  const ov = state.ov;
  const counts = { downloads: ov && ov.downloads, sharing: ov && ov.shared_files };
  const side = h("aside", { class: "side" },
    h("div", { class: "brand" }, h("img", { src: "icon.svg", alt: "" }), "KMule"),
    desk ? desk.badge() : null,
    TABS.map((id) => h("button", { class: "nav" + (state.tab === id ? " on" : ""), onclick: () => go(id) },
      t(id === "downloads" ? "transfers" : id), counts[id] ? h("span", { class: "count" }, counts[id]) : null)),
    h("div", { class: "foot" },
      langPicker(),
      desk ? desk.foot() : h("button", { class: "linkbtn", onclick: guard(async () => { await api("POST", "logout"); state.view = "login"; render(); }) }, t("logout")),
      ov ? "KMule " + ov.version : ""));
  const srv = ov ? ov.server : null;
  const seg = (label, kind, value) => h("span", { class: "seg" }, h("b", {}, label), kind ? h("i", { class: "dot " + kind }) : null, value);
  const kad = ov ? ov.kad : null;
  const top = h("div", { class: "top" }, h("h1", {}, t(state.tab === "downloads" ? "transfers" : state.tab)), !ov ? null : state.lost ? h("div", { class: "statusbar" }, seg("KMule", "bad", t("offline"))) : h("div", { class: "statusbar" },
    srv.connected ? seg("eD2K", srv.high_id ? "ok" : "warn", (srv.name || srv.address) + " · " + (srv.high_id ? t("high_id") : t("low_id")) + (srv.obfuscated ? " · " + t("obf_short") : ""))
      : seg("eD2K", "bad", srv.trying ? t("connecting_to", srv.trying) : t("offline")),
    !kad.running ? seg("Kad", "", t("kad_off")) : !kad.verified ? seg("Kad", "bad", t("kad_connecting"))
      : seg("Kad", kad.firewalled ? "warn" : "ok", (kad.firewalled ? t(kad.udp_open ? "kad_direct" : kad.buddy ? "kad_buddy" : "kad_firewalled") : t("kad_open")) + " · " + t("kad_contacts", kad.verified)),
    !ov.vpn.enabled ? null : seg("VPN", ov.vpn.state === "up" ? "ok" : ov.vpn.state === "connecting" ? "warn" : "bad", ov.vpn.state === "up" ? ov.vpn.name : t("vs_" + ov.vpn.state)),
    seg("↓", "", rate(ov.download_speed)), seg("↑", "", rate(ov.upload_speed)), seg(t("peers"), "", ov.peers)));
  const keep = document.activeElement && document.activeElement.id;
  const pos = keep && document.activeElement.selectionStart;
  app.replaceChildren(h("div", { class: "shell" }, side, h("main", { class: "main" }, top, state.lost ? h("div", { class: "notice bad", role: "status" }, h("div", {}, h("b", {}, t("lost")), h("span", {}, t("lost_text", new Date(state.lost).toLocaleTimeString(lang))))) : null, VIEWS[state.tab]())));
  measure();
  if (keep) { const el = document.getElementById(keep); if (el) { el.focus(); try { el.setSelectionRange(pos, pos); } catch (_) {} } }
}

function langPicker() {
  const el = h("select", { class: "langpick", "aria-label": "Language" }, LANGS.map((l) => h("option", { value: l.code, lang: l.code }, l.name)));
  el.value = lang;
  el.addEventListener("change", async () => { await setLang(el.value); if (desk) desk.language(lang); render(); });
  return el;
}
function go(tab) { state.tab = tab; location.hash = tab; render(); refresh(); }

async function refresh() {
  if (state.view !== "app") return;
  try {
    state.ov = await api("GET", "overview");
    state.lost = null; state.seen = Date.now();
    if (!state.about) state.about = await api("GET", "state");
    const tab = state.tab;
    if (tab === "desk") await desk.load();
    if (tab === "downloads") {
      const r = await api("GET", "downloads?since=" + (state.dlRev || 0));
      if (r.full || !state.dl) state.dl = new Map();
      for (const d of r.items) state.dl.set(d.hash, d);
      for (const gone of r.gone || []) state.dl.delete(gone);
      state.dlRev = r.rev;
      state.data.downloads = [...state.dl.values()];
      state.data.transfers = await api("GET", "transfers");
      const detail = {};
      for (const hash of Object.keys(state.open)) if (state.open[hash] && state.dl.has(hash)) detail[hash] = await api("GET", "downloads/" + hash).catch(() => null);
      state.data.detail = detail;
    }
    if (tab === "vpn") state.data.vpn = await api("GET", "vpn");
    if (tab === "search") state.data.search = await api("GET", "search");
    if (tab === "sharing" || tab === "overview") state.data.shared = await api("GET", "shared");
    if (tab === "log") state.data.log = await api("GET", "log");
    if ((tab === "settings" || tab === "sharing") && !state.data.settings) state.data.settings = await api("GET", "settings");
    if (tab === "settings" && !state.data.srvlists) state.data.srvlists = await api("GET", "serverlists");
  } catch (e) {
    // The page keeps the last data, and says from when they are.
    if (e.lost && !state.lost) state.lost = state.seen || Date.now();
  }
  render();
}
setInterval(() => { if (!document.hidden) refresh(); }, 2500);

// Inputs keep their value across re-renders through state.draft.
function field(id, type, value, attrs) {
  const el = h(type === "textarea" ? "textarea" : "input", Object.assign({ id, type: type === "textarea" ? null : type }, attrs));
  if (type === "checkbox") el.checked = id in state.draft ? state.draft[id] : !!value;
  else el.value = id in state.draft ? state.draft[id] : (value == null ? "" : value);
  el.addEventListener("input", () => { state.draft[id] = type === "checkbox" ? el.checked : el.value; });
  return el;
}
function choice(id, value, options) {
  const el = h("select", { id }, options.map(([v, label]) => h("option", { value: v }, label)));
  el.value = id in state.draft ? state.draft[id] : value;
  el.addEventListener("change", () => { state.draft[id] = el.value; });
  return el;
}
state.sort = {}; state.sub = "down"; state.open = {}; state.cat = ""; state.searchId = null;
// sorter gives a table clickable headers and its rows in the chosen order.
function sorter(id, key, dir) {
  const s = state.sort[id] || { key, dir };
  const plain = (o, k) => (typeof o[k] === "string" ? o[k].toLowerCase() : o[k]);
  return {
    apply: (rows, get) => rows.slice().sort((a, b) => { const x = (get || plain)(a, s.key), y = (get || plain)(b, s.key); return (x < y ? -1 : x > y ? 1 : 0) * s.dir; }),
    th: (k, label, cls) => h("th", { class: (cls || "") + " sortable" + (s.key === k ? " sorted" : ""), onclick: () => { state.sort[id] = { key: k, dir: s.key === k ? -s.dir : (["name", "type", "file", "address", "rank", "network"].includes(k) ? 1 : -1) }; render(); } },
      label, s.key === k ? (s.dir > 0 ? " ▲" : " ▼") : ""),
  };
}
// vrows keeps a long table light: it builds only the rows near the visible
// part of the page and stands in for the others with two spacers. Row
// heights are measured after each render; rows opened into a detail box
// add their measured height.
state.win = {}; state.extra = {};
function vrows(id, items, estimate, make, keyOf) {
  const w = state.win[id] || (state.win[id] = { base: 0, rowH: estimate, cols: 1 });
  const rowH = w.rowH, pad = 15, y0 = window.scrollY - w.base, y1 = y0 + window.innerHeight;
  const extra = (it) => (keyOf && state.open[keyOf(it)] ? (state.extra[keyOf(it)] || 300) : 0);
  let from = 0, to = items.length, before = 0, after = 0;
  if (items.length > 80) {
    let y = 0, i = 0;
    for (; i < items.length; i++) { const hgt = rowH + extra(items[i]); if (y + hgt > y0 - pad * rowH) break; y += hgt; }
    from = i; before = y;
    for (; i < items.length; i++) { if (y > y1 + pad * rowH) break; y += rowH + extra(items[i]); }
    to = i;
    for (let j = i; j < items.length; j++) after += rowH + extra(items[j]);
  }
  w.from = from; w.to = to; w.total = items.length; w.live = true;
  const spacer = (px) => { const td = h("td", { colspan: 20 }); td.style.cssText = "height:" + px + "px;padding:0;border:0"; return h("tr", { class: "spacer", "aria-hidden": "true" }, td); };
  const body = h("tbody", { "data-win": id }, before ? spacer(before) : null, items.slice(from, to).flatMap((it) => [].concat(make(it))), after ? spacer(after) : null);
  return body;
}
function measure() {
  let again = false;
  for (const body of document.querySelectorAll("tbody[data-win]")) {
    const w = state.win[body.dataset.win], row = body.querySelector("tr.vrow");
    w.base = body.getBoundingClientRect().top + window.scrollY;
    if (row && Math.abs(row.offsetHeight - w.rowH) > 1) { w.rowH = row.offsetHeight; again = true; }
    for (const d of body.querySelectorAll("tr.detail[data-x]")) if (Math.abs((state.extra[d.dataset.x] || 0) - d.offsetHeight) > 2) { state.extra[d.dataset.x] = d.offsetHeight; }
  }
  if (again) render();
}
let scrollQueued = false;
window.addEventListener("scroll", () => {
  if (scrollQueued) return;
  scrollQueued = true;
  requestAnimationFrame(() => {
    scrollQueued = false;
    for (const body of document.querySelectorAll("tbody[data-win]")) {
      const w = state.win[body.dataset.win];
      if (!w || w.total <= 80) continue;
      const first = Math.floor((window.scrollY - w.base) / w.rowH), last = Math.ceil((window.scrollY - w.base + window.innerHeight) / w.rowH);
      if ((first < w.from + 3 && w.from > 0) || (last > w.to - 3 && w.to < w.total)) return render();
    }
  });
}, { passive: true });
const val = (id, fallback) => (id in state.draft ? state.draft[id] : fallback);
function clearDraft(prefix) { for (const k of Object.keys(state.draft)) if (k.startsWith(prefix)) delete state.draft[k]; }

// ---------- download list: view, selection, group actions ----------
// The chosen view (density, state filter, order, columns) is remembered in
// the browser.
state.tv = Object.assign({ dense: true, st: "", active: true, cols: {} }, (() => { try { return JSON.parse(localStorage.getItem("kmule-view")) || {}; } catch (_) { return {}; } })());
if (state.tv.sort) state.sort.downloads = state.tv.sort;
let viewSaved = "";
function saveView() {
  state.tv.sort = state.sort.downloads;
  const text = JSON.stringify(state.tv);
  if (text !== viewSaved) { viewSaved = text; localStorage.setItem("kmule-view", text); }
}
state.sel = new Set(); state.cursor = null; state.anchor = null; state.shown = [];
const GROUPS = { transferring: "active", queued: "waiting", connecting: "waiting", queue_full: "waiting", paused: "paused" };
const GROUP_ORDER = { active: 0, waiting: 1, stalled: 2, paused: 3 };
const groupOf = (d) => GROUPS[d.reason] || "stalled";

// bulk applies one action to the selected downloads, or to the given ones.
async function bulk(action, value, hashes) {
  hashes = hashes || [...state.sel];
  if (!hashes.length) return;
  if (action === "remove") {
    const names = hashes.slice(0, 5).map((x) => (state.dl.get(x) || {}).name).filter(Boolean);
    if (!await ask(t(hashes.length === 1 ? "remove_confirm" : "remove_confirm_n", hashes.length) + "\n\n" + names.join("\n") + (hashes.length > 5 ? "\n…" : ""), { ok: t("remove"), danger: true })) return;
  }
  const r = await api("POST", "downloads/bulk", { hashes, action, value: value || "" });
  (r.errors || []).forEach((e) => toast(e, true));
  if (action === "remove") for (const x of hashes) { state.sel.delete(x); delete state.open[x]; }
  if (hashes.length > 1) toast(t("bulk_done", r.done));
  await refresh();
}
async function copyLinks(hashes) {
  await copyText(hashes.map((x) => (state.dl.get(x) || {}).link).filter(Boolean).join("\n"));
  toast(hashes.length > 1 ? t("copied_n", hashes.length) : t("copied"));
}
// pick is a click on a row: alone it selects that row, with Ctrl it adds or
// removes it, with Shift it selects the range from the last picked row.
function pick(hash, ev) {
  const order = state.shown, i = order.indexOf(hash), a = order.indexOf(state.anchor);
  if (i < 0) return;
  if (ev.shiftKey && a >= 0) {
    if (!(ev.ctrlKey || ev.metaKey || ev.toggle)) state.sel.clear();
    for (let k = Math.min(a, i); k <= Math.max(a, i); k++) state.sel.add(order[k]);
  } else if (ev.ctrlKey || ev.metaKey || ev.toggle) {
    if (state.sel.has(hash)) state.sel.delete(hash); else state.sel.add(hash);
    state.anchor = hash;
  } else { state.sel = new Set([hash]); state.anchor = hash; }
  state.cursor = hash;
  render();
}
function reveal(i) {
  const w = state.win.downloads;
  if (!w) return;
  const y = w.base + i * w.rowH, top = window.scrollY + 40, bottom = window.scrollY + window.innerHeight - 70;
  if (y < top) window.scrollTo(0, y - 40); else if (y + w.rowH > bottom) window.scrollTo(0, y + w.rowH - window.innerHeight + 70);
}
// The preview panel lives outside the page's redraws, so a film keeps
// playing while the lists behind it refresh.
let previewEl = null, previewTimer = 0, previewN = 0;
function closePreview() { clearInterval(previewTimer); previewTimer = 0; if (previewEl) { previewEl.remove(); previewEl = null; } }
// The engine names a few kinds of content in words: those are translated.
const PV_FORMATS = { "text": "text", "Windows program": "win", "Linux program": "linux", "program or script": "script", "compressed": "packed", "disc image": "disc", "Office or installer file": "office", "HTML or XML": "html" };
const pvFormat = (info) => PV_FORMATS[info.format] ? t("pv_f_" + PV_FORMATS[info.format]) : info.format || t("pv_k_" + (info.kind || "unknown"));
async function openPreview(hash) {
  closePreview();
  const info = await api("GET", "preview/" + hash), data = "/api/preview/" + hash + "/data", src = desk ? await desk.media(hash) : data;
  const body = h("div", { class: "pv-body" }), facts = h("div", { class: "pv-facts" }), notes = h("div", {});
  const note = (kind, title, text, cls) => notes.append(h("div", { class: "notice " + kind + (cls ? " " + cls : "") }, h("div", {}, h("b", {}, title), text ? h("span", {}, text) : null)));
  const bar = h("div", { class: "pv-bar", role: "img" });
  const drawn = (i) => {
    bar.setAttribute("aria-label", t("pv_have", bytes(i.available), bytes(i.size)));
    bar.replaceChildren(...i.spans.map(([a, b]) => { const el = h("i"); el.style.left = (100 * a / i.size) + "%"; el.style.width = Math.max(0.3, 100 * (b - a) / i.size) + "%"; return el; }));
    bar.hidden = i.complete;
    facts.replaceChildren(h("span", {}, pvFormat(i)), h("span", {}, i.complete ? bytes(i.size) : t("pv_have", bytes(i.available), bytes(i.size))));
    if (!i.complete) facts.append(h("span", {}, t("pv_from_start", bytes(i.from_start))));
    for (const el of notes.querySelectorAll(".while-partial")) el.hidden = i.complete;
  };
  drawn(info);
  if (info.misleading) note("bad", t("pv_mis_" + info.misleading), t("pv_mis_text"));
  const show = (el) => body.replaceChildren(el);
  // A player that met a missing part stays stopped, and the browser
  // remembers the refusal for that address. So the viewer is told what is
  // missing, and when more of the file is there the player is made again,
  // with a new address, at the place it had reached.
  const stuckNote = h("div", { class: "notice warn", hidden: true }, h("div", {}, h("b", {}, t("pv_stuck")), h("span", {}, t("pv_stuck_text"))));
  const player = { el: null, at: 0, stuck: false, made: 0, timer: 0 };
  const stick = (on) => { player.stuck = on; stuckNote.hidden = !on; };
  const media = (tag, resume) => {
    const el = h(tag, { controls: true, preload: "metadata", src: src + (src.includes("?") ? "&" : "?") + "r=" + (++previewN) + "-" + Date.now() });
    let loaded = false;
    el.addEventListener("loadedmetadata", () => { loaded = true; if (resume) { if (player.at > 0) el.currentTime = player.at; el.play().catch(() => {}); } });
    el.addEventListener("timeupdate", () => { if (!el.seeking && el.currentTime > 0) player.at = el.currentTime; });
    el.addEventListener("waiting", () => { clearTimeout(player.timer); player.timer = setTimeout(() => { if (player.el === el && !info.complete && !el.paused && el.readyState < 3) stick(true); }, 2500); });
    el.addEventListener("playing", () => { clearTimeout(player.timer); stick(false); });
    el.addEventListener("error", () => {
      if (player.el !== el) return;
      if (!info.complete && (loaded || resume)) return stick(true);
      if (!player.told) { player.told = true; note("warn", t("pv_cannot_play"), t("pv_use_player")); }
      if (!info.complete) player.stuck = true; // perhaps only the part a browser needs first is missing
    });
    player.el = el; player.made = Date.now();
    return el;
  };
  if (info.wait === "start") note("warn", t("pv_wait"), t(info.preview_first ? "pv_wait_on" : "pv_wait_off"));
  else if (info.misleading) show(h("div", { class: "empty" }, t("pv_not_shown")));
  else if (info.kind === "video" || info.kind === "audio") {
    if (!info.browser) note("warn", t("pv_format", pvFormat(info)), t("pv_use_player"));
    if (!info.complete && !info.first_and_last) note("warn", t("pv_partial"), t("pv_partial_text"), "while-partial");
    show(media(info.kind));
  } else if (info.kind === "image" && info.mime) {
    if (info.from_start < info.size) note("warn", t("pv_partial"), t("pv_image_partial"), "while-partial");
    show(h("img", { src, alt: info.name }));
  } else if (info.kind === "text") {
    const res = await fetch(data, { headers: Object.assign({ Range: "bytes=0-65535" }, desk ? desk.headers() : null) });
    const pre = h("pre", {}, res.ok ? await res.text() : t("pv_not_there"));
    show(pre); if (info.size > 65536) note("ok", t("pv_text_cut"));
  } else if (info.format === "ZIP") {
    try {
      const list = await api("GET", "preview/" + hash + "/list");
      if (list.some((f) => f.program)) note("warn", t("pv_zip_program"));
      show(h("table", {}, h("tbody", {}, list.map((f) => h("tr", {}, h("td", {}, h("div", { class: "name" }, f.name, f.program ? h("span", { class: "tag" }, t("pv_k_program")) : null)), h("td", { class: "num" }, bytes(f.size)))))));
    } catch (e) { note("warn", t("pv_zip_no"), e.message); }
  } else show(h("div", { class: "empty" }, t("pv_none", pvFormat(info))));

  const linkBox = h("div", { class: "pv-link" });
  const mkLink = guard(async () => {
    const l = desk ? null : await api("POST", "preview/" + hash + "/link"), url = desk ? src : location.origin + l.path;
    const inp = h("input", { type: "text", readonly: true, value: url, "aria-label": t("pv_link") });
    linkBox.replaceChildren(inp, h("div", { class: "hint" }, desk ? t("desk_player_hint") : t("pv_link_hint", new Date(l.expires * 1000).toLocaleTimeString(lang))));
    inp.select(); try { await copyText(url); toast(t("copied")); } catch (_) { /* the field is selected */ }
  });
  const first = info.complete ? null : h("label", { class: "check" }, h("input", { type: "checkbox", checked: info.preview_first, onchange: guard(async (ev) => { await api("POST", "downloads/" + hash + "/previewfirst", { value: ev.target.checked ? "on" : "off" }); toast(t("saved")); }) }), t("pv_first"));
  const closeBtn = h("button", { class: "btn small", onclick: closePreview }, t("close"));
  previewEl = h("div", { class: "pv-back", onclick: (ev) => { if (ev.target === previewEl) closePreview(); } },
    h("div", { class: "pv", role: "dialog", "aria-modal": "true", "aria-label": t("preview") },
      h("header", {}, h("div", { class: "name", title: info.name }, info.name), closeBtn),
      bar, facts, notes, stuckNote, body,
      h("div", { class: "pv-actions" }, first, h("button", { class: "btn small", onclick: guard(() => openPreview(hash)) }, t("pv_again")), h("button", { class: "btn small" + (desk ? "" : " primary"), onclick: mkLink }, t("pv_link")),
        desk && !info.misleading && /^(video|audio)$/.test(info.kind) ? h("button", { class: "btn small primary", onclick: guard(() => desk.play(hash)) }, t("desk_player")) : null), linkBox));
  document.body.append(previewEl); closeBtn.focus();
  if (info.complete) return;
  // While the file is still coming: keep the figures true, and start a
  // stopped player again when there is more to play.
  let before = JSON.stringify(info.spans);
  const mine = previewEl;
  previewTimer = setInterval(async () => {
    if (previewEl !== mine) return;
    let now;
    try { now = await api("GET", "preview/" + hash); } catch (_) { return; }
    if (previewEl !== mine) return;
    const spans = JSON.stringify(now.spans), more = spans !== before;
    before = spans; Object.assign(info, { complete: now.complete, available: now.available, from_start: now.from_start, spans: now.spans });
    drawn(info);
    if (first) first.hidden = now.complete;
    if (now.complete) { clearInterval(previewTimer); previewTimer = 0; }
    if (player.el && player.stuck && (more || now.complete) && Date.now() - player.made > 8000) body.replaceChildren(media(player.el.tagName.toLowerCase(), true));
  }, 3000);
}
window.addEventListener("keydown", (ev) => { if (ev.key === "Escape" && previewEl) closePreview(); });

let menuEl = null;
function closeMenu() { if (!menuEl) return false; menuEl.remove(); menuEl = null; return true; }
function openMenu(x, y, hashes) {
  closeMenu();
  const one = hashes.length === 1 ? state.dl.get(hashes[0]) : null;
  const item = (label, fn, cls) => h("button", { class: "mi " + (cls || ""), role: "menuitem", onclick: () => { closeMenu(); guard(fn)(); } }, label);
  const sep = () => h("div", { class: "msep" });
  menuEl = h("div", { class: "menu", role: "menu" },
    h("div", { class: "mhead" }, one ? one.name : t("sel_n", hashes.length)),
    item(t("resume"), () => bulk("resume", "", hashes)), item(t("pause"), () => bulk("pause", "", hashes)), sep(),
    ["high", "normal", "low"].map((p) => item(t("priority") + ": " + t("prio_" + p), () => bulk("priority", p, hashes))), sep(),
    item(t("category") + "…", async () => { const c = await ask(t("category_ask"), { value: one ? one.category : "" }); if (c !== null) await bulk("category", c.trim(), hashes); }),
    one ? item(t("details"), () => { state.open[one.hash] = !state.open[one.hash]; render(); refresh(); }) : null,
    one ? item(t("preview"), () => openPreview(one.hash)) : null,
    item(t(one ? "copy_link" : "copy_links"), () => copyLinks(hashes)), sep(),
    item(t("remove"), () => bulk("remove", "", hashes), "danger"));
  document.body.append(menuEl);
  const r = menuEl.getBoundingClientRect();
  menuEl.style.left = Math.max(4, Math.min(x, window.innerWidth - r.width - 4)) + "px";
  menuEl.style.top = Math.max(4, Math.min(y, window.innerHeight - r.height - 4)) + "px";
  menuEl.querySelector(".mi").focus();
}
window.addEventListener("click", (ev) => { if (menuEl && !menuEl.contains(ev.target)) closeMenu(); }, true);
window.addEventListener("scroll", closeMenu, { passive: true });
window.addEventListener("resize", closeMenu);
// Keyboard on the download list: arrows move, Shift extends, Space adds or
// removes, Ctrl+A takes all the rows shown, Enter opens the details,
// Delete removes after a confirmation, Esc clears.
window.addEventListener("keydown", (ev) => {
  if (document.querySelector("dialog[open]")) return;
  if (ev.key === "Escape" && closeMenu()) return;
  if (menuEl) {
    const items = [...menuEl.querySelectorAll(".mi")], at = items.indexOf(document.activeElement);
    if (ev.key === "ArrowDown" || ev.key === "ArrowUp") { ev.preventDefault(); items[(at + (ev.key === "ArrowDown" ? 1 : items.length - 1)) % items.length].focus(); }
    return;
  }
  if (state.view !== "app" || state.tab !== "downloads" || state.sub !== "down") return;
  const tag = ev.target.tagName || "";
  if (/^(TEXTAREA|SELECT)$/.test(tag) || (tag === "INPUT" && ev.target.type !== "checkbox")) return;
  if ((tag === "BUTTON" || tag === "INPUT") && (ev.key === " " || ev.key === "Enter")) return;
  const order = state.shown;
  if (!order.length) return;
  const i = order.indexOf(state.cursor), page = Math.max(1, Math.floor(window.innerHeight / ((state.win.downloads || {}).rowH || 30)) - 4);
  const step = { ArrowDown: 1, ArrowUp: -1, PageDown: page, PageUp: -page }[ev.key];
  let to = null;
  if (step) to = Math.min(order.length - 1, Math.max(0, (i < 0 ? (step > 0 ? -1 : order.length) : i) + step));
  else if (ev.key === "Home") to = 0;
  else if (ev.key === "End") to = order.length - 1;
  if (to !== null) {
    ev.preventDefault();
    if (ev.ctrlKey || ev.metaKey) { state.cursor = order[to]; render(); } else pick(order[to], { shiftKey: ev.shiftKey });
    return reveal(to);
  }
  if (ev.key === " " && state.cursor) { ev.preventDefault(); pick(state.cursor, { toggle: true }); }
  else if ((ev.ctrlKey || ev.metaKey) && ev.key.toLowerCase() === "a") { ev.preventDefault(); state.sel = new Set(order); render(); }
  else if (ev.key === "Escape" && state.sel.size) { state.sel.clear(); render(); }
  else if (ev.key === "Delete" && state.sel.size) guard(bulk)("remove");
  else if (ev.key === "Enter" && state.cursor) { state.open[state.cursor] = !state.open[state.cursor]; render(); refresh(); }
});

// ---------- views ----------
const VIEWS = {
  overview() {
    const ov = state.ov;
    if (!ov) return h("div", { class: "empty" }, "…");
    const srv = ov.server, notes = [];
    const note = (kind, title, text, action) => notes.push(h("div", { class: "notice " + kind }, h("div", {}, h("b", {}, title), h("span", {}, text)), action));
    const reconnect = h("button", { class: "btn small", onclick: guard(() => api("POST", "server/reconnect")) }, t("reconnect"));
    if (ov.vpn.enabled && ov.vpn.state !== "up") note("bad", t("p_vpn"), t("p_vpn_" + (ov.vpn.state === "no_helper" ? "helper" : "text")) + (ov.vpn.problem ? " " + ov.vpn.problem : ""), h("button", { class: "btn small", onclick: () => go("vpn") }, "VPN"));
    if (!srv.connected) note(ov.kad.verified ? "warn" : "bad", t("p_offline"), t("p_offline_text", srv.known_servers));
    else if (!srv.high_id) note("warn", t("p_lowid", String(ov.tcp_port)), t("p_lowid_text", String(ov.tcp_port)), reconnect);
    const s = state.data.settings || {};
    if (!ov.temp_ok) note("bad", t("p_temp"), t("p_folder_text", s.temp_dir || t("temp")));
    if (!ov.incoming_ok) note("bad", t("p_incoming"), t("p_folder_text", s.incoming_dir || t("incoming")));
    const low = 2 * 1024 ** 3;
    if (ov.temp_ok && ov.temp_free >= 0 && ov.temp_free < low) note("warn", t("p_space", t("temp")), bytes(ov.temp_free));
    const folders = (state.data.shared || {}).folders || [];
    if (folders.some((f) => f.problem || f.unreadable)) note("warn", t("p_share"), t("p_share_text"), h("button", { class: "btn small", onclick: () => go("sharing") }, t("sharing")));
    const lone = ov.orphans || [];
    if (lone.length) {
      const drop = (o) => guard(async () => { if (await ask(t("orphan_ask", o.name, bytes(o.size)), { ok: t("delete"), danger: true })) { await api("POST", "orphans/delete", { name: o.name }); refresh(); } });
      note("warn", t("orphans", lone.length, bytes(lone.reduce((n, o) => n + o.size, 0))), t("orphans_text"), h("button", { class: "btn small", onclick: () => { state.orphans = !state.orphans; render(); } }, t(state.orphans ? "orphans_hide" : "orphans_show")));
      if (state.orphans) notes.push(h("div", { class: "panel" }, h("table", {}, h("tbody", {}, lone.map((o) => h("tr", {}, h("td", {}, h("div", { class: "mono" }, o.name), h("div", { class: "why" }, t(o.damaged ? "orphan_damaged" : "orphan_missing"))), h("td", { class: "num" }, bytes(o.size)), h("td", {}, h("div", { class: "actions" }, h("button", { class: "btn small danger", onclick: drop(o) }, t("delete"))))))))));
    }
    if (!notes.length) note("ok", t("all_good"), t("all_good_text"));
    const card = (title, big, sub) => h("div", { class: "card" }, h("h3", {}, title), h("div", { class: "big" }, big), h("div", { class: "sub" }, sub));
    return h("div", {}, notes, h("div", { class: "grid" },
      card(t("server"), srv.connected ? (srv.high_id ? t("high_id") : t("low_id")) : t("offline"),
        srv.connected ? (srv.name || srv.address) + " · " + t("users", srv.users) : (srv.trying ? t("connecting_to", srv.trying) : "")),
      card("Kad", !ov.kad.running ? t("kad_off") : !ov.kad.verified ? t("kad_connecting") : ov.kad.firewalled ? t(ov.kad.udp_open ? "kad_direct" : ov.kad.buddy ? "kad_buddy" : "kad_firewalled") : t("kad_open"),
        ov.kad.running ? t("kad_contacts", ov.kad.verified) + " · " + t("kad_indexed", ov.kad.indexed) + (ov.kad.udp && ov.kad.udp !== "unknown" ? " · " + t("kad_udp_" + ov.kad.udp) : "") : ""),
      card(t("download"), rate(ov.download_speed), t("files_n", ov.downloads)),
      card(t("upload"), rate(ov.upload_speed), t("total_uploaded", bytes(ov.uploaded))),
      card(t("upload_slots"), ov.upload_active + " / " + ov.upload_slots, t("in_queue", ov.upload_queue)),
      card(t("sharing"), ov.shared_files, ov.scanning ? t("scanning") : t("peers") + ": " + ov.peers),
      card(t("ipfilter"), !ov.ipfilter.enabled ? t("kad_off") : ov.ipfilter.updating ? t("ipf_updating") : ov.ipfilter.ranges ? t("ipf_ranges", ov.ipfilter.ranges) : t("ipf_empty_short"), ov.ipfilter.enabled ? t("ipf_blocked", ov.ipfilter.blocked) : ""),
      card(t("free_space"), bytes(ov.incoming_free), t("temp") + ": " + bytes(ov.temp_free))));
  },

  downloads() {
    const list = state.data.downloads, tr = state.data.transfers || { uploads: [], queue: [], clients: [], slots: 0 };
    const add = guard(async () => {
      const r = await api("POST", "downloads", { links: val("links", "") });
      clearDraft("links");
      (r.errors || []).forEach((e) => toast(e, true));
      if (r.added) toast(t("added_n", r.added));
      refresh();
    });
    const linkText = val("links", ""), linkCount = (linkText.match(/ed2k:\/\//gi) || []).length;
    const adder = h("div", { class: "panel adder" }, h("div", { class: "body row" },
      h("div", { class: "grow" }, field("links", "textarea", "", { rows: Math.min(8, Math.max(1, linkText.split("\n").length)), placeholder: t("add_links") + "  ed2k://|file|…", spellcheck: "false", "aria-label": t("add_links"),
        oninput: () => requestAnimationFrame(render), onkeydown: (ev) => { if (ev.key === "Enter" && !ev.shiftKey) { ev.preventDefault(); add(); } } })),
      linkCount > 1 ? h("span", { class: "n" }, t("links_n", linkCount)) : null,
      h("button", { class: "btn primary", onclick: add }, t("add"))));
    if (!list) return adder;
    const subs = [["down", t("downloads"), list.length], ["up", t("uploads"), tr.uploads.length + " / " + tr.slots], ["queue", t("up_queue"), tr.queue.length], ["clients", t("clients"), tr.clients.length], ["banned", t("banned"), (tr.banned || []).length]];
    const subnav = h("div", { class: "tabs" }, subs.map(([id, label, n]) =>
      h("button", { class: "tab" + (state.sub === id ? " on" : ""), onclick: () => { state.sub = id; render(); } }, label, h("span", { class: "n" }, n))));
    const who = (c) => [h("div", { class: "name" }, c.name || "—"), h("div", { class: "why" }, c.software || "")];
    const table = (head, rows, empty) => h("div", { class: "panel" }, rows.length ? h("table", { class: "vt" }, h("thead", {}, h("tr", {}, head)), h("tbody", {}, rows)) : h("div", { class: "empty" }, empty));
    if (state.sub === "up") {
      const so = sorter("up", "speed", -1);
      return h("div", {}, subnav, table([so.th("name", t("client")), so.th("file", t("file")), so.th("speed", t("speed"), "num"), so.th("sent", t("sent"), "num"), so.th("seconds", t("time"), "num hide-s"), so.th("address", t("address"), "hide-s")],
        so.apply(tr.uploads).map((u) => h("tr", {}, h("td", {}, who(u)), h("td", {}, u.file), h("td", { class: "num" }, rate(u.speed)), h("td", { class: "num" }, bytes(u.sent)), h("td", { class: "num hide-s" }, dur(u.seconds)), h("td", { class: "mono hide-s" }, u.address))), t("no_uploads")));
    }
    if (state.sub === "queue") {
      const so = sorter("queue", "rank", 1);
      return h("div", {}, subnav, table([so.th("rank", "#", "num"), so.th("name", t("client")), so.th("file", t("file")), so.th("seconds", t("waiting"), "num"), so.th("credit", t("credits"), "num"), so.th("online", t("connection"), "hide-s"), so.th("address", t("address"), "hide-s")],
        so.apply(tr.queue).map((u) => h("tr", {}, h("td", { class: "num" }, u.rank), h("td", {}, who(u)), h("td", {}, u.file), h("td", { class: "num" }, dur(u.seconds)), h("td", { class: "num" }, "×" + (u.credit || 1).toFixed(1)), h("td", { class: "hide-s" }, u.online ? t("conn_open") : t("conn_closed")), h("td", { class: "mono hide-s" }, u.address))), t("no_queue")));
    }
    if (state.sub === "banned") {
      const so = sorter("banned", "address", 1);
      const lift = (b) => guard(async () => { await api("POST", "bans/remove", { address: b.address }); refresh(); });
      return h("div", {}, subnav, table([so.th("address", t("address")), so.th("name", t("client")), so.th("reason", t("ban_reason")), so.th("seconds", t("ban_left"), "num"), h("th", {})],
        so.apply(tr.banned || []).map((b) => h("tr", {}, h("td", { class: "mono" }, b.address), h("td", {}, b.name || "—"), h("td", {}, t("ban_" + b.reason)), h("td", { class: "num" }, dur(b.seconds)),
          h("td", {}, h("div", { class: "actions" }, h("button", { class: "btn small", onclick: lift(b) }, t("unban")))))), t("no_banned")));
    }
    if (state.sub === "clients") {
      const so = sorter("clients", "name", 1);
      return h("div", {}, subnav, table([so.th("name", t("client")), so.th("address", t("address")), so.th("incoming", t("direction"), "hide-s"), so.th("obfuscated", t("obf_short"), "hide-s"), so.th("ident", t("identity"), "hide-s"), so.th("download", "↓ " + t("file")), so.th("upload", "↑ " + t("file")), so.th("seconds", t("time"), "num hide-s")],
        so.apply(tr.clients).map((c) => h("tr", {}, h("td", {}, who(c)), h("td", { class: "mono" }, c.address), h("td", { class: "hide-s" }, c.incoming ? t("dir_in") : t("dir_out")), h("td", { class: "hide-s" }, c.obfuscated ? t("yes") : t("no")), h("td", { class: "hide-s" }, t("id_" + (c.ident || "none"))),
          h("td", {}, c.download ? [c.download, h("div", { class: "why" }, t("st_" + c.down_state))] : "—"), h("td", {}, c.upload || "—"), h("td", { class: "num hide-s" }, dur(c.seconds)))), t("no_clients")));
    }

    const why = (d) => {
      const n = d.sources, s = d.states || {};
      switch (d.reason) {
        case "transferring": return ["good", t("r_transferring", d.transferring, n)];
        case "queued": return ["wait", d.best_rank ? t("r_queued", d.queued, d.best_rank) : t("r_queued_norank", d.queued)];
        case "connecting": return ["wait", t("r_connecting", (s.new || 0) + (s.connecting || 0) + (s.asking || 0) + (s.other_file || 0))];
        case "paused": return ["", t("r_paused")];
        case "unreachable": return ["stop", t("r_unreachable", n)];
        default: return [d.reason === "queue_full" ? "wait" : "stop", t("r_" + d.reason)];
      }
    };
    const act = (d, action, value) => guard(() => bulk(action, value, [d.hash]));
    const tv = state.tv, dense = tv.dense, col = (k) => tv.cols[k] !== false;
    const cats = [...new Set(list.map((d) => d.category).filter(Boolean))].sort();
    if (state.cat && state.cat !== "-" && !cats.includes(state.cat)) state.cat = "";
    const chip = (label, n, on, fn) => h("button", { class: "chip" + (on ? " on" : ""), "aria-pressed": on ? "true" : "false", onclick: () => { fn(); saveView(); render(); } }, label, n == null ? null : h("span", { class: "n" }, n));
    const catnav = !cats.length ? null : h("div", { class: "chips" }, [["", t("cat_all"), list.length]].concat(cats.map((c) => [c, c, list.filter((d) => d.category === c).length]), [["-", t("cat_none"), list.filter((d) => !d.category).length]])
      .map(([id, label, n]) => chip(label, n, state.cat === id, () => { state.cat = id; })));
    // Three filters narrow the list: category, words in the name, state.
    const inCat = list.filter((d) => !state.cat || (state.cat === "-" ? !d.category : d.category === state.cat));
    const words = val("dlq", "").toLowerCase().split(/\s+/).filter(Boolean);
    const named = words.length ? inCat.filter((d) => { const n = d.name.toLowerCase(); return words.every((w) => n.includes(w)); }) : inCat;
    const counts = { active: 0, waiting: 0, stalled: 0, paused: 0 };
    for (const d of named) counts[groupOf(d)]++;
    const shown = tv.st ? named.filter((d) => groupOf(d) === tv.st) : named;
    const prio = { low: 0, normal: 1, high: 2 };
    const so = sorter("downloads", "name", 1);
    const sorted = so.apply(shown, (d, k) => k === "progress" ? (d.size ? d.done / d.size : 0) : k === "rank" ? (d.best_rank || 1e9) : k === "priority" ? prio[d.priority] : k === "reason" ? GROUP_ORDER[groupOf(d)] : k === "name" ? d.name.toLowerCase() : d[k]);
    if (tv.active) sorted.sort((a, b) => GROUP_ORDER[groupOf(a)] - GROUP_ORDER[groupOf(b)]);
    state.shown = sorted.map((d) => d.hash);
    const visible = new Set(state.shown);
    for (const x of state.sel) if (!visible.has(x)) state.sel.delete(x); // an action never reaches a row that is not in view
    saveView();
    const COLS = [["state", t("state")], ["size", t("size")], ["speed", t("speed")], ["sources", t("sources")], ["rank", t("queue_rank")], ["priority", t("priority")]];
    const toolbar = h("div", { class: "toolbar" },
      h("div", { class: "chips" }, [["", t("cat_all"), named.length], ["active", t("g_active"), counts.active], ["waiting", t("g_waiting"), counts.waiting], ["stalled", t("g_stalled"), counts.stalled], ["paused", t("g_paused"), counts.paused]]
        .map(([id, label, n]) => chip(label, n, tv.st === id, () => { tv.st = id; }))),
      h("div", { class: "tools" },
        field("dlq", "text", "", { placeholder: t("filter_name"), "aria-label": t("filter_name"), spellcheck: "false", oninput: () => requestAnimationFrame(render) }),
        chip(t("v_dense"), null, dense, () => { tv.dense = !dense; delete state.win.downloads; }), chip(t("v_active"), null, tv.active, () => { tv.active = !tv.active; }), chip(t("v_cols"), null, !!state.colsOpen, () => { state.colsOpen = !state.colsOpen; })),
      state.colsOpen ? h("div", { class: "chips colpick" }, COLS.map(([k, label]) => chip(label, null, col(k), () => { tv.cols[k] = !col(k); }))) : null);
    const shortWhy = (d) => d.reason === "transferring" ? t("s_transferring", d.transferring, d.sources) : d.reason === "queued" ? (d.best_rank ? t("s_queued", d.best_rank) : t("s_queued_norank")) : t("s_" + d.reason);
    const makeRow = (d) => {
      const [kind, text] = why(d), pct = d.size ? (100 * d.done / d.size) : 0, open = !!state.open[d.hash], sel = state.sel.has(d.hash);
      const toggleOpen = (ev) => { ev.stopPropagation(); state.open[d.hash] = !open; render(); refresh(); };
      const box = h("input", { type: "checkbox", "aria-label": d.name, onclick: (ev) => { ev.stopPropagation(); pick(d.hash, { toggle: true, shiftKey: ev.shiftKey }); } });
      box.checked = sel;
      const menuFor = (x, y) => { if (!state.sel.has(d.hash)) { state.sel = new Set([d.hash]); state.cursor = state.anchor = d.hash; render(); } openMenu(x, y, [...state.sel]); };
      const row = h("tr", { class: "vrow" + (dense ? " dense" : "") + (open ? " open" : "") + (sel ? " sel" : "") + (state.cursor === d.hash ? " cur" : ""),
        onclick: (ev) => { if (!ev.target.closest("button,input,select")) pick(d.hash, ev); },
        ondblclick: (ev) => { if (!ev.target.closest("button,input,select")) toggleOpen(ev); },
        oncontextmenu: (ev) => { ev.preventDefault(); menuFor(ev.clientX, ev.clientY); } },
        h("td", { class: "ck" }, box),
        h("td", { class: "nm" }, h("button", { class: "name expand", title: d.name, "aria-expanded": open ? "true" : "false", onclick: toggleOpen }, h("span", { class: "caret" }, open ? "▾" : "▸"), dense ? h("i", { class: "sd " + kind, title: text }, { active: "↓", waiting: "…", stalled: "!", paused: "‖" }[groupOf(d)]) : null, d.name.length > 40 ? [h("span", { class: "clip" }, d.name.slice(0, -16)), h("span", { class: "tail" }, d.name.slice(-16))] : h("span", { class: "clip" }, d.name), d.category ? h("span", { class: "tag" }, d.category) : null),
          dense ? null : [h("div", { class: "why " + kind }, text), partBar(d.map, pct)]),
        dense && col("state") ? h("td", { class: "hide-s stc" }, h("span", { class: "why " + kind, title: text }, shortWhy(d))) : null,
        dense ? h("td", { class: "pc" }, h("div", { class: "pcell" }, partBar(d.map, pct), h("span", {}, pct.toFixed(1) + "%")))
          : h("td", { class: "num" }, pct.toFixed(1) + "%", h("div", { class: "why hide-s" }, bytes(d.done))),
        col("size") ? h("td", { class: "num hide-s" }, bytes(d.size)) : null,
        col("speed") ? h("td", { class: "num hide-s" }, d.speed ? rate(d.speed) : "—") : null,
        col("sources") ? h("td", { class: "num hide-s" }, d.transferring + " / " + d.sources) : null,
        col("rank") ? h("td", { class: "num hide-s hide-m" }, d.best_rank || "—") : null,
        col("priority") ? h("td", { class: "hide-s hide-m" }, h("span", { class: "prio " + d.priority }, t("prio_" + d.priority))) : null,
        h("td", { class: "act" }, h("div", { class: "actions" },
          dense ? null : h("button", { class: "btn small", onclick: act(d, d.paused ? "resume" : "pause") }, d.paused ? t("resume") : t("pause")),
          h("button", { class: "btn small more", title: t("actions"), "aria-label": t("actions"), "aria-haspopup": "menu", onclick: (ev) => { ev.stopPropagation(); const r = ev.currentTarget.getBoundingClientRect(); menuFor(r.right - 200, r.bottom + 2); } }, "⋯"))));
      return open ? [row, h("tr", { class: "detail", "data-x": d.hash }, h("td", { colspan: 12 }, detail(d)))] : [row];
    };
    const detail = (d) => {
      const x = (state.data.detail || {})[d.hash];
      const pr = h("select", { "aria-label": t("priority") }, ["high", "normal", "low"].map((p) => h("option", { value: p }, t("prio_" + p))));
      pr.value = d.priority; pr.addEventListener("change", () => act(d, "priority", pr.value)());
      const catId = "cat-" + d.hash, cat = field(catId, "text", d.category, { list: "cats", placeholder: t("category"), "aria-label": t("category") });
      const setCat = async () => { await act(d, "category", val(catId, d.category || ""))(); clearDraft(catId); };
      const kv = (k, v) => h("div", { class: "kv" }, h("b", {}, k), h("span", {}, v));
      const legend = h("div", { class: "legend" }, [["d", "lg_done"], ["p", "lg_progress"], ["3", "lg_many"], ["2", "lg_few"], ["1", "lg_one"], ["0", "lg_none"]].map(([c, key]) => h("span", {}, h("i", { class: "sw sw-" + c }), t(key))));
      const head = h("div", { class: "dgrid" },
        kv(t("priority"), pr), kv(t("category"), h("span", { class: "row tight" }, cat, h("button", { class: "btn small", onclick: guard(setCat) }, t("set")))),
        kv(t("parts"), x ? x.parts_done + " / " + x.parts + (x.corrupt ? " · " + t("corrupt_n", x.corrupt) : "") : "…"), kv(t("verified"), bytes(d.verified) + " / " + bytes(d.size)),
        kv(t("part_repair"), x ? t(x.aich === "trusted" ? "aich_ready" : x.aich ? "aich_wait" : "aich_none") + (x.aich_saved ? " · " + t("aich_saved", bytes(x.aich_saved)) : "") : "…"),
        kv(t("added_on"), x ? new Date(x.added).toLocaleString(lang) : "…"), kv("eD2K", h("span", { class: "row tight" }, h("code", {}, d.hash), h("button", { class: "btn small", onclick: guard(async () => { await copyText(d.link); toast(t("copied")); }) }, t("copy_link")))));
      if (!x) return h("div", { class: "dbox" }, head, legend);
      const so2 = sorter("src", "", 1), srcs = state.sort.src ? so2.apply(x.source_list) : x.source_list;
      const stateText = (s) => s.state === "queued" && s.rank ? t("st_queued_n", s.rank) : t("st_" + s.state) + (s.next_try > 0 && s.state !== "queued" ? " · " + t("retry_in", dur(s.next_try)) : "");
      const stateKind = { transferring: "good", queued: "wait", asking: "wait", connecting: "wait", failed: "stop", low_id: "stop" };
      const srcRows = srcs.slice(0, 300).map((s) => h("tr", {},
        h("td", {}, h("div", { class: "name" }, s.name || "—"), h("div", { class: "why" }, s.software || "")),
        h("td", { class: "mono hide-s" }, s.address, s.obfuscated ? h("span", { class: "tag" }, t("obf_short")) : null),
        h("td", { class: "hide-s" }, { server: "eD2K", kad: "Kad", link: t("or_link"), exchange: t("or_exchange") }[s.origin] || s.origin),
        h("td", {}, h("span", { class: "why " + (stateKind[s.state] || "") }, stateText(s))),
        h("td", { class: "num hide-s" }, s.parts < 0 ? "?" : s.parts + " / " + x.parts, s.parts >= 0 ? h("div", { class: "why" }, t("needed_n", s.needed)) : null),
        h("td", { class: "num" }, s.speed ? rate(s.speed) : "—"),
        h("td", { class: "num hide-s" }, s.received ? bytes(s.received) : "—")));
      return h("div", { class: "dbox" }, head, legend, x.source_list.length
        ? h("table", { class: "inner" }, h("thead", {}, h("tr", {}, so2.th("name", t("client")), so2.th("address", t("address"), "hide-s"), so2.th("origin", t("origin"), "hide-s"), so2.th("state", t("state")), so2.th("parts", t("parts"), "num hide-s"), so2.th("speed", t("speed"), "num"), so2.th("received", t("received"), "num hide-s"))), h("tbody", {}, srcRows))
        : h("div", { class: "empty" }, t("no_sources_yet")));
    };
    const all = sorted.length > 0 && state.sel.size === sorted.length;
    const headBox = h("input", { type: "checkbox", "aria-label": t("select_all"), title: t("select_all"), onclick: () => { state.sel = all ? new Set() : new Set(state.shown); render(); } });
    headBox.checked = all; headBox.indeterminate = state.sel.size > 0 && !all;
    const head = h("tr", {}, h("th", { class: "ck" }, headBox), so.th("name", t("name")), dense && col("state") ? so.th("reason", t("state"), "hide-s") : null, so.th("progress", t("progress"), dense ? "" : "num"),
      col("size") ? so.th("size", t("size"), "num hide-s") : null, col("speed") ? so.th("speed", t("speed"), "num hide-s") : null, col("sources") ? so.th("sources", t("sources"), "num hide-s") : null,
      col("rank") ? so.th("rank", t("queue_rank"), "num hide-s hide-m") : null, col("priority") ? so.th("priority", t("priority"), "hide-s hide-m") : null, h("th", {}));
    const picked = sorted.filter((d) => state.sel.has(d.hash));
    const selPrio = h("select", { "aria-label": t("priority") }, [["", t("priority") + "…"], ["high", t("prio_high")], ["normal", t("prio_normal")], ["low", t("prio_low")]].map(([v, label]) => h("option", { value: v }, label)));
    selPrio.addEventListener("change", () => { if (selPrio.value) guard(bulk)("priority", selPrio.value); });
    const selbar = !picked.length ? null : h("div", { class: "selbar", role: "toolbar", "aria-label": t("actions") },
      h("b", {}, t("sel_n", picked.length)), h("span", { class: "mono" }, bytes(picked.reduce((n, d) => n + d.size, 0))),
      h("button", { class: "btn small", onclick: guard(() => bulk("resume")) }, t("resume")), h("button", { class: "btn small", onclick: guard(() => bulk("pause")) }, t("pause")), selPrio,
      h("span", { class: "row tight" }, field("selcat", "text", "", { list: "cats", placeholder: t("category"), "aria-label": t("category") }), h("button", { class: "btn small", onclick: guard(async () => { await bulk("category", val("selcat", "").trim()); clearDraft("selcat"); }) }, t("set"))),
      h("button", { class: "btn small hide-s", onclick: guard(() => copyLinks([...state.sel])) }, t("copy_links")),
      h("button", { class: "btn small danger", onclick: guard(() => bulk("remove")) }, t("remove")),
      h("button", { class: "btn small last", onclick: () => { state.sel.clear(); render(); } }, t("deselect")));
    const total = sorted.reduce((n, d) => n + d.size, 0);
    const clear = () => { tv.st = ""; state.cat = ""; clearDraft("dlq"); saveView(); render(); };
    return h("div", {}, adder, subnav, catnav, list.length ? toolbar : null, h("datalist", { id: "cats" }, cats.map((c) => h("option", { value: c }))), h("div", { class: "panel long" }, !list.length ? h("div", { class: "empty" }, t("no_downloads"))
      : !sorted.length ? h("div", { class: "empty" }, t("no_match"), " ", h("button", { class: "btn small", onclick: clear }, t("clear_filters")))
      : h("table", { class: "vt" + (dense ? " dense" : "") }, h("thead", {}, head), vrows("downloads", sorted, dense ? 29 : 62, makeRow, (d) => d.hash))),
      sorted.length ? h("div", { class: "hint listsum" }, t("list_sum", sorted.length.toLocaleString(lang), list.length.toLocaleString(lang), bytes(total)), h("span", { class: "hide-s" }, " · " + t("keys_hint"))) : null, selbar);
  },

  search() {
    const all = state.data.search || [], ov = state.ov;
    const srvOn = ov && ov.server.connected, kadOn = ov && ov.kad.verified > 0, online = srvOn || kadOn || (ov && ov.server.known_servers > 0);
    const mb = (v) => Math.round((Number(v) || 0) * 1024 * 1024);
    const run = guard(async (ev) => {
      ev.preventDefault();
      const r = await api("POST", "search", { query: val("q", ""), method: val("q-method", "auto"), type: val("q-type", ""), min_size: mb(val("q-min", "")), max_size: mb(val("q-max", "")), min_sources: Number(val("q-src", "")) || 0, ext: val("q-ext", "") });
      state.searchId = r.id; await refresh();
    });
    const lab = (id, label, el) => h("div", {}, h("label", { for: id }, label), el);
    const types = ["", "video", "audio", "image", "document", "program", "archive", "iso"];
    const form = h("form", { class: "panel", onsubmit: run }, h("div", { class: "body" },
      h("div", { class: "row" }, h("div", { class: "grow" }, field("q", "text", "", { placeholder: t("search_placeholder"), "aria-label": t("search_placeholder") })),
        h("button", { class: "btn primary", disabled: !online }, t("search_go"))),
      h("div", { class: "filters" },
        lab("q-method", t("method"), choice("q-method", "auto", [["auto", t("m_auto")], ["server", t("m_server")], ["global", t("m_global")], ["kad", "Kad"]])),
        lab("q-type", t("type"), choice("q-type", "", types.map((k) => [k, t("k_" + (k || "any"))]))),
        lab("q-min", t("min_size"), field("q-min", "number", "", { min: 0, step: "any" })),
        lab("q-max", t("max_size"), field("q-max", "number", "", { min: 0, step: "any" })),
        lab("q-src", t("min_sources"), field("q-src", "number", "", { min: 0 })),
        lab("q-ext", t("extension"), field("q-ext", "text", "", { placeholder: "mkv", spellcheck: "false" }))),
      online ? null : h("div", { class: "hint" }, t("need_server"))));
    if (!all.length) return form;
    const s = all.find((x) => x.id === state.searchId) || all[all.length - 1];
    const close = (x) => guard(async (ev) => { ev.stopPropagation(); await api("DELETE", "search/" + x.id); if (state.searchId === x.id) state.searchId = null; refresh(); });
    const tabs = h("div", { class: "tabs" }, all.map((x) => h("span", { class: "tab" + (x === s ? " on" : "") },
      h("button", { class: "tabname", onclick: () => { state.searchId = x.id; render(); } }, x.query, h("span", { class: "n" }, x.results.length)),
      h("button", { class: "x", title: t("close"), "aria-label": t("close"), onclick: close(x) }, "×"))));
    const so = sorter("search", "sources", -1);
    const get = (r) => guard(async () => { const out = await api("POST", "downloads", { links: r.link }); (out.errors || []).forEach((e) => toast(e, true)); if (out.added) toast(t("added_n", 1)); refresh(); });
    const needle = String(val("q-in", "")).toLowerCase().split(/\s+/).filter(Boolean);
    const within = s.results.filter((r) => { const n = r.name.toLowerCase(); return needle.every((w) => n.includes(w)); });
    const top = Math.max(1, ...within.map((r) => r.sources));
    const sortedRes = so.apply(within);
    const makeRes = (r) => {
      const av = h("i"); av.style.width = Math.max(4, 100 * Math.log(1 + r.sources) / Math.log(1 + top)).toFixed(0) + "%";
      return h("tr", { class: "vrow" + (r.state ? " known" : "") },
        h("td", { class: "nm" }, h("div", { class: "name", title: r.name }, r.name, r.state ? h("span", { class: "tag " + r.state }, t("rs_" + r.state)) : null)),
        h("td", { class: "hide-s" }, r.type ? t("k_" + r.type) : "—"),
        h("td", { class: "hide-s" }, { ed2k: "eD2K", kad: "Kad", both: "eD2K + Kad" }[r.network]),
        h("td", { class: "num" }, bytes(r.size)),
        h("td", { class: "num" }, r.sources, h("div", { class: "avail " + (r.sources >= 10 ? "hi" : r.sources >= 3 ? "mid" : "lo") }, av)),
        h("td", { class: "num hide-s" }, r.complete || "—"),
        h("td", {}, h("div", { class: "actions" }, h("button", { class: "btn small primary", disabled: !!r.state, onclick: get(r) }, t("get")))));
    };
    const used = [s.server || s.global ? "eD2K" : null, s.kad ? "Kad" : null].filter(Boolean).join(" + ");
    const head = h("header", { class: "split" }, h("span", {}, t("search_for", s.query), h("span", { class: "tag" }, within.length), h("span", { class: "tag" }, used), s.global && s.servers ? h("span", { class: "tag" }, t("srv_asked", s.asked, s.servers)) : null, s.type ? h("span", { class: "tag" }, t("k_" + s.type)) : null, s.hidden ? h("span", { class: "tag" }, t("hidden_n", s.hidden)) : null),
      field("q-in", "text", "", { placeholder: t("filter_results"), "aria-label": t("filter_results") }));
    return h("div", {}, form, tabs, h("div", { class: "panel" }, head, sortedRes.length
      ? h("table", { class: "vt" }, h("thead", {}, h("tr", {}, so.th("name", t("name")), so.th("type", t("type"), "hide-s"), so.th("network", t("network"), "hide-s"), so.th("size", t("size"), "num"), so.th("sources", t("availability"), "num"), so.th("complete", t("complete"), "num hide-s"), h("th", {}))), vrows("search", sortedRes, 33, makeRes))
      : h("div", { class: "empty" }, t("search_none"))));
  },

  sharing() {
    const data = state.data.shared, set = state.data.settings;
    if (!data || !set) return h("div", { class: "empty" }, "…");
    // One folder is added or removed at a time, so a page that was left open
    // cannot put back an old list.
    const changeShare = guard(async (what, body) => {
      await api("POST", "shares/" + what, body);
      state.data.settings = null; state.data.shared = null; clearDraft("share-"); refresh();
    });
    const folders = data.folders.map((f) => {
      const lines = [];
      if (f.problem) lines.push(["stop", t("f_" + f.problem, f.detail)]);
      else {
        if (f.shared) lines.push(["good", t("f_ok", f.shared)]);
        if (f.pending) lines.push(["wait", t("f_pending", f.pending)]);
        if (!f.files && !f.unreadable) lines.push(["", t("f_empty")]);
        if (f.unreadable) lines.push(["stop", t("f_unreadable", f.unreadable, f.unreadable_example)]);
        if (f.skipped) lines.push(["", t("f_skipped", f.skipped)]);
      }
      return h("tr", {}, h("td", {}, h("div", { class: "name" }, f.path, (f.builtin || f.recursive) ? h("span", { class: "tag" }, f.builtin ? t("builtin") : t("recursive")) : null),
        lines.map(([k, text]) => h("div", { class: "why " + k }, text))),
        h("td", {}, h("div", { class: "actions" }, f.builtin ? null : h("button", { class: "btn small danger", onclick: () => changeShare("remove", { path: f.path }) }, t("remove")))));
    });
    const addForm = h("div", { class: "body" }, h("label", { for: "share-path" }, t("folder_path")), h("div", { class: "row" },
      h("div", { class: "grow" }, field("share-path", "text", "", { placeholder: /^[A-Za-z]:/.test(set.temp_dir || "") ? "D:\\…" : "/srv/…", spellcheck: "false" })), desk ? desk.browse("share-path") : null,
      h("label", { class: "check" }, field("share-rec", "checkbox", true), t("with_subfolders")),
      h("button", { class: "btn primary", onclick: () => { const p = (val("share-path", "") || "").trim(); if (p) changeShare("add", { path: p, recursive: val("share-rec", true) }); } }, t("add_folder"))));
    const copy = (f) => guard(async () => { await copyText(f.link); toast(t("copied")); });
    const so = sorter("shared", "name", 1);
    const setPref = (f, body) => guard(async () => { await api("POST", "shared/bulk", Object.assign({ hashes: [f.hash] }, body)); state.data.shared = null; refresh(); })();
    const prioSel = (f) => { const el = h("select", { "aria-label": t("priority"), onchange: () => setPref(f, { priority: el.value }) }, ["release", "high", "normal", "low", "verylow"].map((p) => h("option", { value: p }, t("prio_" + p)))); el.value = f.priority; return el; };
    const psSel = (f) => {
      const steps = [1, 2, 3, 5, 10]; if (f.powershare === "until" && !steps.includes(f.times)) steps.push(f.times);
      const rare = [1, 3, 5, 10]; if (f.powershare === "rare" && !rare.includes(f.times)) rare.push(f.times);
      const el = h("select", { "aria-label": "PowerShare", onchange: () => { const v = el.value; setPref(f, v.startsWith("u") ? { powershare: "until", times: Number(v.slice(1)) } : v.startsWith("r") ? { powershare: "rare", times: Number(v.slice(1)) } : { powershare: v }); } },
        h("option", { value: "off" }, t("ps_off")), h("option", { value: "on" }, t("ps_on")), rare.map((n) => h("option", { value: "r" + n }, t("ps_rare", n))), steps.map((n) => h("option", { value: "u" + n }, t("ps_until", n))));
      el.value = f.powershare === "until" ? "u" + f.times : f.powershare === "rare" ? "r" + f.times : f.powershare; return el;
    };
    const shq = String(val("shq", "") || "").trim().toLowerCase();
    const shown = shq ? data.files.filter((f) => f.name.toLowerCase().includes(shq) || f.path.toLowerCase().includes(shq)) : data.files;
    const bulkPrio = h("select", { id: "bulk-prio", class: "auto", "aria-label": t("priority") }, h("option", { value: "" }, t("bulk_prio_keep")), ["release", "high", "normal", "low", "verylow"].map((p) => h("option", { value: p }, t("prio_" + p))));
    const bulkPs = h("select", { id: "bulk-ps", class: "auto", "aria-label": "PowerShare" }, h("option", { value: "" }, t("bulk_ps_keep")), h("option", { value: "off" }, "PowerShare: " + t("ps_off")), h("option", { value: "on" }, "PowerShare: " + t("ps_on")), [1, 3, 5, 10].map((n) => h("option", { value: "r" + n }, "PowerShare: " + t("ps_rare", n))), [1, 2, 3, 5, 10].map((n) => h("option", { value: "u" + n }, "PowerShare: " + t("ps_until", n))));
    bulkPrio.value = state.bulkPrio || ""; bulkPs.value = state.bulkPs || "";
    bulkPrio.onchange = () => { state.bulkPrio = bulkPrio.value; }; bulkPs.onchange = () => { state.bulkPs = bulkPs.value; };
    const bulkApply = guard(async () => {
      const body = { hashes: shown.map((f) => f.hash) }, ps = bulkPs.value;
      if (bulkPrio.value) body.priority = bulkPrio.value;
      if (ps) Object.assign(body, ps.startsWith("u") ? { powershare: "until", times: Number(ps.slice(1)) } : ps.startsWith("r") ? { powershare: "rare", times: Number(ps.slice(1)) } : { powershare: ps });
      if (!body.hashes.length || (!body.priority && !body.powershare)) return;
      await api("POST", "shared/bulk", body); state.bulkPrio = state.bulkPs = ""; state.data.shared = null; refresh();
    });
    const bulkBar = h("div", { class: "body row" }, h("div", { class: "grow" }, field("shq", "text", "", { placeholder: t("filter_name"), "aria-label": t("filter_name"), spellcheck: "false", oninput: () => requestAnimationFrame(render) })),
      h("span", { class: "why" }, t("bulk_shown", shown.length)), bulkPrio, bulkPs, h("button", { class: "btn", onclick: bulkApply }, t("apply")));
    const files = so.apply(shown), makeFile = (f) => h("tr", { class: "vrow" }, h("td", { class: "nm" }, h("div", { class: "name", title: f.name }, f.name, f.powered ? h("span", { class: "tag" }, "PowerShare") : null), h("div", { class: "why", title: f.path }, f.path)),
      h("td", { class: "num" }, bytes(f.size)), h("td", { class: "num hide-s" }, bytes(f.uploaded)), h("td", { class: "num hide-s" }, f.requests), h("td", { class: "num hide-s" }, f.complete < 0 ? "—" : f.complete), h("td", {}, prioSel(f)), h("td", {}, psSel(f)),
      h("td", {}, h("div", { class: "actions" }, desk ? desk.fileButtons(f) : null, h("button", { class: "btn small", onclick: guard(() => openPreview(f.hash)) }, t("preview")), h("button", { class: "btn small", onclick: copy(f) }, t("copy_link")))));
    return h("div", {}, desk ? desk.folderNote() : null,
      h("div", { class: "panel" }, h("header", {}, t("shared_folders"), state.ov && state.ov.scanning ? h("span", { class: "tag" }, t("scanning")) : null,
        h("button", { class: "btn small push", title: t("rescan_hint"), onclick: guard(async () => { await api("POST", "shares/rescan"); toast(t("rescan_started")); setTimeout(refresh, 600); }) }, t("rescan"))), h("table", {}, h("tbody", {}, folders)), addForm),
      h("div", { class: "panel" }, h("header", {}, t("shared_files"), h("span", { class: "tag" }, data.files.length)), data.files.length ? h("div", { class: "body hint" }, t("ps_hint")) : null, data.files.length ? bulkBar : null, files.length
        ? h("table", { class: "vt" }, h("thead", {}, h("tr", {}, so.th("name", t("name")), so.th("size", t("size"), "num"), so.th("uploaded", t("uploaded"), "num hide-s"), so.th("requests", t("requests"), "num hide-s"), so.th("complete", t("complete_src"), "num hide-s"), so.th("priority", t("priority")), so.th("powershare", "PowerShare"), h("th", {}))), vrows("shared", files, 48, makeFile))
        : h("div", { class: "empty" }, t("no_shared"))));
  },

  vpn() {
    const v = state.data.vpn;
    if (!v) return h("div", { class: "empty" }, "…");
    if (v.supported === false) return h("div", {}, h("div", { class: "notice warn" }, h("div", {}, h("b", {}, t("vpn_unsupported")), h("span", {}, t("vpn_unsupported_text")))));
    const st = v.status, name = (id) => (v.profiles.find((p) => p.id === id) || {}).name || "—";
    const panel = (title, ...kids) => h("div", { class: "panel" }, h("header", {}, title), h("div", { class: "body" }, kids));
    const order = state.vpnOrder && state.vpnOrder.length === v.profiles.length && state.vpnOrder.every((id) => v.profiles.some((p) => p.id === id)) ? state.vpnOrder : v.profiles.map((p) => p.id);
    const list = order.map((id) => v.profiles.find((p) => p.id === id));
    const save = guard(async () => {
      const on = {}; for (const p of v.profiles) on[p.id] = val("vpn-on-" + p.id, p.enabled);
      await api("PUT", "vpn", { enabled: val("vpn-enabled", v.enabled), kill_switch: val("vpn-kill", !v.no_kill_switch), stable_minutes: Number(val("vpn-stable", v.stable_minutes)), min_stay_minutes: Number(val("vpn-stay", v.min_stay_minutes)),
        check_targets: String(val("vpn-targets", v.check_targets.join(" "))).split(/[\s,]+/).filter(Boolean), order, on });
      clearDraft("vpn-"); state.vpnOrder = null; toast(t("saved")); refresh();
    });
    const move = (i, d) => () => { const o = order.slice(), j = i + d; if (j < 0 || j >= o.length) return; [o[i], o[j]] = [o[j], o[i]]; state.vpnOrder = o; render(); };
    const notes = [];
    const note = (kind, title, text, action) => notes.push(h("div", { class: "notice " + kind }, h("div", {}, h("b", {}, title), h("span", {}, text)), action));
    if (v.enabled && !v.helper_alive) note("bad", t("vpn_nohelper"), t("vpn_nohelper_text"));
    else if (v.enabled && st.problem) note(st.state === "up" ? "warn" : "bad", t("vs_" + st.state), st.problem);
    if (v.enabled && !v.allowed) note("warn", t("vpn_blocked"), t("vpn_blocked_text"));
    const kv = (k, val2) => h("div", { class: "kv" }, h("b", {}, k), h("span", {}, val2));
    const ret = st.return_info === "watching" ? t("vpn_return_at", name(list.find((p) => p.enabled).id), new Date(st.return_at).toLocaleTimeString(lang))
      : st.return_info === "primary_down" ? t("vpn_primary_down", name((list.find((p) => p.enabled) || {}).id)) : "";
    const status = !v.enabled ? null : h("div", { class: "panel" }, h("header", {}, t("state")), h("div", { class: "body" }, h("div", { class: "dgrid" },
      kv(t("state"), h("span", { class: "why " + (st.state === "up" ? "good" : st.state === "connecting" ? "wait" : "stop") }, v.helper_alive ? t("vs_" + (st.state || "waiting")) : t("vs_no_helper"))),
      kv(t("vpn_profile"), st.active ? name(st.active) : "—"), kv(t("vpn_since"), st.state === "up" ? new Date(st.since).toLocaleString(lang) : "—"),
      kv(t("vpn_tunip"), st.tun_ip || "—"), kv("DNS", (st.dns || []).join(", ") || "—"), kv(t("vpn_kill"), st.kill_switch ? t("vpn_kill_on") : t(v.no_kill_switch ? "vpn_kill_disabled" : "vpn_kill_off"))),
      ret ? h("div", { class: "row" }, h("span", { class: "hint grow" }, ret), h("button", { class: "btn small", onclick: guard(async () => { await api("POST", "vpn/return"); toast(t("vpn_return_asked")); }) }, t("vpn_return_now"))) : null));
    const rows = list.map((p, i) => h("tr", {},
      h("td", { class: "num" }, i + 1), h("td", {}, h("div", { class: "name" }, p.name, i === list.findIndex((x) => val("vpn-on-" + x.id, x.enabled)) ? h("span", { class: "tag" }, t("vpn_primary")) : null, st.active === p.id && st.state === "up" ? h("span", { class: "tag shared" }, t("vpn_inuse")) : null),
        (p.dropped || []).length ? h("div", { class: "why" }, t("vpn_dropped", p.dropped.join(", "))) : null),
      h("td", { class: "mono hide-s" }, p.remotes[0].host + ":" + p.remotes[0].port + " " + p.remotes[0].proto + (p.remotes.length > 1 ? " +" + (p.remotes.length - 1) : "")),
      h("td", { class: "hide-s" }, p.user || "—"),
      h("td", {}, h("label", { class: "check" }, field("vpn-on-" + p.id, "checkbox", p.enabled), t("vpn_use"))),
      h("td", {}, h("div", { class: "actions" }, h("button", { class: "btn small", title: t("vpn_up"), "aria-label": t("vpn_up"), disabled: i === 0, onclick: move(i, -1) }, "▲"), h("button", { class: "btn small", title: t("vpn_down"), "aria-label": t("vpn_down"), disabled: i === list.length - 1, onclick: move(i, 1) }, "▼"),
        h("button", { class: "btn small danger", onclick: guard(async () => { if (!await ask(t("vpn_remove_confirm", p.name), { ok: t("remove"), danger: true })) return; await api("DELETE", "vpn/profiles/" + p.id); state.vpnOrder = null; refresh(); }) }, t("remove"))))));
    const file = h("input", { type: "file", accept: ".ovpn,.conf,text/plain", id: "vpn-file", "aria-label": t("vpn_file") });
    file.addEventListener("change", async () => { const f = file.files[0]; if (!f) return; state.draft["imp-ovpn"] = await f.text(); if (!val("imp-name", "")) state.draft["imp-name"] = f.name.replace(/\.(ovpn|conf)$/i, ""); render(); });
    const imp = guard(async () => {
      const p = await api("POST", "vpn/profiles", { name: val("imp-name", ""), ovpn: val("imp-ovpn", ""), user: val("imp-user", ""), password: val("imp-pass", "") });
      clearDraft("imp-"); state.vpnOrder = null; toast(t("vpn_imported", p.name)); refresh();
    });
    const lab = (id, label, el) => h("div", {}, h("label", { for: id }, label), el);
    return h("div", {}, notes, status,
      panel(t("vpn_settings"), h("label", { class: "check" }, field("vpn-enabled", "checkbox", v.enabled), t("vpn_enable")), h("div", { class: "hint" }, t("vpn_enable_hint")),
        h("label", { class: "check" }, field("vpn-kill", "checkbox", !v.no_kill_switch), t("vpn_kill_set")), h("div", { class: "hint" }, t("vpn_kill_hint")),
        h("div", { class: "form2" }, lab("vpn-stable", t("vpn_stable"), field("vpn-stable", "number", v.stable_minutes, { min: 1, max: 1440 })), lab("vpn-stay", t("vpn_stay"), field("vpn-stay", "number", v.min_stay_minutes, { min: 1, max: 1440 }))),
        lab("vpn-targets", t("vpn_targets"), field("vpn-targets", "text", v.check_targets.join(" "), { spellcheck: "false" }))),
      h("div", { class: "panel" }, h("header", {}, t("vpn_profiles"), h("span", { class: "tag" }, list.length)), list.length
        ? h("table", {}, h("thead", {}, h("tr", {}, h("th", { class: "num" }, "#"), h("th", {}, t("name")), h("th", { class: "hide-s" }, t("server")), h("th", { class: "hide-s" }, t("vpn_user")), h("th", {}), h("th", {}))), h("tbody", {}, rows))
        : h("div", { class: "empty" }, t("vpn_none")), h("div", { class: "body hint" }, t("vpn_order_hint"))),
      h("div", { class: "row" }, h("button", { class: "btn primary", onclick: save }, t("save"))), h("br"),
      panel(t("vpn_import"), h("div", { class: "form2" }, lab("vpn-file", t("vpn_file"), file), lab("imp-name", t("name"), field("imp-name", "text", ""))),
        lab("imp-ovpn", t("vpn_text"), field("imp-ovpn", "textarea", "", { spellcheck: "false", placeholder: "client\nremote …" })),
        h("div", { class: "form2" }, lab("imp-user", t("vpn_user"), field("imp-user", "text", "", { autocomplete: "off", spellcheck: "false" })), lab("imp-pass", t("password"), field("imp-pass", "password", "", { autocomplete: "new-password" }))),
        h("div", { class: "row" }, h("span", { class: "hint grow" }, t("vpn_import_hint")), h("button", { class: "btn primary", onclick: imp }, t("vpn_import_go")))),
      h("div", { class: "panel" }, h("header", {}, t("vpn_events")), (st.events || []).length
        ? h("div", { class: "log" }, st.events.slice().reverse().map((e) => new Date(e.time).toLocaleString(lang) + "  " + e.text).join("\n"))
        : h("div", { class: "empty" }, t("vpn_noevents"))));
  },

  settings() {
    const s = state.data.settings;
    if (!s) return h("div", { class: "empty" }, "…");
    const f = (id, label, type, value, attrs) => h("div", {}, h("label", { for: "set-" + id }, label), field("set-" + id, type, value, attrs));
    const save = guard(async () => {
      // What this page did not change is taken from the settings as they are
      // now, not as they were when the page was opened.
      const s = await api("GET", "settings");
      const g = (id, fb) => val("set-" + id, fb);
      const out = Object.assign({}, s, {
        nick: g("nick", s.nick), tcp_port: Number(g("port", s.tcp_port)), upload_slots: Number(g("slots", s.upload_slots)), slot_speed_kb: Number(g("slotspeed", s.slot_speed_kb || 0)), session_mb: Number(g("session", s.session_mb || 0)), protection_off: !g("prot", !s.protection_off),
        upload_limit_kb: Number(g("limit", s.upload_limit_kb)), temp_dir: g("temp", s.temp_dir), incoming_dir: g("incoming", s.incoming_dir),
        server_met_url: String(g("met", s.server_met_url)).split(/\s+/).filter(Boolean).join("\n"), server_lists: (state.data.srvlists || []).filter((l) => g("sl-" + l.id, (s.server_lists || []).includes(l.id))).map((l) => l.id), allow_lan: g("lan", s.allow_lan), obfuscation: g("obf", s.obfuscation),
        udp_port: Number(g("udp", s.udp_port)), kad_disabled: !g("kad", !s.kad_disabled), nodes_dat_url: g("nodes", s.nodes_dat_url),
        dns_server: g("dns", s.dns_server), ipfilter_off: !g("ipf", !s.ipfilter_off), ipfilter_url: g("ipfurl", s.ipfilter_url), ipfilter_level: Number(g("ipflevel", s.ipfilter_level)), ipfilter_days: Number(g("ipfdays", s.ipfilter_days)),
        kad_nodes: String(g("kadnodes", (s.kad_nodes || []).join("\n"))).split(/\s+/).filter(Boolean),
        servers: String(g("servers", (s.servers || []).join("\n"))).split(/\s+/).filter(Boolean),
        arr: Object.assign({}, s.arr, { enabled: g("arr-on", s.arr.enabled), min_sources: Number(g("arr-src", s.arr.min_sources)), min_size_mb: Number(g("arr-size", s.arr.min_size_mb)),
          search_seconds: Number(g("arr-wait", s.arr.search_seconds)), stalled_hours: Number(g("arr-stall", s.arr.stalled_hours)), share_days: Number(g("arr-days", s.arr.share_days)), dir: g("arr-dir", s.arr.dir),
          discard_hours: Number(g("arr-discard", s.arr.discard_hours || 0)), apps: arrApps(g("arr-apps", (s.arr.apps || []).map((a) => a.url).join("\n"))) }),
      });
      const r = await api("PUT", "settings", out);
      state.data.settings = null; clearDraft("set-");
      toast(r.restart_needed ? t("saved_restart") : t("saved")); refresh();
    });
    // One program per line: its address, then its API key. Stored keys
    // never come to the page: a line without one keeps the key it has.
    const arrApps = (text) => String(text).split("\n").map((l) => l.trim().split(/\s+/)).filter((p) => p[0]).map((p) => ({ url: p[0], key: p[1] || "" }));
    const arrLines = () => arrApps(val("set-arr-apps", (s.arr.apps || []).map((a) => a.url).join("\n")));
    const arrSay = (a, r) => t(r.indexer && r.client ? "arr_app_linked" : "arr_app_ok", a.url, r.name, r.version);
    const arrEach = async (call) => {
      const out = [];
      for (const a of arrLines()) {
        try { out.push({ ok: true, text: arrSay(a, await call(a)) }); }
        catch (err) { out.push({ ok: false, text: err.message.includes(a.url) ? err.message : a.url + ": " + err.message }); }
      }
      state.arrTest = out; state.arrGivenUp = await api("GET", "arr/givenup");
    };
    const arrTest = guard(async () => { await arrEach((a) => api("POST", "arr/apps/test", a)); render(); });
    // Ties both ways: KMule is set in each program as indexer and download
    // client, and the program is kept here. The keys leave the page.
    const arrLink = guard(async () => {
      const own = val("set-arr-own", (desk ? desk.origin() : location.origin));
      await arrEach((a) => api("POST", "arr/apps/link", Object.assign({ own }, a)));
      delete state.draft["set-arr-apps"]; state.data.settings = null; refresh();
    });
    const pw = guard(async () => {
      await api("POST", "password", { old: val("pw-old", ""), new: val("pw-new", "") });
      clearDraft("pw-"); toast(t("password_changed")); render();
    });
    const panel = (title, ...kids) => h("div", { class: "panel" }, h("header", {}, title), h("div", { class: "body" }, kids));
    const ipf = state.ov && state.ov.ipfilter;
    const arr = s.arr || {};
    return h("div", {},
      panel(t("s_network"), h("div", { class: "form2" }, f("nick", t("nick"), "text", s.nick), f("port", t("tcp_port"), "number", s.tcp_port, { min: 1, max: 65535 })),
        h("div", { class: "form2" }, h("div", {}, h("label", { for: "set-obf" }, t("obfuscation")), choice("set-obf", s.obfuscation, [["on", t("obf_on")], ["required", t("obf_required")], ["off", t("obf_off")]]), h("div", { class: "hint" }, t("obf_hint")))),
        h("label", { class: "check" }, field("set-lan", "checkbox", s.allow_lan), t("allow_lan"))),
      panel(t("s_upload"), h("div", { class: "form2" }, f("slots", t("slots"), "number", s.upload_slots, { min: 0, max: 100 }), f("limit", t("limit"), "number", s.upload_limit_kb, { min: 0 })),
        h("div", { class: "form2" }, f("slotspeed", t("slot_speed"), "number", s.slot_speed_kb || 0, { min: 0 }), f("session", t("session_mb"), "number", s.session_mb || 0, { min: 0, max: 4096 })),
        h("div", { class: "hint" }, t("slots_hint"))),
      panel(t("protection"), h("label", { class: "check" }, field("set-prot", "checkbox", !s.protection_off), t("prot_on")), h("div", { class: "hint" }, t("prot_hint"))),
      panel(t("s_folders"), desk ? desk.folderNote() : null, h("div", { class: "form2" }, f("temp", t("temp_dir"), "text", s.temp_dir), f("incoming", t("incoming_dir"), "text", s.incoming_dir)), desk ? desk.folderTools() : null),
      panel(t("s_servers"), h("label", {}, t("srvlists")),
        (state.data.srvlists || []).map((l) => h("label", { class: "check" }, field("set-sl-" + l.id, "checkbox", (s.server_lists || []).includes(l.id)), l.name, h("span", { class: "hint" }, " · " + t(l.curated ? "srvlist_curated" : "srvlist_wide") + " · " + l.url))),
        h("div", { class: "hint" }, t("srvlists_hint")), f("met", t("server_met"), "textarea", s.server_met_url, { rows: 2, spellcheck: "false" }), f("servers", t("servers_extra"), "textarea", (s.servers || []).join("\n"))),
      panel("Kad", h("label", { class: "check" }, field("set-kad", "checkbox", !s.kad_disabled), t("kad_enabled")),
        h("div", { class: "form2" }, f("udp", t("udp_port"), "number", s.udp_port, { min: 1, max: 65535 }), f("nodes", t("nodes_dat"), "text", s.nodes_dat_url)),
        f("kadnodes", t("kad_nodes"), "textarea", (s.kad_nodes || []).join("\n"))),
      panel("DNS", f("dns", t("dns_server"), "text", s.dns_server, { placeholder: "192.168.1.2", spellcheck: "false" }), h("div", { class: "hint" }, t("dns_hint")),
        h("div", { class: "row" }, h("div", { class: "grow" }, field("dns-name", "text", "upd.emule-security.org", { "aria-label": t("dns_name"), spellcheck: "false" })),
          h("button", { class: "btn", onclick: guard(async () => { state.dnsTest = await api("POST", "dns/test", { name: val("dns-name", "upd.emule-security.org") }); render(); }) }, t("dns_test"))),
        state.dnsTest ? h("div", { class: "why " + (state.dnsTest.error || state.dnsTest.blocked ? "stop" : "good") },
          state.dnsTest.error ? t("dns_error", state.dnsTest.error) : state.dnsTest.blocked ? t("dns_blocked", state.dnsTest.server || t("dns_system"))
            : t("dns_ok", state.dnsTest.addresses.join(", "), state.dnsTest.server || t("dns_system"), state.dnsTest.millis)) : null),
      panel(t("ipfilter"), h("label", { class: "check" }, field("set-ipf", "checkbox", !s.ipfilter_off), t("ipf_enabled")),
        f("ipfurl", t("ipf_url"), "text", s.ipfilter_url),
        h("div", { class: "form2" }, f("ipflevel", t("ipf_level"), "number", s.ipfilter_level, { min: 1, max: 255 }), f("ipfdays", t("ipf_days"), "number", s.ipfilter_days, { min: 1, max: 365 })),
        ipf ? h("div", { class: "row" }, h("span", { class: "hint grow" },
          ipf.updating ? t("ipf_updating") : ipf.ranges ? t("ipf_state", ipf.ranges, ipf.blocked, new Date(ipf.updated).toLocaleString(lang)) : t("ipf_empty"),
          ipf.error ? h("div", { class: "why stop" }, t("ipf_error", ipf.error)) : null),
          h("button", { class: "btn small", disabled: ipf.updating, onclick: guard(async () => { await api("POST", "ipfilter/update"); toast(t("ipf_started")); refresh(); }) }, t("ipf_update"))) : null),
      panel(t("s_arr"), h("label", { class: "check" }, field("set-arr-on", "checkbox", arr.enabled), t("arr_enabled")), h("div", { class: "hint" }, t("arr_hint")),
        arr.enabled && arr.key ? [
          h("div", { class: "form2" }, h("div", {}, h("label", { for: "arr-url" }, t("arr_indexer")), h("input", { id: "arr-url", type: "text", readonly: true, value: (desk ? desk.origin() : location.origin) + "/arr/torznab", onfocus: (e) => e.target.select() })),
            h("div", {}, h("label", { for: "arr-key" }, t("arr_key")), h("div", { class: "row" }, h("div", { class: "grow" }, h("input", { id: "arr-key", type: "text", readonly: true, spellcheck: "false", value: arr.key, onfocus: (e) => e.target.select() })),
              h("button", { class: "btn small", onclick: guard(async () => { await api("POST", "arr/key"); state.data.settings = null; toast(t("arr_newkey_done")); refresh(); }) }, t("arr_newkey"))))),
          h("div", { class: "hint" }, t("arr_client", "/arr/qbit"))] : arr.enabled ? h("div", { class: "hint" }, t("arr_save_first")) : null,
        h("div", { class: "form2" }, f("arr-src", t("arr_min_sources"), "number", arr.min_sources, { min: 0, max: 1000 }), f("arr-size", t("arr_min_size"), "number", arr.min_size_mb, { min: 0 })),
        h("div", { class: "form2" }, f("arr-wait", t("arr_search_seconds"), "number", arr.search_seconds, { min: 0, max: 60 }), f("arr-stall", t("arr_stalled"), "number", arr.stalled_hours, { min: -1 })),
        h("div", { class: "form2" }, f("arr-days", t("arr_share_days"), "number", arr.share_days, { min: 0, max: 3650 }), f("arr-dir", t("arr_dir"), "text", arr.dir, { spellcheck: "false" })),
        f("arr-discard", t("arr_discard"), "number", arr.discard_hours || 0, { min: 0 }),
        f("arr-own", t("arr_own"), "text", desk ? desk.origin() : location.origin, { spellcheck: "false" }),
        f("arr-apps", t("arr_apps"), "textarea", (arr.apps || []).map((a) => a.url).join("\n"), { rows: 5, spellcheck: "false", autocomplete: "off", placeholder: "http://sonarr:8989 …" }),
        h("div", { class: "row" }, h("span", { class: "hint grow" }, t("arr_apps_hint")), h("button", { class: "btn small", onclick: arrTest }, t("arr_apps_test")), h("button", { class: "btn small", disabled: !(arr.enabled && arr.key), onclick: arrLink }, t("arr_link"))),
        (state.arrTest || []).map((r) => h("div", { class: "why " + (r.ok ? "good" : "stop") }, r.text)),
        (state.arrGivenUp || []).length ? h("div", { class: "hint" }, t("arr_givenup"), (state.arrGivenUp || []).slice(0, 8).map((g) => h("div", {}, new Date(g.at * 1000).toLocaleString(lang) + " · " + g.app + " · " + g.name))) : null),
      h("div", { class: "row" }, h("button", { class: "btn primary", onclick: save }, t("save"))), h("br"),
      state.about && state.about.fingerprint ? panel("HTTPS", h("div", {}, t("https_text")), h("code", { class: "fprint" }, state.about.fingerprint), h("div", { class: "hint" }, t("https_hint"))) : null,
      panel(t("change_password"), desk && desk.local() ? h("div", { class: "hint" }, t("desk_pw_hint")) : null, h("div", { class: "form2" },
        desk && desk.local() ? null : h("div", {}, h("label", { for: "pw-old" }, t("password_old")), field("pw-old", "password", "", { autocomplete: "current-password" })),
        h("div", {}, h("label", { for: "pw-new" }, t("password_new")), field("pw-new", "password", "", { autocomplete: "new-password" }))),
        h("br"), h("button", { class: "btn", onclick: pw }, t("change_password"))));
  },

  log() {
    const lines = state.data.log || [];
    return h("div", { class: "panel" }, h("div", { class: "log" }, lines.slice().reverse().join("\n")));
  },
};

window.addEventListener("hashchange", () => { const tab = location.hash.slice(1); if (TABS.includes(tab) && tab !== state.tab) go(tab); });
if (!TABS.includes(state.tab)) state.tab = "overview";
if (desk) desk.attach(VIEWS);
boot().catch((e) => (desk && desk.failed(e)) || toast(e.message, true));
