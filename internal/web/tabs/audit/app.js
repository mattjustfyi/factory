// The history of one order, batch, lot or machine, from the audit service. The
// ID and filters are in the page's address, so a history can be linked to.
// Everything from the graph goes in as text, never as HTML.

const $ = (id) => document.getElementById(id);

function el(tag, attrs, ...children) {
  const node = document.createElement(tag);
  for (const [name, value] of Object.entries(attrs || {})) {
    node.setAttribute(name, value);
  }
  node.append(...children);
  return node;
}

// The lines a commit shows before it's opened.
const MAX_LINES = 4;

// The hub's handlers, in the page's words.
const HANDLERS = {
  Update: "machine message",
  Start: "start order",
  StartNext: "start next job",
  JobRunning: "job running",
  MixerDone: "mixer done",
  OvenDone: "oven done",
  Complete: "complete order",
  Check: "stuck job check",
  SendAgain: "send job again",
};

const FIELDS = {
  dispatchStatus: "status",
  requestState: "status",
  equipment: "machine",
  startTime: "started",
  endTime: "ended",
  unitOfMeasure: "unit",
  materialDefinition: "material",
  jobOrder: "job",
};

const TYPES = {
  OperationsRequest: "Order",
  WorkRequest: "Batch",
  JobOrder: "Job",
  JobResponse: "Job record",
  MaterialLot: "Lot",
  MaterialActual: "Material used or made",
  EquipmentProperty: "Reading",
};

const STATES = { NotResponding: "Not responding" };

// name is a record in plain words. IDs inside an order start with the order's,
// which is left out while looking at that order or something in it.
function name(id, type) {
  const m = id.match(/^(.+?)-batch-(\d+)(?:-(.+))?$/);
  if (!m) {
    return type === "OperationsRequest" ? `Order ${id.slice(-4)}` : id;
  }
  const [, order, number, rest] = m;
  const batch = `Batch ${Number(number)}` + (shownID.startsWith(order) ? "" : ` of order ${order.slice(-4)}`);
  if (!rest) {
    return batch;
  }
  const [step, ...more] = rest.split("-");
  if (step !== "mix" && step !== "bake") {
    return `${batch}'s ${rest}`;
  }
  const job = `${batch}'s ${step} job`;
  if (more.length === 0) {
    return job;
  }
  const lot = more.slice(1).join("-"); // after "response"
  return lot ? `${job}: use of ${name(lot)}` : `${job}'s record`;
}

function value(v, field) {
  if (v === null) {
    return "none";
  }
  if (/Time$|At$/.test(field) && !Number.isNaN(Date.parse(v))) {
    return new Date(v).toLocaleTimeString();
  }
  if (["jobOrder", "jobResponse", "workRequest", "materialLot"].includes(field)) {
    return name(v);
  }
  return STATES[v] || v;
}

function old(f) {
  return f.oldUnknown ? "not recorded" : value(f.old, f.name);
}

// lines is what a commit changed, one line for each record or field.
function lines(commit) {
  const out = [];
  if (commit.dropped) {
    out.push([el("strong", {}, commit.dropped === "all" ? "The whole graph was cleared" : `Cleared from the graph: ${commit.dropped}`)]);
  }
  for (const r of commit.records || []) {
    const who = name(r.id, r.type);
    if (r.created || r.deleted) {
      const amount = r.fields.find((f) => f.name === "quantity");
      const unit = r.fields.find((f) => f.name === "unitOfMeasure");
      const shown = r.created && amount?.new ? `, ${amount.new}${unit?.new ? ` ${unit.new}` : ""}` : "";
      out.push([`${who}: `, el("strong", {}, r.created ? "added" : "deleted"), shown]);
      continue;
    }
    for (const f of r.fields) {
      out.push([`${who}: `, el("span", { class: "field" }, `${FIELDS[f.name] || f.name} `),
        el("span", { class: "none" }, old(f)), " → ", el("strong", {}, value(f.new, f.name))]);
    }
  }
  return out;
}

const SERVICES = { hub: "Hub", chatbot: "Chatbot", script: "Script" };

function service(commit) {
  const s = commit.note?.service;
  return Object.hasOwn(SERVICES, s || "") ? s : "unknown";
}

function drawCommit(commit) {
  const what = lines(commit);
  const shown = what.length > MAX_LINES + 1 ? what.slice(0, MAX_LINES) : what;
  const changes = el("div", {}, ...shown.map((line) => el("div", {}, ...line)));
  if (shown.length < what.length) {
    changes.append(el("div", { class: "detail" }, `and ${what.length - shown.length} more`));
  }

  const note = commit.note || {};
  const by = service(commit);
  const who = el("div", {}, el("span", { class: `badge by-${by}` }, SERVICES[by] || "Unknown"), " ",
    by === "unknown" ? "" : HANDLERS[note.by] || note.by || "");
  const why = el("div", {}, note.because || "");
  if (note.job && !shownID.startsWith(note.job)) {
    why.append(el("div", { class: "detail" }, name(note.job)));
  }

  const at = new Date(commit.at);
  const item = el("details", { class: "commit" },
    el("summary", {},
      el("time", { class: "time", datetime: commit.at, title: at.toLocaleString() }, `${at.toLocaleDateString(undefined, { day: "numeric", month: "short" })} ${at.toLocaleTimeString()}`),
      changes, who, why));
  // Most are never opened, so what's inside is only made when one is.
  item.addEventListener("toggle", () => {
    if (item.open && item.children.length === 1) {
      item.append(drawRaw(commit));
    }
  });
  return item;
}

