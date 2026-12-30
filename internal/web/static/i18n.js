"use strict";
// Interface texts. One JSON file per language in lang/, listed in
// lang/index.json. English is the reference: a text missing from another
// language is shown in English. To add a language, add its file and its line
// in the index; `go test ./internal/web` checks every file against English.
const TEXTS = { en: {} };
let LANGS = [{ code: "en", name: "English" }];
const RTL = ["ar", "he", "fa", "ur"];
let lang = "en";
const t = (key, ...args) => ((TEXTS[lang] || {})[key] || TEXTS.en[key] || key).replace(/\{(\d)\}/g, (_, i) => args[i]);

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
