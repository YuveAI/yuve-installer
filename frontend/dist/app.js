(function () {
  "use strict";

  var productsEl = document.getElementById("products");
  var folderEl = document.getElementById("folder-path");
  var changeBtn = document.getElementById("change-folder");
  var toastEl = document.getElementById("toast");

  var state = { installDir: "", products: [] };
  var ops = {}; // id -> { stage, percent, error, kind }

  var ICONS = {
    "yuve-harness":
      '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 256 256"><rect x="8" y="8" width="240" height="240" rx="52" fill="#111617" stroke="#6ED2CB" stroke-width="7"/><g transform="translate(55.0 53.0) scale(1.180)"><path d="M14 16 L48 50 L14 84" fill="none" stroke="#6ED2CB" stroke-width="17" stroke-linecap="round" stroke-linejoin="round"/><path d="M58 84 H92" stroke="#E6F4F3" stroke-width="17" stroke-linecap="round"/></g><g transform="translate(148.72 144.87) scale(1.54)"><path d="M17 18C26 18 32 24 32 34C22 34 17 28 17 18Z" fill="#6ED2CB"/><path d="M47 18C38 18 32 24 32 34C42 34 47 28 47 18Z" fill="#8F3443"/><path d="M32 33V49" stroke="#6ED2CB" stroke-width="6.0" stroke-linecap="round"/></g></svg>',
    "yuve-desktop":
      '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 256 256"><rect x="8" y="8" width="240" height="240" rx="52" fill="#111617" stroke="#6ED2CB" stroke-width="7"/><g transform="translate(12.80 13.80) scale(3.6)"><path d="M17 18C26 18 32 24 32 34C22 34 17 28 17 18Z" fill="#6ED2CB"/><path d="M47 18C38 18 32 24 32 34C42 34 47 28 47 18Z" fill="#8F3443"/><path d="M32 33V49" stroke="#6ED2CB" stroke-width="5.5" stroke-linecap="round"/></g></svg>'
  };
  var DEFAULT_ICON =
    '<svg viewBox="0 0 64 64" fill="none" aria-hidden="true"><path d="M17 18C26 18 32 24 32 34C22 34 17 28 17 18Z" fill="#6ED2CB"/><path d="M47 18C38 18 32 24 32 34C42 34 47 28 47 18Z" fill="#8F3443"/><path d="M32 33V49" stroke="#6ED2CB" stroke-width="5.5" stroke-linecap="round"/></svg>';

  function displayVersion(v) {
    // Display only: hide the Flutter build suffix (+N). Update checks compare the raw full versions.
    return String(v == null ? "" : v).replace(/\+.*$/, "");
  }

  function backend() {
    return window.go && window.go.main && window.go.main.App ? window.go.main.App : null;
  }

  function esc(s) {
    return String(s == null ? "" : s).replace(/[&<>"']/g, function (c) {
      return { "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c];
    });
  }

  var toastTimer = null;
  function toast(msg) {
    toastEl.textContent = msg;
    toastEl.hidden = false;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(function () { toastEl.hidden = true; }, 4000);
  }

  function button(cls, label, action, id, disabled) {
    return '<button type="button" class="btn ' + cls + '" data-action="' + action + '" data-id="' + esc(id) + '"' +
      (disabled ? " disabled" : "") + '><span class="btn-label">' + esc(label) + "</span></button>";
  }

  var bannersEl = document.getElementById("banners");
  var failedIcons = {};
  var dismissedNotice = "";
  var dismissedUpdated = false;

  function allowedUrl(u) {
    if (typeof u !== "string" || u.indexOf("https://yuve.dev/") !== 0 || u.length <= 17) return "";
    if (/[\s"'<>\\`{}|^]/.test(u)) return "";
    try {
      var parsed = new URL(u);
      return parsed.protocol === "https:" && parsed.host === "yuve.dev" && !parsed.username && !parsed.password ? u : "";
    } catch (e) {
      return "";
    }
  }

  function fallbackIcon(id) {
    return Object.prototype.hasOwnProperty.call(ICONS, id) ? ICONS[id] : DEFAULT_ICON;
  }

  function iconHtml(p) {
    var url = allowedUrl(p.iconUrl);
    if (!url || failedIcons[url]) return fallbackIcon(p.id);
    return '<img src="' + esc(url) + '" alt="" class="card-icon-img" draggable="false" data-icon="' + esc(p.id) + '">';
  }

  function banner(kind, text, action, label, dismiss) {
    var el = document.createElement("div");
    el.className = "banner banner-" + kind;
    el.setAttribute("role", "status");
    var msg = document.createElement("span");
    msg.className = "banner-text";
    msg.textContent = text;
    el.appendChild(msg);
    if (action) {
      var link = document.createElement("button");
      link.type = "button";
      link.className = "banner-link";
      link.setAttribute("data-banner", action);
      link.textContent = label;
      el.appendChild(link);
    }
    if (dismiss) {
      var close = document.createElement("button");
      close.type = "button";
      close.className = "banner-close";
      close.setAttribute("data-banner", "dismiss");
      close.setAttribute("aria-label", "Dismiss");
      close.textContent = "×";
      el.appendChild(close);
    }
    return el;
  }

  function renderBanners() {
    var items = [];
    if (state.launcherUpdate) {
      items.push(banner("update", "Update available for Yuve Launcher", "download", "Download", false));
    }
    if (state.updatedTo && !dismissedUpdated) {
      items.push(banner("updated", "Yuve Launcher updated to " + state.updatedTo, "", "", true));
    }
    var n = state.notice;
    var text = n && typeof n.text === "string" ? n.text.trim() : "";
    if (text && text !== dismissedNotice) {
      items.push(banner("notice", text, allowedUrl(n.url) ? "notice" : "", "Learn more", true));
    }
    bannersEl.replaceChildren.apply(bannersEl, items);
    bannersEl.hidden = items.length === 0;
  }

  bannersEl.addEventListener("click", function (ev) {
    var btn = ev.target.closest("[data-banner]");
    if (!btn) return;
    var action = btn.getAttribute("data-banner");
    var b = backend();
    if (action === "dismiss" && btn.closest(".banner-updated")) {
      dismissedUpdated = true;
      renderBanners();
    } else if (action === "dismiss") {
      dismissedNotice = String(state.notice.text).trim();
      renderBanners();
    } else if (b && action === "download") {
      b.OpenLauncherDownload();
    } else if (b && action === "notice") {
      b.OpenNotice();
    }
  });

  var motionQuery = window.matchMedia ? window.matchMedia("(prefers-reduced-motion: reduce)") : null;
  var FADE_OUT_MS = 170;
  var FADE_IN_MS = 220;
  var transitions = new Set();
  var transitionMap = new WeakMap();
  var runSeq = 0;
  var completions = {};

  function reducedMotion() {
    return !!(motionQuery && motionQuery.matches);
  }

  function currentOpacity(el) {
    var value = parseFloat(getComputedStyle(el).opacity);
    return isFinite(value) ? value : 1;
  }

  function stopTransition(t) {
    clearTimeout(t.timer);
    t.timer = 0;
    if (t.anim) {
      t.anim.cancel();
      t.anim = null;
    }
    t.phase = "";
    transitions.delete(t);
  }

  function playOpacity(t, el, from, to, duration, easing) {
    if (t.anim) t.anim.cancel();
    t.anim = el.animate([{ opacity: from }, { opacity: to }], {
      duration: duration,
      easing: easing || "ease-out",
      fill: "forwards"
    });
  }

  function controller(el, key) {
    var t = transitionMap.get(el);
    if (!t) {
      t = { el: el, key: key, apply: null, phase: "", timer: 0, anim: null };
      transitionMap.set(el, t);
    }
    return t;
  }

  function fadeInElement(el) {
    if (reducedMotion() || !el.animate) return;
    var t = controller(el, el.textContent);
    stopTransition(t);
    t.phase = "in";
    transitions.add(t);
    playOpacity(t, el, 0, 1, FADE_IN_MS, "ease-out");
    t.timer = setTimeout(function () { stopTransition(t); }, FADE_IN_MS);
  }

  // Sequential fade: the old content fades out, the latest content replaces it,
  // and the new content fades in. Repeated updates during fade-out only change
  // the pending content, so rapid progress events cannot restart or stack fades.
  function transitionContent(el, key, apply) {
    var t = transitionMap.get(el);
    if (!t) {
      t = controller(el, key);
      apply();
      return;
    }
    if (t.key === key) return;
    t.key = key;
    t.apply = apply;
    if (reducedMotion() || !el.animate || !el.isConnected) {
      stopTransition(t);
      t.apply = null;
      apply();
      return;
    }
    if (t.phase === "out") return;
    var from = currentOpacity(el);
    stopTransition(t);
    t.phase = "out";
    transitions.add(t);
    playOpacity(t, el, from, 0, FADE_OUT_MS, "ease-in");
    t.timer = setTimeout(function () {
      var latest = t.apply;
      t.apply = null;
      if (latest) latest();
      t.phase = "in";
      playOpacity(t, el, 0, 1, FADE_IN_MS, "ease-out");
      t.timer = setTimeout(function () { stopTransition(t); }, FADE_IN_MS);
    }, FADE_OUT_MS);
  }

  function fadeText(el, value) {
    value = String(value == null ? "" : value);
    if (!transitionMap.has(el)) {
      controller(el, el.textContent);
    }
    transitionContent(el, value, function () { el.textContent = value; });
  }

  function directText(el, value) {
    value = String(value == null ? "" : value);
    var t = transitionMap.get(el);
    if (t && t.phase === "out") {
      t.key = value;
      t.apply = function () { el.textContent = value; };
      return;
    }
    if (t) t.key = value;
    else controller(el, value);
    if (el.textContent !== value) el.textContent = value;
  }

  if (motionQuery) {
    var onMotionChange = function () {
      if (!reducedMotion()) return;
      Array.from(transitions).forEach(function (t) {
        var apply = t.apply;
        t.apply = null;
        stopTransition(t);
        if (apply) apply();
      });
    };
    if (motionQuery.addEventListener) motionQuery.addEventListener("change", onMotionChange);
    else if (motionQuery.addListener) motionQuery.addListener(onMotionChange);
  }

  function setBar(stage, value, initial) {
    var fill = stage.querySelector(".bar > i");
    if (!fill) return;
    value = Math.max(0, Math.min(100, Number(value) || 0));
    if (!initial && fill.dataset.progress != null) {
      value = Math.max(value, Number(fill.dataset.progress) || 0);
    }
    fill.dataset.progress = String(value);
    if (initial && !reducedMotion() && value > 0) {
      fill.style.transition = "none";
      fill.style.width = "0%";
      void fill.offsetWidth;
      fill.style.transition = "";
    }
    if (fill.style.width !== value + "%") fill.style.width = value + "%";
  }

  function insertStatus(body, next, animate) {
    body.appendChild(next);
    var fill = next.querySelector(".bar > i");
    if (fill) setBar(next, parseFloat(fill.style.width) || 0, animate);
    if (animate) fadeInElement(next);
  }

  function updateStatusContent(current, next) {
    if (current.classList.contains("error")) {
      fadeText(current, next.textContent);
      return;
    }
    var oldName = current.querySelector(".stage-name");
    var newName = next.querySelector(".stage-name");
    var oldMeta = current.querySelector(".stage-meta");
    var newMeta = next.querySelector(".stage-meta");
    var nameState = transitionMap.get(oldName);
    var previousName = nameState ? nameState.key : oldName.textContent;
    var changed = previousName !== newName.textContent;
    fadeText(oldName, newName.textContent);
    var fill = next.querySelector(".bar > i");
    setBar(current, parseFloat(fill.style.width) || 0, false);
    var metaState = transitionMap.get(oldMeta);
    var previousMeta = metaState ? metaState.key : oldMeta.textContent;
    if (changed || (!previousMeta && newMeta.textContent) || (previousMeta && !newMeta.textContent)) {
      fadeText(oldMeta, newMeta.textContent);
    } else {
      directText(oldMeta, newMeta.textContent);
    }
  }

  function sameStatus(a, b) {
    if (!a || !b) return !a && !b;
    return a.classList.contains("error") === b.classList.contains("error") &&
      a.getAttribute("data-run") === b.getAttribute("data-run");
  }

  var statusControllers = new WeakMap();

  function patchStatus(body, next) {
    var c = statusControllers.get(body);
    if (!c) {
      c = { desired: next, leaving: false, timer: 0, anim: null, el: body, phase: "", apply: null };
      statusControllers.set(body, c);
    }
    c.desired = next;
    if (c.leaving) return;
    var current = body.querySelector(":scope > .stage");
    if (sameStatus(current, next)) {
      if (current) updateStatusContent(current, next);
      return;
    }
    if (!current) {
      insertStatus(body, next, true);
      return;
    }
    function replace() {
      c.leaving = false;
      var old = body.querySelector(":scope > .stage");
      if (old) old.remove();
      if (c.desired) insertStatus(body, c.desired, true);
    }
    if (reducedMotion() || !current.animate) {
      current.remove();
      if (next) insertStatus(body, next, false);
      return;
    }
    c.leaving = true;
    c.phase = "out";
    c.apply = replace;
    transitions.add(c);
    var from = currentOpacity(current);
    var entering = transitionMap.get(current);
    if (entering) stopTransition(entering);
    playOpacity(c, current, from, 0, FADE_OUT_MS, "ease-in");
    c.timer = setTimeout(function () {
      c.apply = null;
      stopTransition(c);
      replace();
    }, FADE_OUT_MS);
  }

  function buttonLabel(btn) {
    var label = btn.querySelector(".btn-label");
    return label ? label.textContent : btn.textContent;
  }

  function actionsKey(actions) {
    return Array.prototype.map.call(actions.querySelectorAll("button"), function (b) {
      return b.getAttribute("data-action") + ":" + buttonLabel(b);
    }).join("|");
  }

  function syncButton(oldBtn, newBtn) {
    Array.prototype.slice.call(oldBtn.attributes).forEach(function (attr) {
      if (!newBtn.hasAttribute(attr.name)) oldBtn.removeAttribute(attr.name);
    });
    Array.prototype.slice.call(newBtn.attributes).forEach(function (attr) {
      if (oldBtn.getAttribute(attr.name) !== attr.value) oldBtn.setAttribute(attr.name, attr.value);
    });
  }

  function patchActions(current, next) {
    var t = transitionMap.get(current);
    var key = actionsKey(next);
    var oldButtons = current.querySelectorAll("button");
    var newButtons = next.querySelectorAll("button");

    // Keep a single button (or an unchanged set of actions) and fade only its labels.
    var compatible = oldButtons.length === newButtons.length && oldButtons.length > 0;
    if (compatible && oldButtons.length > 1) {
      for (var i = 0; i < oldButtons.length; i++) {
        if (oldButtons[i].getAttribute("data-action") !== newButtons[i].getAttribute("data-action")) compatible = false;
      }
    }
    if (compatible && !(t && t.phase === "out")) {
      if (t) t.key = key;
      Array.prototype.forEach.call(oldButtons, function (oldBtn, i) {
        var newBtn = newButtons[i];
        syncButton(oldBtn, newBtn);
        var label = oldBtn.querySelector(".btn-label");
        var value = buttonLabel(newBtn);
        if (!transitionMap.has(label)) controller(label, label.textContent);
        // If a label returns to its displayed text while fading out, reverse smoothly.
        fadeText(label, value);
      });
      return;
    }

    if (!t) {
      t = controller(current, actionsKey(current));
    }
    if (t.key === key) {
      if (t.phase === "out") {
        t.apply = function () { replaceActions(current, next); };
      }
      return;
    }
    current.classList.add("actions-changing");
    transitionContent(current, key, function () { replaceActions(current, next); });
  }

  function replaceActions(current, next) {
    var focused = current.contains(document.activeElement);
    current.replaceChildren.apply(current, Array.prototype.slice.call(next.childNodes));
    current.classList.remove("actions-changing");
    if (focused) {
      var target = current.querySelector("button:not(:disabled)");
      if (target) target.focus({ preventScroll: true });
    }
  }

  function patchCard(card, next) {
    var icon = card.querySelector(".card-icon");
    var nextIcon = next.querySelector(".card-icon");
    if (icon.getAttribute("data-source") !== nextIcon.getAttribute("data-source")) {
      icon.replaceWith(nextIcon);
      bindIcon(nextIcon);
    }

    var body = card.querySelector(".card-body");
    var nextBody = next.querySelector(".card-body");
    var title = body.querySelector(".card-title");
    var nextTitle = nextBody.querySelector(".card-title");
    var name = title.querySelector(".card-name");
    var nextName = nextTitle.querySelector(".card-name");
    if (name.textContent !== nextName.textContent) name.textContent = nextName.textContent;

    var badge = title.querySelector(".badge");
    var nextBadge = nextTitle.querySelector(".badge");
    if (badge && nextBadge) {
      if (!transitionMap.has(badge)) controller(badge, badge.className + "|" + badge.textContent);
      transitionContent(badge, nextBadge.className + "|" + nextBadge.textContent, function () {
        badge.className = nextBadge.className;
        badge.textContent = nextBadge.textContent;
      });
    } else if (badge && !nextBadge) {
      badge.remove();
    } else if (!badge && nextBadge) {
      title.appendChild(nextBadge);
      fadeInElement(nextBadge);
    }

    var desc = body.querySelector(".card-desc");
    var nextDesc = nextBody.querySelector(".card-desc");
    if (desc.textContent !== nextDesc.textContent) desc.textContent = nextDesc.textContent;

    patchStatus(body, nextBody.querySelector(":scope > .stage"));
    patchActions(card.querySelector(".actions"), next.querySelector(".actions"));
  }

  function bindIcon(root) {
    root.querySelectorAll("img.card-icon-img").forEach(function (img) {
      img.onerror = function () {
        failedIcons[img.getAttribute("src")] = true;
        if (img.parentNode) img.parentNode.innerHTML = fallbackIcon(img.getAttribute("data-icon"));
      };
    });
  }

  function clearCompletion(id) {
    if (completions[id]) {
      clearTimeout(completions[id].timer);
      delete completions[id];
    }
  }

  var lastBanners = null;
  function render() {
    var bannerKey = JSON.stringify([state.updatedTo || "", state.launcherUpdate || false, state.notice || null, dismissedNotice]);
    if (bannerKey !== lastBanners) {
      renderBanners();
      lastBanners = bannerKey;
    }
    if (folderEl.textContent !== (state.installDir || "")) folderEl.textContent = state.installDir || "";
    folderEl.title = state.installDir || "";
    var html = "";
    state.products.forEach(function (p) {
      var op = ops[p.id] || completions[p.id];
      var busy = op && !op.error && !op.completed;
      var badges = "";
      if (p.installed) {
        badges += '<span class="badge installed">Installed' + (p.installedVersion ? " " + esc(displayVersion(p.installedVersion)) : "") + "</span>";
      } else if (p.latestVersion) {
        badges += '<span class="badge">' + esc(displayVersion(p.latestVersion)) + "</span>";
      }

      var status = "";
      if (op) {
        if (op.error) {
          status = '<div class="stage error" data-run="' + esc(op.run || "") + '">' + esc(op.error) + "</div>";
        } else {
          var meta = op.detail || "";
          if (!meta && !op.completed && op.stage !== "Downloading" && op.kind !== "uninstall") meta = Math.max(0, Math.min(100, op.percent || 0)) + "%";
          status = '<div class="stage" data-run="' + esc(op.run || "") + '"><span class="stage-name">' + esc(op.stage) + '</span><span class="bar"><i style="width:' +
            Math.max(0, Math.min(100, op.percent || 0)) + '%"></i></span><span class="stage-meta">' + esc(meta) + '</span></div>';
        }
      }

      var actions = "";
      if (busy) {
        var busyLabel = op.kind === "uninstall" ? "Removing…" : "Downloading…";
        if (op.kind !== "uninstall" && op.stage !== "Downloading") busyLabel = op.stage + "…";
        actions = button("btn-primary btn-busy", busyLabel, "none", p.id, true);
      } else if (!p.installed) {
        actions = button("btn-primary", "Download", "install", p.id, false);
      } else {
        actions = button("btn-quiet", "Uninstall", "uninstall", p.id, false);
        if (p.updateAvailable) actions += button("btn-primary", "Update", "update", p.id, false);
        if (p.hasConsole || p.consoleExecutable) actions += button("btn-quiet", "Console", "console", p.id, false);
        actions += button("btn-primary", "Open", "launch", p.id, false);
      }

      html += '<section class="card" data-id="' + esc(p.id) + '">' +
        '<div class="card-icon" data-source="' + esc(iconHtml(p)) + '">' + iconHtml(p) + "</div>" +
        '<div class="card-body"><div class="card-title"><span class="card-name">' + esc(p.name) + "</span>" + badges + "</div>" +
        '<div class="card-desc">' + esc(p.description) + "</div>" +
        status + "</div>" +
        '<div class="actions">' + actions + "</div></section>";
    });

    var template = document.createElement("template");
    template.innerHTML = html;
    var existing = new Map();
    Array.prototype.forEach.call(productsEl.children, function (card) {
      existing.set(card.getAttribute("data-id"), card);
    });
    Array.prototype.slice.call(template.content.children).forEach(function (next, index) {
      var id = next.getAttribute("data-id");
      var card = existing.get(id);
      if (card) {
        existing.delete(id);
        patchCard(card, next);
      } else {
        card = next;
        bindIcon(card);
        var initialFill = card.querySelector(".bar > i");
        if (initialFill) initialFill.dataset.progress = String(parseFloat(initialFill.style.width) || 0);
      }
      var at = productsEl.children[index] || null;
      if (at !== card) productsEl.insertBefore(card, at);
    });
    existing.forEach(function (card) { card.remove(); });
  }

  function refresh() {
    var b = backend();
    if (!b) return Promise.resolve();
    return b.GetState().then(function (s) {
      state = s || state;
      render();
    }).catch(function (err) {
      toast(String(err));
    });
  }

  function startOp(id, kind) {
    var b = backend();
    if (!b) return;
    clearCompletion(id);
    var run = ++runSeq;
    ops[id] = { stage: kind === "uninstall" ? "Removing" : "Downloading", percent: 2, kind: kind, detail: "", run: run };
    render();
    var call = kind === "install" ? b.Install(id) : kind === "update" ? b.Update(id) : b.Uninstall(id);
    call.catch(function (err) {
      if (auth.status !== "signed_in") delete ops[id];
      else ops[id] = { error: String(err), kind: kind, run: run };
      render();
    });
  }

  productsEl.addEventListener("click", function (ev) {
    var btn = ev.target.closest("button[data-action]");
    if (!btn || btn.disabled || btn.closest(".actions-changing")) return;
    var id = btn.getAttribute("data-id");
    var action = btn.getAttribute("data-action");
    if (action === "launch" || action === "console") {
      var b = backend();
      if (b) (action === "console" ? b.LaunchConsole(id) : b.Launch(id)).catch(function (err) { toast(String(err)); });
      return;
    }
    if (action === "uninstall") {
      openRemoveConfirm(id);
      return;
    }
    if (action === "install" || action === "update") {
      delete ops[id];
      startOp(id, action);
    }
  });

  var removeEl = document.getElementById("remove-confirm");
  var removeTitleEl = document.getElementById("remove-title");
  var removeTextEl = document.getElementById("remove-text");
  var removeCancelBtn = document.getElementById("remove-cancel");
  var removeApplyBtn = document.getElementById("remove-apply");
  var removeId = "";
  var removeReturnFocus = null;

  function productName(id) {
    for (var i = 0; i < state.products.length; i++) {
      if (state.products[i].id === id) return state.products[i].name || id;
    }
    return id;
  }

  function openRemoveConfirm(id) {
    var name = productName(id);
    removeId = id;
    removeTitleEl.textContent = "Remove " + name + "?";
    removeTextEl.textContent = "Are you sure you want to remove " + name + " from this computer?";
    removeReturnFocus = document.activeElement;
    appEl.inert = true;
    removeEl.inert = false;
    removeEl.setAttribute("aria-hidden", "false");
    removeEl.classList.add("open");
    removeCancelBtn.focus({ preventScroll: true });
  }

  function closeRemoveConfirm() {
    if (!removeEl.classList.contains("open")) return;
    removeEl.classList.remove("open");
    removeEl.inert = true;
    removeEl.setAttribute("aria-hidden", "true");
    appEl.inert = auth.status !== "signed_in";
    removeId = "";
    if (removeReturnFocus && removeReturnFocus.focus) removeReturnFocus.focus({ preventScroll: true });
  }

  removeCancelBtn.addEventListener("click", closeRemoveConfirm);
  removeEl.querySelector(".gate-scrim").addEventListener("click", closeRemoveConfirm);
  document.addEventListener("keydown", function (ev) {
    if (ev.key === "Escape" && removeEl.classList.contains("open")) closeRemoveConfirm();
  });
  removeApplyBtn.addEventListener("click", function () {
    var id = removeId;
    if (!id) return;
    closeRemoveConfirm();
    delete ops[id];
    startOp(id, "uninstall");
  });

  var moveEl = document.getElementById("move-confirm");
  var movePathEl = document.getElementById("move-path");
  var moveStatusEl = document.getElementById("move-status");
  var moveErrorEl = document.getElementById("move-error");
  var moveCancelBtn = document.getElementById("move-cancel");
  var moveApplyBtn = document.getElementById("move-apply");
  var moveTarget = "";
  var moving = false;
  var moveReturnFocus = null;

  function anyOpRunning() {
    return Object.keys(ops).some(function (id) { return ops[id] && !ops[id].error; });
  }

  function openMoveConfirm(target) {
    moveTarget = target;
    movePathEl.textContent = target;
    movePathEl.title = target;
    moveErrorEl.hidden = true;
    moveErrorEl.textContent = "";
    moveStatusEl.hidden = true;
    moveApplyBtn.disabled = false;
    moveCancelBtn.disabled = false;
    moveApplyBtn.textContent = "Move files";
    moveReturnFocus = document.activeElement;
    appEl.inert = true;
    moveEl.inert = false;
    moveEl.setAttribute("aria-hidden", "false");
    moveEl.classList.add("open");
    moveApplyBtn.focus({ preventScroll: true });
  }

  function closeMoveConfirm() {
    if (moving) return;
    moveEl.classList.remove("open");
    moveEl.inert = true;
    moveEl.setAttribute("aria-hidden", "true");
    appEl.inert = auth.status !== "signed_in";
    moveTarget = "";
    if (moveReturnFocus && moveReturnFocus.focus) moveReturnFocus.focus({ preventScroll: true });
  }

  function setMoving(on) {
    moving = on;
    moveApplyBtn.disabled = on;
    moveCancelBtn.disabled = on;
    changeBtn.disabled = on;
    if (on) {
      moveErrorEl.hidden = true;
      moveStatusEl.innerHTML = '<span class="spinner"></span>Moving files…';
      moveStatusEl.hidden = false;
    } else {
      moveStatusEl.hidden = true;
    }
  }

  function errorText(err) {
    var s = String(err && err.message ? err.message : err);
    return s.replace(/^Error:\s*/, "");
  }

  moveCancelBtn.addEventListener("click", closeMoveConfirm);
  moveEl.querySelector(".gate-scrim").addEventListener("click", closeMoveConfirm);
  document.addEventListener("keydown", function (ev) {
    if (ev.key === "Escape" && moveEl.classList.contains("open")) closeMoveConfirm();
  });
  moveApplyBtn.addEventListener("click", function () {
    var b = backend();
    if (!b || !moveTarget || moving) return;
    if (anyOpRunning()) {
      moveErrorEl.textContent = "Wait for the current operation to finish before moving the install folder.";
      moveErrorEl.hidden = false;
      return;
    }
    var target = moveTarget;
    setMoving(true);
    b.MoveInstallDir(target).then(function (dir) {
      if (dir) state.installDir = dir;
      setMoving(false);
      closeMoveConfirm();
      return refresh();
    }).catch(function (err) {
      setMoving(false);
      moveErrorEl.textContent = errorText(err);
      moveErrorEl.hidden = false;
      return refresh();
    });
  });

  changeBtn.addEventListener("click", function () {
    var b = backend();
    if (!b || moving) return;
    if (anyOpRunning()) {
      toast("Wait for the current operation to finish before changing the install folder.");
      return;
    }
    changeBtn.disabled = true;
    b.ChooseInstallDir().then(function (choice) {
      if (choice && choice.needsConfirm && choice.target) {
        openMoveConfirm(choice.target);
        return;
      }
      if (choice && choice.installDir) state.installDir = choice.installDir;
      return refresh();
    }).catch(function (err) {
      toast(errorText(err));
    }).then(function () {
      changeBtn.disabled = false;
    });
  });

  var PHASE = { "Downloading": 1, "Checking files": 2, "Installing": 3, "Setting up": 4 };

  function onProgress(p) {
    if (!p || !p.id) return;
    var prev = ops[p.id] || {};
    if (p.done) {
      if (p.error) {
        clearCompletion(p.id);
        ops[p.id] = { error: p.error, kind: prev.kind, run: prev.run || ++runSeq };
        render();
        return;
      }
      delete ops[p.id];
      clearCompletion(p.id);
      var c = null;
      if (prev.stage) {
        c = { stage: prev.stage, percent: prev.percent, detail: prev.detail, kind: prev.kind, run: prev.run, waiting: true };
        completions[p.id] = c;
      }
      refresh().then(function () {
        if (!c || completions[p.id] !== c) return;
        c.waiting = false;
        c.completed = true;
        c.stage = c.kind === "uninstall" ? "Removed" : "Installed";
        c.percent = 100;
        c.detail = "";
        render();
        c.timer = setTimeout(function () {
          if (completions[p.id] !== c) return;
          delete completions[p.id];
          render();
        }, 1800);
      });
      return;
    }
    if (!prev.stage && !prev.error) clearCompletion(p.id);
    var kind = prev.kind || (p.stage === "Removing" ? "uninstall" : "install");
    var stage = p.stage;
    var percent = Math.max(0, Math.min(100, Number(p.percent) || 0));
    var detail = p.detail || "";
    if (kind !== "uninstall" && !prev.error && prev.stage) {
      // Monotonic guard: never move back a phase or a percent within one run.
      if ((PHASE[prev.stage] || 0) > (PHASE[stage] || 0) && PHASE[stage]) {
        stage = prev.stage;
        if (stage !== "Downloading") detail = prev.detail || "";
      }
      if (typeof prev.percent === "number") percent = Math.max(prev.percent, percent);
      if (!detail && stage === prev.stage && prev.detail) detail = prev.detail;
    }
    ops[p.id] = { stage: stage, percent: percent, detail: detail, kind: kind, run: prev.run || ++runSeq };
    render();
  }

  var accountEl = document.getElementById("account");
  var appEl = document.getElementById("app");
  var gateEl = document.getElementById("gate");
  var panes = {
    guest: document.getElementById("pane-start"),
    waiting: document.getElementById("pane-wait"),
    checking: document.getElementById("pane-check"),
    offline: document.getElementById("pane-offline")
  };
  var codeEl = document.getElementById("device-code");
  var auth = { status: "guest" };

  function renderAuth() {
    if (auth.status !== "signed_in") {
      accountEl.innerHTML = "";
      return;
    }
    var label = auth.email || auth.name || "Yuve";
    var initial = Array.from(String(label).trim())[0] || "Y";
    accountEl.innerHTML = '<button type="button" class="chip" data-auth="menu" aria-haspopup="menu" aria-expanded="false" title="' + esc(label) + '">' +
      '<span class="avatar" aria-hidden="true">' + esc(initial) + '</span><span class="chip-label">' + esc(label) + "</span>" +
      (auth.admin ? '<span class="chip-role">Admin</span>' : '') +
      '<svg class="chip-caret" viewBox="0 0 10 10" fill="none" aria-hidden="true"><path d="M2 3.8 5 6.8l3-3" stroke="#8FA0A3" stroke-width="1.3" stroke-linecap="round" stroke-linejoin="round"/></svg></button>' +
      '<div class="menu" role="menu" hidden><button type="button" role="menuitem" data-auth="account">Profile</button>' +
      '<button type="button" role="menuitem" class="danger" data-auth="signout">Sign out</button></div>';
  }

  function renderGate() {
    var locked = auth.status !== "signed_in";
    var waiting = auth.status === "waiting";
    document.body.classList.toggle("locked", locked);
    appEl.inert = locked;
    gateEl.inert = !locked;
    gateEl.setAttribute("aria-hidden", locked ? "false" : "true");
    if (waiting) codeEl.textContent = auth.userCode || "····-····";
    if (!locked) return; // keep the current pane while the modal fades out
    var active = panes[auth.status] || panes.guest;
    Object.keys(panes).forEach(function (k) {
      panes[k].classList.toggle("active", panes[k] === active);
      panes[k].inert = panes[k] !== active;
    });
  }

  function setAuth(next) {
    if (!next) return;
    auth = next;
    renderAuth();
    renderGate();
    if (next.error) toast(next.error);
  }

  function revealAuth(next) {
    var body = document.body;
    if (next && next.status === "signed_in") {
      body.classList.add("instant");
      setAuth(next);
      body.classList.remove("booting");
      void body.offsetWidth;
      body.classList.remove("instant");
      return;
    }
    setAuth(next || { status: "guest" });
    void body.offsetWidth;
    body.classList.remove("booting");
  }

  function toggleMenu(open) {
    var menu = accountEl.querySelector(".menu");
    var chip = accountEl.querySelector(".chip");
    if (!menu || !chip) return;
    menu.hidden = !open;
    chip.setAttribute("aria-expanded", open ? "true" : "false");
  }

  function fail(err) { toast(String(err)); }

  gateEl.addEventListener("click", function (ev) {
    var btn = ev.target.closest("[data-gate]");
    if (!btn) return;
    var action = btn.getAttribute("data-gate");
    var b = backend();
    if (action === "register" || action === "login") {
      setAuth({ status: "waiting" });
      if (!b) return;
      b.StartSignIn(action).then(function (s) {
        // Events may already have moved past this answer.
        if (auth.status === "waiting") setAuth(s);
      }).catch(function (err) { setAuth({ status: "guest" }); fail(err); });
    } else if (action === "retry") {
      setAuth({ status: "checking" });
      if (b) b.VerifySession().then(setAuth).catch(function () { setAuth({ status: "offline" }); });
    } else if (action === "reopen") {
      if (b) b.ReopenSignIn().catch(fail);
    } else if (action === "cancel") {
      setAuth({ status: "guest" });
      if (b) b.CancelDeviceAuth().then(setAuth).catch(fail);
    }
  });

  accountEl.addEventListener("click", function (ev) {
    var btn = ev.target.closest("[data-auth]");
    if (!btn) return;
    var action = btn.getAttribute("data-auth");
    if (action === "menu") {
      toggleMenu(btn.getAttribute("aria-expanded") !== "true");
      return;
    }
    toggleMenu(false);
    var b = backend();
    if (!b) return;
    if (action === "account") {
      b.OpenAccount().catch(fail);
    } else if (action === "signout") {
      b.SignOut().then(function (s) { auth = s; renderAuth(); renderGate(); }).catch(fail);
    }
  });

  document.addEventListener("click", function (ev) {
    if (!accountEl.contains(ev.target)) toggleMenu(false);
  });
  document.addEventListener("keydown", function (ev) {
    if (ev.key === "Escape") toggleMenu(false);
  });

  function recheck() {
    var b = backend();
    if (!b || auth.status !== "signed_in" || document.visibilityState === "hidden") return;
    b.VerifySessionIfStale().then(function (s) {
      if (s && auth.status === "signed_in") setAuth(s);
    }).catch(function () {});
  }
  window.addEventListener("focus", recheck);
  document.addEventListener("visibilitychange", recheck);

  var early = null;
  function onAuth(s) {
    if (document.body.classList.contains("booting")) { early = s; return; }
    setAuth(s);
  }

  function boot() {
    if (window.runtime && window.runtime.EventsOn) {
      window.runtime.EventsOn("install:progress", onProgress);
      window.runtime.EventsOn("auth:changed", onAuth);
    }
    if (backend()) {
      var b = backend();
      b.GetAuth().then(function (s) {
        s = early || s;
        revealAuth(s);
        if (s && s.status === "checking") {
          b.VerifySessionIfStale().then(function (next) {
            if (auth.status === "checking") setAuth(next);
          }).catch(function () { setAuth({ status: "offline" }); });
        }
      }).catch(function () { revealAuth({ status: "guest" }); });
      refresh();
    } else {
      // Preview outside the launcher (used for visual checks).
      state = window.__YUVE_PREVIEW__ || {
        installDir: "C:\\Users\\you\\AppData\\Local\\Yuve",
        products: [
          { id: "yuve-harness", name: "Yuve Harness", description: "CLI & AI agent runtime", latestVersion: "0.1.0" },
          { id: "yuve-desktop", name: "Yuve Desktop", description: "Cross-platform Yuve chat client", latestVersion: "1.0.4+7" }
        ]
      };
      render();
      revealAuth(window.__YUVE_PREVIEW_AUTH__ || { status: "guest" });
    }
  }

  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", boot);
  else boot();
})();
