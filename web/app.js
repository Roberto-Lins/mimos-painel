"use strict";
// Interface do Mimos. Sem framework: só o terminal (xterm.js) e DOM direto.

const $ = (id) => document.getElementById(id);

function h(tag, props, ...kids) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(props || {})) {
    if (k.startsWith("on")) el.addEventListener(k.slice(2), v);
    else if (k === "class") el.className = v;
    else if (k in el && k !== "list") el[k] = v;
    else if (v !== null && v !== undefined) el.setAttribute(k, v);
  }
  el.append(...kids.flat().filter((x) => x !== null && x !== undefined && x !== false));
  return el;
}
function icon(name, cls) {
  const s = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  const u = document.createElementNS("http://www.w3.org/2000/svg", "use");
  u.setAttribute("href", "#i-" + name);
  if (cls) s.setAttribute("class", cls);
  s.setAttribute("aria-hidden", "true");
  s.append(u);
  return s;
}
const iconButton = (name, label, onclick) => h("button", { class: "icon", type: "button", title: label, "aria-label": label, onclick }, icon(name));

// ---------- conexão ----------

const hash = new URLSearchParams(location.hash.slice(1));
if (hash.get("k")) {
  sessionStorage.setItem("chave", hash.get("k"));
  history.replaceState(null, "", location.pathname);
}
const key = sessionStorage.getItem("chave") || "";

let ws, nextCall = 1, tries = 0, everConnected = false;
const calls = new Map();
const encoder = new TextEncoder();

function connect() {
  ws = new WebSocket(`ws://${location.host}/ws`, ["mimos", "k." + key]);
  ws.binaryType = "arraybuffer";
  ws.onopen = () => { tries = 0; everConnected = true; state.offline = false; sendVisible(); render(); };
  ws.onmessage = (m) => (typeof m.data === "string" ? onMessage(JSON.parse(m.data)) : onOutput(m.data));
  ws.onclose = () => {
    for (const c of calls.values()) c.reject(new Error("O Mimos foi fechado."));
    calls.clear();
    if (++tries > 2 || !everConnected) { state.offline = true; render(); }
    setTimeout(connect, Math.min(4000, 300 * tries));
  };
}
function send(op, args, id) { if (ws && ws.readyState === 1) ws.send(JSON.stringify({ id: id || 0, op, args })); }
function call(op, args) {
  return new Promise((resolve, reject) => {
    if (!ws || ws.readyState !== 1) return reject(new Error("O Mimos está reconectando. Tente de novo em instantes."));
    const id = nextCall++;
    calls.set(id, { resolve, reject });
    send(op, args || {}, id);
  });
}
// Para ações de botão: mostra o erro em vez de sumir com ele.
const tell = (p) => p.catch((e) => { toast(e.message); });
const sendVisible = () => send("visible", !document.hidden);
document.addEventListener("visibilitychange", sendVisible);

// ---------- estado ----------

const state = { phase: "ligando", detail: "", tabs: [], active: 0, restart: null, hello: null, offline: false };
const terms = new Map();
const PROJECTS = "~/projetos";

function onMessage(m) {
  if (m.id) {
    const c = calls.get(m.id);
    calls.delete(m.id);
    if (c) m.error ? c.reject(new Error(m.error)) : c.resolve(m.data);
    return;
  }
  switch (m.ev) {
    case "status": {
      const was = state.phase;
      state.phase = m.phase; state.detail = m.detail; state.hello = m.hello;
      state.restart = m.restart ? { ...m.restart, until: performance.now() + m.restart.ms } : null;
      if (m.phase === "pronto" && was !== "pronto") loadTree();
      render();
      break;
    }
    case "tabs":
      if (m.fresh) for (const t of terms.values()) t.xterm.reset();
      setTabs(m.tabs);
      if (m.fresh) for (const t of terms.values()) t.fresh = true;
      break;
    case "stats": showStats(m.stats); break;
    case "notice": toast(m.text); break;
    case "bye": window.close(); break;
    case "approval": showApproval(m.ask); break;
    case "approval-gone": document.getElementById("ask-" + m.id)?.remove(); break;
    case "progress": showProgress(m.card); break;
    case "progress-gone": progressCard(m.title)?.remove(); break;
  }
}

function setTabs(tabs) {
  const before = new Set(state.tabs.map((t) => t.id));
  state.tabs = tabs;
  for (const [id, t] of terms) if (!tabs.some((x) => x.id === id)) { t.webgl?.dispose(); t.xterm.dispose(); t.box.remove(); terms.delete(id); }
  for (const t of tabs) if (!terms.has(t.id)) createTerm(t.id);
  if (!tabs.some((t) => t.id === state.active)) state.active = tabs.length ? tabs[tabs.length - 1].id : 0;
  else if (before.size && state.waitingFor && tabs.some((t) => t.id === state.waitingFor)) state.active = state.waitingFor;
  render();
}

const current = () => state.tabs.find((t) => t.id === state.active);
const folder = (p) => (!p || p === "~" || p === state.hello?.home ? "início" : p.split("/").filter(Boolean).pop() || "/");
const short = (p) => (state.hello && p?.startsWith(state.hello.home) ? "~" + p.slice(state.hello.home.length) : p || "~");
const here = () => current()?.cwd || PROJECTS;
const tabName = (t) => t.title || (t.claude ? "Claude, " + folder(t.cwd) : folder(t.cwd));

// ---------- terminais ----------

const theme = {
  background: "#FFFFFF", foreground: "#17302B", cursor: "#C42E59", cursorAccent: "#FFFFFF",
  selectionBackground: "#CFE4DA", selectionInactiveBackground: "#E3EBE7",
  black: "#17302B", red: "#B8264F", green: "#1C7355", yellow: "#835900", blue: "#23609E", magenta: "#8A3C9C", cyan: "#0B6E78", white: "#5F736C",
  brightBlack: "#5F736C", brightRed: "#D0345F", brightGreen: "#238A66", brightYellow: "#966700", brightBlue: "#2E74BD", brightMagenta: "#A04DB3", brightCyan: "#0F828E", brightWhite: "#17302B",
};

