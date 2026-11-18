(() => {
  "use strict";
  let dirty = document.body.dataset.hasForm === "true";
  const feedback = message => {
    const node = document.getElementById("action-feedback");
    if (node) { node.textContent = message; node.hidden = false; }
  };
  document.querySelectorAll("form").forEach(form => {
    form.addEventListener("input", () => { dirty = true; });
    form.addEventListener("change", () => { dirty = true; });
    form.addEventListener("submit", event => {
      const warning = event.submitter?.dataset.confirm;
      if (warning && !window.confirm(warning)) { event.preventDefault(); return; }
      // Only disable after serialization, and only when another handler has not canceled.
      setTimeout(() => {
        if (!event.defaultPrevented) form.querySelectorAll('button[type="submit"], button:not([type])').forEach(button => { button.disabled = true; });
      }, 0);
    });
  });
  document.querySelectorAll("[data-copy]").forEach(button => {
    const original = button.textContent;
    button.addEventListener("click", async () => {
      const target = document.getElementById(button.dataset.copy);
      if (!target) return;
      try {
        await navigator.clipboard.writeText(target.textContent);
        button.textContent = "Copied ✓";
        feedback("Copied to your clipboard.");
        setTimeout(() => { button.textContent = original; }, 1800);
      } catch (_) {
        const range = document.createRange();
        range.selectNodeContents(target);
        window.getSelection().removeAllRanges();
        window.getSelection().addRange(range);
        feedback("Text selected. Use your keyboard’s copy command to copy it.");
      }
    });
  });

  const scopeChoices = [...document.querySelectorAll('select[name^="decision:"]')];
  const scopeCount = document.querySelector("[data-scope-count]");
  if (scopeCount) {
    const update = () => {
      const counts = { included: 0, deferred: 0, excluded: 0 };
      scopeChoices.forEach(select => { if (select.value in counts) counts[select.value]++; });
      const remaining = scopeChoices.filter(select => !select.value).length;
      scopeCount.textContent = `${counts.included} included · ${counts.deferred} deferred · ${counts.excluded} excluded · ${remaining ? remaining + " still need a decision" : "Every requirement has a decision"}`;
    };
    scopeChoices.forEach(select => select.addEventListener("change", update));
    update();
  }

  // A progressive command editor: JSON remains the native, no-script fallback.
  const rawChecks = document.getElementById("checks");
  const checkEditor = document.getElementById("check-editor");
  if (rawChecks && checkEditor) {
    const list = document.getElementById("command-list");
    const advanced = document.getElementById("checks-json");
    const checkFeedback = document.getElementById("checks-feedback");
    let serial = 0;
    const syncCount = () => {
      const count = list.querySelectorAll(".command-card").length;
      checkFeedback.textContent = count + (count === 1 ? " check configured." : " checks configured.");
      list.querySelectorAll(".command-remove").forEach(button => { button.disabled = count <= 1; });
    };
    const rowsToJSON = () => {
      const checks = [...list.querySelectorAll(".command-card")].map(card => ({
        name: card.querySelector('[data-part="name"]').value.trim(),
        argv: [card.querySelector('[data-part="executable"]').value, ...card.querySelector('[data-part="arguments"]').value.split("\n").filter(arg => arg !== "")]
      }));
      rawChecks.value = JSON.stringify(checks, null, 2);
      rawChecks.setCustomValidity("");
      syncCount();
    };
    const addCheck = (check, focus = false) => {
      const card = document.createElement("div"); card.className = "command-card";
      const fields = document.createElement("div"); fields.className = "command-fields";
      const id = ++serial;
      const parts = [
        ["name", "Check name", check.name, "unit-tests"],
        ["executable", "Executable", check.argv[0], "go"],
        ["arguments", "Arguments · one per line", check.argv.slice(1).join("\n"), "test\n./..."]
      ];
      for (const [part, title, value, placeholder] of parts) {
        const field = document.createElement("div"); field.className = "field";
        const label = document.createElement("label"); label.htmlFor = `check-${id}-${part}`; label.textContent = title;
        const input = document.createElement(part === "arguments" ? "textarea" : "input");
        input.id = label.htmlFor; input.dataset.part = part; input.value = value || ""; input.placeholder = placeholder; input.spellcheck = false;
        if (part === "arguments") { input.rows = 2; input.setAttribute("aria-describedby", "command-arguments-help"); } else input.required = true;
        if (part === "name") { input.pattern = "[A-Za-z0-9][A-Za-z0-9_.\\-]{0,79}"; input.title = "Use a unique name up to 80 characters: letters, numbers, dots, underscores, or hyphens."; }
        input.addEventListener("input", rowsToJSON);
        field.append(label, input); fields.append(field);
      }
      const remove = document.createElement("button"); remove.type = "button"; remove.className = "button danger-ghost small command-remove"; remove.textContent = "Remove check";
      remove.addEventListener("click", () => {
        if (list.querySelectorAll(".command-card").length <= 1) return;
        card.remove(); dirty = true; rowsToJSON(); document.getElementById("add-command").focus();
      });
      card.append(fields, remove); list.append(card);
      if (focus) fields.querySelector("input").focus();
    };
    const parse = () => {
      const checks = JSON.parse(rawChecks.value);
      if (!Array.isArray(checks) || !checks.length || checks.some(check => !check || typeof check.name !== "string" || !Array.isArray(check.argv) || !check.argv.length || check.argv.some(arg => typeof arg !== "string"))) throw new Error("Invalid check definitions");
      // The advanced editor preserves argument forms the simple editor cannot round-trip.
      if (checks.some(check => check.argv.some(arg => !arg || /[\r\n]/.test(arg)) || check.argv[0] !== check.argv[0].trim())) throw new Error("Use advanced JSON for arguments the simple fields cannot preserve exactly");
      return checks;
    };
    try {
      parse().forEach(check => addCheck(check));
      checkEditor.hidden = false; rawChecks.required = false; advanced.open = false;
      const help = document.createElement("p"); help.className = "hint"; help.id = "command-arguments-help"; help.textContent = "Use unique check names such as unit-tests or build (no spaces). Each argument goes on its own line; paths with spaces stay on one line, without quotes.";
      checkEditor.prepend(help); rowsToJSON();
      document.getElementById("add-command").addEventListener("click", () => { addCheck({ name: "", argv: [""] }, true); dirty = true; rowsToJSON(); });
      rawChecks.addEventListener("input", () => {
        try {
          const checks = parse(); list.replaceChildren(); checks.forEach(check => addCheck(check)); checkEditor.hidden = false; rawChecks.required = false; rawChecks.setCustomValidity(""); syncCount();
        } catch (_) {
          // Raw JSON remains usable for valid advanced argument shapes, with server validation.
          checkEditor.hidden = true; list.replaceChildren(); rawChecks.required = true; advanced.open = true;
          try { JSON.parse(rawChecks.value); rawChecks.setCustomValidity(""); checkFeedback.textContent = "Using advanced JSON. The server will validate these check definitions."; }
          catch (_) { rawChecks.setCustomValidity("Enter valid JSON for the verification commands."); checkFeedback.textContent = "The JSON is incomplete or invalid. Correct it before registering the repository."; }
        }
      });
      rawChecks.addEventListener("invalid", () => { advanced.open = true; });
      rawChecks.form.addEventListener("submit", () => { if (!checkEditor.hidden) rowsToJSON(); });
    } catch (_) { advanced.open = true; }
  }

  const description = document.getElementById("description");
  const source = document.getElementById("source");
  if (description && source) {
    const validateSource = () => description.setCustomValidity(description.value.trim() || source.value.trim() ? "" : "Paste a specification or enter a GitLab source.");
    description.addEventListener("input", validateSource); source.addEventListener("input", validateSource); validateSource();
  }
  document.querySelectorAll("[data-diff]").forEach(pre => {
    const lines = pre.textContent.split("\n"); const fragment = document.createDocumentFragment();
    lines.forEach((line, index) => {
      const span = document.createElement("span"); span.className = "diff-line";
      if (line.startsWith("+")) span.classList.add("diff-add");
      else if (line.startsWith("-")) span.classList.add("diff-remove");
      else if (line.startsWith("@@")) span.classList.add("diff-hunk");
      span.textContent = line + (index < lines.length - 1 ? "\n" : ""); fragment.append(span);
    });
    pre.replaceChildren(fragment);
  });

  const view = document.body.dataset.view;
  if (view !== "queue" && view !== "task") return;
  let revision = document.body.dataset.revision;
  const task = document.body.dataset.task;
  const scrollKey = "engineer-scroll:" + location.pathname + location.search;
  try { const previous = sessionStorage.getItem(scrollKey); if (previous !== null) { window.scrollTo(0, Number(previous)); sessionStorage.removeItem(scrollKey); } } catch (_) {}
  const refresh = () => { try { sessionStorage.setItem(scrollKey, String(window.scrollY)); } catch (_) {} location.reload(); };
  document.getElementById("refresh-button")?.addEventListener("click", () => { if (!dirty || window.confirm("Refresh and discard unsaved form edits?")) refresh(); });
  const connection = (state, message) => document.querySelectorAll("[data-connection]").forEach(node => { node.dataset.state = state; const text = node.querySelector("[data-connection-text]"); if (text.textContent !== message) text.textContent = message; });
  const poll = async () => {
    try {
      if (document.hidden) return;
      const response = await fetch("/api/revision" + (task ? "?task=" + encodeURIComponent(task) : ""), { credentials: "same-origin", cache: "no-store", signal: AbortSignal.timeout(8000) });
      if (response.status === 401) {
        connection("offline", "Session locked · sign in again");
        const notice = document.getElementById("live-update"); notice.hidden = false;
        notice.querySelector("span").textContent = "Your session expired. Copy unsaved edits before refreshing to sign in again.";
        return;
      }
      if (!response.ok) throw new Error("Update unavailable");
      const next = await response.json(); connection("live", "Live · checks every 5 seconds");
      if (next.revision !== revision) {
        const notice = document.getElementById("live-update");
        if (view === "queue" && window.engineerRefreshMission) {
          // This replaces only read-only mission content, preserving the composer.
          const incomingRevision = await window.engineerRefreshMission();
          if (incomingRevision !== revision) {
            revision = incomingRevision;
            document.body.dataset.revision = revision;
            connection("live", "Live · checks every 5 seconds");
            notice.hidden = true;
          } else notice.hidden = false;
        } else {
          const readingDetails = document.querySelector("details[open]");
          if (dirty || window.engineerMissionBusy?.() || readingDetails || document.activeElement?.matches("input, select, textarea, button, a, summary") || window.getSelection()?.toString()) notice.hidden = false;
          else refresh();
        }
      }
    } catch (_) { connection("offline", "Reconnecting · showing saved state"); }
    finally { setTimeout(poll, 5000); }
  };
  setTimeout(poll, 5000);
})();
