// F-Mesh debugger UI: renders the snapshot the server streams on /api/events.
"use strict";

const W = 190, H_HEAD = 34, H_PORT = 16, GAP_X = 90, GAP_Y = 30;
let snap = null;
let hovered = null; // name of the component shown in the details panel

const $ = (id) => document.getElementById(id);
const svgEl = (tag, attrs = {}, text) => {
  const el = document.createElementNS("http://www.w3.org/2000/svg", tag);
  for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, v);
  if (text !== undefined) el.textContent = text;
  return el;
};

async function post(path, body, method = "POST") {
  await fetch(path, {
    method,
    headers: body ? { "Content-Type": "application/json" } : {},
    body: body ? JSON.stringify(body) : undefined,
  });
}

$("step").onclick = () => post("api/step");
$("continue").onclick = () => post("api/continue");
$("pause").onclick = () => post("api/pause");

function isBreak(component, port) {
  return snap.breakpoints.some((b) => b.component === component && (b.port || "") === (port || ""));
}

function toggleBreak(component, port) {
  const body = port ? { component, port } : { component };
  post("api/breakpoints", body, isBreak(component, port) ? "DELETE" : "POST");
}

// Layers: a component sits one column right of its rightmost upstream one.
function layout(s) {
  const upstream = new Map(s.components.map((c) => [c.name, new Set()]));
  for (const p of s.pipes || []) {
    if (p.fromComponent !== p.toComponent) upstream.get(p.toComponent)?.add(p.fromComponent);
  }
  const layer = new Map();
  const visiting = new Set();
  const depth = (name) => {
    if (layer.has(name)) return layer.get(name);
    if (visiting.has(name)) return 0; // a cycle in the graph
    visiting.add(name);
    let d = 0;
    for (const u of upstream.get(name)) d = Math.max(d, depth(u) + 1);
    visiting.delete(name);
    layer.set(name, d);
    return d;
  };
  s.components.forEach((c) => depth(c.name));
  const columns = [];
  for (const c of s.components) (columns[layer.get(c.name)] ||= []).push(c);
  const pos = new Map();
  columns.forEach((col, x) => {
    let y = 20;
    for (const c of col) {
      const h = H_HEAD + H_PORT * Math.max(c.inputs.length, c.outputs.length, 1);
      pos.set(c.name, { x: 20 + x * (W + GAP_X), y, h });
      y += h + GAP_Y;
    }
  });
  return pos;
}

