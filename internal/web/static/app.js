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

// ERP: the order status.
function drawERP(state) {
  const box = document.getElementById("erp-status");
  if (!state.order) {
    box.replaceChildren(empty("No orders yet."));
    return;
  }
  const o = state.order;
  box.replaceChildren(
    el("p", {}, "Newest order: ", el("strong", {}, o.label || o.id), ` (${o.quantity} loaves), ${orderState(o.state)}`),
  );
}

// Data hub: machines, the newest order with its batches, earlier orders.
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

  const order = document.getElementById("order");
  if (!state.order) {
    order.replaceChildren(empty("No orders yet."));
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

  const earlier = document.getElementById("earlier");
  if (state.earlierOrders.length === 0) {
    earlier.replaceChildren(empty("None."));
  } else {
    earlier.replaceChildren(
      el("ul", {}, ...state.earlierOrders.map((e) =>
        el("li", {}, e.label || e.id, el("span", { class: "detail" }, ` · ${e.id} · ${orderState(e.state)}`)),
      )),
    );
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
