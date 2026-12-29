// Asks the web app for the latest state every 2 seconds and redraws the
// page. Everything from the graph goes in as text, never as HTML.

const POLL_MS = 2000;

// el("li", {class: "x"}, "text", child) makes an element with attributes and
// children; strings become text nodes.
function el(tag, attrs, ...children) {
  const node = document.createElement(tag);
  for (const [name, value] of Object.entries(attrs || {})) {
    node.setAttribute(name, value);
  }
  for (const child of children) {
    node.append(child);
  }
  return node;
}

function empty(text) {
  return el("p", { class: "empty" }, text);
}

// historyLink is an ID that opens its history on the Audit tab.
function historyLink(id) {
  return el("a", { href: `/audit?id=${encodeURIComponent(id)}`, title: "Show its history" }, id);
}

// Held is ISA-95's word for an order that can't go ahead; here that's only
// ever for lack of stock.
function orderState(state) {
  return state === "Held" ? "waiting for materials" : state;
}

// ERP: the status of the order sent last.
function drawERP(state) {
  const box = document.getElementById("erp-status");
  const o = state.newestOrder;
  if (!o) {
    box.replaceChildren(empty("No orders yet."));
    return;
  }
  box.replaceChildren(
    el("p", {}, "Newest order: ", el("strong", {}, o.label || o.id), ` (${o.quantity} loaves), ${orderState(o.state)}`),
  );
}

// orderList draws orders as a list, in the given kind of list element.
function orderList(tag, orders) {
  return el(tag, {}, ...orders.map((o) =>
    el("li", {}, o.label || o.id, el("span", { class: "detail" }, " · ", historyLink(o.id), ` · ${orderState(o.state)}`)),
  ));
}

// Data hub: machines, the order being made with its batches, the orders
// waiting their turn, and past ones.
function drawHub(state) {
  const machines = document.getElementById("machines");
  if (state.machines.length === 0) {
    machines.replaceChildren(empty("No machines in the graph."));
  } else {
    machines.replaceChildren(
      el("ul", {}, ...state.machines.map((m) => {
        // State has its own badge; empty readings (no job yet) are left out.
        const props = Object.entries(m.properties)
          .filter(([k, v]) => k !== "state" && v !== "")
          .sort(([a], [b]) => a.localeCompare(b))
          .map(([k, v]) => `${k}: ${v}`)
          .join(", ");
        const st = m.properties.state || "unknown";
        return el("li", {},
          el("span", { class: `badge state-${st}` }, st), " ",
          el("strong", {}, m.label || m.id), ` (${m.class})`,
          props ? el("span", { class: "detail" }, ` · ${props}`) : "",
        );
      })),
    );
  }

  // With nothing running or waiting, the order shown is the last one finished.
  const finished = state.order?.state === "Completed";
  document.getElementById("order-heading").textContent = finished ? "Last finished order" : "Order being made";

  const order = document.getElementById("order");
  if (!state.order) {
    order.replaceChildren(empty("None."));
  } else {
    const o = state.order;
    order.replaceChildren(
      el("p", {}, el("strong", {}, o.label || o.id), " · ", historyLink(o.id), ` · ${orderState(o.state)}`),
      el("ol", {}, ...o.batches.map((b) =>
        el("li", {},
          el("span", { class: `badge progress-${b.progress}` }, b.progress), " ",
          b.label || b.id, ` (${b.quantity} loaves)`,
        ),
      )),
    );
  }

  document.getElementById("waiting").replaceChildren(
    state.waitingOrders.length === 0 ? empty("None.") : orderList("ol", state.waitingOrders),
  );
  document.getElementById("past").replaceChildren(
    state.pastOrders.length === 0 ? empty("None.") : orderList("ul", state.pastOrders),
  );
}

// What the hub found wrong with a job, in the page's words.
const PROBLEMS = {
  Late: "taking longer than expected",
  Stuck: "stuck",
  NotResponding: "not responding",
};

const STEPS = { "mix-dough": "mix", "bake-bread": "bake" };

// What the problems list shows now, so it's only redrawn when that changes: a
// button replaced on every poll could miss a click or lose keyboard focus.
let problemsShown;

