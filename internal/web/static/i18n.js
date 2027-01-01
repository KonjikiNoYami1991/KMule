"use strict";
// Interface texts. One JSON file per language in lang/, listed in
// lang/index.json. English is the reference: a text missing from another
// language is shown in English. To add a language, add its file and its line
// in the index; `go test ./internal/web` checks every file against English.
const TEXTS = { en: {} };
let LANGS = [{ code: "en", name: "English" }];
const RTL = ["ar", "he", "fa", "ur"];
let lang = "en";
// Plural rules follow the language a text is written in. European
// Portuguese, which the pt file is written in, counts zero as plural.
const PLURAL_LOCALE = { pt: "pt-PT" };
const pluralRules = {};
function pluralOf(code, n) {
  try { return (pluralRules[code] = pluralRules[code] || new Intl.PluralRules(PLURAL_LOCALE[code] || code)).select(n); } catch (_) { return "other"; }
}
// t returns a text with its {0}, {1}… filled in. A number is written the
// way the language writes numbers. {0|one:file|other:files} picks a form
// by the plural class of that number in the text's language (zero, one,
// two, few, many, other; "other" is used for a missing class), and # inside
// a form stands for the number.
function t(key, ...args) {
  let code = lang, text = (TEXTS[lang] || {})[key];
  if (!text) { code = "en"; text = TEXTS.en[key]; }
  if (!text) return key;
  const show = (v) => typeof v === "number" ? v.toLocaleString(lang) : v;
  return text.replace(/\{(\d)(?:\|([^{}]*))?\}/g, (_, i, forms) => {
    if (forms === undefined) return show(args[i]);
    const n = Number(args[i]), found = {};
    for (const f of forms.split("|")) { const c = f.indexOf(":"); found[f.slice(0, c)] = f.slice(c + 1); }
    const form = found[pluralOf(code, n)];
    return (form !== undefined ? form : found.other || "").replace(/#/g, show(args[i]));
  });
}

// told translates a message that came from KMule or from the desktop client.
// They write English, whatever version they are: the err_ texts in en.json
// are those messages word for word, and lead to the other languages.
// Anything else, such as a message of the system, is returned as it is.
let errTexts = null;
function told(msg) {
  msg = String(msg);
  if (lang === "en") return msg;
  if (!errTexts) errTexts = Object.entries(TEXTS.en).filter(([k]) => k.startsWith("err_"))
    .map(([k, text]) => [k, new RegExp("^" + text.split(/\{\d\}/).map((x) => x.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")).join("([^]+?)") + "$")]);
  for (const [k, re] of errTexts) { const m = re.exec(msg); if (m) return t(k, ...m.slice(1).map(told)); } // one message can hold another
  return msg;
}

async function loadLang(code) {
  if (!TEXTS[code] || code === "en" && !Object.keys(TEXTS.en).length) {
    const res = await fetch("lang/" + code + ".json");
    if (!res.ok) throw new Error("language " + code + " not found");
    TEXTS[code] = await res.json();
  }
}
// setLang switches the interface language; an unknown or broken one falls
// back to English.
async function setLang(code) {
  if (!LANGS.some((l) => l.code === code)) code = "en";
  try { await loadLang(code); } catch (_) { code = "en"; }
  lang = code;
  localStorage.setItem("kmule-lang", code);
  document.documentElement.lang = code;
  document.documentElement.dir = RTL.includes(code) ? "rtl" : "ltr";
}
// initLang loads English and the language chosen before, or the browser's.
async function initLang() {
  await loadLang("en");
  try { LANGS = await (await fetch("lang/index.json")).json(); } catch (_) { /* English only */ }
  const want = localStorage.getItem("kmule-lang") || (navigator.languages || [navigator.language]).map((l) => l.toLowerCase())
    .map((l) => (LANGS.find((x) => x.code.toLowerCase() === l) || LANGS.find((x) => x.code === l.split("-")[0]) || {}).code).find(Boolean) || "en";
  await setLang(want);
}