function createTerm(id) {
  const box = h("div", { class: "term" });
  $("terms").append(box);
  const xterm = new Terminal({
    theme, fontFamily: '"JetBrains Mono", Consolas, "Segoe UI Symbol", "Segoe UI Emoji", monospace', fontSize: 14, lineHeight: 1.2,
    scrollback: 5000, cursorBlink: true, cursorStyle: "bar", cursorWidth: 2, minimumContrastRatio: 4.5, allowProposedApi: true, macOptionIsMeta: true,
  });
  const fit = new FitAddon.FitAddon();
  xterm.loadAddon(fit);
  xterm.loadAddon(new WebLinksAddon.WebLinksAddon((e, url) => { if (/^https?:/.test(url)) window.open(url, "_blank", "noopener"); }));
  xterm.open(box);
  const t = { id, box, xterm, fit, webgl: null, fresh: false, replaying: false };
  terms.set(id, t);
  const typed = (bytes) => {
    const m = new Uint8Array(4 + bytes.length);
    new DataView(m.buffer).setUint32(0, id, true);
    m.set(bytes, 4);
    if (ws.readyState === 1) ws.send(m);
  };
  // Ao receber o histórico, o xterm responde a perguntas antigas do terminal; essas respostas não podem virar texto digitado.
  xterm.onData((d) => { if (!t.replaying) typed(encoder.encode(d)); });
  xterm.onBinary((d) => { if (!t.replaying) typed(Uint8Array.from(d, (c) => c.charCodeAt(0))); });
  xterm.onResize(({ cols, rows }) => { if (state.phase === "pronto") call("resize", { id, cols, rows }).catch(() => {}); });
  xterm.attachCustomKeyEventHandler((e) => {
    if (e.type !== "keydown") return true;
    if (shortcut(e)) return false;
    const k = e.key.toLowerCase();
    if (e.ctrlKey && !e.altKey && k === "c" && (e.shiftKey || xterm.hasSelection())) {
      e.preventDefault();
      if (xterm.hasSelection()) { navigator.clipboard.writeText(xterm.getSelection()); xterm.clearSelection(); }
      return false;
    }
    if (e.ctrlKey && !e.altKey && k === "v") return false; // o navegador cola
    if (e.key === "Enter" && e.shiftKey && !e.ctrlKey && !e.altKey && !e.metaKey) {
      e.preventDefault(); // o xterm manda Enter igual com e sem Shift; ESC+Enter é a quebra de linha do Claude Code
      if (!t.replaying) typed(encoder.encode("\x1b\r"));
      return false;
    }
    return true;
  });
  xterm.onTitleChange((s) => autoTitle(id, s));
  return t;
}

function onOutput(buffer) {
  const id = new DataView(buffer).getUint32(0, true);
  const data = new Uint8Array(buffer, 4);
  const t = terms.get(id);
  const ack = () => send("ack", { id, n: data.length });
  if (!t) return ack();
  const replay = t.fresh;
  if (replay) { t.fresh = false; t.replaying = true; }
  const hidden = document.hidden;
  if (hidden) ack(); // escondida, a janela processa devagar e não deve segurar o programa
  t.xterm.write(data, () => {
    if (replay) { t.replaying = false; redraw(t); }
    if (!hidden) ack();
  });
}
// Programas de tela cheia, como o Claude, só se redesenham quando o tamanho muda.
function redraw(t) {
  if (!state.tabs.find((x) => x.id === t.id)?.claude) return;
  const { cols, rows } = t.xterm;
  call("resize", { id: t.id, cols, rows: rows - 1 }).then(() => setTimeout(() => call("resize", { id: t.id, cols, rows }).catch(() => {}), 80)).catch(() => {});
}

// Só a aba visível usa a placa de vídeo.
function activate() {
  for (const [id, t] of terms) {
    const on = id === state.active;
    t.box.classList.toggle("on", on);
    if (!on && t.webgl) { t.webgl.dispose(); t.webgl = null; }
    if (on && !t.webgl) {
      try {
        t.webgl = new WebglAddon.WebglAddon();
        t.webgl.onContextLoss(() => { t.webgl?.dispose(); t.webgl = null; });
        t.xterm.loadAddon(t.webgl);
      } catch { t.webgl = null; }
    }
    refit(t);
  }
}
function refit(t) {
  const d = t.fit.proposeDimensions();
  if (d && d.cols > 1 && d.rows > 1 && (d.cols !== t.xterm.cols || d.rows !== t.xterm.rows)) t.xterm.resize(d.cols, d.rows);
}
new ResizeObserver(() => requestAnimationFrame(() => { for (const t of terms.values()) refit(t); })).observe($("terms"));

function select(id, focus = true) {
  state.active = id; state.waitingFor = 0;
  render();
  if (focus) terms.get(id)?.xterm.focus();
}
function size() {
  const t = terms.get(state.active);
  if (t) return { cols: t.xterm.cols, rows: t.xterm.rows };
  return { cols: Math.max(60, Math.floor(($("terms").clientWidth - 34) / 8.4)), rows: Math.max(12, Math.floor(($("terms").clientHeight - 10) / 22)) };
}
async function open(cwd, command = "", title = "") {
  const id = await call("open", { cwd, command, title, ...size() });
  goTo(id);
}
function goTo(id) {
  state.waitingFor = id;
  if (terms.has(id)) select(id);
  else setTimeout(() => terms.has(id) && select(id), 60);
}
async function claude(cwd, text = "", tab = 0) { goTo(await call("claude", { id: tab, cwd, text, ...size() })); }