function render(s) {
  snap = s;
  $("mesh").textContent = s.mesh;
  $("status").textContent = `cycle ${s.cycle} · ${s.mode}` + (s.hit && s.hit.length ? ` · hit ${s.hit.map(b => b.port ? b.component + "." + b.port : b.component).join(", ")}` : "");
  const paused = s.mode === "paused";
  $("step").disabled = !paused;
  $("continue").disabled = !paused;
  $("pause").disabled = s.mode !== "running";

  const activated = new Map((s.lastCycle || []).map((a) => [a.component, a]));
  const pos = layout(s);
  const svg = $("graph");
  svg.replaceChildren();
  const defs = svgEl("defs");
  const marker = svgEl("marker", { id: "arrow", viewBox: "0 0 10 10", refX: 10, refY: 5, markerWidth: 6, markerHeight: 6, orient: "auto" });
  marker.append(svgEl("path", { d: "M0,0 L10,5 L0,10 z", fill: "#999" }));
  defs.append(marker);
  svg.append(defs);

  const portY = new Map();
  const key = (component, port) => JSON.stringify([component, port]);
  let maxX = 0, maxY = 0;
  for (const c of s.components) {
    const p = pos.get(c.name);
    maxX = Math.max(maxX, p.x + W); maxY = Math.max(maxY, p.y + p.h);
    const a = activated.get(c.name);
    const cls = ["comp", c.willRun && "will-run", a && "activated", a && a.error && "failed", isBreak(c.name) && "break"].filter(Boolean).join(" ");
    const g = svgEl("g", { class: cls, transform: `translate(${p.x},${p.y})` });
    g.append(svgEl("rect", { width: W, height: p.h, rx: 6 }));
    const name = svgEl("text", { x: 8, y: 16, class: "name" }, c.name);
    name.onclick = () => toggleBreak(c.name);
    g.append(name);
    if (c.description) g.append(svgEl("text", { x: 8, y: 29, fill: "#666" }, c.description.slice(0, 26)));
    c.inputs.forEach((port, i) => {
      const y = H_HEAD + 12 + i * H_PORT;
      const t = svgEl("text", { x: 8, y, class: ["port", port.signals && "has-signals", isBreak(c.name, port.name) && "break"].filter(Boolean).join(" ") },
        `▸ ${port.name}${port.signals ? ` (${port.signals.length})` : ""}`);
      t.onclick = () => toggleBreak(c.name, port.name);
      g.append(t);
      portY.set(key(c.name, port.name), { x: p.x, y: p.y + y - 4 });
    });
    c.outputs.forEach((port, i) => {
      const y = H_HEAD + 12 + i * H_PORT;
      g.append(svgEl("text", { x: W - 8, y, "text-anchor": "end", class: ["port", port.signals && "has-signals"].filter(Boolean).join(" ") },
        `${port.name}${port.signals ? ` (${port.signals.length})` : ""} ▸`));
      portY.set(key(c.name, port.name), { x: p.x + W, y: p.y + y - 4 });
    });
    g.onmouseenter = () => { hovered = c.name; details(c, a); };
    if (hovered === c.name) details(c, a);
    svg.append(g);
  }
  for (const pipe of s.pipes || []) {
    const a = portY.get(key(pipe.fromComponent, pipe.fromPort)), b = portY.get(key(pipe.toComponent, pipe.toPort));
    if (!a || !b) continue;
    const mid = (a.x + b.x) / 2;
    svg.prepend(svgEl("path", { class: "pipe", d: `M${a.x},${a.y} C${mid},${a.y} ${mid},${b.y} ${b.x},${b.y}` }));
  }
  svg.prepend(defs);
  svg.setAttribute("width", maxX + 20);
  svg.setAttribute("height", maxY + 20);

  $("breakpoints").replaceChildren(...(s.breakpoints.length ? s.breakpoints.map((b) => {
    const li = document.createElement("li");
    li.textContent = b.port ? `${b.component}.${b.port}` : b.component;
    li.title = "click to remove";
    li.style.cursor = "pointer";
    li.onclick = () => toggleBreak(b.component, b.port);
    return li;
  }) : [Object.assign(document.createElement("li"), { textContent: "none", className: "hint" })]));

  $("last-cycle").replaceChildren(...((s.lastCycle || []).length ? s.lastCycle.map((a) => {
    const li = document.createElement("li");
    li.textContent = `${a.component}: ${a.code}${a.error ? " · " + a.error : ""}`;
    if (a.error) li.className = "error";
    return li;
  }) : [Object.assign(document.createElement("li"), { textContent: "nothing yet", className: "hint" })]));
}

function details(c, a) {
  $("detail-title").textContent = c.name;
  const lines = [];
  if (c.description) lines.push(c.description, "");
  if (a) lines.push(`last cycle: ${a.code}${a.error ? "\n" + a.error : ""}`, "");
  if (c.meta) lines.push("meta:", ...Object.entries(c.meta).map(([k, v]) => `  ${k} = ${v}`), "");
  if (c.state) lines.push("state:", ...Object.entries(c.state).map(([k, v]) => `  ${k} = ${v}`), "");
  for (const [side, ports] of [["inputs", c.inputs], ["outputs", c.outputs]]) {
    const withSignals = ports.filter((p) => p.signals);
    if (!withSignals.length) continue;
    lines.push(side + ":");
    for (const p of withSignals) {
      lines.push(`  ${p.name}:`);
      for (const sig of p.signals) {
        lines.push(`    ${sig.payload}  (${sig.type})` + (sig.meta ? "  " + JSON.stringify(sig.meta) : ""));
      }
    }
    lines.push("");
  }
  const pre = document.createElement("pre");
  pre.textContent = lines.join("\n") || "nothing to show";
  $("detail").replaceChildren(pre);
}

const events = new EventSource("api/events");
events.onmessage = (e) => render(JSON.parse(e.data));
