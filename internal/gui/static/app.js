"use strict";

// Winnow GUI. All dynamic text is inserted as text nodes, so file names and
// other scanned data can never be interpreted as markup.

const state = { scanners: [], results: [], selected: new Set(), busy: false, groupUpdaters: [] };

const $ = (id) => document.getElementById(id);

function h(tag, props, ...children) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(props || {})) {
    if (k === "class") el.className = v;
    else if (k === "text") el.textContent = v;
    else if (k.startsWith("on")) el.addEventListener(k.slice(2), v);
    else if (v === true) el.setAttribute(k, "");
    else if (v !== false && v != null) el.setAttribute(k, v);
  }
  for (const c of children.flat()) {
    if (c == null) continue;
    el.append(c.nodeType ? c : document.createTextNode(String(c)));
  }
  return el;
}

function fmtSize(n) {
  if (n < 0) return "unknown";
  if (n < 1024) return n + " B";
  const units = ["KiB", "MiB", "GiB", "TiB"];
  let v = n / 1024, i = 0;
  while (v >= 1024 && i < units.length - 1) { v /= 1024; i++; }
  return v.toFixed(1) + " " + units[i];
}

async function api(path, body) {
  const opts = body === undefined
    ? { method: "GET" }
    : { method: "POST", headers: { "Content-Type": "application/json", "X-Winnow": "1" }, body: JSON.stringify(body) };
  const res = await fetch(path, opts);
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(data.error || res.statusText);
  return data;
}

function allItems() {
  return state.results.flatMap((r) => r.items);
}

function setBusy(b, msg) {
  state.busy = b;
  $("results").setAttribute("aria-busy", b ? "true" : "false");
  for (const id of ["btn-scan", "btn-preview", "btn-clean"]) $(id).disabled = b;
  $("scan-status").textContent = msg || "";
}

// ------------------------------------------------------------- scanners

function chip(s) {
  const cb = h("input", { type: "checkbox", value: s.id, checked: !s.deep && !s.inventory });
  return h("label", { class: "chip", title: s.description }, cb, s.name, s.deep ? h("small", { text: "slow" }) : null);
}

function renderScanners() {
  const sys = $("scanner-list");
  const pkg = $("package-list");
  const apps = $("app-list");
  sys.replaceChildren();
  pkg.replaceChildren();
  apps.replaceChildren();
  for (const s of state.scanners) {
    const box = !s.inventory ? sys : s.id.startsWith("app-") ? apps : pkg;
    box.append(chip(s));
  }
}

function chosenScanners() {
  return [...document.querySelectorAll("#scanner-list input:checked, #package-list input:checked, #app-list input:checked")].map((i) => i.value);
}

async function scan() {
  const ids = chosenScanners();
  if (ids.length === 0) { $("scan-status").textContent = "Choose at least one scanner."; return; }
  setBusy(true, "Scanning...");
  try {
    const data = await api("/api/scan", { scanners: ids, deep: false });
    state.results = data.results;
    state.selected = new Set(allItems().filter((i) => i.selected).map((i) => i.id));
    renderResults();
    setBusy(false, "Scan finished.");
  } catch (e) {
    setBusy(false, "Scan failed: " + e.message);
  }
}

// -------------------------------------------------------------- results

function riskBadge(it) {
  const kind = it.action.kind === "report_only" ? "report" : it.risk;
  return h("span", { class: "badge " + kind, text: kind === "report" ? "report only" : it.risk + " risk" });
}

function explainPanel(it) {
  const rows = [
    ["What it is", it.explain.what],
    ["Why it exists", it.explain.why],
    ["If removed", it.explain.if_removed],
    ["How to undo", it.explain.undo],
    ["Winnow will", h("code", { text: it.action_text })],
  ];
  if (it.path) rows.push(["Path", h("code", { text: it.path })]);
  if (it.detail && it.detail.length) {
    rows.push(["Details", h("ul", {}, it.detail.map((d) => h("li", { text: d })))]);
  }
  const dl = h("dl");
  for (const [k, v] of rows) {
    if (!v) continue;
    dl.append(h("dt", { text: k }), h("dd", {}, v));
  }
  return h("div", { class: "explain" }, dl);
}

