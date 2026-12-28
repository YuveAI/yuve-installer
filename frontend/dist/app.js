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
      '<svg viewBox="0 0 24 24" fill="none" aria-hidden="true"><rect x="3" y="4.5" width="18" height="15" rx="3" stroke="#6ED2CB" stroke-width="1.6"/><path d="M7 9.5l3 2.5-3 2.5" stroke="#6ED2CB" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"/><path d="M12.5 14.5H17" stroke="#8F3443" stroke-width="1.8" stroke-linecap="round"/></svg>',
    "yuve-desktop":
      '<svg viewBox="0 0 24 24" fill="none" aria-hidden="true"><rect x="3" y="4.5" width="18" height="12.5" rx="3" stroke="#6ED2CB" stroke-width="1.6"/><path d="M9 20h6M12 17v3" stroke="#6ED2CB" stroke-width="1.6" stroke-linecap="round"/><path d="M7.5 9h6" stroke="#8F3443" stroke-width="1.8" stroke-linecap="round"/></svg>'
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

  function render() {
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
          status = '<div class="stage"><span>' + esc(op.stage) + '</span><span class="bar"><i style="width:' +
            Math.max(0, Math.min(100, op.percent || 0)) + '%"></i></span></div>';
        }
      }

      var actions = "";
      if (busy) {
        actions = button("btn-primary", op.kind === "uninstall" ? "Removing…" : "Downloading…", "none", p.id, true);
        if (op.kind !== "uninstall" && op.stage !== "Downloading") {
          actions = button("btn-primary", op.stage + "…", "none", p.id, true);
        }
      } else if (!p.installed) {
        actions = button("btn-primary", "Download", "install", p.id, false);
      } else {
        actions = button("btn-quiet", "Uninstall", "uninstall", p.id, false);
        if (p.updateAvailable) actions += button("btn-primary", "Update", "update", p.id, false);
        actions += button("btn-primary", "Open", "launch", p.id, false);
      }

      html += '<section class="card" data-id="' + esc(p.id) + '">' +
        '<div class="card-icon">' + (ICONS[p.id] || DEFAULT_ICON) + "</div>" +
        '<div class="card-body"><div class="card-title"><span class="card-name">' + esc(p.name) + "</span>" + badges + "</div>" +
        '<div class="card-desc">' + esc(p.description) + "</div>" +
        status + "</div>" +
        '<div class="actions">' + actions + "</div></section>";
    });
    productsEl.innerHTML = html;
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
    ops[id] = { stage: kind === "uninstall" ? "Removing" : "Downloading", percent: 2, kind: kind };
    render();
    var call = kind === "install" ? b.Install(id) : kind === "update" ? b.Update(id) : b.Uninstall(id);
    call.catch(function (err) {
      ops[id] = { error: String(err), kind: kind };
      render();
    });
  }

  productsEl.addEventListener("click", function (ev) {
    var btn = ev.target.closest("button[data-action]");
    if (!btn || btn.disabled) return;
    var id = btn.getAttribute("data-id");
    var action = btn.getAttribute("data-action");
    if (action === "launch") {
      var b = backend();
      if (b) b.Launch(id).catch(function (err) { toast(String(err)); });
      return;
    }
    if (action === "install" || action === "update" || action === "uninstall") {
      delete ops[id];
      startOp(id, action);
    }
  });

  changeBtn.addEventListener("click", function () {
    var b = backend();
    if (!b) return;
    changeBtn.disabled = true;
    b.ChooseInstallDir().then(function (dir) {
      if (dir) state.installDir = dir;
      return refresh();
    }).catch(function (err) {
      toast(String(err));
    }).then(function () {
      changeBtn.disabled = false;
    });
  });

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
    ops[p.id] = { stage: p.stage, percent: p.percent, kind: prev.kind || (p.stage === "Removing" ? "uninstall" : "install") };
    render();
  }

  function boot() {
    if (window.runtime && window.runtime.EventsOn) {
      window.runtime.EventsOn("install:progress", onProgress);
    }
    if (backend()) {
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
    }
  }

  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", boot);
  else boot();
})();
