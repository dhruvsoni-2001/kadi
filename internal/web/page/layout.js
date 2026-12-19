"use strict";

// outer returns the group around a group.
function outer(id) {
  if (!id || id === "folder:") return "";
  const path = id.slice(id.indexOf(":") + 1);
  return "folder:" + path.slice(0, Math.max(0, path.lastIndexOf("/")));
}

// arrange gives every bubble ({id, parent, size}) a place. Each open group is a
// circle around what is in it, so nothing floats without a home, and linked
// things come close to each other. It returns the places, and the circles with
// the outer ones first. The same graph always gives the same picture.
function arrange(bubbles, lines, wide) {
  const groups = new Map();
  const groupOf = (id) => {
    let g = groups.get(id);
    if (!g) {
      g = { id, items: [], springs: new Map(), depth: 0 };
      groups.set(id, g);
      if (id !== "folder:") {
        const parent = groupOf(outer(id));
        g.depth = parent.depth + 1;
        parent.items.push({ id, group: g, r: 0, x: 0, y: 0 });
      }
    }
    return g;
  };
  const homes = new Map();
  for (const b of bubbles) {
    groupOf(b.parent).items.push({ id: b.id, r: b.size, x: 0, y: 0 });
    homes.set(b.id, b.parent);
  }
  // A link pulls the two things that hold its ends in the smallest group around
  // both of them.
  const chain = (id) => {
    const list = [id];
    for (let g = homes.get(id); g; g = outer(g)) list.unshift(g);
    return list;
  };
  for (const l of lines) {
    const a = chain(l.from), b = chain(l.to);
    let i = 0;
    while (i < a.length && i < b.length && a[i] === b[i]) i++;
    if (i === 0 || i >= a.length || i >= b.length) continue;
    const springs = groups.get(a[i - 1]).springs, name = a[i] < b[i] ? a[i] + "\n" + b[i] : b[i] + "\n" + a[i];
    springs.set(name, (springs.get(name) || 0) + ((l.calls || 0) + (l.imports || 0) + (l.other || 0) || 0.3));
  }

  const solve = (g) => {
    for (const item of g.items) if (item.group) item.r = solve(item.group);
    pack(g.items, g.springs, g.id === "folder:" && wide ? 1.7 : 1);
    let [left, right, low, high] = [Infinity, -Infinity, Infinity, -Infinity];
    for (const { x, y, r } of g.items) {
      left = Math.min(left, x - r); right = Math.max(right, x + r); low = Math.min(low, y - r); high = Math.max(high, y + r);
    }
    const x = (left + right) / 2, y = (low + high) / 2;
    let radius = 0;
    for (const item of g.items) {
      item.x -= x; item.y -= y;
      radius = Math.max(radius, Math.hypot(item.x, item.y) + item.r);
    }
    return radius + 12;
  };
  const places = new Map(), circles = [];
  const put = (g, x, y) => {
    for (const item of g.items) {
      const at = { x: x + item.x, y: y + item.y, r: item.r };
      if (item.group) {
        circles.push({ id: item.id, depth: item.group.depth, ...at });
        put(item.group, at.x, at.y);
      } else {
        places.set(item.id, at);
      }
    }
  };
  const root = groupOf("folder:");
  if (root.items.length) { solve(root); put(root, 0, 0); }
  circles.sort((a, b) => a.depth - b.depth);
  return { places, circles };
}

// pack puts circles close together without overlap. Springs pull linked ones
// together. A wide group is spread more to the sides.
function pack(items, springs, wide) {
  const n = items.length, gap = items.some((i) => i.group) ? 16 : n < 60 ? 22 : 12;
  if (n === 1) return;
  const links = new Map();
  for (const [name, weight] of springs) for (const id of name.split("\n")) links.set(id, (links.get(id) || 0) + Math.log2(1 + weight));
  items.sort((a, b) => (links.get(b.id) || 0) + b.r / 8 - (links.get(a.id) || 0) - a.r / 8 || (a.id < b.id ? -1 : 1));
  const mean = items.reduce((sum, i) => sum + i.r * i.r, 0) / n;
  const step = (Math.sqrt(mean) + gap / 2) * 1.75;
  items.forEach((item, i) => {
    const angle = i * 2.39996, distance = step * Math.sqrt(i);
    item.x = distance * Math.cos(angle) * wide; item.y = distance * Math.sin(angle);
  });
  const at = new Map(items.map((item, i) => [item.id, i]));
  const pulls = n > 900 ? [] : [...springs].map(([name, weight]) => {
    const [a, b] = name.split("\n").map((id) => at.get(id));
    return [a, b, Math.min(1, 0.35 + Math.log10(1 + weight) / 3) / Math.sqrt(Math.min(links.get(items[a].id), links.get(items[b].id)) + 1)];
  });
  // Small groups settle in fewer rounds. A group stops early once nothing
  // moves by more than a hair, so the same graph still gives the same picture.
  const rounds = n > 900 ? 12 : n > 250 ? 60 : n > 60 ? 200 : pulls.length ? 120 : 60;
  const order = items.map((_, i) => i), still = 0.02 * Math.sqrt(mean);
  for (let round = 0; round < rounds + 40; round++) {
    const heat = Math.max(0, 1 - round / rounds); // at the end, only overlap counts
    let moved = 0;
    if (heat) {
      for (const [a, b, strength] of pulls) {
        const p = items[a], q = items[b], x = q.x - p.x, y = q.y - p.y;
        const length = Math.hypot(x, y) || 1, extra = length - p.r - q.r - gap * 2.5;
        if (extra <= 0) continue;
        const pull = 0.16 * strength * heat * extra / length, share = q.r * q.r / (p.r * p.r + q.r * q.r);
        p.x += x * pull * share; p.y += y * pull * share; q.x -= x * pull * (1 - share); q.y -= y * pull * (1 - share);
        moved = Math.max(moved, pull * length);
      }
      for (const item of items) { item.x *= 1 - 0.02 * heat / wide; item.y *= 1 - 0.02 * heat * wide; }
    }
    moved = Math.max(moved, separate(items, gap, order));
    if (moved < still && (round >= rounds || !pulls.length && round > 10)) break;
  }
}