// itemRow builds one row. cb is null for report-only items.
function itemRow(it) {
  const reportOnly = it.action.kind === "report_only";
  const cb = reportOnly ? null : h("input", {
    type: "checkbox", checked: state.selected.has(it.id), "aria-label": "Select " + it.title,
    onchange: (e) => { e.target.checked ? state.selected.add(it.id) : state.selected.delete(it.id); updateBar(); },
  });
  let panel = null;
  const panelId = "explain-" + it.id.replace(/[^a-z0-9]/gi, "-");
  const btn = h("button", {
    class: "ghost explain-btn", type: "button", "aria-expanded": "false", "aria-controls": panelId,
    "aria-label": "Explain " + it.title,
    onclick: () => {
      if (panel) { panel.remove(); panel = null; btn.setAttribute("aria-expanded", "false"); return; }
      panel = explainPanel(it);
      panel.id = panelId;
      row.append(panel);
      btn.setAttribute("aria-expanded", "true");
    },
  }, "Explain");
  const hideBtn = h("button", {
    class: "ghost hide-btn", type: "button", "aria-label": "Hide " + it.title + " from future scans",
    title: "Stop showing this item. You can bring it back from Hidden items.",
    onclick: () => hideItem(it),
  }, "Hide");
  const sub = it.path || (it.detail && it.detail[0]) || "";
  const row = h("div", { class: "item", role: "group", "aria-label": it.title },
    h("div", { class: "item-head" },
      cb || h("span", { class: "spacer" }),
      h("div", { class: "item-title" },
        h("div", { class: "t", text: it.title }),
        sub ? h("div", { class: "p", text: sub }) : null),
      h("span", { class: "size", text: fmtSize(it.size) }),
      riskBadge(it),
      btn, hideBtn));
  row.dataset.search = (it.title + " " + sub).toLowerCase();
  return { row, cb };
}

function renderGroup(r) {
  const cleanable = r.items.filter((i) => i.action.kind !== "report_only");
  const recommended = cleanable.filter((i) => i.selected);
  const rows = r.items.map((it) => ({ it, ...itemRow(it) }));
  const noun = !r.scanner.inventory ? "items" : r.scanner.id.startsWith("app-") ? "applications" : "packages";

  const meta = h("span", { class: "g-meta" });
  const hint = h("span", { class: "hint" });
  const refresh = () => {
    const sel = cleanable.filter((i) => state.selected.has(i.id)).length;
    const base = r.items.length ? r.items.length + " " + noun + ", " + fmtSize(r.total_bytes) : "nothing found";
    meta.textContent = base + (cleanable.length ? " · " + sel + " selected" : "") + (r.ignored ? " · " + r.ignored + " hidden" : "");
  };
  state.groupUpdaters.push(refresh);

  // Select/deselect apply to the rows currently shown, so a filter narrows them.
  const setRows = (pick) => {
    for (const x of rows) {
      if (!x.cb || x.row.hidden) continue;
      const on = pick(x.it);
      x.cb.checked = on;
      if (on) state.selected.add(x.it.id); else state.selected.delete(x.it.id);
    }
    updateBar();
  };

  const g = h("details", { class: "group", open: r.items.length > 0 || !!r.error, "data-scanner": r.scanner.id });
  g.append(h("summary", {}, h("span", { class: "g-name", text: r.scanner.name }), meta));
  if (r.error) g.append(h("div", { class: "g-err", text: r.error }));
  if (!r.items.length && !r.error) g.append(h("div", { class: "g-none", text: "Nothing to clean here." }));

  if (cleanable.length) {
    const tools = h("div", { class: "g-tools" },
      h("button", { class: "ghost", type: "button", "data-act": "select-all", title: "Select all in " + r.scanner.name, onclick: () => setRows(() => true) }, "Select all"),
      h("button", { class: "ghost", type: "button", "data-act": "deselect-all", title: "Deselect all in " + r.scanner.name, onclick: () => setRows(() => false) }, "Deselect all"),
      recommended.length
        ? h("button", { class: "ghost", type: "button", "data-act": "select-recommended", title: "Select only what Winnow recommends", onclick: () => setRows((it) => it.selected) }, "Select recommended")
        : null);
    if (r.items.length > 12) {
      const input = h("input", {
        type: "search", class: "filter", placeholder: "Filter " + noun + "...", "aria-label": "Filter " + r.scanner.name,
        oninput: (e) => {
          const q = e.target.value.trim().toLowerCase();
          let shown = 0;
          for (const x of rows) { x.row.hidden = q !== "" && !x.row.dataset.search.includes(q); if (!x.row.hidden) shown++; }
          hint.textContent = q ? "Select all / Deselect all now apply to the " + shown + " shown." : "";
        },
      });
      tools.append(input);
    }
    tools.append(hint);
    g.append(tools);
  }
  for (const x of rows) g.append(x.row);
  return g;
}