async function closeTab(t) {
  if (t.busy || t.claude) {
    const ok = await confirmBox(`Fechar ${tabName(t)}?`, t.claude ? "O Claude desta aba será encerrado. A conversa continua salva e você pode retomá-la depois." : "O comando que está rodando será encerrado.", "Fechar sessão");
    if (!ok) return;
  }
  await call("close", { id: t.id });
}

function shortcut(e) {
  if (e.ctrlKey && e.shiftKey && e.code === "KeyT") { e.preventDefault(); tell(open(here())); return true; }
  if (e.ctrlKey && e.shiftKey && e.code === "KeyW") { e.preventDefault(); const t = current(); if (t) tell(closeTab(t)); return true; }
  if (e.altKey && !e.ctrlKey && /^Digit[1-9]$/.test(e.code)) {
    const t = state.tabs[+e.code[5] - 1];
    e.preventDefault();
    if (t) select(t.id);
    return true;
  }
  return false;
}
document.addEventListener("keydown", (e) => {
  if (e.defaultPrevented) return;
  if (e.key === "Escape") { if (!$("menu").hidden) hideMenu(); else if (!$("panel").hidden) closePanel(); return; }
  if (!e.target.closest?.(".xterm")) shortcut(e);
});

// ---------- tela ----------

function render() {
  const t = current();
  $("tabs").replaceChildren(...state.tabs.map((x) => h("li", {},
    h("button", { class: "tab" + (x.claude ? " claude" : ""), type: "button", "aria-current": String(x.id === state.active), title: short(x.cwd) + " · clique duplo ou botão direito para renomear", onclick: () => select(x.id), ondblclick: () => renameTab(x),
      oncontextmenu: (ev) => { ev.preventDefault(); showMenu(ev, [["Renomear", () => renameTab(x)], ["Fechar", () => tell(closeTab(x))]]); } },
      icon(x.claude ? "sparkles" : "square-terminal"),
      h("span", {}, h("b", {}, tabName(x)), h("small", {}, short(x.cwd))),
      x.busy && !x.claude ? h("i", { class: "dot busy", title: "Rodando um comando" }) : x.exit && !x.claude ? h("i", { class: "dot fail", title: "O último comando terminou com erro " + x.exit }) : null),
    iconButton("x", "Fechar " + tabName(x), () => tell(closeTab(x))))));
  if (!state.tabs.length) $("tabs").append(h("li", { class: "hint" }, "Nenhuma aberta"));
  document.title = t ? tabName(t) + " | Mimos" : "Mimos";
  activate();
  renderCover();
  renderBanner();
  const composer = $("composer"), hide = state.phase !== "pronto" || state.offline || !!t?.claude;
  composer.hidden = hide;
  $("prompt").placeholder = "Pedir ao Claude em " + folder(t?.cwd || PROJECTS);
  const on = state.phase === "pronto" && !state.offline;
  for (const b of document.querySelectorAll(".bar button:not([data-panel=settings]), #new-tab, #new-project, #reload-projects")) b.disabled = !on;
  $("where").textContent = state.hello ? `${state.hello.distro}, ${state.hello.user}` : "";
}

function renderCover() {
  const c = $("cover");
  const step = { desligando: 0, ligando: 1, restaurando: 2 }[state.phase];
  let body = null;
  if (state.offline) {
    body = [h("h2", {}, "O Mimos está fechado"), h("p", {}, "Abra o Mimos de novo pelo atalho. Pode fechar esta janela.")];
  } else if (state.phase === "sem-ubuntu") {
    body = [h("h2", {}, "O Ubuntu não abriu"), h("p", {}, state.detail), h("button", { class: "act primary", onclick: () => tell(call("wake")) }, "Tentar de novo")];
  } else if (state.phase === "parado") {
    body = [h("h2", {}, "O Ubuntu foi desligado"), h("p", {}, "Alguém desligou o WSL por fora do Mimos. Ligue de novo e as tuas sessões voltam nas mesmas pastas."), h("button", { class: "act primary", onclick: () => tell(call("wake")) }, "Ligar o Ubuntu")];
  } else if (state.phase === "ligando" && !state.tabs.length) {
    body = [h("h2", {}, "Ligando o Ubuntu")];
  } else if (step !== undefined) {
    body = [h("h2", {}, "Reiniciando o WSL"), h("ul", { class: "steps" }, ["Desligar o Ubuntu", "Ligar de novo", "Reabrir as sessões"].map((s, i) => h("li", { class: i < step ? "done" : i === step ? "now" : "" }, s)))];
  } else if (!state.tabs.length) {
    const dirs = (tree.root?.entries || []).filter((e) => e.dir).slice(0, 5);
    body = [h("h2", {}, "Por onde a gente começa?"),
      h("div", { class: "starts" },
        dirs.map((d) => h("button", { onclick: () => tell(claude(`${PROJECTS}/${d.name}`)) }, icon("sparkles"), "Abrir o Claude em " + d.name)),
        h("button", { onclick: () => tell(open(PROJECTS)) }, icon("square-terminal"), "Abrir um terminal"))];
  }
  c.hidden = !body;
  const sig = body ? state.phase + state.offline + state.detail + (tree.root?.entries?.length || 0) : "";
  if (body && c.dataset.sig !== sig) c.replaceChildren(...body);
  c.dataset.sig = sig;
}

