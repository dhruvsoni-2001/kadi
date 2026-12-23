"use strict";

// The look that the user chose. It loads before the page shows, so that a light
// page doesn't start dark.
const choices = {
  theme: "system", lines: "1", text: "14", by: "kind", close: "ask", side: "", panel: "show", left: "", tree: "show",
  load() {
    try {
      const saved = JSON.parse(localStorage.getItem("look") || "{}");
      for (const name of ["theme", "lines", "text", "by", "close", "side", "panel", "left", "tree"]) if (typeof saved[name] === "string") this[name] = saved[name];
    } catch { /* nothing was saved, or it may not be */ }
    this.apply();
  },
  save(name, value) {
    this[name] = value;
    try { localStorage.setItem("look", JSON.stringify(this)); } catch { /* it counts until the page closes */ }
    this.apply();
  },
  apply() {
    const theme = this.theme !== "system" ? this.theme : matchMedia("(prefers-contrast: more)").matches ? "contrast"
      : matchMedia("(prefers-color-scheme: light)").matches ? "light" : "dark";
    document.documentElement.dataset.theme = theme;
    document.documentElement.dataset.text = this.text;
    if (this.side) document.documentElement.style.setProperty("--side", this.side);
    document.documentElement.classList.toggle("nopanel", this.panel === "hide");
    if (this.left) document.documentElement.style.setProperty("--left", this.left);
    document.documentElement.classList.toggle("notree", this.tree === "hide");
  },
};
choices.load();
