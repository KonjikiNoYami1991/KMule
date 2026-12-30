"use strict";
// KMule web interface. Plain JavaScript, no build step. Everything that
// comes from the network (file names, server messages) is inserted as text,
// never as HTML.

let lang = localStorage.getItem("kmule-lang") || (navigator.language.startsWith("it") ? "it" : "en");
const t = (key, ...args) => (TEXTS[lang][key] || TEXTS.en[key] || key).replace(/\{(\d)\}/g, (_, i) => args[i]);

function h(tag, attrs, ...kids) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (k === "class") el.className = v;
    else if (k.startsWith("on")) el.addEventListener(k.slice(2), v);
    else if (v === true) el.setAttribute(k, "");
    else if (v !== false && v != null) el.setAttribute(k, v);
  }
  for (const kid of kids.flat()) if (kid != null && kid !== false) el.append(kid.nodeType ? kid : String(kid));
  return el;
}

async function api(method, path, body) {
  const res = await fetch("/api/" + path, {
    method, headers: { "Content-Type": "application/json", "X-KMule": "1" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const data = await res.json().catch(() => ({}));
  if (res.status === 401 && state.view === "app") { state.view = "login"; render(); }
  if (!res.ok) throw new Error(data.error || res.statusText);
  return data;
}

function toast(msg, bad) {
  const el = h("div", { class: "toast" + (bad ? " bad" : "") }, msg);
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
const TABS = ["overview", "downloads", "search", "sharing", "vpn", "settings", "log"];

async function boot() {
  const s = await api("GET", "state");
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
    if (setup) await api("POST", "setup", { code: code.value, password: pass.value });
    else await api("POST", "login", { password: pass.value });
    state.view = "app"; render(); refresh();
  });
  return h("div", { class: "center" }, h("form", { class: "auth", onsubmit: submit },
    h("div", { class: "brand" }, h("img", { src: "icon.svg", alt: "" }), "KMule"),
    setup ? h("p", {}, t("setup_text")) : null,
    setup ? [h("label", { for: "code" }, t("setup_code")), code] : null,
    h("label", { for: "pass" }, setup ? t("password_new") : t("password")), pass,
    h("button", { class: "btn primary" }, setup ? t("start") : t("login"))));
}

// ---------- shell ----------
function render() {
  const app = document.getElementById("app");
  document.documentElement.lang = lang;
  if (state.view === "loading") return app.replaceChildren();
  if (state.view !== "app") return app.replaceChildren(authView(state.view === "setup"));
  const ov = state.ov;
  const counts = { downloads: ov && ov.downloads, sharing: ov && ov.shared_files };
  const side = h("aside", { class: "side" },
    h("div", { class: "brand" }, h("img", { src: "icon.svg", alt: "" }), "KMule"),
    TABS.map((id) => h("button", { class: "nav" + (state.tab === id ? " on" : ""), onclick: () => go(id) },
      t(id === "downloads" ? "transfers" : id), counts[id] ? h("span", { class: "count" }, counts[id]) : null)),
    h("div", { class: "foot" },
      h("button", { class: "linkbtn", onclick: () => { lang = lang === "it" ? "en" : "it"; localStorage.setItem("kmule-lang", lang); render(); } }, t("language")),
      h("button", { class: "linkbtn", onclick: guard(async () => { await api("POST", "logout"); state.view = "login"; render(); }) }, t("logout")),
      ov ? "KMule " + ov.version : ""));
  const srv = ov ? ov.server : null;
  const seg = (label, kind, value) => h("span", { class: "seg" }, h("b", {}, label), kind ? h("i", { class: "dot " + kind }) : null, value);
  const kad = ov ? ov.kad : null;
  const top = h("div", { class: "top" }, h("h1", {}, t(state.tab === "downloads" ? "transfers" : state.tab)), !ov ? null : h("div", { class: "statusbar" },
    srv.connected ? seg("eD2K", srv.high_id ? "ok" : "warn", (srv.name || srv.address) + " · " + (srv.high_id ? t("high_id") : t("low_id")))
      : seg("eD2K", "bad", srv.trying ? t("connecting_to", srv.trying) : t("offline")),
    !kad.running ? seg("Kad", "", t("kad_off")) : !kad.verified ? seg("Kad", "bad", t("kad_connecting"))
      : seg("Kad", kad.firewalled ? "warn" : "ok", (kad.firewalled ? t("kad_firewalled") : t("kad_open")) + " · " + t("kad_contacts", kad.verified)),
    !ov.vpn.enabled ? null : seg("VPN", ov.vpn.state === "up" ? "ok" : ov.vpn.state === "connecting" ? "warn" : "bad", ov.vpn.state === "up" ? ov.vpn.name : t("vs_" + ov.vpn.state)),
    seg("↓", "", rate(ov.download_speed)), seg("↑", "", rate(ov.upload_speed)), seg(t("peers"), "", ov.peers)));
  const keep = document.activeElement && document.activeElement.id;
  const pos = keep && document.activeElement.selectionStart;
  app.replaceChildren(h("div", { class: "shell" }, side, h("main", { class: "main" }, top, VIEWS[state.tab]())));
  measure();
  if (keep) { const el = document.getElementById(keep); if (el) { el.focus(); try { el.setSelectionRange(pos, pos); } catch (_) {} } }
}

function go(tab) { state.tab = tab; location.hash = tab; render(); refresh(); }

async function refresh() {
  if (state.view !== "app") return;
  try {
    state.ov = await api("GET", "overview");
    const tab = state.tab;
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
  } catch (e) { /* shown on the next successful refresh */ }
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
    else if (!srv.high_id) note("warn", t("p_lowid", ov.tcp_port), t("p_lowid_text", ov.tcp_port), reconnect);
    const s = state.data.settings || {};
    if (!ov.temp_ok) note("bad", t("p_temp"), t("p_folder_text", s.temp_dir || t("temp")));
    if (!ov.incoming_ok) note("bad", t("p_incoming"), t("p_folder_text", s.incoming_dir || t("incoming")));
    const low = 2 * 1024 ** 3;
    if (ov.temp_ok && ov.temp_free >= 0 && ov.temp_free < low) note("warn", t("p_space", t("temp")), bytes(ov.temp_free));
    const folders = (state.data.shared || {}).folders || [];
    if (folders.some((f) => f.problem || f.unreadable)) note("warn", t("p_share"), t("p_share_text"), h("button", { class: "btn small", onclick: () => go("sharing") }, t("sharing")));
    if (!notes.length) note("ok", t("all_good"), t("all_good_text"));
    const card = (title, big, sub) => h("div", { class: "card" }, h("h3", {}, title), h("div", { class: "big" }, big), h("div", { class: "sub" }, sub));
    return h("div", {}, notes, h("div", { class: "grid" },
      card(t("server"), srv.connected ? (srv.high_id ? t("high_id") : t("low_id")) : t("offline"),
        srv.connected ? (srv.name || srv.address) + " · " + t("users", srv.users.toLocaleString()) : (srv.trying ? t("connecting_to", srv.trying) : "")),
      card("Kad", !ov.kad.running ? t("kad_off") : !ov.kad.verified ? t("kad_connecting") : ov.kad.firewalled ? t("kad_firewalled") : t("kad_open"),
        ov.kad.running ? t("kad_contacts", ov.kad.verified) + " · " + t("kad_indexed", ov.kad.indexed) : ""),
      card(t("download"), rate(ov.download_speed), t("files_n", ov.downloads)),
      card(t("upload"), rate(ov.upload_speed), t("total_uploaded", bytes(ov.uploaded))),
      card(t("upload_slots"), ov.upload_active + " / " + ov.upload_slots, t("in_queue", ov.upload_queue)),
      card(t("sharing"), ov.shared_files, ov.scanning ? t("scanning") : t("peers") + ": " + ov.peers),
      card(t("ipfilter"), !ov.ipfilter.enabled ? t("kad_off") : ov.ipfilter.updating ? t("ipf_updating") : ov.ipfilter.ranges ? t("ipf_ranges", ov.ipfilter.ranges.toLocaleString(lang)) : t("ipf_empty_short"), ov.ipfilter.enabled ? t("ipf_blocked", ov.ipfilter.blocked.toLocaleString(lang)) : ""),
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
    const adder = h("div", { class: "panel" }, h("div", { class: "body row" },
      h("div", { class: "grow" }, field("links", "text", "", { placeholder: t("add_links") + "  ed2k://|file|…", spellcheck: "false" })),
      h("button", { class: "btn primary", onclick: add }, t("add"))));
    if (!list) return adder;
    const subs = [["down", t("downloads"), list.length], ["up", t("uploads"), tr.uploads.length + " / " + tr.slots], ["queue", t("up_queue"), tr.queue.length], ["clients", t("clients"), tr.clients.length]];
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
      return h("div", {}, subnav, table([so.th("rank", "#", "num"), so.th("name", t("client")), so.th("file", t("file")), so.th("seconds", t("waiting"), "num"), so.th("online", t("connection"), "hide-s"), so.th("address", t("address"), "hide-s")],
        so.apply(tr.queue).map((u) => h("tr", {}, h("td", { class: "num" }, u.rank), h("td", {}, who(u)), h("td", {}, u.file), h("td", { class: "num" }, dur(u.seconds)), h("td", { class: "hide-s" }, u.online ? t("conn_open") : t("conn_closed")), h("td", { class: "mono hide-s" }, u.address))), t("no_queue")));
    }
    if (state.sub === "clients") {
      const so = sorter("clients", "name", 1);
      return h("div", {}, subnav, table([so.th("name", t("client")), so.th("address", t("address")), so.th("incoming", t("direction"), "hide-s"), so.th("obfuscated", t("obf_short"), "hide-s"), so.th("download", "↓ " + t("file")), so.th("upload", "↑ " + t("file")), so.th("seconds", t("time"), "num hide-s")],
        so.apply(tr.clients).map((c) => h("tr", {}, h("td", {}, who(c)), h("td", { class: "mono" }, c.address), h("td", { class: "hide-s" }, c.incoming ? t("dir_in") : t("dir_out")), h("td", { class: "hide-s" }, c.obfuscated ? t("yes") : t("no")),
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
    const act = (d, action, value) => guard(async () => {
      if (action === "remove") { if (!confirm(t("remove_confirm"))) return; await api("DELETE", "downloads/" + d.hash); }
      else await api("POST", "downloads/" + d.hash + "/" + action, value === undefined ? undefined : { value });
      refresh();
    });
    const cats = [...new Set(list.map((d) => d.category).filter(Boolean))].sort();
    if (state.cat && state.cat !== "-" && !cats.includes(state.cat)) state.cat = "";
    const catnav = !cats.length ? null : h("div", { class: "chips" }, [["", t("cat_all"), list.length]].concat(cats.map((c) => [c, c, list.filter((d) => d.category === c).length]), [["-", t("cat_none"), list.filter((d) => !d.category).length]])
      .map(([id, label, n]) => h("button", { class: "chip" + (state.cat === id ? " on" : ""), onclick: () => { state.cat = id; render(); } }, label, h("span", { class: "n" }, n))));
    const shown = list.filter((d) => !state.cat || (state.cat === "-" ? !d.category : d.category === state.cat));
    const prio = { low: 0, normal: 1, high: 2 };
    const so = sorter("downloads", "name", 1);
    const sorted = so.apply(shown, (d, k) => k === "progress" ? (d.size ? d.done / d.size : 0) : k === "rank" ? (d.best_rank || 1e9) : k === "priority" ? prio[d.priority] : k === "name" ? d.name.toLowerCase() : d[k]);
    const makeRow = (d) => {
      const [kind, text] = why(d), pct = d.size ? (100 * d.done / d.size) : 0, open = !!state.open[d.hash];
      const row = h("tr", { class: "vrow" + (open ? " open" : "") },
        h("td", {}, h("button", { class: "name expand", title: d.name, "aria-expanded": open ? "true" : "false", onclick: () => { state.open[d.hash] = !open; render(); refresh(); } }, h("span", { class: "caret" }, open ? "▾" : "▸"), h("span", { class: "clip" }, d.name), d.category ? h("span", { class: "tag" }, d.category) : null),
          h("div", { class: "why " + kind }, text), partBar(d.map, pct)),
        h("td", { class: "num hide-s" }, bytes(d.size)),
        h("td", { class: "num" }, pct.toFixed(1) + "%", h("div", { class: "why hide-s" }, bytes(d.done))),
        h("td", { class: "num hide-s" }, d.speed ? rate(d.speed) : "—"),
        h("td", { class: "num hide-s" }, d.transferring + " / " + d.sources),
        h("td", { class: "num hide-s" }, d.best_rank || "—"),
        h("td", { class: "hide-s" }, h("span", { class: "prio " + d.priority }, t("prio_" + d.priority))),
        h("td", {}, h("div", { class: "actions" },
          h("button", { class: "btn small", onclick: act(d, d.paused ? "resume" : "pause") }, d.paused ? t("resume") : t("pause")),
          h("button", { class: "btn small danger", onclick: act(d, "remove") }, t("remove")))));
      return open ? [row, h("tr", { class: "detail", "data-x": d.hash }, h("td", { colspan: 8 }, detail(d)))] : [row];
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
        kv(t("added_on"), x ? new Date(x.added).toLocaleString(lang) : "…"), kv("eD2K", h("span", { class: "row tight" }, h("code", {}, d.hash), h("button", { class: "btn small", onclick: guard(async () => { await navigator.clipboard.writeText(d.link); toast(t("copied")); }) }, t("copy_link")))));
      if (!x) return h("div", { class: "dbox" }, head, legend);
      const so2 = sorter("src", "", 1), srcs = state.sort.src ? so2.apply(x.source_list) : x.source_list;
      const stateText = (s) => s.state === "queued" && s.rank ? t("st_queued_n", s.rank) : t("st_" + s.state) + (s.next_try > 0 && s.state !== "queued" ? " · " + t("retry_in", dur(s.next_try)) : "");
      const stateKind = { transferring: "good", queued: "wait", asking: "wait", connecting: "wait", failed: "stop", low_id: "stop" };
      const srcRows = srcs.slice(0, 300).map((s) => h("tr", {},
        h("td", {}, h("div", { class: "name" }, s.name || "—"), h("div", { class: "why" }, s.software || "")),
        h("td", { class: "mono hide-s" }, s.address, s.obfuscated ? h("span", { class: "tag" }, t("obf_short")) : null),
        h("td", { class: "hide-s" }, { server: "eD2K", kad: "Kad", link: t("or_link") }[s.origin] || s.origin),
        h("td", {}, h("span", { class: "why " + (stateKind[s.state] || "") }, stateText(s))),
        h("td", { class: "num hide-s" }, s.parts < 0 ? "?" : s.parts + " / " + x.parts, s.parts >= 0 ? h("div", { class: "why" }, t("needed_n", s.needed)) : null),
        h("td", { class: "num" }, s.speed ? rate(s.speed) : "—"),
        h("td", { class: "num hide-s" }, s.received ? bytes(s.received) : "—")));
      return h("div", { class: "dbox" }, head, legend, x.source_list.length
        ? h("table", { class: "inner" }, h("thead", {}, h("tr", {}, so2.th("name", t("client")), so2.th("address", t("address"), "hide-s"), so2.th("origin", t("origin"), "hide-s"), so2.th("state", t("state")), so2.th("parts", t("parts"), "num hide-s"), so2.th("speed", t("speed"), "num"), so2.th("received", t("received"), "num hide-s"))), h("tbody", {}, srcRows))
        : h("div", { class: "empty" }, t("no_sources_yet")));
    };
    return h("div", {}, adder, subnav, catnav, h("datalist", { id: "cats" }, cats.map((c) => h("option", { value: c }))), h("div", { class: "panel" }, list.length
      ? h("table", { class: "vt" }, h("thead", {}, h("tr", {}, so.th("name", t("name")), so.th("size", t("size"), "num hide-s"), so.th("progress", t("progress"), "num"), so.th("speed", t("speed"), "num hide-s"), so.th("sources", t("sources"), "num hide-s"), so.th("rank", t("queue_rank"), "num hide-s"), so.th("priority", t("priority"), "hide-s"), h("th", {}))), vrows("downloads", sorted, 62, makeRow, (d) => d.hash))
      : h("div", { class: "empty" }, t("no_downloads"))));
  },

  search() {
    const all = state.data.search || [], ov = state.ov;
    const srvOn = ov && ov.server.connected, kadOn = ov && ov.kad.verified > 0, online = srvOn || kadOn;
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
        lab("q-method", t("method"), choice("q-method", "auto", [["auto", t("m_auto")], ["server", t("m_server")], ["kad", "Kad"]])),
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
        h("td", {}, h("div", { class: "name", title: r.name }, r.name, r.state ? h("span", { class: "tag " + r.state }, t("rs_" + r.state)) : null)),
        h("td", { class: "hide-s" }, r.type ? t("k_" + r.type) : "—"),
        h("td", { class: "hide-s" }, { ed2k: "eD2K", kad: "Kad", both: "eD2K + Kad" }[r.network]),
        h("td", { class: "num" }, bytes(r.size)),
        h("td", { class: "num" }, r.sources, h("div", { class: "avail " + (r.sources >= 10 ? "hi" : r.sources >= 3 ? "mid" : "lo") }, av)),
        h("td", { class: "num hide-s" }, r.complete || "—"),
        h("td", {}, h("div", { class: "actions" }, h("button", { class: "btn small primary", disabled: !!r.state, onclick: get(r) }, t("get")))));
    };
    const used = [s.server ? "eD2K" : null, s.kad ? "Kad" : null].filter(Boolean).join(" + ");
    const head = h("header", { class: "split" }, h("span", {}, t("search_for", s.query), h("span", { class: "tag" }, within.length), h("span", { class: "tag" }, used), s.type ? h("span", { class: "tag" }, t("k_" + s.type)) : null, s.hidden ? h("span", { class: "tag" }, t("hidden_n", s.hidden)) : null),
      field("q-in", "text", "", { placeholder: t("filter_results"), "aria-label": t("filter_results") }));
    return h("div", {}, form, tabs, h("div", { class: "panel" }, head, sortedRes.length
      ? h("table", { class: "vt" }, h("thead", {}, h("tr", {}, so.th("name", t("name")), so.th("type", t("type"), "hide-s"), so.th("network", t("network"), "hide-s"), so.th("size", t("size"), "num"), so.th("sources", t("availability"), "num"), so.th("complete", t("complete"), "num hide-s"), h("th", {}))), vrows("search", sortedRes, 33, makeRes))
      : h("div", { class: "empty" }, t("search_none"))));
  },

  sharing() {
    const data = state.data.shared, set = state.data.settings;
    if (!data || !set) return h("div", { class: "empty" }, "…");
    const saveShares = guard(async (shares) => {
      await api("PUT", "settings", Object.assign({}, set, { shares }));
      state.data.settings = null; clearDraft("share-"); refresh();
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
        h("td", {}, h("div", { class: "actions" }, f.builtin ? null : h("button", { class: "btn small danger", onclick: () => saveShares(set.shares.filter((s) => s.path !== f.path)) }, t("remove")))));
    });
    const addForm = h("div", { class: "body" }, h("label", { for: "share-path" }, t("folder_path")), h("div", { class: "row" },
      h("div", { class: "grow" }, field("share-path", "text", "", { placeholder: "/srv/…", spellcheck: "false" })),
      h("label", { class: "check" }, field("share-rec", "checkbox", true), t("with_subfolders")),
      h("button", { class: "btn primary", onclick: () => { const p = (val("share-path", "") || "").trim(); if (p) saveShares(set.shares.concat([{ path: p, recursive: val("share-rec", true) }])); } }, t("add_folder"))));
    const copy = (f) => guard(async () => { await navigator.clipboard.writeText(f.link); toast(t("copied")); });
    const so = sorter("shared", "name", 1);
    const files = so.apply(data.files), makeFile = (f) => h("tr", { class: "vrow" }, h("td", {}, h("div", { class: "name", title: f.name }, f.name), h("div", { class: "why", title: f.path }, f.path)),
      h("td", { class: "num" }, bytes(f.size)), h("td", { class: "num hide-s" }, bytes(f.uploaded)), h("td", { class: "num hide-s" }, f.requests),
      h("td", {}, h("div", { class: "actions" }, h("button", { class: "btn small", onclick: copy(f) }, t("copy_link")))));
    return h("div", {},
      h("div", { class: "panel" }, h("header", {}, t("shared_folders"), state.ov && state.ov.scanning ? h("span", { class: "tag" }, t("scanning")) : null), h("table", {}, h("tbody", {}, folders)), addForm),
      h("div", { class: "panel" }, h("header", {}, t("shared_files"), h("span", { class: "tag" }, data.files.length)), files.length
        ? h("table", { class: "vt" }, h("thead", {}, h("tr", {}, so.th("name", t("name")), so.th("size", t("size"), "num"), so.th("uploaded", t("uploaded"), "num hide-s"), so.th("requests", t("requests"), "num hide-s"), h("th", {}))), vrows("shared", files, 48, makeFile))
        : h("div", { class: "empty" }, t("no_shared"))));
  },

  vpn() {
    const v = state.data.vpn;
    if (!v) return h("div", { class: "empty" }, "…");
    const st = v.status, name = (id) => (v.profiles.find((p) => p.id === id) || {}).name || "—";
    const panel = (title, ...kids) => h("div", { class: "panel" }, h("header", {}, title), h("div", { class: "body" }, kids));
    const order = state.vpnOrder && state.vpnOrder.length === v.profiles.length && state.vpnOrder.every((id) => v.profiles.some((p) => p.id === id)) ? state.vpnOrder : v.profiles.map((p) => p.id);
    const list = order.map((id) => v.profiles.find((p) => p.id === id));
    const save = guard(async () => {
      const on = {}; for (const p of v.profiles) on[p.id] = val("vpn-on-" + p.id, p.enabled);
      await api("PUT", "vpn", { enabled: val("vpn-enabled", v.enabled), stable_minutes: Number(val("vpn-stable", v.stable_minutes)), min_stay_minutes: Number(val("vpn-stay", v.min_stay_minutes)),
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
      kv(t("vpn_tunip"), st.tun_ip || "—"), kv("DNS", (st.dns || []).join(", ") || "—"), kv(t("vpn_kill"), st.kill_switch ? t("vpn_kill_on") : t("vpn_kill_off"))),
      ret ? h("div", { class: "row" }, h("span", { class: "hint grow" }, ret), h("button", { class: "btn small", onclick: guard(async () => { await api("POST", "vpn/return"); toast(t("vpn_return_asked")); }) }, t("vpn_return_now"))) : null));
    const rows = list.map((p, i) => h("tr", {},
      h("td", { class: "num" }, i + 1), h("td", {}, h("div", { class: "name" }, p.name, i === list.findIndex((x) => val("vpn-on-" + x.id, x.enabled)) ? h("span", { class: "tag" }, t("vpn_primary")) : null, st.active === p.id && st.state === "up" ? h("span", { class: "tag shared" }, t("vpn_inuse")) : null),
        (p.dropped || []).length ? h("div", { class: "why" }, t("vpn_dropped", p.dropped.join(", "))) : null),
      h("td", { class: "mono hide-s" }, p.remotes[0].host + ":" + p.remotes[0].port + " " + p.remotes[0].proto + (p.remotes.length > 1 ? " +" + (p.remotes.length - 1) : "")),
      h("td", { class: "hide-s" }, p.user || "—"),
      h("td", {}, h("label", { class: "check" }, field("vpn-on-" + p.id, "checkbox", p.enabled), t("vpn_use"))),
      h("td", {}, h("div", { class: "actions" }, h("button", { class: "btn small", title: t("vpn_up"), "aria-label": t("vpn_up"), disabled: i === 0, onclick: move(i, -1) }, "▲"), h("button", { class: "btn small", title: t("vpn_down"), "aria-label": t("vpn_down"), disabled: i === list.length - 1, onclick: move(i, 1) }, "▼"),
        h("button", { class: "btn small danger", onclick: guard(async () => { if (!confirm(t("vpn_remove_confirm", p.name))) return; await api("DELETE", "vpn/profiles/" + p.id); state.vpnOrder = null; refresh(); }) }, t("remove"))))));
    const file = h("input", { type: "file", accept: ".ovpn,.conf,text/plain", id: "vpn-file", "aria-label": t("vpn_file") });
    file.addEventListener("change", async () => { const f = file.files[0]; if (!f) return; state.draft["imp-ovpn"] = await f.text(); if (!val("imp-name", "")) state.draft["imp-name"] = f.name.replace(/\.(ovpn|conf)$/i, ""); render(); });
    const imp = guard(async () => {
      const p = await api("POST", "vpn/profiles", { name: val("imp-name", ""), ovpn: val("imp-ovpn", ""), user: val("imp-user", ""), password: val("imp-pass", "") });
      clearDraft("imp-"); state.vpnOrder = null; toast(t("vpn_imported", p.name)); refresh();
    });
    const lab = (id, label, el) => h("div", {}, h("label", { for: id }, label), el);
    return h("div", {}, notes, status,
      panel(t("vpn_settings"), h("label", { class: "check" }, field("vpn-enabled", "checkbox", v.enabled), t("vpn_enable")), h("div", { class: "hint" }, t("vpn_enable_hint")),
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
      const g = (id, fb) => val("set-" + id, fb);
      const out = Object.assign({}, s, {
        nick: g("nick", s.nick), tcp_port: Number(g("port", s.tcp_port)), upload_slots: Number(g("slots", s.upload_slots)),
        upload_limit_kb: Number(g("limit", s.upload_limit_kb)), temp_dir: g("temp", s.temp_dir), incoming_dir: g("incoming", s.incoming_dir),
        server_met_url: g("met", s.server_met_url), allow_lan: g("lan", s.allow_lan), obfuscation: g("obf", s.obfuscation),
        udp_port: Number(g("udp", s.udp_port)), kad_disabled: !g("kad", !s.kad_disabled), nodes_dat_url: g("nodes", s.nodes_dat_url),
        dns_server: g("dns", s.dns_server), ipfilter_off: !g("ipf", !s.ipfilter_off), ipfilter_url: g("ipfurl", s.ipfilter_url), ipfilter_level: Number(g("ipflevel", s.ipfilter_level)), ipfilter_days: Number(g("ipfdays", s.ipfilter_days)),
        kad_nodes: String(g("kadnodes", (s.kad_nodes || []).join("\n"))).split(/\s+/).filter(Boolean),
        servers: String(g("servers", (s.servers || []).join("\n"))).split(/\s+/).filter(Boolean),
      });
      const r = await api("PUT", "settings", out);
      state.data.settings = null; clearDraft("set-");
      toast(r.restart_needed ? t("saved_restart") : t("saved")); refresh();
    });
    const pw = guard(async () => {
      await api("POST", "password", { old: val("pw-old", ""), new: val("pw-new", "") });
      clearDraft("pw-"); toast(t("password_changed")); render();
    });
    const panel = (title, ...kids) => h("div", { class: "panel" }, h("header", {}, title), h("div", { class: "body" }, kids));
    const ipf = state.ov && state.ov.ipfilter;
    return h("div", {},
      panel(t("s_network"), h("div", { class: "form2" }, f("nick", t("nick"), "text", s.nick), f("port", t("tcp_port"), "number", s.tcp_port, { min: 1, max: 65535 })),
        h("div", { class: "form2" }, h("div", {}, h("label", { for: "set-obf" }, t("obfuscation")), choice("set-obf", s.obfuscation, [["on", t("obf_on")], ["required", t("obf_required")], ["off", t("obf_off")]]), h("div", { class: "hint" }, t("obf_hint")))),
        h("label", { class: "check" }, field("set-lan", "checkbox", s.allow_lan), t("allow_lan"))),
      panel(t("s_upload"), h("div", { class: "form2" }, f("slots", t("slots"), "number", s.upload_slots, { min: 1, max: 100 }), f("limit", t("limit"), "number", s.upload_limit_kb, { min: 0 }))),
      panel(t("s_folders"), h("div", { class: "form2" }, f("temp", t("temp_dir"), "text", s.temp_dir), f("incoming", t("incoming_dir"), "text", s.incoming_dir))),
      panel(t("s_servers"), f("met", t("server_met"), "text", s.server_met_url), f("servers", t("servers_extra"), "textarea", (s.servers || []).join("\n"))),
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
          ipf.updating ? t("ipf_updating") : ipf.ranges ? t("ipf_state", ipf.ranges.toLocaleString(lang), ipf.blocked.toLocaleString(lang), new Date(ipf.updated).toLocaleString(lang)) : t("ipf_empty"),
          ipf.error ? h("div", { class: "why stop" }, t("ipf_error", ipf.error)) : null),
          h("button", { class: "btn small", disabled: ipf.updating, onclick: guard(async () => { await api("POST", "ipfilter/update"); toast(t("ipf_started")); refresh(); }) }, t("ipf_update"))) : null),
      h("div", { class: "row" }, h("button", { class: "btn primary", onclick: save }, t("save"))), h("br"),
      panel(t("change_password"), h("div", { class: "form2" },
        h("div", {}, h("label", { for: "pw-old" }, t("password_old")), field("pw-old", "password", "", { autocomplete: "current-password" })),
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
boot().catch((e) => toast(e.message, true));
