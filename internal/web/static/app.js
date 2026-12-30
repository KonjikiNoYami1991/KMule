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

const state = { view: "loading", tab: location.hash.slice(1) || "overview", ov: null, data: {}, draft: {} };
const TABS = ["overview", "downloads", "search", "sharing", "settings", "log"];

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
      t(id), counts[id] ? h("span", { class: "count" }, counts[id]) : null)),
    h("div", { class: "foot" },
      h("button", { class: "linkbtn", onclick: () => { lang = lang === "it" ? "en" : "it"; localStorage.setItem("kmule-lang", lang); render(); } }, t("language")),
      h("button", { class: "linkbtn", onclick: guard(async () => { await api("POST", "logout"); state.view = "login"; render(); }) }, t("logout")),
      ov ? "KMule " + ov.version : ""));
  const srv = ov ? ov.server : null;
  const seg = (label, kind, value) => h("span", { class: "seg" }, h("b", {}, label), kind ? h("i", { class: "dot " + kind }) : null, value);
  const kad = ov ? ov.kad : null;
  const top = h("div", { class: "top" }, h("h1", {}, t(state.tab)), !ov ? null : h("div", { class: "statusbar" },
    srv.connected ? seg("eD2K", srv.high_id ? "ok" : "warn", (srv.name || srv.address) + " · " + (srv.high_id ? t("high_id") : t("low_id")))
      : seg("eD2K", "bad", srv.trying ? t("connecting_to", srv.trying) : t("offline")),
    !kad.running ? seg("Kad", "", t("kad_off")) : !kad.verified ? seg("Kad", "bad", t("kad_connecting"))
      : seg("Kad", kad.firewalled ? "warn" : "ok", (kad.firewalled ? t("kad_firewalled") : t("kad_open")) + " · " + t("kad_contacts", kad.verified)),
    seg("↓", "", rate(ov.download_speed)), seg("↑", "", rate(ov.upload_speed)), seg(t("peers"), "", ov.peers)));
  const keep = document.activeElement && document.activeElement.id;
  const pos = keep && document.activeElement.selectionStart;
  app.replaceChildren(h("div", { class: "shell" }, side, h("main", { class: "main" }, top, VIEWS[state.tab]())));
  if (keep) { const el = document.getElementById(keep); if (el) { el.focus(); try { el.setSelectionRange(pos, pos); } catch (_) {} } }
}

function go(tab) { state.tab = tab; location.hash = tab; render(); refresh(); }

