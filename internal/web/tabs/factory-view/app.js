// Asks the web app where everything is once a second and redraws the factory.
// The code says order, batch and job. The page says operations request, work
// request and job order, which are ISA-95's names for them.
// Everything from the graph goes in as text, never as HTML.

const POLL_MS = 1000;

// A job this many seconds past its time is overdue. It allows for the time the
// machine's "done" takes to reach the graph and then the page.
const GRACE_SECONDS = 2;

const $ = (id) => document.getElementById(id);
const calm = matchMedia("(prefers-reduced-motion: reduce)");
const number = (n) => n.toLocaleString("en-GB");
const plural = (n, one, many) => `${number(n)} ${n === 1 ? one : many}`;

// el("li", {class: "x"}, "text", child) makes an element with attributes and
// children; strings become text nodes.
function el(tag, attrs, ...children) {
  const node = document.createElement(tag);
  for (const [name, value] of Object.entries(attrs || {})) {
    node.setAttribute(name, value);
  }
  node.append(...children);
  return node;
}

// setText leaves the page alone if nothing changed.
function setText(node, text) {
  if (node.textContent !== text) {
    node.textContent = text;
  }
}

let state; // the latest answer
let stateAt = 0; // when it came, by performance.now()

// ---- Lines and machines

const machineCards = new Map(); // by machine ID
let linesDrawn;

// The lines and machines are only drawn again if the graph's change. Which
// ones there are comes from the data.
function drawLines() {
  const key = JSON.stringify(state.lines.map((l) => [l.id, l.label, l.machines.map((m) => [m.id, m.label, m.kind])]));
  if (key === linesDrawn) {
    return;
  }
  linesDrawn = key;
  machineCards.clear();
  // The batches are drawn again too, as some may be on the old lines.
  tokens.forEach((t) => t.remove());
  tokens.clear();

  $("lines").replaceChildren(...state.lines.map((line) => {
    const parts = line.machines.map(machineCard);
    // The dough waits between the mixer and the oven.
    parts.splice(1, 0, el("div", { class: "buffer" }, el("div", { class: "slot", id: `slot-dough-${line.id}` }), el("p", {}, "Dough")));
    return el("div", { class: "line" }, el("h3", {}, line.label), ...parts);
  }));
  if (state.lines.length === 0) {
    $("lines").append(el("p", { class: "soft" }, "No machines in the graph."));
  }
}

function machineCard(m) {
  const picture = el("div", { class: "picture" });
  picture.innerHTML = DRAWINGS[m.kind] || "";
  picture.append(el("div", { class: "slot", id: `slot-${m.id}` }));
  const card = {
    status: el("span", { class: "status" }),
    detail: el("p", { class: "detail" }),
    fill: el("i"),
    button: el("button", { type: "button", class: "send-again", "aria-label": `Send job again, ${m.label}` }, "Send job again"),
  };
  card.button.hidden = true;
  card.button.addEventListener("click", () => sendAgain(card));
  card.node = el("div", { class: `machine ${m.kind}` },
    picture, el("h4", {}, m.label, " ", card.status), card.detail, el("div", { class: "bar" }, card.fill), card.button);
  machineCards.set(m.id, card);
  return card.node;
}

const VERBS = { mixer: "Mixing", oven: "Baking" };

