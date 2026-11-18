(() => {
  "use strict";

  const stateKey = "engineer-mission-view:v1";
  const reducedMotion = () => window.matchMedia("(prefers-reduced-motion: reduce)").matches;
  const readState = () => {
    try {
      const value = JSON.parse(sessionStorage.getItem(stateKey) || "{}");
      return value && typeof value === "object" ? value : {};
    } catch (_) { return {}; }
  };
  const writeState = state => {
    try { sessionStorage.setItem(stateKey, JSON.stringify(state)); } catch (_) {}
  };

  let missionView = null;
  const palette = document.getElementById("command-palette");
  const canUsePalette = palette && typeof palette.showModal === "function";
  window.engineerMissionBusy = () => Boolean(palette?.open);

  function initializeMission(root) {
    if (!root) return null;
    const cards = [...root.querySelectorAll(".mission-card[data-mission-id]")];
    const nodes = [...root.querySelectorAll(".topology-node[data-stage]")];
    const templates = new Map([...root.querySelectorAll("template[data-inspector-for]")].map(template => [template.dataset.inspectorFor, template]));
    const inspector = root.querySelector("#focus-inspector");
    const search = root.querySelector("#task-search");
    const filters = [...root.querySelectorAll("[data-filter]")];
    const stageLabel = root.querySelector("#stage-filter-label");
    const stageFeedback = root.querySelector("#stage-feedback");
    const clearStage = root.querySelector("#clear-stage");
    const count = root.querySelector("#filter-count");
    const empty = root.querySelector("#filter-empty");
    const saved = readState();
    let filter = filters.some(button => button.dataset.filter === saved.filter) ? saved.filter : "all";
    let stage = nodes.some(node => node.dataset.stage === saved.stage) ? saved.stage : "";
    let focusID = "";
    if (search && typeof saved.query === "string") search.value = saved.query;

    const persist = () => writeState({ query: search?.value || "", filter, stage, focusID });
    const stageName = key => nodes.find(node => node.dataset.stage === key)?.querySelector(".node-label")?.textContent.trim() || key;
    const applyFilter = () => {
      const words = (search?.value || "").trim().toLocaleLowerCase().split(/\s+/).filter(Boolean);
      let shown = 0;
      cards.forEach(card => {
        const text = (card.dataset.search || card.textContent).toLocaleLowerCase();
        const matches = (!stage || card.dataset.stage === stage) &&
          (filter === "all" || card.dataset.bucket === filter) && words.every(word => text.includes(word));
        card.hidden = !matches;
        if (matches) shown++;
      });
      filters.forEach(button => button.setAttribute("aria-pressed", String(button.dataset.filter === filter)));
      nodes.forEach(node => {
        node.classList.toggle("is-selected", node.dataset.stage === stage);
        node.setAttribute("aria-pressed", String(node.dataset.stage === stage));
      });
      if (stageLabel) { stageLabel.hidden = !stage; stageLabel.textContent = stage ? stageName(stage) + " stage" : ""; }
      if (clearStage) clearStage.hidden = !stage;
      const focusedOutsideFilter = cards.some(card => card.dataset.missionId === focusID && card.hidden);
      if (count) count.textContent = `${shown} of ${cards.length} missions${stage ? " · " + stageName(stage) : ""}${focusedOutsideFilter ? " · Selected mission remains open" : ""}`;
      if (empty) empty.hidden = shown !== 0 || cards.length === 0;
      if (stageFeedback) stageFeedback.textContent = stage ? `${shown} matching ${shown === 1 ? "mission" : "missions"} in ${stageName(stage)}. ${shown ? "Select a mission below to inspect it." : "Choose another stage to explore."}` : "Select a stage to see its missions.";
      root.dataset.filtered = String(Boolean(stage || filter !== "all" || words.length));
      persist();
    };

    const selectMission = (id, reveal = false) => {
      const card = cards.find(item => item.dataset.missionId === id);
      const template = templates.get(id);
      if (!card || !template || !inspector) return false;
      focusID = id;
      root.dataset.focusId = id;
      root.dataset.selectedStage = card.dataset.stage || "";
      cards.forEach(item => {
        const selected = item === card;
        item.classList.toggle("is-selected", selected);
        if (selected) item.setAttribute("aria-current", "true");
        else item.removeAttribute("aria-current");
      });
      nodes.forEach(node => node.classList.toggle("is-current", node.dataset.stage === card.dataset.stage));
      inspector.replaceChildren(template.content.cloneNode(true));
      inspector.classList.add("has-focus");
      inspector.dataset.missionId = id;
      persist();
      applyFilter();
      if (reveal) {
        inspector.setAttribute("tabindex", "-1");
        inspector.focus({ preventScroll: true });
        inspector.scrollIntoView({ behavior: reducedMotion() ? "auto" : "smooth", block: "start" });
      }
      root.dispatchEvent(new CustomEvent("mission:selection", { bubbles: true, detail: { id, stage: card.dataset.stage } }));
      return true;
    };

    cards.forEach(card => {
      card.setAttribute("aria-controls", "focus-inspector");
      card.addEventListener("click", event => {
        if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey || event.defaultPrevented) return;
        if (selectMission(card.dataset.missionId, true)) event.preventDefault();
      });
    });
    nodes.forEach(node => node.addEventListener("click", () => {
      stage = stage === node.dataset.stage ? "" : node.dataset.stage;
      // A stage is a complete slice of the workflow, independent of the status filter.
      filter = "all";
      applyFilter();
      const first = stage && cards.find(card => !card.hidden);
      if (first) selectMission(first.dataset.missionId);
    }));
    filters.forEach(button => button.addEventListener("click", () => { filter = button.dataset.filter; applyFilter(); }));
    search?.addEventListener("input", applyFilter);
    clearStage?.addEventListener("click", () => { stage = ""; applyFilter(); });
    root.querySelector("#clear-filters")?.addEventListener("click", () => {
      stage = ""; filter = "all"; if (search) search.value = ""; applyFilter(); search?.focus();
    });
    root.querySelectorAll("[data-queue-tools]").forEach(element => { element.hidden = cards.length === 0; });
    if (canUsePalette) root.querySelectorAll("[data-open-command]").forEach(button => { button.hidden = false; });
    root.classList.add("is-enhanced");
    const initial = cards.some(card => card.dataset.missionId === saved.focusID) ? saved.focusID : root.dataset.focusId;
    if (!selectMission(initial) && cards.length) selectMission(cards[0].dataset.missionId);
    applyFilter();
    return { decisions() { filter = "needs-decision"; stage = ""; applyFilter(); } };
  }
  missionView = initializeMission(document.getElementById("mission-control"));

  function openComposer() {
    const composer = document.getElementById("new-task");
    if (!composer) return false;
    if (composer instanceof HTMLDetailsElement) composer.open = true;
    return true;
  }
  function followHash() {
    if (location.hash === "#new-task") openComposer();
    if (location.hash === "#decisions") missionView?.decisions();
  }
  followHash();
  window.addEventListener("hashchange", followHash);
  if (document.body.dataset.hasForm === "true" && document.body.dataset.view === "queue") openComposer();

  document.addEventListener("click", event => {
    if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    const link = event.target.closest("a[href]");
    if (!link) return;
    const destination = new URL(link.href, location.href);
    if (destination.origin !== location.origin || destination.pathname !== location.pathname) return;
    if (destination.hash === "#new-task") openComposer();
    if (destination.hash === "#decisions") missionView?.decisions();
  });

  let filterCommands = () => {};
  if (canUsePalette) {
    const search = palette.querySelector("#command-search");
    let returnFocus = null;
    const commands = () => [...palette.querySelectorAll(".command-result")];
    const visible = () => commands().filter(command => !command.hidden);
    filterCommands = () => {
      const words = (search?.value || "").trim().toLocaleLowerCase().split(/\s+/).filter(Boolean);
      commands().forEach(command => {
        const text = (command.dataset.commandSearch || command.textContent).toLocaleLowerCase();
        command.hidden = !words.every(word => text.includes(word));
      });
      const shown = visible().length;
      const empty = palette.querySelector("#command-empty");
      const count = palette.querySelector("#command-result-count");
      if (empty) empty.hidden = shown !== 0;
      if (count) count.textContent = shown + (shown === 1 ? " destination" : " destinations");
    };
    const openPalette = () => {
      if (palette.open) return;
      returnFocus = document.activeElement;
      if (search) search.value = "";
      filterCommands();
      palette.showModal();
      search?.focus();
    };
    document.querySelectorAll("[data-open-command]").forEach(button => { button.hidden = false; });
    document.addEventListener("click", event => {
      if (event.target.closest("[data-open-command]")) openPalette();
    });
    palette.querySelector("#close-command")?.addEventListener("click", () => palette.close());
    palette.addEventListener("close", () => {
      if (returnFocus instanceof HTMLElement && returnFocus.isConnected) returnFocus.focus({ preventScroll: true });
    });
    palette.addEventListener("click", event => {
      if (event.target === palette) {
        const bounds = palette.getBoundingClientRect();
        if (event.clientX < bounds.left || event.clientX > bounds.right || event.clientY < bounds.top || event.clientY > bounds.bottom) palette.close();
      } else if (event.target.closest(".command-result")) palette.close();
    });
    search?.addEventListener("input", filterCommands);
    palette.addEventListener("keydown", event => {
      if (event.altKey || event.ctrlKey || event.metaKey || event.shiftKey || event.isComposing) return;
      const results = visible();
      if (event.key === "ArrowDown" || event.key === "ArrowUp") {
        if (!results.length) return;
        event.preventDefault();
        const index = results.indexOf(document.activeElement);
        const next = event.key === "ArrowDown" ? (index + 1) % results.length : (index < 0 ? results.length - 1 : (index - 1 + results.length) % results.length);
        results[next].focus();
        results[next].scrollIntoView({ block: "nearest" });
      } else if (event.key === "Enter" && document.activeElement === search && results.length) {
        event.preventDefault(); results[0].click();
      }
    });
    document.addEventListener("keydown", event => {
      if (event.key.toLocaleLowerCase() !== "k" || !(event.metaKey || event.ctrlKey) || event.altKey || event.shiftKey || event.isComposing) return;
      event.preventDefault();
      if (palette.open) palette.close(); else openPalette();
    });
  }

  // Refresh only the read-only mission region. The task composer and any other
  // forms live outside this boundary and retain their DOM nodes and user input.
  let refreshing = null;
  window.engineerRefreshMission = () => {
    if (refreshing) return refreshing;
    refreshing = (async () => {
      const current = document.getElementById("mission-control");
      if (!current || palette?.open) return document.body.dataset.revision;
      const response = await fetch("/", { credentials: "same-origin", cache: "no-store", signal: AbortSignal.timeout(10000) });
      if (!response.ok) throw new Error("Mission update unavailable");
      const next = new DOMParser().parseFromString(await response.text(), "text/html");
      const incoming = next.getElementById("mission-control");
      if (!incoming || next.body.dataset.view !== "queue" || !next.body.dataset.revision) throw new Error("Mission update requires an active dashboard session");
      const selection = window.getSelection();
      if (palette?.open || !current.isConnected || current.contains(document.activeElement) ||
          current.querySelector("details[open]") ||
          (selection && !selection.isCollapsed && current.contains(selection.anchorNode))) return document.body.dataset.revision;
      const scrollX = window.scrollX, scrollY = window.scrollY;
      const focused = document.activeElement instanceof HTMLElement && document.activeElement !== document.body ? document.activeElement : null;
      const focusTop = focused?.getBoundingClientRect().top;
      const replacement = document.importNode(incoming, true);
      current.replaceWith(replacement);
      missionView = initializeMission(replacement);
      const incomingCommands = next.getElementById("command-results");
      const currentCommands = document.getElementById("command-results");
      if (incomingCommands && currentCommands) {
        currentCommands.replaceWith(document.importNode(incomingCommands, true));
        filterCommands();
      }
      const shift = focused?.isConnected ? focused.getBoundingClientRect().top - focusTop : 0;
      window.scrollTo({ left: scrollX, top: scrollY + shift, behavior: "instant" });
      return next.body.dataset.revision;
    })().finally(() => { refreshing = null; });
    return refreshing;
  };
})();