function renderResults() {
  const box = $("results");
  box.replaceChildren();
  state.groupUpdaters = [];
  $("empty").hidden = state.results.length > 0;
  for (const r of state.results) box.append(renderGroup(r));
  updateBar();
}

function updateBar() {
  const sel = allItems().filter((i) => state.selected.has(i.id));
  const total = sel.reduce((n, i) => n + Math.max(i.size, 0), 0);
  $("bar").hidden = state.results.length === 0;
  $("sel-count").textContent = sel.length + (sel.length === 1 ? " item selected" : " items selected");
  $("sel-size").textContent = sel.length ? "about " + fmtSize(total) : "";
  $("btn-preview").disabled = $("btn-clean").disabled = state.busy || sel.length === 0;
  for (const f of state.groupUpdaters) f();
}

// ----------------------------------------------------------- hidden items

async function hideItem(it) {
  try {
    await api("/api/ignore", { id: it.id });
  } catch (e) {
    $("scan-status").textContent = "Could not hide it: " + e.message;
    return;
  }
  for (const r of state.results) {
    if (r.items.some((i) => i.id === it.id)) {
      r.items = r.items.filter((i) => i.id !== it.id);
      r.total_bytes = r.items.reduce((n, i) => n + Math.max(i.size, 0), 0);
      r.ignored = (r.ignored || 0) + 1;
    }
  }
  state.selected.delete(it.id);
  renderResults();
  $("scan-status").textContent = "Hidden \u201c" + it.title + "\u201d. Bring it back from Hidden items.";
  $("results").focus();
}

async function showHidden() {
  const body = $("hidden-body");
  body.replaceChildren();
  try {
    const data = await api("/api/ignore");
    if (!data.entries.length) body.append(h("p", { class: "muted", text: "Nothing is hidden." }));
    for (const e of data.entries) {
      const btn = h("button", {
        class: "ghost", type: "button", "aria-label": "Show " + (e.Title || e.ID) + " again",
        onclick: async () => {
          try {
            await api("/api/ignore", { id: e.ID, undo: true });
            row.remove();
            $("hidden-note").textContent = "Shown again. Scan to see it in the list.";
            $("hidden-close").focus(); // the button that had focus is gone

          } catch (err) {
            $("hidden-note").textContent = "Could not change it: " + err.message;
          }
        },
      }, "Show again");
      const row = h("div", { class: "out-row hidden-row" }, h("span", { class: "st skipped", text: "hidden" }),
        h("div", {}, h("div", { text: e.Title || e.ID }), h("div", { class: "out-msg", text: e.ID })), btn);
      body.append(row);
    }
  } catch (e) {
    body.append(h("p", { text: "Could not load the list: " + e.message }));
  }
  $("hidden-note").textContent = "";
  $("dlg-hidden").showModal();
}

// ---------------------------------------------------------------- clean

function outcomeRow(o) {
  return h("div", { class: "out-row" },
    h("span", { class: "st " + o.status, text: o.status }),
    h("div", {}, h("div", { text: o.title }), o.message ? h("div", { class: "out-msg", text: o.message }) : null));
}

function showOutcomes(title, outcomes, dry) {
  $("outcome-title").textContent = title;
  const body = $("outcome-body");
  body.replaceChildren();
  let freed = 0, trashed = 0;
  for (const o of outcomes) { freed += o.freed; trashed += o.trashed; body.append(outcomeRow(o)); }
  if (!dry) {
    const parts = ["Freed " + fmtSize(freed)];
    if (trashed > 0) parts.push("moved " + fmtSize(trashed) + " to the Trash (empty it to free the space)");
    body.prepend(h("p", { text: parts.join(", ") + "." }));
  }
  $("dlg-outcome").showModal();
}