// Several times a second, so the seconds and the bars move between answers.
function drawMachines() {
  const since = (performance.now() - stateAt) / 1000;
  for (const m of state.lines.flatMap((l) => l.machines)) {
    const { node, status, detail, fill, button } = machineCards.get(m.id);
    const job = m.job;
    const started = job != null && job.runningFor !== null;
    const seconds = started ? job.runningFor + since : 0;
    // Only an answer can say a job is late, not the page's own counting: the
    // job may have finished since.
    const late = started && job.runningFor > state.jobSeconds + GRACE_SECONDS;

    let look = "", says = m.state === "running" ? "Running" : "Idle";
    if (job?.problem === "Stuck") {
      [look, says] = ["stuck", "Stuck"];
    } else if (job?.problem === "NotResponding") {
      [look, says] = ["stuck", "Not responding"];
    } else if (late || job?.problem === "Late") {
      [look, says] = ["late", "Overdue"];
    } else if (started) {
      [look, says] = ["running", VERBS[m.kind] || "Running"];
    } else if (job) {
      says = "Starting";
    }
    for (const name of ["running", "late", "stuck"]) {
      node.classList.toggle(name, name === look);
    }
    setText(status, says);
    const shown = Math.floor(late ? seconds : Math.min(seconds, state.jobSeconds));
    setText(detail, !job ? "No job order"
      : !started ? `Job order: work request ${job.batch}`
      : late ? `Job order: work request ${job.batch}, ${number(shown)}\u00a0s (should be\u00a0${state.jobSeconds})`
      : `Job order: work request ${job.batch}, ${shown}\u00a0of\u00a0${state.jobSeconds}\u00a0s`);
    fill.style.width = `${Math.min(100, (seconds / state.jobSeconds) * 100)}%`;
    button.hidden = job?.problem !== "Stuck";
    button.dataset.job = job?.id ?? "";
  }
}

// ---- Batches

const tokens = new Map(); // the batches' buttons, by batch ID
let picked; // the ID of the batch being traced

const PLACES = { waiting: "queued", mixing: "being mixed", dough: "dough, waiting for the oven", baking: "in the oven", finished: "finished" };

// slotFor finds where a batch goes on the drawing now.
function slotFor(batch) {
  const kind = { mixing: "mixer", baking: "oven" }[batch.place];
  const machine = kind && state.lines.find((l) => l.id === batch.line)?.machines.find((m) => m.kind === kind);
  const id = machine ? machine.id : batch.place === "dough" ? `dough-${batch.line}` : batch.place;
  // A line that isn't shown has no slots, so its batches stay with the waiting ones.
  return $(`slot-${id}`) ?? $("slot-waiting");
}

// Moves each batch to where it is now, however many steps have been missed,
// and slides it there from wherever it was.
function drawBatches() {
  const batches = state.order?.batches ?? [];
  const first = tokens.size === 0;
  const wanted = new Set(batches.map((b) => b.id));
  const gone = [...tokens.keys()].filter((id) => !wanted.has(id));
  const moving = batches.filter((b) => !tokens.has(b.id) || tokens.get(b.id).parentNode !== slotFor(b));

  if (gone.length > 0 || moving.length > 0) {
    // A batch leaving a slot moves its neighbours up, so measure them all.
    const before = new Map([...tokens].map(([id, t]) => [id, t.getBoundingClientRect()]));
    for (const id of gone) {
      tokens.get(id).remove();
      tokens.delete(id);
    }
    for (const b of moving) {
      let token = tokens.get(b.id);
      if (!token) {
        token = el("button", { type: "button" }, String(b.number));
        token.addEventListener("click", () => pick(b.id));
        tokens.set(b.id, token);
      }
      const focused = document.activeElement === token;
      slotFor(b).append(token);
      if (focused) {
        token.focus({ preventScroll: true });
      }
    }
    if (!first && !calm.matches) {
      slide(before);
    }
  }

  for (const b of batches) {
    const token = tokens.get(b.id);
    const look = `batch ${b.place}`;
    if (token.className !== look) {
      token.className = look;
      token.setAttribute("aria-label", `Work request ${b.number}, ${PLACES[b.place]}`);
    }
    token.setAttribute("aria-pressed", b.id === picked);
  }
}

