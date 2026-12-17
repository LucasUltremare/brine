// Brine's preview selector (internal/preview/pick.go). Loaded into the site's
// pages in the UI's frame, it does nothing until the UI sends "on": then a
// click selects an element and a drag moves one, and what was picked goes to
// the UI, which asks the person what to change. It answers only the frame's
// parent (frame-ancestors makes that Brine's UI) and changes the page only
// while it is on.
(function () {
  "use strict";
  var me = document.currentScript;
  if (me && me.parentNode) me.parentNode.removeChild(me); // out of the way of hydration
  var win = window;
  if (win.parent === win) return;
  try {
    if (win.__brinePick) return;
    Object.defineProperty(win, "__brinePick", { value: true });
  } catch (e) {
    return;
  }

  var MAX = 2147483647;
  var DRAG_PX = 6;
  var HOLD_MS = 350;
  var TOUCH_SLOP = 10;
  var VOID =
    /^(area|base|br|col|embed|hr|img|input|link|meta|source|track|wbr|textarea|select|svg|video|audio|canvas|iframe)$/;
  var ATTRS = ["href", "src", "alt", "aria-label", "role", "data-testid", "name", "type", "placeholder"];
  var STYLES = ["color", "background-color", "font-size", "font-weight", "padding", "margin", "border-radius", "display", "gap"]; // prettier-ignore

  var on = false;
  var uiOrigin = null;
  var host, ui; // overlay: a shadow root of our own
  var hover = null;
  var selected = null;
  var press = null; // {x, y, el, touch, armed, dragging, timer}
  var drop = null; // {target, where}
  var justDragged = false;
  var moves = []; // {el, parent, next}: for undo

  function send(m) {
    if (!uiOrigin) return;
    try {
      win.parent.postMessage({ brinePick: m }, uiOrigin);
    } catch (e) {
      /* the parent went away */
    }
  }

  win.addEventListener("message", function (e) {
    if (e.source !== win.parent || !e.data || typeof e.data !== "object") return;
    var c = e.data.brinePick;
    if (!c || typeof c !== "object" || typeof c.cmd !== "string") return;
    uiOrigin = e.origin;
    if (c.cmd === "on") {
      start();
      send({ kind: "ready" });
    } else if (c.cmd === "off") stop();
    else if (c.cmd === "clear") clearSelection();
    else if (c.cmd === "undo") undo();
  });

  // --- turning on and off

  var listeners = [
    ["pointermove", onMove, { capture: true, passive: true }],
    ["pointerdown", onDown, true],
    ["pointerup", onUp, true],
    ["pointercancel", cancelPress, true],
    ["mousedown", block, true],
    ["mouseup", block, true],
    ["click", onClick, true],
    ["dblclick", block, true],
    ["auxclick", block, true],
    ["contextmenu", block, true],
    ["submit", block, true],
    ["dragstart", block, true],
    ["touchstart", onTouchStart, { capture: true, passive: true }],
    ["touchmove", onTouchMove, { capture: true, passive: false }],
    ["touchend", onTouchEnd, { capture: true, passive: false }],
    ["touchcancel", cancelPress, true],
    ["keydown", onKey, true],
    ["scroll", draw, { capture: true, passive: true }],
    ["resize", draw, { passive: true }],
  ];

  function start() {
    if (on) return;
    on = true;
    for (var i = 0; i < listeners.length; i++) win.addEventListener(listeners[i][0], listeners[i][1], listeners[i][2]);
    draw();
  }

  function stop() {
    if (!on) return;
    on = false;
    for (var i = 0; i < listeners.length; i++)
      win.removeEventListener(listeners[i][0], listeners[i][1], listeners[i][2]);
    cancelPress();
    hover = selected = drop = null;
    if (host && host.parentNode) host.parentNode.removeChild(host);
  }

  function clearSelection() {
    selected = drop = null;
    cancelPress();
    draw();
  }

  function undo() {
    var m = moves.pop();
    if (!m) return;
    try {
      if (m.parent.isConnected) m.parent.insertBefore(m.el, m.next && m.next.parentNode === m.parent ? m.next : null);
    } catch (e) {
      /* the page changed under it */
    }
    selected = null;
    draw();
  }

  // --- events

  function block(e) {
    e.preventDefault();
    e.stopPropagation();
    e.stopImmediatePropagation();
  }

  function pickable(el) {
    if (!el || el.nodeType !== 1 || el === document.documentElement || el === host) return null;
    return el;
  }

  function at(x, y) {
    return pickable(document.elementFromPoint(x, y));
  }

  function onMove(e) {
    if (e.pointerType === "touch") return; // touch has its own events
    if (press && !press.touch) {
      if (!press.dragging && dist(press, e) > DRAG_PX) {
        press.dragging = true;
        selected = press.el;
      }
      if (press.dragging) {
        drop = dropAt(e.clientX, e.clientY, press.el);
        hover = null;
        draw();
        return;
      }
    }
    var el = at(e.clientX, e.clientY);
    if (el !== hover) {
      hover = el;
      draw();
    }
  }

  function onDown(e) {
    block(e);
    justDragged = false;
    if (e.pointerType === "touch" || e.button !== 0 || !e.isPrimary) return;
    var el = at(e.clientX, e.clientY);
    if (el) press = { x: e.clientX, y: e.clientY, el: el, touch: false, dragging: false };
  }

  function onUp(e) {
    block(e);
    if (e.pointerType === "touch") return;
    if (press && press.dragging) {
      finishDrag();
      justDragged = true;
    }
    press = null;
  }

  function onClick(e) {
    block(e);
    if (justDragged) {
      justDragged = false;
      return;
    }
    var el = pickable(e.target) || at(e.clientX, e.clientY);
    if (el) choose(el);
  }

  function onTouchStart(e) {
    cancelPress();
    if (e.touches.length !== 1) return;
    var t = e.touches[0];
    var el = at(t.clientX, t.clientY);
    if (!el) return;
    var p = { x: t.clientX, y: t.clientY, el: el, touch: true, armed: false, dragging: false };
    p.timer = setTimeout(function () {
      if (press !== p) return;
      p.armed = true;
      selected = el;
      hover = null;
      draw();
    }, HOLD_MS);
    press = p;
  }

  function onTouchMove(e) {
    if (!press || !press.touch) return;
    var t = e.touches[0];
    if (!t) return;
    if (!press.armed) {
      // Moving before the hold: the page scrolls as usual.
      if (dist(press, t) > TOUCH_SLOP) cancelPress();
      return;
    }
    e.preventDefault();
    if (!press.dragging && dist(press, t) > DRAG_PX) press.dragging = true;
    if (press.dragging) {
      drop = dropAt(t.clientX, t.clientY, press.el);
      draw();
    }
  }

  function onTouchEnd(e) {
    if (!press || !press.touch) return;
    var p = press;
    if (p.timer) clearTimeout(p.timer);
    if (!p.armed) {
      press = null; // a tap: the click that follows selects
      return;
    }
    e.preventDefault(); // no click after a hold
    if (p.dragging) finishDrag();
    else choose(p.el);
    press = null;
  }

  function cancelPress() {
    if (press && press.timer) clearTimeout(press.timer);
    press = null;
    if (drop) {
      drop = null;
      draw();
    }
  }

  function onKey(e) {
    if (e.key !== "Escape") return;
    block(e);
    if (press) {
      cancelPress();
      return;
    }
    selected = drop = null;
    draw();
    send({ kind: "cancel" });
  }

  function dist(a, b) {
    return Math.abs(a.x - b.clientX) + Math.abs(a.y - b.clientY);
  }

  // --- selecting and moving

  function choose(el) {
    selected = el;
    draw();
    send({ kind: "select", el: describe(el), page: page() });
  }

  function finishDrag() {
    var d = drop;
    var el = press.el;
    drop = null;
    if (!d) {
      draw();
      return;
    }
    // Described where they are now: that is what the source says.
    var msg = { kind: "move", el: describe(el), target: describe(d.target), where: d.where, page: page() };
    try {
      var m = { el: el, parent: el.parentNode, next: el.nextSibling };
      if (d.where === "inside") d.target.appendChild(el);
      else d.target.parentNode.insertBefore(el, d.where === "before" ? d.target : d.target.nextSibling);
      moves.push(m);
    } catch (e) {
      draw();
      return;
    }
    selected = el;
    draw();
    send(msg);
  }

  // dropAt: where the dragged element would go for a pointer at x, y.
  function dropAt(x, y, dragged) {
    var t = at(x, y);
    if (!t || t === document.body || dragged.contains(t)) return null;
    if (emptyContainer(t)) return { target: t, where: "inside" };
    if (!t.parentNode || t.parentNode === document) return null;
    var r = t.getBoundingClientRect();
    var side = sideways(t);
    var before = side ? x < r.left + r.width / 2 : y < r.top + r.height / 2;
    return { target: t, where: before ? "before" : "after", side: side };
  }

  function emptyContainer(el) {
    if (VOID.test(el.tagName.toLowerCase()) || el.children.length) return false;
    return !(el.textContent || "").trim();
  }

  // sideways: siblings of el sit left and right of each other.
  function sideways(el) {
    try {
      if (/^inline/.test(getComputedStyle(el).display)) return true;
      var ps = getComputedStyle(el.parentNode);
      if (/flex$/.test(ps.display)) return !/column/.test(ps.flexDirection);
      if (/grid$/.test(ps.display)) return true;
    } catch (e) {
      /* not an element with a style */
    }
    return false;
  }

  // --- describing an element for the agent

  function cut(s, n) {
    s = String(s == null ? "" : s)
      .replace(/\s+/g, " ")
      .trim();
    return s.length > n ? s.slice(0, n - 1) + "…" : s;
  }

  function tagOf(el) {
    return el.tagName.toLowerCase();
  }

  function describe(el) {
    var d = { tag: tagOf(el) };
    try {
      if (el.id) d.id = cut(el.id, 100);
      var cl = [];
      for (var i = 0; i < el.classList.length && cl.length < 6; i++) cl.push(cut(el.classList[i], 60));
      if (cl.length) d.classes = cl;
      var text = cut(el.innerText != null ? el.innerText : el.textContent, 80);
      if (text) d.text = text;
      d.selector = selector(el);
      d.html = opening(el, text);
      var attrs = {};
      var any = false;
      for (var j = 0; j < ATTRS.length; j++) {
        var v = el.getAttribute(ATTRS[j]);
        if (v != null) {
          attrs[ATTRS[j]] = cut(v, 200);
          any = true;
        }
      }
      if (any) d.attrs = attrs;
      var r = el.getBoundingClientRect();
      d.box = {
        x: Math.round(r.left + win.scrollX),
        y: Math.round(r.top + win.scrollY),
        w: Math.round(r.width),
        h: Math.round(r.height),
      };
      var cs = getComputedStyle(el);
      var st = {};
      for (var k = 0; k < STYLES.length; k++) st[STYLES[k]] = cut(cs.getPropertyValue(STYLES[k]), 80);
      d.style = st;
    } catch (e) {
      /* keep what we have */
    }
    try {
      var c = component(el);
      if (c) d.component = c;
    } catch (e) {
      /* no framework info */
    }
    return d;
  }

  function esc(s) {
    return win.CSS && CSS.escape ? CSS.escape(s) : String(s).replace(/[^\w-]/g, "\\$&");
  }

  function selector(el) {
    var parts = [];
    for (
      var n = el;
      n && n.nodeType === 1 && n !== document.body && n !== document.documentElement;
      n = n.parentElement
    ) {
      if (n.id) {
        parts.unshift("#" + esc(n.id));
        break;
      }
      var part = tagOf(n);
      var first = n.classList && n.classList[0];
      if (first && first.length <= 30) part += "." + esc(first);
      var p = n.parentElement;
      if (p) {
        var same = 0;
        var index = 0;
        for (var c = p.firstElementChild; c; c = c.nextElementSibling) {
          if (c.tagName === n.tagName) {
            same++;
            if (c === n) index = same;
          }
        }
        if (same > 1) part += ":nth-of-type(" + index + ")";
      }
      parts.unshift(part);
      if (parts.length >= 5) break;
    }
    return cut(parts.join(" > "), 300);
  }

  function opening(el, text) {
    var tag = tagOf(el);
    var s = "<" + tag;
    for (var i = 0; i < el.attributes.length; i++) {
      var a = el.attributes[i];
      if (a.name === "style" && a.value.length > 80) continue;
      s += a.value === "" ? " " + a.name : " " + a.name + '="' + cut(a.value, 80).replace(/"/g, "&quot;") + '"';
    }
    s += ">";
    if (!VOID.test(tag) || tag === "textarea" || tag === "select") s += cut(text, 60) + "</" + tag + ">";
    return cut(s, 300);
  }

  function component(el) {
    var c = {};
    // React: the fiber on the element, then up to the nearest component.
    var key = null;
    for (var k in el) {
      if (k.indexOf("__reactFiber$") === 0 || k.indexOf("__reactInternalInstance$") === 0) {
        key = k;
        break;
      }
    }
    if (key) {
      var f = el[key];
      var src = f && f._debugSource;
      for (var i = 0; f && i < 60; i++, f = f.return) {
        var name = typeName(f.type);
        if (name) {
          c.name = cut(name, 80);
          src = src || f._debugSource;
          break;
        }
      }
      if (src && src.fileName) c.file = cut(src.fileName, 200) + (src.lineNumber ? ":" + src.lineNumber : "");
      if (c.name || c.file) {
        c.framework = "react";
        return c;
      }
    }
    // Vue 3 and 2, on the element or the nearest above it.
    for (var n = el; n && n.nodeType === 1; n = n.parentElement) {
      var v = n.__vueParentComponent;
      if (v && v.type) {
        c.framework = "vue";
        if (v.type.__name || v.type.name) c.name = cut(v.type.__name || v.type.name, 80);
        if (v.type.__file) c.file = cut(v.type.__file, 200);
        return c;
      }
      if (n.__vue__ && n.__vue__.$options) {
        c.framework = "vue";
        if (n.__vue__.$options.name) c.name = cut(n.__vue__.$options.name, 80);
        if (n.__vue__.$options.__file) c.file = cut(n.__vue__.$options.__file, 200);
        return c;
      }
      var sv = n.__svelte_meta;
      if (sv && sv.loc) {
        c.framework = "svelte";
        if (sv.loc.file) c.file = cut(sv.loc.file, 200) + (sv.loc.line != null ? ":" + (sv.loc.line + 1) : "");
        return c;
      }
    }
    return null;
  }

  function typeName(t) {
    if (!t || typeof t === "string") return "";
    if (typeof t === "function") return t.displayName || t.name || "";
    if (typeof t === "object") return t.displayName || typeName(t.render) || typeName(t.type) || "";
    return "";
  }

  function page() {
    return cut(location.pathname + location.search + location.hash, 500);
  }

  // --- the overlay

  function overlay() {
    if (host && host.isConnected) return ui;
    if (!host) {
      host = document.createElement("brine-pick");
      host.style.cssText =
        "all:initial;position:fixed;inset:0;pointer-events:none;z-index:" + MAX + ";display:block;contain:strict";
      var root = host.attachShadow({ mode: "closed" });
      root.innerHTML =
        "<style>div{position:fixed;pointer-events:none;box-sizing:border-box;display:none}" +
        ".h{border:2px solid #38bdf8;background:rgba(56,189,248,.08);border-radius:2px}" +
        ".s{border:2px solid #f59e0b;background:rgba(245,158,11,.10);border-radius:2px}" +
        ".l{font:600 11px/16px ui-monospace,monospace;color:#04111f;background:#38bdf8;padding:0 5px;border-radius:3px;white-space:nowrap;max-width:60vw;overflow:hidden;text-overflow:ellipsis}" +
        ".d{background:#f43f5e;border-radius:2px;box-shadow:0 0 0 1px #fff}" +
        ".i{border:2px dashed #f43f5e;background:rgba(244,63,94,.08)}</style>" +
        '<div class="h"></div><div class="s"></div><div class="l"></div><div class="d"></div>';
      ui = {
        hover: root.querySelector(".h"),
        sel: root.querySelector(".s"),
        label: root.querySelector(".l"),
        line: root.querySelector(".d"),
      };
    }
    document.documentElement.appendChild(host);
    return ui;
  }

  function place(div, r) {
    div.style.display = "block";
    div.style.left = r.left + "px";
    div.style.top = r.top + "px";
    div.style.width = r.width + "px";
    div.style.height = r.height + "px";
  }

  function hide(div) {
    div.style.display = "none";
  }

  function short(el) {
    var s = tagOf(el);
    if (el.id) return s + "#" + el.id;
    if (el.classList && el.classList[0]) s += "." + el.classList[0];
    return s;
  }

  function draw() {
    if (!on) return;
    var o = overlay();
    var focus = hover && hover !== selected ? hover : null;
    if (selected && selected.isConnected) place(o.sel, selected.getBoundingClientRect());
    else hide(o.sel);
    if (focus && !(press && press.dragging)) place(o.hover, focus.getBoundingClientRect());
    else hide(o.hover);
    var named = focus || selected;
    if (named && named.isConnected && !(press && press.dragging)) {
      var r = named.getBoundingClientRect();
      o.label.textContent = short(named);
      o.label.style.display = "block";
      o.label.style.left = Math.max(0, r.left) + "px";
      o.label.style.top = (r.top > 20 ? r.top - 18 : r.bottom + 2) + "px";
      o.label.style.width = o.label.style.height = "";
    } else hide(o.label);
    var d = drop;
    if (d && d.target.isConnected) {
      var t = d.target.getBoundingClientRect();
      if (d.where === "inside") {
        o.line.className = "i";
        place(o.line, t);
      } else {
        o.line.className = "d";
        var x = d.where === "before" ? t.left : t.right;
        var y = d.where === "before" ? t.top : t.bottom;
        place(o.line, d.side ? { left: x - 2, top: t.top, width: 4, height: t.height } : { left: t.left, top: y - 2, width: t.width, height: 4 }); // prettier-ignore
      }
    } else hide(o.line);
  }
})();