let bannerTimer;
function renderBanner() {
  const b = $("banner"), r = state.restart;
  clearInterval(bannerTimer);
  b.hidden = !r;
  if (!r) return;
  const line = h("p", {});
  const tick = () => {
    const s = Math.max(0, Math.ceil((r.until - performance.now()) / 1000));
    line.textContent = `${r.byClaude ? "O Claude pediu para reiniciar o WSL" : "O WSL vai reiniciar"} em ${s} s.${r.reason ? " Motivo: " + r.reason : ""}`;
  };
  tick();
  bannerTimer = setInterval(tick, 250);
  b.replaceChildren(icon("triangle-alert"), line,
    h("button", { class: "act", onclick: () => send("restart-cancel") }, "Cancelar"),
    h("button", { class: "act primary", onclick: () => send("restart-now") }, "Reiniciar agora"));
}

const gb = (n) => (n / 2 ** 30).toLocaleString("pt-BR", { maximumFractionDigits: 1, minimumFractionDigits: 1 });
function meter(id, label, pct) {
  const m = $(id);
  m.hidden = false;
  m.querySelector("em").textContent = label;
  if (pct === undefined) return;
  m.style.setProperty("--v", Math.min(100, pct) + "%");
  m.style.setProperty("--tone", pct > 88 ? "var(--guava)" : "var(--leaf)");
}
function showStats(s) {
  meter("m-mem", `${gb(s.memUsed)} de ${gb(s.memTotal)} GB`, 100 * s.memUsed / s.memTotal);
  meter("m-cpu", Math.round(s.cpu) + "%", s.cpu);
  if (s.gpuTotal) meter("m-gpu", `${gb(s.gpuUsed)} de ${gb(s.gpuTotal)} GB`, 100 * s.gpuUsed / s.gpuTotal);
  meter("m-disk", Math.round(s.diskFree / 2 ** 30) + " GB livres");
}

let toastTimer;
function toast(text) {
  const t = $("toast");
  t.textContent = text; t.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { t.hidden = true; }, 3500 + text.length * 35);
}

// ---------- projetos ----------

const tree = { root: null, open: new Set() };
async function loadTree() {
  try { tree.root = await call("ls", { path: PROJECTS }); } catch (e) { tree.root = { entries: [], error: e.message }; }
  const box = $("tree");
  const rows = await branch(tree.root, PROJECTS, 0);
  box.replaceChildren(...rows);
  if (tree.root.error) box.append(h("p", { class: "hint" }, tree.root.error));
  else if (!tree.root.entries.length) box.append(h("p", { class: "hint" }, "Crie o primeiro projeto no botão +. Ele fica em ~/projetos."));
  renderCover();
}
async function branch(list, base, deep) {
  const out = [];
  for (const e of list.entries) {
    const path = `${base}/${e.name}`, isOpen = tree.open.has(path);
    const name = h("button", { class: "name" + (isOpen ? " open" : ""), type: "button", title: e.name, "aria-expanded": e.dir ? String(isOpen) : null,
      onclick: () => { if (e.dir) { isOpen ? tree.open.delete(path) : tree.open.add(path); loadTree(); } else tell(call("reveal", { path, with: "vscode" })); } },
      e.dir ? icon("chevron-right", "chev") : h("i", { style: "width:12px;flex:none" }), icon(e.dir ? (isOpen ? "folder-open" : "folder") : "file"), h("span", {}, e.name));
    const row = h("div", { class: "row" }, name,
      e.dir ? iconButton("sparkles", "Abrir o Claude em " + e.name, () => tell(claude(path))) : null,
      e.dir ? iconButton("square-terminal", "Abrir um terminal em " + e.name, () => tell(open(path))) : null,
      iconButton("ellipsis", "Mais opções de " + e.name, (ev) => showMenu(ev.currentTarget, fileMenu(e, path))));
    row.style.setProperty("--deep", deep);
    row.oncontextmenu = (ev) => { ev.preventDefault(); showMenu(ev, fileMenu(e, path)); };
    out.push(row);
    if (e.dir && isOpen) {
      try { out.push(...await branch(await call("ls", { path }), path, deep + 1)); } catch { tree.open.delete(path); }
    }
  }
  if (list.more) out.push(h("p", { class: "hint" }, `E mais ${list.more} itens. Use o terminal para ver todos.`));
  return out;
}
function fileMenu(e, path) {
  return [
    ["Abrir no VS Code", () => tell(call("reveal", { path, with: "vscode" }))],
    e.dir && ["Abrir no Explorador do Windows", () => tell(call("reveal", { path, with: "explorer" }))],
    e.dir && ["Nova pasta aqui", () => newFolder(path, "Nova pasta em " + e.name)],
    ["Renomear", async () => {
      const name = await askText("Renomear " + e.name, "Novo nome", e.name, "Renomear");
      if (name && name !== e.name) tell(call("rename", { path, name }).then(loadTree));
    }],
    ["Copiar caminho", () => navigator.clipboard.writeText(path.replace("~", state.hello?.home || "~"))],
  ].filter(Boolean);
}
async function newFolder(path, title) {
  const name = await askText(title, "Nome", "", "Criar pasta");
  if (name) tell(call("mkdir", { path, name }).then(() => { if (path !== PROJECTS) tree.open.add(path); return loadTree(); }));
}
const autoTitled = new Set(); // abas cujo nome veio do programa; quem renomeia à mão manda nelas
function autoTitle(id, raw) {
  const s = String(raw || "").replace(/^[^\p{L}\p{N}]+/u, "").trim().slice(0, 60);
  if (!s || /^\S+@\S+:/.test(s) || /^(claude|bash|-?bash|claude code)$/i.test(s)) return; // título do shell ou genérico
  const x = state.tabs.find((y) => y.id === id);
  if (!x || x.title === s || (x.title && !autoTitled.has(id))) return;
  autoTitled.add(id);
  send("title", { id, title: s });
}
async function renameTab(t) {
  const name = await askText("Renomear sessão", "Nome", tabName(t), "Renomear");
  if (name) { autoTitled.delete(t.id); send("title", { id: t.id, title: name }); }
}

// ---------- menu e perguntas ----------