function slide(before) {
  for (const [id, token] of tokens) {
    const from = before.get(id);
    token.getAnimations().forEach((a) => a instanceof CSSTransition || a.cancel());
    const to = token.getBoundingClientRect();
    if (from && (from.x !== to.x || from.y !== to.y)) {
      token.animate(
        [{ transform: `translate(${from.x - to.x}px, ${from.y - to.y}px)`, zIndex: 1 }, { transform: "none", zIndex: 1 }],
        { duration: 600, easing: "cubic-bezier(.3,.7,.3,1)" },
      );
    }
  }
}

// ---- The orders and ingredients

// The current order and the queued ones, as cards of the same kind.
function drawOrders() {
  const o = state.order;
  setText($("current-heading"), !o ? "Current operations request"
    : `${o.finished >= o.loaves ? "Last" : "Current"} operations request: ${o.name}`);
  setText($("loaves"), o ? plural(o.finished, "loaf", "loaves") : "");
  $("held").hidden = !state.held;
  setText($("held"), state.held ? `Operations request ${state.held} can't start: there aren't enough ingredients.` : "");

  const key = JSON.stringify([o && [o.name, o.loaves, o.finished, underway(o)], state.queued]);
  const list = $("orders");
  if (list.dataset.key === key) {
    return;
  }
  list.dataset.key = key;
  if (!o) {
    list.replaceChildren(el("li", { class: "soft" }, "None yet. Press the button to start one."));
    return;
  }
  const status = o.finished >= o.loaves ? "Completed" : underway(o) ? "Running" : "Waiting";
  const bar = el("i");
  bar.style.width = `${(o.finished / o.loaves) * 100}%`;
  list.replaceChildren(
    orderCard(o.name, status, `${number(o.finished)} of ${number(o.loaves)} loaves`, el("div", { class: "bar" }, bar)),
    ...state.queued.map((q, i) => orderCard(q.name, i === 0 ? "Queued, next" : "Queued", plural(q.loaves, "loaf", "loaves"))),
  );
}

// underway says whether any of an order's batches have reached a machine.
const underway = (o) => o.batches.some((b) => b.place !== "waiting" || b.line);

function orderCard(name, status, loaves, ...more) {
  return el("li", { class: `order ${status.split(",")[0].toLowerCase()}` },
    el("h3", {}, name, " ", el("span", { class: "status" }, status)), el("p", {}, loaves), ...more);
}

function drawIngredients() {
  const key = JSON.stringify(state.ingredients);
  const list = $("ingredients");
  if (list.dataset.key === key) {
    return;
  }
  list.dataset.key = key;
  list.replaceChildren(...state.ingredients.map((i) => el("div", { class: i.orders === 0 ? "short" : "" },
    el("dt", {}, i.label),
    el("dd", {}, `${number(i.left)} ${i.unit}`),
    el("dd", { class: "soft" }, i.orders === 0 ? "Not enough for an operations request" : `Enough for ${plural(i.orders, "more operations request", "more operations requests")}`),
  )));
}

// ---- Tracing

let traced; // what the trace on the page was drawn for

function pick(id) {
  if (id !== picked) {
    pickedLot = undefined;
    drawMadeFrom();
  }
  picked = id;
  drawBatches();
  drawTrace();
  // On a phone the trace is below the drawing, out of sight.
  $("trace").scrollIntoView({ block: "nearest", behavior: calm.matches ? "auto" : "smooth" });
}

// Reads the picked batch's trace when it's picked and each time the batch
// moves on. Once its order has left the drawing, the last trace stays.
async function drawTrace() {
  const batch = state.order?.batches.find((b) => b.id === picked);
  const key = `${picked} ${batch?.place}`;
  if (!batch || key === traced) {
    return;
  }
  traced = key;
  try {
    const res = await fetch(`/api/factory-view/batches/${encodeURIComponent(picked)}/trace`, { cache: "no-store" });
    if (!res.ok) {
      throw new Error(`${res.status} ${res.statusText}`);
    }
    const trace = await res.json();
    if (key === traced) { // not if another batch was picked meanwhile
      showTrace(trace);
    }
  } catch (err) {
    if (key === traced) {
      traced = undefined; // try again with the next answer
      $("trace-body").replaceChildren(el("p", { class: "error" }, `Couldn't read the genealogy: ${err.message}`));
    }
  }
}