// drawRaw is the fields as the graph has them, the commit's number and the note.
function drawRaw(commit) {
  const rows = (commit.records || []).flatMap((r) => (r.fields.length ? r.fields : [null]).map((f) =>
    el("tr", {}, el("td", {}, TYPES[r.type] || r.type), el("td", {}, link(r.id)),
      ...(f
        ? [f.name, f.oldUnknown ? "not recorded" : f.old ?? "", f.new ?? ""]
        : ["", "", ""]).map((text) => el("td", {}, text)))));
  const raw = el("div", { class: "raw" });
  if (rows.length) {
    raw.append(el("table", {},
      el("thead", {}, el("tr", {}, ...["Record", "ID", "Field", "Old", "New"].map((h) => el("th", {}, h)))),
      el("tbody", {}, ...rows)));
  }
  raw.append(el("p", {}, `Commit ${commit.number}. Note: `, el("code", {}, commit.note ? JSON.stringify(commit.note) : "none")));
  return raw;
}

function link(id) {
  return el("a", { href: `/audit?id=${encodeURIComponent(id)}` }, id);
}

let shownID = "";
let current; // the answer on screen
let latest = 0; // so a slow answer can't replace a newer one

function setStatus(text, isError) {
  $("status").textContent = text;
  $("status").classList.toggle("error", Boolean(isError));
}

function draw() {
  const by = $("by").value;
  let commits = current.commits.filter((c) => !by || service(c) === by);
  const total = current.commits.length;
  if ($("newest").checked) {
    commits = commits.toReversed();
  }
  $("history").replaceChildren(...commits.map(drawCommit));
  let text = commits.length === total
    ? `${total} ${total === 1 ? "change" : "changes"} to ${shownID}`
    : `${commits.length} of ${total} changes to ${shownID}`;
  if (current.cut) {
    text += ". There are too many to show, so the oldest are left out. Pick a time to see them.";
  }
  setStatus(text);
}

const time = (input) => (input.value ? new Date(input.value).toISOString() : "");

async function load() {
  const n = ++latest;
  const params = new URLSearchParams({ id: shownID });
  if (time($("from"))) params.set("from", time($("from")));
  if (time($("to"))) params.set("to", time($("to")));
  if ($("readings").checked) params.set("readings", "true");
  setStatus("Loading…");
  try {
    const res = await fetch(`/api/audit/history?${params}`, { cache: "no-store" });
    if (n !== latest) return;
    if (res.status === 404) {
      current = undefined;
      $("history").replaceChildren();
      $("filters").hidden = true;
      setStatus(`Nothing is recorded with the ID ${shownID}. It has to be the whole ID.`, true);
      return;
    }
    if (!res.ok) throw new Error(`${res.status} ${res.statusText}`);
    const answer = await res.json();
    if (n !== latest) return;
    current = answer;
    $("filters").hidden = false;
    draw();
  } catch (err) {
    if (n === latest) setStatus(`Couldn't read the history: ${err.message}`, true);
  }
}

async function read(url) {
  const res = await fetch(url, { cache: "no-store" });
  if (!res.ok) throw new Error(`${res.status} ${res.statusText}`);
  return res.json();
}

// Shortcuts to the newest orders and stock lots, and the machines. If one can't
// be read, the others still show.
async function suggest() {
  const [state, lots] = await Promise.allSettled([read("/api/state"), read("/api/audit/lots")]);
  const rows = [];
  if (state.status === "fulfilled") {
    const { order, waitingOrders, pastOrders, machines } = state.value;
    const orders = [order, ...waitingOrders, ...pastOrders].filter(Boolean);
    rows.push(["Newest orders", orders.slice(0, 3).map((o) => o.id)], ["Machines", machines.map((m) => m.id)]);
  }
  if (lots.status === "fulfilled") {
    rows.push(["Newest stock lots", lots.value]);
  }
  $("suggestions").replaceChildren(...rows.filter(([, ids]) => ids.length)
    .map(([label, ids]) => el("div", {}, `${label}: `, ...ids.map(link))));
}

$("search").addEventListener("submit", (event) => {
  event.preventDefault();
  const id = $("id").value.trim();
  if (id) {
    location.assign(`/audit?id=${encodeURIComponent(id)}`);
  }
});
for (const id of ["by", "newest"]) {
  $(id).addEventListener("change", () => current && draw());
}
for (const id of ["from", "to", "readings"]) {
  $(id).addEventListener("change", load);
}
$("refresh").addEventListener("click", load);

shownID = (new URLSearchParams(location.search).get("id") || "").trim();
$("id").value = shownID;
if (shownID) {
  load();
}
suggest();
