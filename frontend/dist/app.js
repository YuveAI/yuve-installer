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
      (disabled ? " disabled" : "") + ">" + esc(label) + "</button>";
  }

  var bannersEl = document.getElementById("banners");
  var failedIcons = {};
  var dismissedNotice = "";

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
    if (action === "dismiss") {
      dismissedNotice = String(state.notice.text).trim();
      renderBanners();
    } else if (b && action === "download") {
      b.OpenLauncherDownload();
    } else if (b && action === "notice") {
      b.OpenNotice();
    }
  });

  function render() {
    renderBanners();
    folderEl.textContent = state.installDir || "";
    folderEl.title = state.installDir || "";
    var html = "";
    state.products.forEach(function (p) {
      var op = ops[p.id];
      var busy = op && !op.error;
      var badges = "";
      if (p.installed) {
        badges += '<span class="badge installed">Installed' + (p.installedVersion ? " " + esc(displayVersion(p.installedVersion)) : "") + "</span>";
      } else if (p.latestVersion) {
        badges += '<span class="badge">' + esc(displayVersion(p.latestVersion)) + "</span>";
      }

      var status = "";
      if (op) {
        if (op.error) {
          status = '<div class="stage error">' + esc(op.error) + "</div>";
        } else {
          var meta = op.detail || "";
          if (!meta && op.stage !== "Downloading" && op.kind !== "uninstall") meta = Math.max(0, Math.min(100, op.percent || 0)) + "%";
          status = '<div class="stage"><span class="stage-name">' + esc(op.stage) + '</span><span class="bar"><i style="width:' +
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
        '<div class="card-icon">' + iconHtml(p) + "</div>" +
        '<div class="card-body"><div class="card-title"><span class="card-name">' + esc(p.name) + "</span>" + badges + "</div>" +
        '<div class="card-desc">' + esc(p.description) + "</div>" +
        status + "</div>" +
        '<div class="actions">' + actions + "</div></section>";
    });
    productsEl.innerHTML = html;
    productsEl.querySelectorAll("img.card-icon-img").forEach(function (img) {
      img.onerror = function () {
        failedIcons[img.getAttribute("src")] = true;
        if (img.parentNode) img.parentNode.innerHTML = fallbackIcon(img.getAttribute("data-icon"));
      };
    });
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
    ops[id] = { stage: kind === "uninstall" ? "Removing" : "Downloading", percent: 2, kind: kind, detail: "" };
    render();
    var call = kind === "install" ? b.Install(id) : kind === "update" ? b.Update(id) : b.Uninstall(id);
    call.catch(function (err) {
      if (auth.status !== "signed_in") delete ops[id];
      else ops[id] = { error: String(err), kind: kind };
      render();
    });
  }

  productsEl.addEventListener("click", function (ev) {
    var btn = ev.target.closest("button[data-action]");
    if (!btn || btn.disabled) return;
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
        ops[p.id] = { error: p.error, kind: prev.kind };
        render();
        return;
      }
      delete ops[p.id];
      refresh();
      return;
    }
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
    ops[p.id] = { stage: stage, percent: percent, detail: detail, kind: kind };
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