let menuFrom;
function showMenu(at, items) {
  const m = $("menu");
  menuFrom = at.currentTarget || at;
  m.replaceChildren(...items.map(([label, run]) => h("button", { role: "menuitem", type: "button", onclick: () => { hideMenu(); run(); } }, label)));
  m.hidden = false;
  const r = at.getBoundingClientRect ? at.getBoundingClientRect() : { left: at.clientX, bottom: at.clientY, top: at.clientY };
  m.style.left = Math.min(r.left, innerWidth - m.offsetWidth - 8) + "px";
  m.style.top = (r.bottom + m.offsetHeight + 8 > innerHeight ? Math.max(8, r.top - m.offsetHeight) : r.bottom + 2) + "px";
  m.firstChild.focus();
}
function hideMenu() { $("menu").hidden = true; menuFrom?.focus?.(); }
$("menu").addEventListener("keydown", (e) => {
  const list = [...$("menu").children], i = list.indexOf(document.activeElement);
  if (e.key === "ArrowDown" || e.key === "ArrowUp") { e.preventDefault(); list[(i + (e.key === "ArrowDown" ? 1 : list.length - 1)) % list.length].focus(); }
});
addEventListener("pointerdown", (e) => { if (!$("menu").hidden && !$("menu").contains(e.target)) $("menu").hidden = true; });

function ask(title, body, okLabel) {
  const d = $("dialog");
  return new Promise((done) => {
    let result = false;
    const form = h("form", { method: "dialog", onsubmit: () => { result = true; } }, h("h2", {}, title), ...body,
      h("div", { class: "acts" }, h("button", { class: "act", type: "button", onclick: () => d.close() }, "Cancelar"), h("button", { class: "act primary" }, okLabel)));
    d.replaceChildren(form);
    d.onclose = () => { done(result); terms.get(state.active)?.xterm.focus(); };
    d.showModal();
  });
}
const confirmBox = (title, text, ok) => ask(title, [h("p", {}, text)], ok);
async function askText(title, label, value, ok) {
  const input = h("input", { class: "field", value, required: true, maxLength: 120, autocomplete: "off", spellcheck: false });
  const p = ask(title, [h("label", {}, label, input)], ok);
  input.focus(); input.select();
  return (await p) ? input.value.trim() : "";
}

// ---------- cartões do Claude ----------

const progressCard = (title) => [...$("cards").children].find((c) => c.dataset.title === title);
function showProgress(c) {
  const bar = h("i", {});
  if (c.percent !== null) bar.style.scale = `${c.percent / 100} 1`;
  const el = h("div", { class: "card" },
    h("header", {}, icon(c.state === "erro" ? "circle-alert" : c.state === "pronto" ? "circle-check" : "sparkles", c.state === "erro" ? "bad" : c.state === "pronto" ? "ok" : "bad"),
      h("b", {}, c.title), iconButton("x", "Dispensar", () => send("dismiss", { title: c.title }))),
    h("p", {}, c.step + (c.percent !== null && c.state === "andando" ? ` (${c.percent}%)` : "")),
    c.percent !== null && c.state === "andando" ? h("div", { class: "track", role: "progressbar", "aria-valuenow": c.percent, "aria-valuemin": 0, "aria-valuemax": 100, "aria-label": c.title }, bar) : null);
  el.dataset.title = c.title;
  const old = progressCard(c.title);
  old ? old.replaceWith(el) : $("cards").append(el);
}
function showApproval(a) {
  if (document.getElementById("ask-" + a.id)) return;
  const decide = (allow) => { send("decide", { ask: a.id, allow }); document.getElementById("ask-" + a.id)?.remove(); };
  $("cards").append(h("div", { class: "card ask", id: "ask-" + a.id, role: "alertdialog", "aria-label": a.title },
    h("b", {}, a.title), h("code", { class: "cmd" }, a.command), h("p", {}, "Pasta: " + short(a.cwd || "~")),
    h("div", { class: "acts" }, h("button", { class: "act primary", onclick: () => decide(true) }, "Permitir"), h("button", { class: "act", onclick: () => decide(false) }, "Não permitir"))));
}

// ---------- painéis ----------

let panelName = "", panelTimer;
function closePanel() {
  clearInterval(panelTimer);
  $("panel").hidden = true; panelName = "";
  for (const b of document.querySelectorAll("[data-panel]")) b.setAttribute("aria-expanded", "false");
  terms.get(state.active)?.xterm.focus();
}
function showPanel(name) {
  if (panelName === name) return closePanel();
  clearInterval(panelTimer);
  panelName = name;
  for (const b of document.querySelectorAll("[data-panel]")) b.setAttribute("aria-expanded", String(b.dataset.panel === name));
  const body = h("div", { style: "display:contents" });
  const [title, build] = panels[name];
  $("panel").replaceChildren(h("header", {}, h("h2", {}, title), iconButton("x", "Fechar painel", closePanel)), body);
  $("panel").hidden = false;
  const put = (...kids) => { if (panelName === name) body.replaceChildren(...kids.flat().filter(Boolean)); };
  Promise.resolve(build(put)).catch((e) => put(h("p", {}, e.message)));
}
for (const b of document.querySelectorAll("[data-panel]")) b.onclick = () => showPanel(b.dataset.panel);
addEventListener("pointerdown", (e) => {
  if (panelName && !e.target.closest("#panel, [data-panel], dialog, #cards, #menu")) closePanel();
});

// Botão que abre uma aba e digita o comando nela, para você ver o que ele faz.
const runButton = (label, command, cwd, primary) => h("button", { class: "act" + (primary ? " primary" : ""), title: command, onclick: () => { closePanel(); tell(open(cwd, command, label)); } }, label);
const quote = (s) => "'" + s.replace(/[\u0000-\u001f\u007f]/g, " ").replaceAll("'", "'\\''") + "'";
const codes = { M: "alterado", A: "novo", D: "apagado", R: "renomeado", "??": "novo", U: "em conflito" };

