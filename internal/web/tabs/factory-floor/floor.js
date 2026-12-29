// Draws the factory floor in SVG, in isometric view: a 3D-looking drawing with
// no perspective. app.js says what state each machine is in.

// The words for each state a machine can be in. "off" is one that doesn't
// answer, and "unknown" one that hasn't been asked yet.
const WORDS = { running: "Running", done: "Finished, waiting", idle: "Idle", off: "Not responding", unknown: "Loading…" };

const U = 40;                       // drawing units per floor unit
const C = Math.cos(Math.PI / 6);
// Floor position (x to the lower right, y to the lower left, z up) to the page.
const P = (x, y, z = 0) => [(x - y) * C * U, ((x + y) * 0.5 - z) * U];
const pt = (...p) => P(...p).map((n) => n.toFixed(1)).join(",");
const poly = (points, fill, extra = "") =>
  `<polygon points="${points.map((p) => pt(...p)).join(" ")}" fill="${fill}" ${extra}/>`;

function box(x, y, z, w, d, h, [top, front, end] = ["var(--top)", "var(--front)", "var(--end)"]) {
  return poly([[x, y + d, z], [x + w, y + d, z], [x + w, y + d, z + h], [x, y + d, z + h]], front)
    + poly([[x + w, y, z], [x + w, y + d, z], [x + w, y + d, z + h], [x + w, y, z + h]], end)
    + poly([[x, y, z + h], [x + w, y, z + h], [x + w, y + d, z + h], [x, y + d, z + h]], top);
}

// Draw flat onto a front face (facing lower left) or onto the floor.
function onFront(x, y, z, inner) {
  const [tx, ty] = P(x, y, z);
  return `<g transform="matrix(${C} 0.5 0 1 ${tx} ${ty})">${inner}</g>`;
}
function onFloor(x, y, inner) {
  const [tx, ty] = P(x, y);
  return `<g transform="matrix(${C} 0.5 ${-C} 0.5 ${tx} ${ty})">${inner}</g>`;
}

// A circle lying flat, seen from this angle, is an ellipse.
const RX = Math.SQRT2 * C * U, RY = Math.SQRT2 * 0.5 * U;
function disc(x, y, z, r, fill, extra = "") {
  const [cx, cy] = P(x, y, z);
  return `<ellipse cx="${cx}" cy="${cy}" rx="${r * RX}" ry="${r * RY}" fill="${fill}" ${extra}/>`;
}
function cylinder(x, y, z, r, h, side, top) {
  const [cx, cy] = P(x, y, z);
  const rx = r * RX, ry = r * RY, H = h * U;
  return `<path d="M${cx - rx} ${cy - H}V${cy}A${rx} ${ry} 0 0 0 ${cx + rx} ${cy}V${cy - H}z" fill="${side}"/>`
    + disc(x, y, z + h, r, top);
}

const LAMPS = [["red", "#ef2b2b"], ["amber", "#ffb31a"], ["green", "#22c55e"]]; // top to bottom
const LIT = { running: "green", done: "amber" };

function stackLight(x, y, z, state) {
  const [cx, cy] = P(x, y, z);
  let s = `<path d="M${cx} ${cy}v-14" stroke="var(--iron)" stroke-width="4"/>`;
  LAMPS.forEach(([name, colour], i) => {
    const ly = cy - 14 - (3 - i) * 12;
    const on = LIT[state] === name;
    if (on) s += `<rect x="${cx - 16}" y="${ly - 6}" width="32" height="23" rx="11" fill="${colour}" opacity="0.3"/>`;
    s += `<rect x="${cx - 8}" y="${ly}" width="16" height="11.5" rx="2" fill="${state === "off" ? "#6b7079" : colour}"/>`;
    if (!on) s += `<rect x="${cx - 8}" y="${ly}" width="16" height="11.5" rx="2" fill="#000" opacity="${state === "off" ? 0.35 : 0.6}"/>`;
    else s += `<rect x="${cx - 5}" y="${ly + 2}" width="4" height="7" rx="1.5" fill="#fff" opacity="0.7"/>`;
  });
  return s + `<rect x="${cx - 9}" y="${cy - 53}" width="18" height="4" rx="2" fill="var(--iron)"/>`;
}