async function runClean(dry) {
  const ids = [...state.selected];
  if (!ids.length) return;
  setBusy(true, dry ? "Checking..." : "Cleaning...");
  try {
    const data = await api("/api/clean", { ids, dry_run: dry, permanent: $("chk-permanent").checked });
    showOutcomes(dry ? "Preview: nothing was changed" : "Cleanup finished", data.outcomes, dry);
    if (!dry) {
      const done = new Set(data.outcomes.filter((o) => o.status === "ok").map((o) => o.item_id));
      for (const r of state.results) r.items = r.items.filter((i) => !done.has(i.id));
      for (const r of state.results) r.total_bytes = r.items.reduce((n, i) => n + Math.max(i.size, 0), 0);
      done.forEach((id) => state.selected.delete(id));
      renderResults();
      $("results").focus();
    }
    setBusy(false, "");
  } catch (e) {
    setBusy(false, "Failed: " + e.message);
  }
  updateBar();
}

function confirmClean() {
  const sel = allItems().filter((i) => state.selected.has(i.id));
  if (!sel.length) return;
  const total = sel.reduce((n, i) => n + Math.max(i.size, 0), 0);
  const perm = $("chk-permanent").checked;
  const needsPw = sel.some((i) => i.action.kind === "priv_op");
  const hasApt = sel.some((i) => i.scanner === "pkg-apt" || i.scanner === "app-deb");
  let text = sel.length + " items, about " + fmtSize(total) + ". ";
  text += perm ? "Files will be deleted permanently. " : "Files in your home folder go to the Trash first. ";
  if (needsPw) text += "Some steps need administrator rights, so you will be asked for your password. ";
  if (hasApt) text += "Uninstalling APT packages and applications can also remove packages that depend on them; press Preview first to see the full list.";
  $("confirm-text").textContent = text;
  const dlg = $("dlg-confirm");
  dlg.returnValue = "";
  dlg.showModal();
}

async function showHistory() {
  const body = $("history-body");
  body.replaceChildren();
  try {
    const data = await api("/api/log?n=100");
    if (!data.entries.length) body.append(h("p", { class: "muted", text: "No actions recorded yet." }));
    if (data.reinstall && data.reinstall.length) {
      body.append(h("p", { class: "restore-title", text: "To put back the packages and apps Winnow removed, run:" }));
      for (const c of data.reinstall) body.append(h("pre", { class: "restore-cmd" }, h("code", { text: c })));
    }
    for (const e of data.entries.slice().reverse()) {
      body.append(outcomeRow({
        status: e.status, title: e.title,
        message: new Date(e.time).toLocaleString() + " · " + fmtSize(e.freed + e.trashed) + (e.message ? " · " + e.message : ""),
      }));
    }
  } catch (e) {
    body.append(h("p", { text: "Could not load history: " + e.message }));
  }
  $("dlg-history").showModal();
}

// ----------------------------------------------------------------- boot

async function init() {
  $("btn-scan").addEventListener("click", scan);
  // "Include slow scanners" ticks (or unticks) the slow scanner chips.
  $("chk-deep").addEventListener("change", (e) => {
    const deepIds = new Set(state.scanners.filter((s) => s.deep).map((s) => s.id));
    for (const cb of $("scanner-list").querySelectorAll("input")) {
      if (deepIds.has(cb.value)) cb.checked = e.target.checked;
    }
  });
  $("btn-preview").addEventListener("click", () => runClean(true));
  $("btn-clean").addEventListener("click", confirmClean);
  $("btn-history").addEventListener("click", showHistory);
  $("btn-hidden").addEventListener("click", showHidden);
  $("hidden-close").addEventListener("click", () => $("dlg-hidden").close());
  $("outcome-close").addEventListener("click", () => $("dlg-outcome").close());
  $("history-close").addEventListener("click", () => $("dlg-history").close());
  $("dlg-confirm").addEventListener("close", (e) => { if (e.target.returnValue === "ok") runClean(false); });
  try {
    const info = await api("/api/info");
    state.scanners = info.scanners;
    $("version").textContent = "v" + info.version + " · kernel " + info.kernel;
    $("root-warning").hidden = !info.is_root;
    renderScanners();
  } catch (e) {
    $("scan-status").textContent = "Cannot reach Winnow: " + e.message;
  }
}

init();