async function refresh() {
  if (state.view !== "app") return;
  try {
    state.ov = await api("GET", "overview");
    const tab = state.tab;
    if (tab === "downloads") state.data.downloads = await api("GET", "downloads");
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
state.sort = {};
// sorter gives a table clickable headers and its rows in the chosen order.
function sorter(id, key, dir) {
  const s = state.sort[id] || { key, dir };
  const plain = (o, k) => (typeof o[k] === "string" ? o[k].toLowerCase() : o[k]);
  return {
    apply: (rows, get) => rows.slice().sort((a, b) => { const x = (get || plain)(a, s.key), y = (get || plain)(b, s.key); return (x < y ? -1 : x > y ? 1 : 0) * s.dir; }),
    th: (k, label, cls) => h("th", { class: (cls || "") + " sortable" + (s.key === k ? " sorted" : ""), onclick: () => { state.sort[id] = { key: k, dir: s.key === k ? -s.dir : (k === "name" || k === "type" ? 1 : -1) }; render(); } },
      label, s.key === k ? (s.dir > 0 ? " ▲" : " ▼") : ""),
  };
}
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
      card(t("free_space"), bytes(ov.incoming_free), t("temp") + ": " + bytes(ov.temp_free))));
  },

  downloads() {
    const list = state.data.downloads;
    const add = guard(async () => {
      const r = await api("POST", "downloads", { links: val("links", "") });
      clearDraft("links");
      (r.errors || []).forEach((e) => toast(e, true));
      if (r.added) toast(t("added_n", r.added));
      refresh();
    });
    const adder = h("div", { class: "panel" }, h("header", {}, t("add_links")), h("div", { class: "body" },
      field("links", "textarea", "", { placeholder: "ed2k://|file|…", spellcheck: "false" }),
      h("div", { class: "row" }, h("span", { class: "hint grow" }, t("add_links_hint")), h("button", { class: "btn primary", onclick: add }, t("add")))));
    if (!list) return adder;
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
    const act = (d, action) => guard(async () => {
      if (action === "remove") { if (!confirm(t("remove_confirm"))) return; await api("DELETE", "downloads/" + d.hash); }
      else await api("POST", "downloads/" + d.hash + "/" + action);
      refresh();
    });
    const so = sorter("downloads", "name", 1);
    const rows = so.apply(list, (d, k) => k === "progress" ? (d.size ? d.done / d.size : 0) : k === "rank" ? (d.best_rank || 1e9) : k === "name" ? d.name.toLowerCase() : d[k]).map((d) => {
      const [kind, text] = why(d), pct = d.size ? (100 * d.done / d.size) : 0;
      const fill = h("i"); fill.style.width = pct.toFixed(1) + "%";
      return h("tr", {},
        h("td", {}, h("div", { class: "name" }, d.name), h("div", { class: "why " + kind }, text), h("div", { class: "bar" }, fill)),
        h("td", { class: "num hide-s" }, bytes(d.size)),
        h("td", { class: "num" }, pct.toFixed(1) + "%", h("div", { class: "why hide-s" }, bytes(d.done))),
        h("td", { class: "num hide-s" }, d.speed ? rate(d.speed) : "—"),
        h("td", { class: "num hide-s" }, d.transferring + " / " + d.sources),
        h("td", { class: "num hide-s" }, d.best_rank || "—"),
        h("td", {}, h("div", { class: "actions" },
          h("button", { class: "btn small", onclick: act(d, d.paused ? "resume" : "pause") }, d.paused ? t("resume") : t("pause")),
          h("button", { class: "btn small danger", onclick: act(d, "remove") }, t("remove")))));
    });
    return h("div", {}, adder, h("div", { class: "panel" }, list.length
      ? h("table", {}, h("thead", {}, h("tr", {}, so.th("name", t("name")), so.th("size", t("size"), "num hide-s"), so.th("progress", t("progress"), "num"), so.th("speed", t("speed"), "num hide-s"), so.th("sources", t("sources"), "num hide-s"), so.th("rank", t("queue_rank"), "num hide-s"), h("th", {}))), h("tbody", {}, rows))
      : h("div", { class: "empty" }, t("no_downloads"))));
  },

  search() {
    const s = state.data.search, online = state.ov && (state.ov.server.connected || state.ov.kad.verified > 0);
    const so = sorter("search", "sources", -1);
    const run = guard(async (ev) => { ev.preventDefault(); await api("POST", "search", { query: val("q", "") }); state.data.search = null; refresh(); });
    const form = h("form", { class: "panel", onsubmit: run }, h("div", { class: "body row" },
      h("div", { class: "grow" }, field("q", "text", "", { placeholder: t("search_placeholder") })),
      h("button", { class: "btn primary", disabled: !online }, t("search_go"))),
      online ? null : h("div", { class: "body hint" }, t("need_server")));
    if (!s) return form;
    const get = (r) => guard(async () => { const out = await api("POST", "downloads", { links: r.link }); (out.errors || []).forEach((e) => toast(e, true)); if (out.added) toast(t("added_n", 1)); });
    const rows = so.apply(s.results).slice(0, 300).map((r) => h("tr", {},
      h("td", {}, h("div", { class: "name" }, r.name)), h("td", { class: "hide-s" }, r.type === "kad" ? "Kad" : "eD2K"),
      h("td", { class: "num" }, bytes(r.size)), h("td", { class: "num" }, r.sources), h("td", { class: "num hide-s" }, r.complete),
      h("td", {}, h("div", { class: "actions" }, h("button", { class: "btn small primary", onclick: get(r) }, t("get"))))));
    return h("div", {}, form, h("div", { class: "panel" }, h("header", {}, t("search_for", s.query), h("span", { class: "tag" }, s.results.length)), rows.length
      ? h("table", {}, h("thead", {}, h("tr", {}, so.th("name", t("name")), so.th("type", t("network"), "hide-s"), so.th("size", t("size"), "num"), so.th("sources", t("availability"), "num"), so.th("complete", t("complete"), "num hide-s"), h("th", {}))), h("tbody", {}, rows))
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
    const files = so.apply(data.files).slice(0, 500).map((f) => h("tr", {}, h("td", {}, h("div", { class: "name" }, f.name), h("div", { class: "why" }, f.path)),
      h("td", { class: "num" }, bytes(f.size)), h("td", { class: "num hide-s" }, bytes(f.uploaded)), h("td", { class: "num hide-s" }, f.requests),
      h("td", {}, h("div", { class: "actions" }, h("button", { class: "btn small", onclick: copy(f) }, t("copy_link"))))));
    return h("div", {},
      h("div", { class: "panel" }, h("header", {}, t("shared_folders"), state.ov && state.ov.scanning ? h("span", { class: "tag" }, t("scanning")) : null), h("table", {}, h("tbody", {}, folders)), addForm),
      h("div", { class: "panel" }, h("header", {}, t("shared_files"), h("span", { class: "tag" }, data.files.length)), files.length
        ? h("table", {}, h("thead", {}, h("tr", {}, so.th("name", t("name")), so.th("size", t("size"), "num"), so.th("uploaded", t("uploaded"), "num hide-s"), so.th("requests", t("requests"), "num hide-s"), h("th", {}))), h("tbody", {}, files))
        : h("div", { class: "empty" }, t("no_shared"))));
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
