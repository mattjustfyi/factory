// Asks the web app what each machine says it's doing, once a second, and draws
// the floor. None of it comes from the data hub. Everything a machine says goes
// into the panel as text, never as HTML.

const POLL_MS = 1000;
const LIGHTS = { running: "#22c55e", done: "#ffb31a" };

const $ = (id) => document.getElementById(id);
const svg = $("floor");

let machines = new Map(); // what each said last, or null if it didn't answer
let picked = null; // the machine whose panel is open

function stateOf(id) {
  if (!machines.has(id)) {
    return "unknown";
  }
  const state = machines.get(id)?.state;
  return state in WORDS ? state : "off";
}

// The drawing is only made again when something on it changes, so the
// animations don't jump every second.
let drawnAs;
function draw() {
  const ids = BANDS.flatMap((b) => [b.mixer, b.oven]);
  const as = JSON.stringify([ids.map(stateOf), picked, $("scroller").clientWidth]);
  if (as === drawnAs) {
    return;
  }
  drawnAs = as;
  const focused = document.activeElement?.closest?.("#floor [data-id]")?.dataset.id;
  drawFloor(svg, stateOf, picked);
  if (focused) {
    svg.querySelector(`[data-id="${focused}"]`).focus({ preventScroll: true });
  }
}

// ---- The panel

// el("dd", {class: "x"}, "text", child) makes an element with attributes and
// children; strings become text nodes.
function el(tag, attrs, ...children) {
  const node = document.createElement(tag);
  for (const [name, value] of Object.entries(attrs || {})) {
    node.setAttribute(name, value);
  }
  node.append(...children);
  return node;
}

const item = (name, ...value) => [el("dt", {}, name), el("dd", {}, ...value)];

const OUTCOMES = {
  sending: "Waiting for Redpanda to confirm",
  confirmed: "✓ Redpanda confirmed",
  lost: "✗ Not confirmed: the machine gave up sending",
};

function progress(m) {
  const done = m.state === "done";
  const seconds = Math.min(Math.floor(m.elapsedSeconds), m.jobSeconds);
  const bar = el("i");
  bar.style.width = `${done ? 100 : (100 * m.elapsedSeconds) / m.jobSeconds}%`;
  bar.style.background = LIGHTS[m.state];
  return item("Progress", done ? "Finished" : `${seconds} of ${m.jobSeconds} seconds`, el("div", { class: "bar" }, bar));
}

function panelBody(id) {
  const m = machines.get(id);
  if (!m) {
    return machines.has(id) ? item("Status", "The machine isn't answering, so there's nothing to read.") : [];
  }
  const sent = m.messages.map((s) => [
    el("pre", {}, JSON.stringify(s.message)),
    el("span", { class: "sent" }, OUTCOMES[s.outcome] || s.outcome),
  ]);
  return [
    ...item("Job ID", m.jobOrder ? el("code", {}, m.jobOrder) : "None since it was switched on"),
    ...(m.jobOrder ? progress(m) : []),
    ...item("Jobs finished since switched on", String(m.jobsFinished)),
    ...item("Last messages sent", ...(sent.length ? sent.flat() : ["None"])),
  ];
}

let panelAs;
function panel() {
  $("panel").hidden = !picked;
  $("stage").classList.toggle("open", !!picked);
  document.body.classList.toggle("sheet", !!picked);
  if (!picked) {
    panelAs = undefined;
    return;
  }
  // Left alone if nothing changed, so text stays selected.
  const as = JSON.stringify([picked, stateOf(picked), machines.get(picked)]);
  if (as === panelAs) {
    return;
  }
  panelAs = as;
  const state = stateOf(picked);
  const spare = BANDS.some((b) => b.spare && (b.mixer === picked || b.oven === picked));
  const dot = el("span", { class: "dot" });
  dot.style.background = LIGHTS[state] || "#6b7079";
  $("panel-name").textContent = picked;
  $("panel-state").replaceChildren(dot, ` ${WORDS[state]}${spare ? " · line not in use" : ""}`);
  $("panel-body").replaceChildren(...panelBody(picked));
}

function pick(id) {
  picked = id;
  panel();
  draw();
  // On a phone, keep the floor above the panel.
  if (id && matchMedia("(max-width: 52rem)").matches) {
    $("scroller").scrollIntoView();
  }
}

svg.addEventListener("click", (e) => {
  const g = e.target.closest("[data-id], [data-for]");
  pick(g ? g.dataset.id || g.dataset.for : null);
});
svg.addEventListener("keydown", (e) => {
  const g = e.target.closest("[data-id]");
  if (g && (e.key === "Enter" || e.key === " ")) {
    e.preventDefault();
    pick(g.dataset.id);
  }
});
$("close").addEventListener("click", () => pick(null));
new ResizeObserver(() => draw()).observe($("scroller"));

// ---- Asking

let asking = false;
let timer;

async function poll() {
  clearTimeout(timer);
  if (asking || document.hidden) {
    return;
  }
  asking = true;
  try {
    const res = await fetch("/api/factory-floor/machines", { signal: AbortSignal.timeout(5000) });
    if (!res.ok) {
      throw new Error(`the web app answered ${res.status}`);
    }
    const answer = await res.json();
    machines = new Map(answer.machines.map((m) => [m.equipment, m.status]));
    $("stale").hidden = true;
    draw();
    panel();
  } catch (err) {
    // Keep the last drawing on screen and say it's stale.
    $("stale").hidden = false;
    $("stale").textContent = `Couldn't update: ${err.message}`;
  } finally {
    asking = false;
    timer = setTimeout(poll, POLL_MS);
  }
}

document.addEventListener("visibilitychange", poll);
draw();
poll();