// Shop floor: the jobs the hub has found something wrong with, and a button to
// send a stuck one again.
function drawFloor(state) {
  const problems = (state.order?.batches ?? []).flatMap((b) =>
    b.jobs.filter((j) => j.problem).map((j) => ({
      id: j.id,
      problem: j.problem,
      text: `${j.machine || "No machine"}, ${b.label || b.id} ${STEPS[j.workMaster] || j.workMaster} job`,
    })),
  );
  const shown = JSON.stringify(problems);
  if (shown === problemsShown) {
    return;
  }
  problemsShown = shown;
  // The last press's answer goes once there's nothing left to press for.
  if (!problems.some((p) => p.problem === "Stuck")) {
    setResult("", false);
  }

  const box = document.getElementById("problems");
  if (problems.length === 0) {
    box.replaceChildren(empty("None."));
    return;
  }
  box.replaceChildren(el("ul", {}, ...problems.map((p) => {
    const item = el("li", {},
      el("span", { class: `badge problem-${p.problem}` }, PROBLEMS[p.problem] || p.problem), " ",
      p.text,
    );
    if (p.problem === "Stuck") {
      const button = el("button", { type: "button", class: "send-again" }, "Send job again");
      button.addEventListener("click", () => sendAgain(p.id, button));
      item.append(" ", button);
    }
    return item;
  })));
}

function setResult(text, isError) {
  const result = document.getElementById("send-again-result");
  result.textContent = text;
  result.classList.toggle("error", isError);
}

// Shop floor: the Send job again button. The hub clears the job's mark once it
// has sent it, so a later poll takes the button away.
async function sendAgain(id, button) {
  button.disabled = true;
  setResult("Sending job…", false);
  try {
    const res = await fetch(`/api/floor/jobs/${encodeURIComponent(id)}/send-again`, { method: "POST" });
    if (res.status === 409) {
      setResult("That job isn't stuck any more.", false);
      return;
    }
    if (!res.ok) {
      throw new Error(`${res.status} ${res.statusText}`);
    }
    setResult("Asked to send the job again.", false);
  } catch (err) {
    setResult(`Couldn't send the job: ${err.message}`, true);
  } finally {
    button.disabled = false;
  }
}

function setStatus(text, isError) {
  const status = document.getElementById("status");
  status.textContent = text;
  status.classList.toggle("error", isError);
}

async function poll() {
  try {
    const res = await fetch("/api/state", { cache: "no-store" });
    if (!res.ok) {
      throw new Error(`${res.status} ${res.statusText}`);
    }
    const state = await res.json();
    drawERP(state);
    drawHub(state);
    drawFloor(state);
    setStatus(`Updated ${new Date().toLocaleTimeString()}`, false);
  } catch (err) {
    // Keep the last good data on screen and say it's stale.
    setStatus(`Couldn't update: ${err.message}`, true);
  } finally {
    setTimeout(poll, POLL_MS);
  }
}

// ERP: the order button. It asks the web app to send an order. The data hub
// writes it to the graph afterwards, so a later poll shows it: usually the
// next one, or once the graph is back if it's down. The button doesn't poll
// early, so there's only ever one poll loop.
async function placeOrder() {
  const button = document.getElementById("order-button");
  const result = document.getElementById("order-result");
  button.disabled = true;
  result.classList.remove("error");
  result.textContent = "Sending order…";
  try {
    const res = await fetch("/api/erp/orders", { method: "POST" });
    // 409 is the queue limit; the rate limit's refusal is 429.
    if (res.status === 409) {
      result.textContent = "Queue full: try again when an order finishes.";
      result.classList.add("error");
      return;
    }
    if (!res.ok) {
      throw new Error(`${res.status} ${res.statusText}`);
    }
    const { id } = await res.json();
    result.textContent = `Sent ${id}`;
  } catch (err) {
    result.textContent = `Couldn't send the order: ${err.message}`;
    result.classList.add("error");
  } finally {
    button.disabled = false;
  }
}

document.getElementById("order-button").addEventListener("click", placeOrder);
poll();