const time = (t) => new Date(t).toLocaleTimeString("en-GB");

function lots(list, name = (l) => el("span", { class: "lot" }, l.id)) {
  return el("ul", {}, ...list.map((l) => el("li", {},
    `${number(l.quantity)} ${l.unit === "loaf" && l.quantity !== 1 ? "loaves" : l.unit}${l.unit === "loaf" ? "" : ` ${l.material.toLowerCase()}`}`,
    name(l))));
}

// lotButton is an ingredient lot's name, which traces it forwards when pressed.
function lotButton({ id }) {
  const button = el("button", { type: "button", class: "lot", "data-lot": id, "aria-pressed": id === pickedLot }, id);
  button.addEventListener("click", () => {
    pickedLot = id === pickedLot ? undefined : id;
    drawMadeFrom(true);
  });
  return button;
}

// ranOn says where and when a job ran.
function ranOn(job, verb) {
  if (!job?.started) {
    return el("p", { class: "soft" }, `Not ${verb} yet`);
  }
  return el("p", { class: "soft" }, job.finished
    ? `${verb[0].toUpperCase()}${verb.slice(1)} on ${job.machine}, ${time(job.started)} to ${time(job.finished)}`
    : `On ${job.machine} since ${time(job.started)}`);
}

// Backwards: the bread, the dough it was baked from, and the ingredients that
// went into the dough.
function showTrace({ order, batch, mix, bake }) {
  setText($("trace-heading"), `Genealogy: operations request ${order}, work request ${batch}`);
  if (!mix) {
    $("trace-body").replaceChildren(el("p", { class: "soft" }, "Nothing here yet: it's still waiting to be mixed."));
    return;
  }
  // The dough lot the bread was baked from, or until then the one that was made.
  const dough = bake?.used.length ? bake.used : mix.made;
  $("trace-body").replaceChildren(el("ol", {},
    el("li", { class: "bread" }, el("h3", {}, "Bread"), lots(bake?.made ?? []), ranOn(bake, "baked")),
    el("li", { class: "dough-step" }, el("h3", {}, "Dough"), lots(dough), ranOn(mix, "mixed")),
    el("li", {}, el("h3", {}, "Ingredients"), lots(mix.used, lotButton),
      el("p", { class: "soft" }, mix.used.length ? "Pick a lot to see everything made from it." : "Recorded once the dough is mixed")),
  ));
}

// ---- Tracing forwards, from an ingredient lot to every batch made from it

let pickedLot; // the ID of the lot being traced
let lotTraced; // what the list on the page was drawn for

// Reads the picked lot's batches when it's picked, and again each time a batch
// moves on.
async function drawMadeFrom(pressed = false) {
  for (const button of document.querySelectorAll("#trace [data-lot]")) {
    button.setAttribute("aria-pressed", button.dataset.lot === pickedLot);
  }
  const box = $("made-from");
  if (!pickedLot) {
    lotTraced = undefined;
    box.hidden = true;
    box.replaceChildren();
    return;
  }
  const key = JSON.stringify([pickedLot, state.order?.name, state.order?.batches.map((b) => b.place)]);
  if (key === lotTraced) {
    return;
  }
  lotTraced = key;
  try {
    const res = await fetch(`/api/factory-view/lots/${encodeURIComponent(pickedLot)}/made-from`, { cache: "no-store" });
    if (!res.ok) {
      throw new Error(`${res.status} ${res.statusText}`);
    }
    const made = await res.json();
    if (key !== lotTraced) { // another lot was picked meanwhile
      return;
    }
    showMadeFrom(made);
  } catch (err) {
    if (key !== lotTraced) {
      return;
    }
    lotTraced = undefined; // try again with the next answer
    box.replaceChildren(el("p", { class: "error" }, `Couldn't trace the lot: ${err.message}`));
  }
  box.hidden = false;
  if (pressed) {
    box.scrollIntoView({ block: "nearest", behavior: calm.matches ? "auto" : "smooth" });
  }
}

