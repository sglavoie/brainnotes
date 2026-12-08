// The Local Graph webview: draws bn/neighbourhood (a note, the notes within two
// links of it, and the links among them) with a small force layout. Clicking a
// note opens it; the extension re-centres the graph on the note in the editor.
"use strict";

(function () {
  const vscode = acquireVsCodeApi();
  const svgNS = "http://www.w3.org/2000/svg";
  const svg = document.getElementById("graph");
  const status = document.getElementById("status");
  let view = { x: -400, y: -300, w: 800, h: 600 };

  function el(name, attrs, parent) {
    const node = document.createElementNS(svgNS, name);
    for (const [k, v] of Object.entries(attrs)) {
      node.setAttribute(k, v);
    }
    parent.appendChild(node);
    return node;
  }

  // layout starts each ring of notes on a circle and relaxes it: notes repel,
  // links pull, and the centre note stays put.
  function layout(graph) {
    const pos = new Map();
    const rings = new Map();
    for (const n of graph.nodes) {
      rings.set(n.distance, (rings.get(n.distance) || []).concat(n));
    }
    for (const [d, ring] of rings) {
      ring.forEach((n, i) => {
        const a = (2 * Math.PI * i) / ring.length + d;
        pos.set(n.id, { x: d * 160 * Math.cos(a), y: d * 160 * Math.sin(a), vx: 0, vy: 0 });
      });
    }
    const nodes = graph.nodes.map((n) => pos.get(n.id));
    const edges = graph.edges.map((e) => [pos.get(e.from), pos.get(e.to)]);
    for (let step = 0; step < 300; step++) {
      const cool = 1 - step / 300;
      for (let i = 0; i < nodes.length; i++) {
        for (let j = i + 1; j < nodes.length; j++) {
          const a = nodes[i], b = nodes[j];
          const dx = a.x - b.x || 0.1, dy = a.y - b.y || 0.1;
          const d2 = Math.max(dx * dx + dy * dy, 25);
          const f = 4000 / d2;
          a.vx += dx * f / Math.sqrt(d2); a.vy += dy * f / Math.sqrt(d2);
          b.vx -= dx * f / Math.sqrt(d2); b.vy -= dy * f / Math.sqrt(d2);
        }
      }
      for (const [a, b] of edges) {
        const dx = b.x - a.x, dy = b.y - a.y;
        const d = Math.sqrt(dx * dx + dy * dy) || 1;
        const f = (d - 110) * 0.02;
        a.vx += dx / d * f; a.vy += dy / d * f;
        b.vx -= dx / d * f; b.vy -= dy / d * f;
      }
      for (const p of nodes) {
        p.x += Math.max(-20, Math.min(20, p.vx)) * cool;
        p.y += Math.max(-20, Math.min(20, p.vy)) * cool;
        p.vx *= 0.5; p.vy *= 0.5;
      }
      const c = pos.get(graph.center);
      for (const p of nodes) {
        p.x -= c.x; p.y -= c.y;
      }
    }
    return pos;
  }

  function fit(pos) {
    const xs = [...pos.values()].map((p) => p.x), ys = [...pos.values()].map((p) => p.y);
    const pad = 80;
    const minX = Math.min(...xs) - pad, minY = Math.min(...ys) - pad;
    view = { x: minX, y: minY, w: Math.max(...xs) + pad - minX, h: Math.max(...ys) + pad - minY };
    applyView();
  }

  function applyView() {
    svg.setAttribute("viewBox", `${view.x} ${view.y} ${view.w} ${view.h}`);
  }

  function draw(graph) {
    svg.textContent = "";
    if (!graph.center) {
      status.textContent = "This note is not in the vault's graph.";
      return;
    }
    const pos = layout(graph);
    const edgeLayer = el("g", { class: "edges" }, svg);
    for (const e of graph.edges) {
      const a = pos.get(e.from), b = pos.get(e.to);
      el("line", { x1: a.x, y1: a.y, x2: b.x, y2: b.y, class: "edge" }, edgeLayer);
    }
    const nodeLayer = el("g", { class: "nodes" }, svg);
    for (const n of [...graph.nodes].reverse()) {
      const p = pos.get(n.id);
      const role = n.distance === 0 ? "center" : n.role === "Home" ? "home" : n.role === "hub" ? "hub" : `ring${n.distance}`;
      const g = el("g", { class: `node ${role}`, transform: `translate(${p.x},${p.y})`, tabindex: "0", role: "link" }, nodeLayer);
      el("circle", { r: role === "center" || role === "home" ? 9 : role === "hub" ? 7 : 5 }, g);
      const label = el("text", { x: 11, y: 4 }, g);
      label.textContent = n.title;
      el("title", {}, g).textContent = `${n.relPath} · ${n.role}`;
      const open = () => vscode.postMessage({ open: n.uri });
      g.addEventListener("click", open);
      g.addEventListener("keydown", (ev) => ev.key === "Enter" && open());
    }
    const links = graph.nodes.length - 1;
    status.textContent = `${links} note(s) within two links${graph.truncated ? " (the outer ring is cut short)" : ""}`;
    fit(pos);
  }

  svg.addEventListener("wheel", (ev) => {
    ev.preventDefault();
    const k = ev.deltaY > 0 ? 1.1 : 1 / 1.1;
    const r = svg.getBoundingClientRect();
    const mx = view.x + ((ev.clientX - r.left) / r.width) * view.w;
    const my = view.y + ((ev.clientY - r.top) / r.height) * view.h;
    view = { x: mx - (mx - view.x) * k, y: my - (my - view.y) * k, w: view.w * k, h: view.h * k };
    applyView();
  }, { passive: false });

  let drag;
  svg.addEventListener("pointerdown", (ev) => {
    drag = { x: ev.clientX, y: ev.clientY, view: { ...view } };
  });
  window.addEventListener("pointerup", () => { drag = undefined; });
  window.addEventListener("pointermove", (ev) => {
    if (!drag) {
      return;
    }
    const r = svg.getBoundingClientRect();
    view = { ...drag.view, x: drag.view.x - ((ev.clientX - drag.x) / r.width) * view.w, y: drag.view.y - ((ev.clientY - drag.y) / r.height) * view.h };
    applyView();
  });

  window.addEventListener("message", (ev) => {
    if (ev.data && ev.data.graph) {
      draw(ev.data.graph);
    }
  });
  vscode.postMessage({ ready: true });
})();