// Nomes que o Handy usa para teclas e botões do mouse.
const keyNames = { ctrl: "Ctrl", control: "Ctrl", shift: "Shift", alt: "Alt", option: "Alt", super: "Windows", win: "Windows", space: "Espaço", escape: "Esc", enter: "Enter", mousex1: "botão lateral do mouse (voltar)", mousex2: "botão lateral do mouse (avançar)", mousemiddle: "botão do meio do mouse" };
const keyLabel = (s) => s.split("+").map((k) => keyNames[k] || k.toUpperCase()).join("+");

const panels = {
  git: ["GitHub", async (put) => {
    const cwd = here();
    put(h("p", {}, "Olhando " + short(cwd) + "..."));
    const g = await call("git", { cwd });
    const login = g.login ? null : h("section", {}, h("p", {}, "Você ainda não entrou no GitHub neste Ubuntu."), h("div", { class: "acts" }, runButton("Entrar no GitHub", "gh auth login -h github.com -p https -w", "~", true)));
    if (!g.repo) return put(login, h("section", {}, h("p", {}, `A pasta ${short(cwd)} ainda não guarda versões com o Git.`), h("div", { class: "acts" }, runButton("Começar a guardar versões", "git init", cwd))));
    const msg = h("input", { class: "field", placeholder: "Corrige o cálculo do telefone", autocomplete: "off", maxLength: 200 });
    const save = h("form", { style: "display:contents", onsubmit: (e) => {
      e.preventDefault();
      if (!msg.value.trim()) { msg.focus(); return toast("Escreva em poucas palavras o que mudou."); }
      closePanel();
      tell(open(g.root, `git add -A && git commit -m ${quote(msg.value.trim())}`, "Salvar versão"));
    } }, h("label", {}, "O que mudou", msg), h("div", { class: "acts" }, h("button", { class: "act primary", title: "git add -A && git commit" }, `Salvar versão (${g.changes.length})`)));
    const secrets = g.changes.filter((c) => /(^|\/)\.env(\.(?!example)|$)|\.pem$|id_rsa|credentials/i.test(c.file));
    put(login,
      h("section", {}, h("p", {}, `${folder(g.root)}, ramo ${g.branch}`),
        h("p", {}, g.remote ? [g.ahead ? `${g.ahead} para enviar` : "", g.behind ? `${g.behind} para baixar` : ""].filter(Boolean).join(", ") || "Em dia com o GitHub, pelo que foi baixado por último." : "Este projeto ainda não está no GitHub."),
        h("div", { class: "acts" }, g.remote ? [runButton("Enviar", "git push", g.root), runButton("Baixar", "git pull", g.root)] : runButton("Criar no GitHub (privado)", "gh repo create --private --source=. --remote=origin", g.root))),
      h("section", {}, h("h3", {}, g.changes.length ? "Mudanças" : "Nada mudou desde a última versão"),
        secrets.length ? h("p", { class: "bad" }, `Cuidado: ${secrets[0].file} pode ter senhas. Coloque no .gitignore antes de salvar.`) : null,
        g.changes.length ? h("ul", { class: "list" }, g.changes.slice(0, 12).map((c) => h("li", {}, h("div", { class: "what" }, h("b", {}, c.file)), h("span", { class: "num" }, codes[c.code] || codes[c.code[0]] || c.code)))) : null,
        g.changes.length > 12 ? h("p", {}, `E mais ${g.changes.length - 12}.`) : null,
        g.changes.length ? save : null));
  }],

  docker: ["Docker", async (put) => {
    const load = async () => {
      const list = await call("docker");
      if (!list.length) return put(h("p", {}, "Nenhum contêiner ainda. Quando um projeto subir com o Docker, ele aparece aqui."));
      put(h("ul", { class: "list" }, list.map((c) => {
        const on = c.State === "running";
        return h("li", {}, h("div", { class: "what" }, h("b", {}, c.Names), h("small", { title: c.Image }, (on ? "Ligado" : "Desligado") + ", " + c.Image)),
          iconButton("square-terminal", "Ver registros de " + c.Names, () => { closePanel(); tell(open("~", "docker logs -f --tail 100 " + quote(c.Names), "Registros de " + c.Names)); }),
          h("button", { class: "act", onclick: async (e) => { e.currentTarget.disabled = true; await tell(call("docker-do", { item: c.Names, command: on ? "stop" : "start" })); load().catch((x) => toast(x.message)); } }, on ? "Parar" : "Ligar"));
      })));
    };
    put(h("p", {}, "Consultando o Docker..."));
    await load();
  }],

  apps: ["Instalar app", (put) => {
    let source = "ubuntu", turn = 0;
    const results = h("div", {});
    const input = h("input", { class: "field", type: "search", placeholder: "ffmpeg", "aria-label": "Nome do app", autocomplete: "off", spellcheck: false });
    const pick = (s) => { source = s; for (const b of seg.children) b.setAttribute("aria-pressed", String(b.value === s)); input.placeholder = s === "ubuntu" ? "ffmpeg" : "Firefox"; if (input.value.trim().length > 1) search(); };
    const seg = h("div", { class: "seg", role: "group", "aria-label": "Onde instalar" }, h("button", { type: "button", value: "ubuntu", onclick: () => pick("ubuntu") }, "No Ubuntu"), h("button", { type: "button", value: "windows", onclick: () => pick("windows") }, "No Windows"));
    async function search() {
      const mine = ++turn;
      results.replaceChildren(h("p", {}, "Procurando..."));
      let list;
      try { list = await call("search", { source, text: input.value }); } catch (e) { if (mine === turn) results.replaceChildren(h("p", {}, e.message)); return; }
      if (mine !== turn) return;
      if (!list.length) return results.replaceChildren(h("p", {}, "Nada com esse nome. Tente em inglês ou só uma parte do nome."));
      results.replaceChildren(h("ul", { class: "list" }, list.map((x) => h("li", {}, h("div", { class: "what" }, h("b", {}, x.id), h("small", { title: x.name }, x.name)),
        x.installed ? h("span", { class: "num ok" }, "Instalado") : h("button", { class: "act", title: x.command, onclick: () => install(x) }, "Instalar")))));
    }
    async function install(x) {
      const ok = await ask(`Instalar ${x.id}?`, [h("p", {}, source === "ubuntu" ? "Este comando vai rodar em uma nova aba. O Ubuntu pode pedir a tua senha nela." : "Este comando vai rodar em uma nova aba. O Windows pode pedir permissão de administrador."), h("code", { class: "cmd" }, x.command)], "Instalar");
      if (!ok) return;
      closePanel();
      goTo(await tell(call("install", { source, item: x.id, ...size() })));
    }
    put(seg, h("form", { onsubmit: (e) => { e.preventDefault(); search(); } }, h("div", { style: "display:flex;gap:7px" }, input, h("button", { class: "act primary", type: "submit" }, "Procurar"))), results);
    pick("ubuntu");
    input.focus();
  }],

  extensions: ["Extensões", async (put) => {
    let last = "", opened = new Set();
    const more = (title, ...kids) => {
      const d = h("details", { class: "more", open: opened.has(title) }, h("summary", {}, title), ...kids);
      d.ontoggle = () => (d.open ? opened.add(title) : opened.delete(title));
      return d;
    };
    const load = async () => {
      const x = await call("handy");
      if (JSON.stringify(x) === last) return;
      last = JSON.stringify(x);
      const keys = x.shortcut ? keyLabel(x.shortcut) : "Ctrl+Espaço";
      const ready = x.installed && x.model;
      const openHandy = (primary) => h("button", { class: "act" + (primary ? " primary" : ""), onclick: () => tell(call("handy-open").then(() => toast("O Handy abriu em outra janela."))) }, "Abrir o Handy");
      const step = (done, now, title, ...kids) => h("li", { class: done ? "done" : now ? "now" : "" }, h("div", {}, h("b", {}, title), ...(now ? kids : [])));
      put(h("section", {},
        h("h3", {}, "Handy"),
        h("p", {}, "Fale em vez de digitar. Gratuito, de código aberto, e a transcrição acontece no teu computador."),
        ready ? h("p", { class: "state ok" }, icon("circle-check"), "Pronto para usar") : null,
        h("ol", { class: "steps guide" },
          step(x.installed, !x.installed, x.installed ? "Instalado" : "Instalar",
            h("p", {}, "O Mimos instala pelo winget em uma aba e deixa a colagem pronta para o terminal."),
            h("div", { class: "acts" }, h("button", { class: "act primary", title: x.command, onclick: install }, "Instalar o Handy"))),
          step(ready, x.installed && !x.model, ready ? "Modelo de voz escolhido" : "Escolher o modelo de voz",
            h("p", {}, "Na janela do Handy, diga que você fala português e escolha um modelo marcado como recomendado que entenda português. O download acontece uma vez só."),
            h("div", { class: "acts" }, openHandy(true))),
          step(false, ready, "Falar",
            h("p", {}, "Clique no terminal ou no campo de pedir ao Claude. Segure " + (keys.startsWith("botão") ? "o " : ""), h("b", { class: "key" }, keys), ", fale e solte. O texto aparece onde estava o cursor."))),
        x.installed ? h("label", { class: "check" }, h("input", { type: "checkbox", checked: x.auto, onchange: (e) => { last = ""; tell(call("handy-auto", { on: e.target.checked })); } }), "Abrir o Handy junto com o Mimos") : null),
      x.installed ? h("section", {},
        more("Como mudar o atalho",
          h("ol", { class: "how" }, h("li", {}, "Abra o Handy pelo botão abaixo."), h("li", {}, "Nas configurações dele, clique no atalho de transcrição."), h("li", {}, "Aperte a nova tecla ou o botão do mouse.")),
          h("p", {}, "Atalho atual: ", h("b", { class: "key" }, keys), x.shortcut ? "" : " (padrão)"),
          h("div", { class: "acts" }, openHandy(false))),
        more("Como funciona com o Mimos",
          h("p", {}, "O Handy é um programa separado. Ele ouve o atalho, transcreve e cola o texto onde está o cursor, no Mimos ou em qualquer outro programa."),
          h("p", {}, "O Mimos só instala e abre o Handy. Modelo, idioma e microfone ficam nas configurações dele. Fechar o Mimos não fecha o Handy.")),
        more("Falei e nada apareceu",
          h("ol", { class: "how" }, h("li", {}, "Veja se o cursor está no lugar onde o texto deve entrar."), h("li", {}, "Confira o microfone nas configurações do Handy."), h("li", {}, "Se o outro programa foi aberto como administrador, o Windows impede a colagem."), h("li", {}, "O texto fica salvo no histórico do Handy.")))) : null);
    };
    async function install() {
      const x = JSON.parse(last);
      if (!(await ask("Instalar o Handy?", [h("p", {}, "Este comando vai rodar em uma nova aba. Se ele perguntar sobre os termos, responda na própria aba. Depois volte em Extensões para o próximo passo."), h("code", { class: "cmd" }, x.command)], "Instalar"))) return;
      goTo(await tell(call("handy-install", size())));
    }
    put(h("p", {}, "Verificando..."));
    await load();
    panelTimer = setInterval(() => { if (!document.hidden && !$("dialog").open) load().catch(() => {}); }, 3000);
  }],

  machine: ["Uso da máquina", async (put) => {
    const load = async () => {
      const list = await call("procs");
      put(h("p", {}, "O que mais usa memória dentro do WSL. Parar um programa fecha ele na hora."), h("ul", { class: "list" }, list.slice(0, 15).map((p) => h("li", {},
        h("div", { class: "what" }, h("b", {}, p.name), h("small", { title: p.cmd }, p.cmd)),
        h("span", { class: "num" }, Math.round(p.mem / 2 ** 20).toLocaleString("pt-BR") + " MB", h("br"), Math.round(p.cpu) + "%"),
        p.mine && !p.cmd.includes("/.mimos/bin/") ? iconButton("square", "Parar " + p.name, async () => {
          if (await confirmBox(`Parar ${p.name}?`, "O que ele não salvou pode se perder.", "Parar programa")) { await tell(call("stop", { pid: p.pid })); setTimeout(() => load().catch(() => {}), 500); }
        }) : h("i", { style: "width:28px" })))));
    };
    put(h("p", {}, "Medindo..."));
    await load();
    panelTimer = setInterval(() => { if (!document.hidden && !$("dialog").open && !$("panel").contains(document.activeElement)) load().catch(() => {}); }, 5000);
  }],

  restart: ["Reiniciar o WSL", (put) => {
    const who = state.tabs.filter((t) => t.claude), t = current();
    const target = t?.claude ? t : who[0];
    const busy = state.tabs.filter((x) => x.busy && !x.claude).length;
    const msg = h("textarea", { class: "field", rows: 3, placeholder: "Continue o teste do Docker de onde parou" });
    put(h("p", {}, "O Mimos continua aberto. As sessões voltam nas mesmas pastas, e cada Claude retoma a conversa dele."),
      busy ? h("p", { class: "bad" }, busy === 1 ? "1 comando em andamento será encerrado." : busy + " comandos em andamento serão encerrados.") : null,
      h("p", {}, "Contêineres do Docker e o Ollama também param. Só volta sozinho o que estiver configurado para ligar junto."),
      target ? h("label", {}, `Mensagem para ${tabName(target)} ao voltar (opcional)`, msg) : null,
      h("div", { class: "acts" }, h("button", { class: "act primary", onclick: () => { tell(call("restart", { message: msg.value, id: target && msg.value.trim() ? target.id : 0 })); closePanel(); } }, "Reiniciar WSL")));
  }],

  settings: ["Ajustes", async (put) => {
    const ready = state.phase === "pronto";
    const info = await call("connect-info");
    const connected = h("p", {}, ready ? "Verificando..." : "Disponível quando o Ubuntu ligar.");
    const versions = h("div", {}, h("p", {}, ready ? "Verificando..." : "Disponível quando o Ubuntu ligar."));
    const desktop = JSON.stringify({ mcpServers: { mimos: { command: info.command, args: ["mcp"] } } }, null, 2);
    put(
      h("section", {}, h("h3", {}, "Claude Code"), h("p", {}, "Com o conector, o Claude vê a máquina, mostra o andamento das tarefas e reinicia o WSL sem perder a conversa."), connected),
      h("section", {}, h("h3", {}, "App Claude no Windows"), h("p", {}, "No app: Configurações, Desenvolvedor, Editar configuração. Junte este trecho ao arquivo e reabra o app."), h("code", { class: "cmd", style: "white-space:pre-wrap" }, desktop),
        h("div", { class: "acts" }, h("button", { class: "act", onclick: () => navigator.clipboard.writeText(desktop).then(() => toast("Trecho copiado.")) }, "Copiar trecho"))),
      h("section", {}, h("h3", {}, "Programas no Ubuntu"), versions),
      h("section", {}, h("h3", {}, "Este app"), h("p", {}, `Mimos ${state.version || "1.0.0"}. Fechar a janela não encerra as sessões.`),
        h("div", { class: "acts" }, h("button", { class: "act", onclick: () => tell(call("shortcut").then(() => toast("Atalho criado na área de trabalho e no menu Iniciar."))) }, "Criar atalho"),
          h("button", { class: "act", onclick: async () => { if (await confirmBox("Encerrar o Mimos?", "Todas as sessões abertas serão fechadas. O Ubuntu continua ligado.", "Encerrar")) send("quit"); } }, "Encerrar o Mimos"))));
    if (!ready) return;
    const t = await call("tools");
    connected.replaceWith(t.connected ? h("p", { class: "state ok" }, icon("circle-check"), "Conectado") : h("div", { class: "acts" }, runButton("Conectar ao Claude Code", info.claudeCode, "~", true)));
    versions.replaceChildren(h("ul", { class: "list" }, t.tools.map((x) => h("li", {}, h("div", { class: "what" }, h("b", {}, x.name)), h("span", { class: "num" + (x.version ? "" : " bad") }, x.version || "Não encontrado")))));
  }],
};

// ---------- botões fixos ----------

$("new-tab").onclick = () => tell(open(here()));
$("new-project").onclick = () => newFolder(PROJECTS, "Novo projeto");
$("reload-projects").onclick = loadTree;
$("go-claude").onclick = () => tell(claude(here()));
const prompt = $("prompt");
const grow = () => { prompt.style.height = "auto"; prompt.style.height = prompt.scrollHeight + "px"; };
prompt.oninput = grow;
prompt.onkeydown = (e) => { if (e.key === "Enter" && !e.shiftKey && !e.isComposing) { e.preventDefault(); $("composer").requestSubmit(); } };
$("composer").onsubmit = async (e) => {
  e.preventDefault();
  const text = prompt.value.trim();
  if (!text) return prompt.focus();
  try { await claude(here(), text); prompt.value = ""; grow(); } catch (err) { toast(err.message); }
};

document.fonts.load('14px "JetBrains Mono"').finally(() => { render(); connect(); });
