"use strict";

// arrange gives every bubble a place: linked ones near each other, the contents
// of one open group together, and nothing on top of anything else. It changes x
// and y of the given nodes ({id, parent, size, x, y}), and stops early if it
// takes too long.
function arrange(nodes, lines, milliseconds) {
  const count = nodes.length;
  const index = new Map(nodes.map((n, i) => [n.id, i]));
  const springs = lines.map((l) => {
    const weight = (l.calls || 0) + (l.imports || 0) + (l.other || 0);
    return [index.get(l.from), index.get(l.to), weight ? Math.min(1, 0.25 + Math.log10(1 + weight) / 3) : 0.1];
  });
  const links = new Array(count).fill(1);
  for (const [a, b] of springs) { links[a]++; links[b]++; }

  const groups = new Map();
  nodes.forEach((n, i) => {
    if (!groups.has(n.parent)) groups.set(n.parent, []);
    groups.get(n.parent).push(i);
  });
  const clusters = [...groups.values()];
  const dx = new Float64Array(count), dy = new Float64Array(count);
  const deadline = performance.now() + milliseconds;
  const rounds = 350;
  for (let round = 0; round < rounds && performance.now() < deadline; round++) {
    const heat = 14 * (1 - round / rounds) + 0.4;
    dx.fill(0); dy.fill(0);
    for (let i = 0; i < count; i++) {
      for (let j = i + 1; j < count; j++) {
        let x = nodes[i].x - nodes[j].x, y = nodes[i].y - nodes[j].y;
        const squared = x * x + y * y + 0.01;
        if (squared > 90000) continue;
        const space = nodes[i].size + nodes[j].size;
        let push = (260 + space * space) / squared;
        if (nodes[i].parent !== nodes[j].parent) push *= 1.8;
        x *= push; y *= push;
        dx[i] += x; dy[i] += y; dx[j] -= x; dy[j] -= y;
      }
    }
    for (const [a, b, strength] of springs) {
      const x = nodes[a].x - nodes[b].x, y = nodes[a].y - nodes[b].y;
      // Something linked to everything should not pull it all into one knot.
      const pull = 0.12 * strength / Math.sqrt(Math.min(links[a], links[b]));
      dx[a] -= x * pull; dy[a] -= y * pull; dx[b] += x * pull; dy[b] += y * pull;
    }
    for (const members of clusters) {
      let x = 0, y = 0;
      for (const i of members) { x += nodes[i].x; y += nodes[i].y; }
      x /= members.length; y /= members.length;
      for (const i of members) {
        dx[i] += (x - nodes[i].x) * 0.06 - nodes[i].x * 0.012;
        dy[i] += (y - nodes[i].y) * 0.06 - nodes[i].y * 0.012;
      }
    }
    for (let i = 0; i < count; i++) {
      const length = Math.hypot(dx[i], dy[i]) || 1, move = Math.min(length, heat) / length;
      nodes[i].x += dx[i] * move; nodes[i].y += dy[i] * move;
    }
  }
}

// around returns the place of the nth of several things that start around a
// point, in a spiral, so that no two start at the same place.
function around(center, n) {
  const angle = n * 2.39996, distance = 9 * Math.sqrt(n + 0.5);
  return { x: center.x + distance * Math.cos(angle), y: center.y + distance * Math.sin(angle) };
}