function showMadeFrom({ lot, material, left, unit, total, orders }) {
  const listed = orders.reduce((n, o) => n + o.batches.length, 0);
  $("made-from").replaceChildren(
    el("h3", {}, `Made from ${lot}`),
    el("p", { class: "soft" }, `${plural(total, "work request", "work requests")} used this ${material.toLowerCase()}. `
      + (left > 0 ? `${number(left)} ${unit} of it is left.` : "It's all used up.")
      + (listed < total ? ` These are the latest ${number(listed)}.` : "")),
    el("ul", {}, ...orders.map((o) => el("li", {},
      el("h4", {}, o.name),
      el("ul", { class: "slot", "aria-label": `Work requests of ${o.name}` }, ...o.batches.map((b) =>
        el("li", { class: `batch ${b.place}`, title: PLACES[b.place] },
          String(b.number), el("span", { class: "unseen" }, `, ${PLACES[b.place]}`)))),
    ))),
  );
}

// ---- Buttons

const RESULT_MS = 8000; // how long a button's answer stays

let resultTimer;

function setResult(text, isError = false) {
  clearTimeout(resultTimer);
  resultTimer = setTimeout(() => setText($("result"), ""), RESULT_MS);
  setText($("result"), text);
  $("result").classList.toggle("error", isError);
}

// press sends a button's request, and says how it went.
async function press(button, url, { sending, refused, sent }) {
  button.disabled = true;
  setResult(sending);
  try {
    const res = await fetch(url, { method: "POST" });
    if (res.status === 409) {
      setResult(refused);
    } else if (res.status === 429) {
      setResult("Too many presses. Try again in a few seconds.", true);
    } else if (!res.ok) {
      throw new Error(`${res.status} ${res.statusText}`);
    } else {
      setResult(sent);
    }
  } catch (err) {
    setResult(`That didn't work: ${err.message}`, true);
  } finally {
    button.disabled = false;
  }
}

$("order-button").addEventListener("click", () => press($("order-button"), "/api/erp/orders", {
  sending: "Sending operations request…",
  refused: "Queue full. Try again when an operations request finishes.",
  sent: "Operations request sent.",
}));

// The hub clears the problem once it has sent the job, which hides the button.
function sendAgain({ button }) {
  press(button, `/api/floor/jobs/${encodeURIComponent(button.dataset.job)}/send-again`, {
    sending: "Sending job order…",
    refused: "That job order isn't stuck any more.",
    sent: "Asked to send the job order again.",
  });
}

// ---- Refreshing

let timer;
let asking = false;

// One request at a time, and none while the browser tab is in the background.
async function poll() {
  clearTimeout(timer);
  if (asking || document.hidden) {
    return;
  }
  asking = true;
  try {
    const res = await fetch("/api/factory-view/state", { cache: "no-store" });
    if (!res.ok) {
      throw new Error(`${res.status} ${res.statusText}`);
    }
    state = await res.json();
    stateAt = performance.now();
    drawLines();
    drawMachines();
    drawBatches();
    drawOrders();
    drawIngredients();
    drawTrace();
    drawMadeFrom();
    $("stale").hidden = true;
  } catch (err) {
    // Keep the last drawing on screen and say it's stale.
    $("stale").hidden = false;
    setText($("stale"), `Couldn't update: ${err.message}`);
  } finally {
    asking = false;
    timer = setTimeout(poll, POLL_MS);
  }
}

document.addEventListener("visibilitychange", poll);

// Stops with the answers, so the drawing doesn't move when it's stale.
setInterval(() => {
  if (state && performance.now() - stateAt < 3 * POLL_MS) {
    drawMachines();
  }
}, 200);

poll();