// A spiral mixer: a column at the back, a head reaching over the bowl, and the
// spiral coming down into the dough.
function mixer(x, y, state) {
  const bx = x + 1.5, by = y + 1;
  const [sx, sy] = P(bx - 0.05, by - 0.05, 1.78);
  const spiral = `M${sx} ${sy}` + "c13 3 13 6 0 9s-13 6 0 9".repeat(2);
  const dough = state === "running" || state === "done" ? "#f3d27a" : "var(--inside)";
  return box(x, y, 0, 2.3, 2, 0.2, ["var(--end)", "var(--iron)", "var(--inside)"])
    + box(x + 0.1, y + 0.35, 0.2, 0.75, 1.3, 1.6)
    + cylinder(bx, by, 0.2, 0.62, 0.8, "var(--front)", "var(--top)")
    + disc(bx, by, 1, 0.52, "var(--inside)")
    + disc(bx, by, 0.96, 0.43, dough)
    + `<path d="${spiral}" fill="none" stroke="var(--end)" stroke-width="5" stroke-linecap="round"/>`
    + (state === "running" ? `<path class="spin" d="${spiral}" fill="none" stroke="#fff" stroke-width="2"/>` : "")
    + box(x + 0.1, y + 0.45, 1.8, 1.75, 1.1, 0.6)
    + onFront(x + 0.95, y + 1.55, 2.25, `<rect width="30" height="12" rx="2" fill="var(--iron)"/><circle cx="8" cy="6" r="3" fill="var(--top)"/><circle cx="21" cy="6" r="3" fill="var(--end)"/>`)
    + onFront(x + 0.22, y + 1.65, 1.5, `<path d="M0 0h20M0 8h20M0 16h20M0 24h20" stroke="var(--end)" stroke-width="3" stroke-linecap="round"/>`)
    + stackLight(x + 0.45, y + 0.9, 2.4, state);
}

// A deck oven with two decks, under a hood.
function oven(x, y, state) {
  const W = 2.5, D = 1.7;
  const hot = state === "running";
  const bread = state === "running" || state === "done";
  let s = "";
  for (const [lx, ly] of [[0.05, D - 0.2], [W - 0.2, D - 0.2], [W - 0.2, 0.05]]) {
    s += box(x + lx, y + ly, 0, 0.15, 0.15, 0.35, ["var(--iron)", "var(--iron)", "var(--inside)"]);
  }
  s += box(x, y, 0.35, W, D, 1.75);
  for (const z of [1.98, 1.14]) {
    const loaves = [6, 25, 44].map((u) => `<path d="M${u} 22v-5q0-7 7-7t7 7v5z" fill="${state === "running" ? "#8f5423" : "#c9863f"}"/>`).join("");
    s += onFront(x + 0.12, y + D, z, `<rect width="${1.72 * U}" height="31" rx="3" fill="var(--top)"/>
      <rect x="4" y="3" width="${1.72 * U - 8}" height="20" rx="2" fill="${hot ? "#e8761c" : "var(--inside)"}"/>
      ${bread ? loaves : ""}
      <path d="M12 27h${1.72 * U - 24}" stroke="var(--iron)" stroke-width="3" stroke-linecap="round"/>`);
  }
  s += onFront(x + 1.94, y + D, 1.98, `<rect width="18" height="64" rx="2" fill="var(--iron)"/>
    <rect x="3" y="4" width="12" height="9" rx="1" fill="${hot ? "#ff9d3b" : "var(--inside)"}"/>
    <circle cx="9" cy="28" r="5" fill="var(--end)"/><circle cx="9" cy="45" r="5" fill="var(--end)"/>`);
  s += box(x - 0.08, y - 0.08, 2.1, W + 0.16, D + 0.16, 0.22, ["var(--front)", "var(--end)", "var(--iron)"]);
  s += box(x + 1.7, y + 0.3, 2.32, 0.45, 0.45, 0.45);
  return s + stackLight(x + 0.45, y + D - 0.45, 2.32, state);
}

const BANDS = [
  { words: ["LINE 2", "NOT IN USE"], y: 0.4, spare: true, mixer: "mixer-2", oven: "oven-2" },
  { words: ["LINE 1"], y: 5.2, mixer: "mixer-1", oven: "oven-1" },
];
const LX = 11.6, LY = 9.6;

