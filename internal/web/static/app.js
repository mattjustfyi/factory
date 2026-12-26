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
    el("li", {}, o.label || o.id, el("span", { class: "detail" }, ` · ${o.id} · ${orderState(o.state)}`)),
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
      el("p", {}, el("strong", {}, o.label || o.id), ` · ${o.id} · ${orderState(o.state)}`),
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
