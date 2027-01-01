"use strict";
// What the desktop client adds to the interface: the choice of the KMule
// shown, servers, links from outside, folders of this computer. app.js
// finds it as window.kmuleDesk; this script uses app.js's own functions.
window.kmuleDesk = (() => {
  let s = null;        // the client's state, as last told
  let cur = "";        // the KMule this page was opened on: it stays the same until the page reloads
  let problem = null;  // why that KMule cannot be shown
  let probe = null, asking = false, retry = 0;
  const mac = () => s && s.platform === "darwin";
  const here = () => cur === "local";
  const remote = () => s && s.remotes.find((r) => r.id === cur);

  async function call(method, path, body, conn) {
    const res = await fetch(path, { method, headers: Object.assign({ "Content-Type": "application/json", "X-KMule": "1" }, conn ? { "X-KMule-Conn": conn } : null), body: body === undefined ? undefined : JSON.stringify(body) });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) throw Object.assign(new Error(told(data.error || res.statusText)), { code: data.code });
    return data;
  }
  const post = (path, body) => call("POST", "/desktop/" + path, body || {});
  const reload = async () => { s = await call("GET", "/desktop/state"); };
  const show = (id) => guard(async () => { await post("active", { id }); location.hash = ""; location.reload(); })(); // app.js comes after this script: its functions exist only later
  const startHere = async () => { const done = post("local", { on: true }); done.catch(() => {}); await post("active", { id: "local" }); location.reload(); };

  // ---------- following the client ----------
  async function follow() {
    for (;;) {
      try { s = await call("GET", "/desktop/wait?rev=" + s.rev); } catch (_) { await new Promise((r) => setTimeout(r, 2000)); continue; }
      for (const n of s.notes) toast(n, true);
      if (s.active !== cur) return location.reload();
      if (here() && (s.local.state === "on") === (state.view === "desk")) again();
      else if (state.view === "desk" && here()) render();
      askLinks();
    }
  }
  function again() { clearTimeout(retry); problem = null; boot().catch((e) => failed(e)); }
  async function start() {
    const first = !s;
    await reload();
    for (const n of s.notes) toast(n, true);
    if (first) {
      cur = s.active;
      follow();
      call("POST", "/desktop/language", { language: lang }).catch(() => {});
      askLinks();
    }
    if (!cur || (here() && s.local.state !== "on")) { state.view = "desk"; render(); return false; }
    return true;
  }
  // failed shows why the chosen KMule does not answer, and tries again.
  function failed(e) {
    if (!s) return false;
    problem = e; state.view = "desk"; render();
    clearTimeout(retry);
    if (e.code !== "pin") retry = setTimeout(again, 6000);
    return true;
  }

  // ---------- links from outside ----------
  function askLinks() {
    if (asking || !s.links.length || document.querySelector("dialog[open]")) { if (s.links.length && !asking) setTimeout(askLinks, 1000); return; }
    const targets = [];
    if (s.local.state === "on") targets.push(["local", t("desk_here")]);
    for (const r of s.remotes) targets.push([r.id, r.name + " (" + host(r.url) + ")"]);
    if (!targets.length) return; // the welcome page comes first
    asking = true;
    const links = s.links, total = links.reduce((n, l) => n + l.size, 0);
    const to = h("select", { "aria-label": t("desk_links_to") }, targets.map(([id, name]) => h("option", { value: id }, name)));
    to.value = targets.some(([id]) => id === cur) ? cur : targets[0][0];
    const err = h("div", { class: "why stop" });
    const finish = async () => { await post("links", { links: links.map((l) => l.link) }); dlg.close(); dlg.remove(); await reload(); asking = false; askLinks(); };
    const add = async () => {
      err.textContent = "";
      try {
        const r = await call("POST", "/api/downloads", { links: links.map((l) => l.link).join("\n") }, to.value);
        for (const e of r.errors || []) toast(e, true);
        if (r.added) toast(t("added_n", r.added));
        await finish(); refresh();
      } catch (e) { err.textContent = e.message; }
    };
    const dlg = h("dialog", { class: "ask" }, h("form", { method: "dialog", onsubmit: (ev) => { ev.preventDefault(); add(); } },
      h("b", {}, t("desk_links", links.length)),
      h("div", { class: "linklist" }, links.slice(0, 50).map((l) => h("div", {}, h("span", {}, l.name), h("span", { class: "mono" }, bytes(l.size)))), links.length > 50 ? h("div", {}, "…") : null),
      links.length > 1 ? h("div", { class: "hint" }, bytes(total)) : null,
      h("label", {}, t("desk_links_to")), to, err,
      h("div", { class: "askrow" }, h("button", { type: "button", class: "btn", onclick: () => finish() }, t("cancel")), h("button", { class: "btn primary" }, t("add")))));
    dlg.addEventListener("cancel", (ev) => { ev.preventDefault(); finish(); });
    document.body.append(dlg); dlg.showModal(); dlg.querySelector(".btn.primary").focus();
  }
  const linksIn = (text) => String(text || "").split(/[\r\n"'<>]+|\s+(?=ed2k:)/i).map((x) => x.trim()).filter((x) => /^ed2k:/i.test(x));
  const offer = (text) => { const links = linksIn(text); if (links.length) post("offer", { links }).catch((e) => toast(e.message, true)); return links.length > 0; };

  // ---------- pieces of the page ----------
  const host = (u) => u.replace(/^https?:\/\//, "");
  const lock = (r) => r.secure ? h("span", { class: "tag shared" }, t("desk_secure")) : h("span", { class: "tag plain" }, t("desk_plain"));
  function badge() {
    const r = remote();
    return h("button", { class: "where" + (here() ? "" : " remote"), title: t("desk_conns"), onclick: () => go("desk") },
      h("span", { class: "what" }, here() ? t("desk_local") : t("server")), h("b", {}, here() ? t("desk_here") : r ? r.name : "?"), r ? h("span", { class: "addr" }, host(r.url)) : null);
  }
  function foot() { return h("button", { class: "linkbtn", onclick: () => post("quit") }, t("desk_quit")); }

  // page is shown instead of the interface: at the first start, and while
  // the chosen KMule does not answer.
  function page() {
    const box = (...kids) => h("div", { class: "center" }, h("div", { class: "auth wide" }, h("div", { class: "brand" }, h("img", { src: "icon.svg", alt: "" }), "KMule"), kids));
    if (!cur) return box(h("p", {}, t("desk_welcome")),
      h("div", { class: "choices" },
        h("div", { class: "choice" }, h("b", {}, t("desk_here")), h("p", {}, t("desk_w_here")), h("button", { class: "btn primary", onclick: guard(startHere) }, t("desk_start"))),
        h("div", { class: "choice" }, h("b", {}, t("desk_w_server")), h("p", {}, t("desk_w_server_text")), adder())), langPicker());
    const others = [];
    if (!here()) others.push(h("button", { class: "btn", onclick: s.local.state === "on" ? () => show("local") : guard(startHere) }, t("desk_here")));
    for (const r of s.remotes) if (r.id !== cur) others.push(h("button", { class: "btn", onclick: () => show(r.id) }, r.name));
    const rest = others.length ? [h("label", {}, t("desk_others")), h("div", { class: "row" }, others)] : null;
    if (here()) {
      const st = s.local.state;
      return box(h("p", {}, h("b", {}, t("desk_here"))), h("p", { class: st === "error" ? "why stop" : "" }, t("desk_st_" + st)), s.local.error ? h("p", { class: "mono" }, told(s.local.error)) : null,
        st === "off" || st === "error" ? h("button", { class: "btn primary", onclick: guard(async () => { await post("local", { on: true }); again(); }) }, t("desk_start")) : null, rest,
        st === "off" || st === "error" ? h("div", { class: "elsewhere" }, h("b", {}, t("desk_w_server")), adder()) : null);
    }
    const r = remote();
    if (!r) return box(h("p", {}, t("desk_conns")), rest, adder());
    if (problem && problem.code === "pin") return box(h("p", {}, h("b", {}, r.name), " ", h("span", { class: "mono" }, host(r.url))), h("p", { class: "why stop" }, t("desk_pin_title")), h("p", {}, t("desk_pin_text")),
      h("label", {}, t("desk_pin_old")), h("code", { class: "fprint" }, r.pin),
      probe && probe.fingerprint ? [h("label", {}, t("desk_pin_new")), h("code", { class: "fprint" }, probe.fingerprint),
        h("button", { class: "btn danger", onclick: guard(async () => { await post("remotes/trust", { id: r.id, pin: probe.trusted ? "" : probe.fingerprint }); probe = null; await reload(); again(); }) }, t("desk_pin_accept"))]
        : h("button", { class: "btn", onclick: guard(async () => { probe = await post("probe", { address: r.url }); render(); }) }, t("desk_pin_look")), rest);
    return box(h("p", {}, h("b", {}, r.name), " ", h("span", { class: "mono" }, host(r.url))), problem ? [h("p", { class: "why stop" }, t("desk_unreach")), h("p", { class: "mono" }, problem.message)] : null,
      h("button", { class: "btn primary", onclick: again }, t(problem ? "desk_retry" : "login")), rest);
  }

  // adder looks at an address before anything is sent there, says what it
  // found, and adds it once the user has accepted that.
  function adder() {
    const look = guard(async (ev) => {
      ev.preventDefault(); probe = null; state.looking = true; render();
      try { probe = await post("probe", { address: val("d-addr", "") }); } finally { state.looking = false; render(); }
    });
    const add = guard(async (ev) => {
      ev.preventDefault();
      if (!probe.secure && !val("d-plain", false)) return toast(t("desk_plain_first"), true);
      const r = await post("remotes/add", { name: val("d-name", ""), url: probe.url, pin: probe.secure && !probe.trusted ? probe.fingerprint : "" });
      clearDraft("d-"); probe = null; await show(r.id);
    });
    return h("div", {}, h("form", { onsubmit: look }, h("label", { for: "d-addr" }, t("desk_addr")),
        h("div", { class: "row" }, h("div", { class: "grow" }, field("d-addr", "text", "", { placeholder: "192.168.1.10", spellcheck: "false", autocomplete: "off" })), h("button", { class: "btn", disabled: !!state.looking }, state.looking ? t("desk_looking") : t("desk_look"))),
        h("div", { class: "hint" }, t("desk_addr_hint"))),
      !probe || !probe.url ? null : h("form", { class: "found", onsubmit: add }, h("div", {}, h("b", {}, "KMule " + probe.version), " ", h("span", { class: "mono" }, probe.url)),
        !probe.secure ? [h("p", { class: "why stop" }, t("desk_found_plain")), h("label", { class: "check" }, field("d-plain", "checkbox", false), t("desk_plain_ok"))]
          : probe.trusted ? h("p", { class: "why good" }, t("desk_found_trusted")) : [h("p", {}, t("desk_found_pin")), h("code", { class: "fprint" }, probe.fingerprint)],
        probe.api > 1 ? h("p", { class: "why wait" }, t("desk_newer")) : null,
        h("label", { for: "d-name" }, t("name")), field("d-name", "text", "", { placeholder: "NAS", maxlength: 60 }),
        h("div", { class: "row" }, h("button", { class: "btn primary" }, t("desk_add_go")))));
  }

  // ---------- the Program page ----------
  const pref = (key, label, hint, on) => { const el = h("input", { type: "checkbox" }); el.checked = on;
    el.addEventListener("change", guard(async () => { try { await post("pref", { key, on: el.checked }); } finally { await reload(); render(); } }));
    return [h("label", { class: "check" }, el, label), hint ? h("div", { class: "hint" }, hint) : null]; };
  function theme() {
    const el = h("select", { id: "d-theme", class: "auto" }, ["dark", "light", "system"].map((v) => h("option", { value: v }, t("desk_theme_" + v))));
    el.value = s.theme || "dark";
    el.addEventListener("change", guard(async () => { await post("theme", { key: el.value }); location.reload(); }));
    return el;
  }
  function view() {
    const panel = (title, ...kids) => h("div", { class: "panel" }, h("header", {}, title), h("div", { class: "body" }, kids));
    const st = s.local.state, on = st === "on";
    const row = (id, name, sub, tags, acts) => h("tr", { class: id === cur ? "cur" : "" }, h("td", {}, h("div", { class: "name" }, name, tags), h("div", { class: "why" }, sub)), h("td", {}, h("div", { class: "actions" }, acts, id === cur ? h("span", { class: "tag" }, t("desk_shown")) : h("button", { class: "btn small primary", onclick: () => id === "local" && !on ? guard(startHere)() : show(id) }, t("desk_show")))));
    const stop = guard(async () => { if (!await ask(t("desk_stop_ask"), { ok: t("desk_stop"), danger: true })) return; await post("local", { on: false }); await reload(); if (here()) again(); else render(); });
    const rows = [row("local", t("desk_here"), s.local.dir, h("span", { class: "tag " + (on ? "shared" : st === "error" ? "plain" : "") }, t("desk_st_" + st)), on ? h("button", { class: "btn small", onclick: stop }, t("desk_stop")) : null)]
      .concat(s.remotes.map((r) => row(r.id, r.name, r.url, lock(r), h("button", { class: "btn small danger", onclick: guard(async () => { if (!await ask(t("desk_remove_ask", r.name), { ok: t("remove"), danger: true })) return; await post("remotes/remove", { id: r.id }); if (r.id === cur) location.reload(); else { await reload(); render(); } }) }, t("remove")))));
    const saveWeb = guard(async () => { try { await post("web", { on: !!val("w-on", s.web_on), lan: !!val("w-lan", s.web_lan), port: Number(val("w-port", s.web_port)) }); clearDraft("w-"); toast(t("saved")); } finally { await reload(); render(); } });
    return h("div", {},
      h("div", { class: "panel" }, h("header", {}, t("desk_conns")), h("table", {}, h("tbody", {}, rows))),
      panel(t("desk_add"), adder()),
      panel(t("desk_program"), pref("keep_open", t("desk_keep"), t(s.tray ? "desk_keep_hint" : "desk_keep_notray"), s.keep_open), pref("notify", t("desk_notify"), "", s.notify),
        h("label", { for: "d-theme" }, t("desk_theme")), theme(), pref("autostart", t("desk_auto"), "", s.autostart), s.ed2k ? pref("ed2k", t("desk_ed2k"), t("desk_ed2k_hint"), s.ed2k_ours) : null),
      panel(t("desk_web"), h("div", { class: "hint" }, t("desk_web_hint")), h("label", { class: "check" }, field("w-on", "checkbox", s.web_on), t("desk_web_on")), h("label", { class: "check" }, field("w-lan", "checkbox", s.web_lan), t("desk_web_lan")),
        h("div", { class: "form2" }, h("div", {}, h("label", { for: "w-port" }, t("desk_web_port")), field("w-port", "number", s.web_port, { min: 1, max: 65535 }))),
        s.local.web_error ? h("div", { class: "why stop" }, s.local.web_error) : s.local.web_up ? h("div", { class: "why good" }, t("desk_web_up", "http://127.0.0.1:" + s.web_port)) : null,
        s.local.setup ? h("div", { class: "hint" }, t("desk_web_setup", s.local.setup)) : null, h("br"), h("button", { class: "btn", onclick: saveWeb }, t("save"))));
  }

  // ---------- files and folders ----------
  const browse = (id) => !here() ? null : h("button", { class: "btn", type: "button", onclick: guard(async () => { const r = await post("pick", { title: t("desk_browse"), path: val(id, "") || "" }); if (r.path) { state.draft[id] = r.path; render(); } }) }, t("desk_browse"));
  const fileButtons = (f) => !here() ? null : [h("button", { class: "btn small", onclick: guard(() => post("file", { hash: f.hash, open: true })) }, t("desk_openfile")), h("button", { class: "btn small", onclick: guard(() => post("file", { hash: f.hash })) }, t("desk_reveal"))];
  const folderNote = () => here() ? null : h("div", { class: "notice" }, h("div", {}, h("b", {}, t("desk_there", (remote() || {}).name || "")), h("span", {}, t("desk_there_text"))));
  const folderTools = () => !here() ? null : h("div", { class: "row foldertools" },
    pickFor("set-temp", "temp_dir"), pickFor("set-incoming", "incoming_dir"), h("button", { class: "btn small", onclick: guard(() => post("folder", { key: "temp" })) }, t("desk_open_temp")), h("button", { class: "btn small", onclick: guard(() => post("folder", { key: "incoming" })) }, t("desk_open_incoming")));
  const pickFor = (id, label) => h("button", { class: "btn small", type: "button", onclick: guard(async () => { const r = await post("pick", { title: t(label), path: val(id, state.data.settings[label]) }); if (r.path) { state.draft[id] = r.path; render(); } }) }, t("desk_browse") + " " + t(label));

  // ---------- window manners ----------
  const typing = (el) => el && /^(INPUT|TEXTAREA|SELECT)$/.test(el.tagName) && el.type !== "checkbox";
  window.addEventListener("contextmenu", (ev) => { if (!typing(ev.target) && !String(window.getSelection())) ev.preventDefault(); });
  for (const name of ["dragover", "drop"]) window.addEventListener(name, (ev) => {
    if (typing(ev.target) && !(ev.dataTransfer && ev.dataTransfer.types.includes("Files"))) return;
    ev.preventDefault(); // a file dropped here must not replace the page
    if (name === "drop") offer(ev.dataTransfer.getData("text/uri-list") || ev.dataTransfer.getData("text/plain"));
  });
  window.addEventListener("paste", (ev) => { if (!typing(ev.target) && offer(ev.clipboardData.getData("text/plain"))) ev.preventDefault(); });
  // Ctrl (Cmd) with 1-8 opens a page, N the field for links, F the filter,
  // the comma the settings.
  window.addEventListener("keydown", (ev) => {
    if (!(mac() ? ev.metaKey : ev.ctrlKey) || ev.altKey || ev.shiftKey || state.view !== "app" || document.querySelector("dialog[open]")) return;
    const focus = (id) => { const el = document.getElementById(id); if (el) { el.focus(); el.select(); } };
    const k = ev.key.toLowerCase();
    if (k >= "1" && k <= String(TABS.length)) go(TABS[k - 1]);
    else if (k === ",") go("settings");
    else if (k === "n") { go("downloads"); focus("links"); }
    else if (k === "f") focus({ downloads: "dlq", search: document.getElementById("q-in") ? "q-in" : "q", sharing: "shq" }[state.tab] || "");
    else return;
    ev.preventDefault();
  });

  return {
    media: async (hash) => (await call("POST", "/desktop/media", { hash }, cur)).url,
    play: (hash) => call("POST", "/desktop/play", { hash }, cur),
    headers: () => ({ "X-KMule-Conn": cur }), start, failed, page, badge, foot, browse, fileButtons, folderNote, folderTools, load: reload, local: here,
    attach: (views) => { views.desk = view; },
    language: (code) => post("language", { language: code }).catch(() => {}),
    origin: () => here() ? "http://127.0.0.1:" + s.web_port : remote().url,
    remember: () => ({ remember: !!val("d-remember", true) }),
    authHead: () => { const r = remote(); return r ? h("p", {}, h("b", {}, r.name), " ", h("span", { class: "mono" }, host(r.url)), " ", lock(r)) : null; },
    authRemember: () => [h("label", { class: "check" }, field("d-remember", "checkbox", true), t("desk_remember")), h("button", { type: "button", class: "linkbtn authback", onclick: () => { state.view = "desk"; problem = null; render(); } }, t("desk_others"))],
  };
})();