function ground() {
  const slab = 0.25;
  let s = poly([[0, LY, 0], [LX, LY, 0], [LX, LY, -slab], [0, LY, -slab]], "var(--floor-side)")
    + poly([[LX, 0, 0], [LX, LY, 0], [LX, LY, -slab], [LX, 0, -slab]], "var(--floor-side)", `opacity="0.75"`)
    + poly([[0, 0], [LX, 0], [LX, LY], [0, LY]], "var(--floor)");
  for (const b of BANDS) {
    const paint = b.spare ? "var(--paint-off)" : "var(--paint)";
    s += poly([[0.25, b.y], [LX - 0.25, b.y], [LX - 0.25, b.y + 3.6], [0.25, b.y + 3.6]], "var(--lane)",
      `stroke="${paint}" stroke-width="5" ${b.spare ? `stroke-dasharray="14 9"` : ""}`);
    if (b.spare) {
      for (let x = 0.6; x < LX - 1.2; x += 0.9) {
        s += `<path d="M${pt(x, b.y + 3.45)}L${pt(x + 0.45, b.y + 2.85)}" stroke="var(--paint-off)" stroke-width="3"/>`;
      }
    }
    // Painted across the far end of the lane, where nothing stands in front.
    const [tx, ty] = P(10.95, b.y + 1.8);
    s += `<g transform="matrix(${C} -0.5 ${C} 0.5 ${tx} ${ty})"><text class="painted" text-anchor="middle" font-size="22" fill="${b.spare ? "var(--soft)" : "var(--paint)"}">${
      b.words.map((w, i) => `<tspan x="0" y="${(i - (b.words.length - 1) / 2) * 26 + 8}">${w}</tspan>`).join("")}</text></g>`;
    // Arrows showing which way the work goes.
    for (const ax of b.spare ? [] : [0.65, 4.85, 9.35]) {
      s += onFloor(ax, b.y + 1.55, `<path d="M0-6h20v-9l18 15-18 15v-9H0z" fill="var(--paint)" opacity="0.85"/>`);
    }
  }
  // The walkway between the lines.
  for (let x = 1; x < LX - 1; x += 1.1) {
    s += poly([[x, 4.55], [x + 0.6, 4.55], [x + 0.6, 4.7], [x, 4.7]], "var(--paint-off)");
  }
  return s;
}

// The name tags to draw, noted as each machine is drawn.
let drawn = [];
const shadow = (x, y, w, d) => poly([[x, y], [x + w + 0.35, y], [x + w + 0.35, y + d + 0.2], [x, y + d + 0.2]], "var(--shadow)");

function machine(id, kind, x, y, spare, state, picked) {
  const [w, d] = kind === "mixer" ? [2.3, 2] : [2.5, 1.7];
  const words = WORDS[state];
  const lamp = kind === "mixer" ? [x + 0.45, y + 0.9, 2.4] : [x + 0.45, y + d - 0.45, 2.32];
  drawn.push({ id, lamp, words });
  return `<g class="machine ${spare ? "spare" : ""} ${state === "off" ? "off" : ""} ${picked ? "picked" : ""}" data-id="${id}" tabindex="0" role="button" aria-label="${id}: ${words}">
    ${shadow(x, y, w, d)}
    ${poly([[x - 0.2, y - 0.2], [x + w + 0.2, y - 0.2], [x + w + 0.2, y + d + 0.2], [x - 0.2, y + d + 0.2]], "none", `class="ring" pointer-events="all"`)}
    <g class="body">${kind === "mixer" ? mixer(x, y, state) : oven(x, y, state)}</g>
  </g>`;
}

// The name tags are drawn last, so nothing covers them.
function tags(px, picked) {
  const [name, small, h] = [13 * px, 12 * px, 33 * px];
  return drawn.map((m) => {
    const w = Math.max(m.id.length * name * 0.62, m.words.length * small * 0.55) + 14 * px;
    let [cx, cy] = P(...m.lamp);
    cy -= 58 + h;
    return `<g class="tag ${m.id === picked ? "picked" : ""}" data-for="${m.id}"><rect x="${cx - w / 2}" y="${cy}" width="${w}" height="${h}" rx="${6 * px}"/>
      <text class="name" x="${cx}" y="${cy + 14 * px}" font-size="${name}">${m.id}</text>
      <text x="${cx}" y="${cy + 28 * px}" font-size="${small}">${m.words}</text></g>`;
  }).join("");
}

// drawFloor draws the floor into svg, with stateOf(id) saying what each
// machine is doing and picked the machine whose panel is open.
function drawFloor(svg, stateOf, picked) {
  drawn = [];
  let s = ground();
  for (const b of BANDS) {
    s += machine(b.mixer, "mixer", 2, b.y + 0.55, b.spare, stateOf(b.mixer), b.mixer === picked);
    s += machine(b.oven, "oven", 6.4, b.y + 0.65, b.spare, stateOf(b.oven), b.oven === picked);
  }
  const left = P(0, LY)[0] - 8, right = P(LX, 0)[0] + 8, bottom = P(LX, LY)[1] + 20;
  // Tag text stays the same size on the screen, however small the floor is.
  const view = (top) => svg.setAttribute("viewBox", `${left} ${top} ${right - left} ${bottom - top}`);
  view(-90); // a first size to measure
  const shown = svg.getBoundingClientRect();
  const scale = Math.min(shown.width / (right - left), shown.height / (bottom + 90)) || 1;
  const px = Math.min(2.4, Math.max(0.9, 1 / scale));
  // Room above the floor for the highest tag, which grows as the floor shrinks.
  view(Math.min(-20, ...drawn.map((m) => P(...m.lamp)[1] - 58 - 39 * px)));
  svg.innerHTML = s + tags(px, picked);
}