// separate moves circles apart that are too close, and returns the furthest
// one moved. It looks only at neighbours, so it is fast for thousands of them.
function separate(items, gap, order = items.map((_, i) => i)) {
  order.sort((a, b) => items[a].x - items[a].r - items[b].x + items[b].r || a - b);
  let moved = 0;
  for (let i = 0; i < order.length; i++) {
    const p = items[order[i]];
    for (let j = i + 1; j < order.length; j++) {
      const q = items[order[j]];
      if (q.x - q.r > p.x + p.r + gap) break;
      let x = q.x - p.x, y = q.y - p.y;
      const need = p.r + q.r + gap;
      if (Math.abs(y) >= need) continue;
      let length = Math.hypot(x, y);
      if (length >= need) continue;
      if (length < 0.01) { x = 1; y = 0.3; length = 1; }
      const push = (need - length) / length / 2, share = 2 * q.r * q.r / (p.r * p.r + q.r * q.r);
      p.x -= x * push * share; p.y -= y * push * share; q.x += x * push * (2 - share); q.y += y * push * (2 - share);
      moved = Math.max(moved, (need - length) / 2 * Math.max(share, 2 - share));
    }
  }
  return moved;
}

// layOut gives the result of arrange without blocking the page: arrange runs
// in a worker, as a large graph takes a second or more, and the window and its
// terminals must keep answering meanwhile. The same graph always gives the same
// picture, so the last few are kept. Without workers it runs here.
const pictures = new Map(), waiting = new Map();
let worker = null, asks = 0;

function layOut(bubbles, lines, wide) {
  const key = pictureKey(bubbles, lines, wide);
  if (pictures.has(key)) return Promise.resolve(pictures.get(key));
  const keep = (picture) => {
    pictures.set(key, picture);
    if (pictures.size > 4) pictures.delete(pictures.keys().next().value);
    return picture;
  };
  const here = () => keep(arrange(bubbles, lines, wide));
  if (worker === null) {
    try {
      worker = new Worker("layout.js");
      worker.onmessage = (e) => {
        const w = waiting.get(e.data.id);
        waiting.delete(e.data.id);
        if (w) w.resolve(w.keep({ places: e.data.places, circles: e.data.circles }));
      };
      worker.onerror = () => { // the script could not run there: do it here
        worker = false;
        for (const w of waiting.values()) w.resolve(w.here());
        waiting.clear();
      };
    } catch {
      worker = false;
    }
  }
  if (!worker) return Promise.resolve(here());
  return new Promise((resolve) => {
    const id = ++asks;
    waiting.set(id, { resolve, keep, here });
    worker.postMessage({ id, bubbles, lines, wide });
  });
}

// pictureKey names a graph and a shape of box, so that a picture can be kept.
function pictureKey(bubbles, lines, wide) {
  let hash = 2166136261;
  const add = (text) => {
    for (let i = 0; i < text.length; i++) hash = Math.imul(hash ^ text.charCodeAt(i), 16777619);
  };
  for (const b of bubbles) add(b.id + "\t" + b.parent + "\t" + b.size + "\n");
  for (const l of lines) add(l.from + "\t" + l.to + "\t" + (l.calls || 0) + "," + (l.imports || 0) + "," + (l.other || 0) + "\n");
  return (hash >>> 0).toString(36) + ":" + bubbles.length + ":" + lines.length + ":" + wide;
}

// In the worker, this file answers layOut.
if (typeof window === "undefined" && typeof postMessage === "function") {
  onmessage = (e) => {
    const { id, bubbles, lines, wide } = e.data;
    const { places, circles } = arrange(bubbles, lines, wide);
    postMessage({ id, places, circles });
  };
}
