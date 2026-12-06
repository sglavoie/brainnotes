import { hasActiveFilters } from "./filters";
import { applyGraphVisualClasses } from "./graph-controller-labels";
import {
  applyViewport,
  clampedSpread,
  currentViewport,
  hasFcose,
  layoutOptionsForSpread,
  seedDeterministicPositions,
  separateIsolatedNodes,
} from "./graph-controller-layout";
import { formatCollapseDepthLabel, formatMinDegreeLabel } from "./graph-controller-params";
import { type GraphRuntime, findSourceNodeModel } from "./graph-controller-runtime";
import { buildGraphStyle } from "./graph-controller-style";
import { type GraphLayoutRunOptions } from "./graph-controller-types";

export const applyGraphVisualState = (runtime: GraphRuntime): void => {
  applyGraphVisualClasses(
    runtime.state.cy,
    runtime.state.labelMode,
    runtime.state.selectedNodeID,
    runtime.state.hoveredNodeID,
    runtime.displayedMatchIDs,
    runtime.state.showSelectedNeighborLabels
  );
};

export const setLabelMode = (runtime: GraphRuntime, nextMode: string): void => {
  runtime.state.labelMode = nextMode === "all" ? "all" : "auto";
  applyGraphVisualState(runtime);
};

export const restyleGraphForTheme = (runtime: GraphRuntime): void => {
  if (!runtime.state.cy) {
    return;
  }
  // Replacing the stylesheet repaints colors only; graph data, selection,
  // viewport, and layout positions are untouched. Re-toggle visual classes so
  // label/focus state stays in sync with the freshly applied style.
  runtime.state.cy.style(buildGraphStyle());
  applyGraphVisualState(runtime);
};

export const stopActiveLayout = (runtime: GraphRuntime): void => {
  if (runtime.state.activeLayout && typeof runtime.state.activeLayout.stop === "function") {
    runtime.state.activeLayout.stop();
  }
  runtime.state.activeLayout = null;
};

export const rememberMeaningfulViewport = (runtime: GraphRuntime): void => {
  if (!runtime.state.cy || runtime.state.cy.nodes().length === 0) {
    return;
  }
  runtime.state.lastMeaningfulViewport = currentViewport(runtime.state.cy);
};

export const fitCurrentGraph = (runtime: GraphRuntime): void => {
  if (!runtime.state.cy || runtime.state.cy.nodes().length === 0) {
    return;
  }
  runtime.state.cy.fit(runtime.state.cy.elements(), 72);
  rememberMeaningfulViewport(runtime);
};

const homeNode = (runtime: GraphRuntime): cytoscape.NodeCollection | null => {
  const node = runtime.state.cy?.nodes(".is-home");
  return node && node.length > 0 ? node.first() : null;
};

// centreOnHome frames Home and its neighbours: the hubs it links, which is
// where a walk through the vault starts. Reports whether Home is displayed.
export const centreOnHome = (runtime: GraphRuntime): boolean => {
  const cy = runtime.state.cy;
  const node = homeNode(runtime);
  if (!cy || !node) {
    return false;
  }
  cy.stop();
  cy.fit(node.closedNeighborhood(), 96);
  rememberMeaningfulViewport(runtime);
  return true;
};

export const updateHomeButton = (runtime: GraphRuntime): void => {
  const button = runtime.dom.homeButton;
  if (button instanceof HTMLButtonElement) {
    button.hidden = homeNode(runtime) === null;
  }
};

// fitOrCentre is the end of a full relayout. The page's first one centres on
// Home when there is one and nothing narrows the graph; later ones fit.
const fitOrCentre = (runtime: GraphRuntime): void => {
  const { state } = runtime;
  const centre = Boolean(state.homeCentrePending) && state.display.isolateID === "" &&
    state.currentQuery === "" && !hasActiveFilters();
  state.homeCentrePending = false;
  if (!centre || !centreOnHome(runtime)) {
    fitCurrentGraph(runtime);
  }
};

export const updateZoomMatchesButton = (runtime: GraphRuntime): void => {
  if (runtime.dom.zoomMatchesButton instanceof HTMLButtonElement) {
    runtime.dom.zoomMatchesButton.disabled = runtime.displayedMatchIDs.size === 0;
  }
};

const updateIsolationContext = (runtime: GraphRuntime): void => {
  const button = runtime.dom.isolateClearButton;
  if (!(button instanceof HTMLButtonElement)) return;
  const isolateID = runtime.state.display.isolateID;
  button.disabled = isolateID === "";
  const bar = button.closest<HTMLElement>(".graph-context-bar");
  if (!bar) return;
  bar.hidden = isolateID === "";
  const title = bar.querySelector<HTMLElement>("[data-graph-context-title]");
  const anchor = findSourceNodeModel(runtime, isolateID);
  if (title) title.textContent = anchor?.title || isolateID;
};

/** Disabled-state of the display controls, refreshed on every rebuild and selection. */
export const updateDisplayControls = (runtime: GraphRuntime): void => {
  const { dom, state } = runtime;
  if (dom.isolateButton instanceof HTMLButtonElement) {
    dom.isolateButton.disabled =
      state.selectedNodeID === "" || state.selectedNodeID === state.display.isolateID;
  }
  updateIsolationContext(runtime);
  if (dom.minDegreeInput instanceof HTMLInputElement) {
    dom.minDegreeInput.value = String(state.display.minDegree);
  }
  if (dom.minDegreeValue) {
    dom.minDegreeValue.textContent = formatMinDegreeLabel(state.display.minDegree);
  }
  if (dom.collapseInput instanceof HTMLInputElement) {
    dom.collapseInput.value = String(state.display.collapseDepth);
  }
  if (dom.collapseValue) {
    dom.collapseValue.textContent = formatCollapseDepthLabel(state.display.collapseDepth);
  }
};

export const zoomToMatches = (runtime: GraphRuntime): void => {
  if (!runtime.state.cy || runtime.displayedMatchIDs.size === 0) {
    return;
  }
  const matchedNodes = runtime.state.cy
    .nodes()
    .filter((node) => runtime.displayedMatchIDs.has(node.id()));
  if (matchedNodes.length === 0) {
    return;
  }
  const cy = runtime.state.cy;
  cy.stop();
  if (window.matchMedia("(prefers-reduced-motion: reduce)").matches) cy.fit(matchedNodes, 96);
  else cy.animate({ fit: { eles: matchedNodes, padding: 96 } }, { duration: 180, queue: false });
  rememberMeaningfulViewport(runtime);
};

// Focus search is an explicit invitation to move around an idea. Preserve zoom
// and all node positions; ordinary graph selection leaves the viewport alone.
export const focusSelectedIdea = (runtime: GraphRuntime): void => {
  const { cy, selectedNodeID, searchMode } = runtime.state;
  if (!cy || searchMode !== "focus" || !selectedNodeID) return;
  const node = cy.getElementById(selectedNodeID);
  if (!node.length) return;
  cy.stop();
  if (window.matchMedia("(prefers-reduced-motion: reduce)").matches) cy.center(node);
  else cy.animate({ center: { eles: node } }, { duration: 180, queue: false });
};

export const runLayout = (
  runtime: GraphRuntime,
  options: GraphLayoutRunOptions = {}
): void => {
  const { dom, state } = runtime;
  if (!state.cy || state.cy.nodes().length === 0) {
    return;
  }
  const layoutOptions = options;
  const fitAfterLayout = Boolean(layoutOptions.fitAfterLayout);
  const preservedViewport = layoutOptions.preserveViewport ? currentViewport(state.cy) : null;
  const runID = state.layoutRunID + 1;
  state.layoutRunID = runID;
  stopActiveLayout(runtime);

  if (layoutOptions.resetPositions) {
    seedDeterministicPositions(state.cy, clampedSpread(dom.spreadInput));
  }

  let finalized = false;
  const finalizeLayout = () => {
    if (finalized || runID !== state.layoutRunID) {
      return;
    }
    finalized = true;
    // fcose's `tile: true` already parks zero-degree nodes; running both
    // fights the layout. The helper stays as the cose fallback path.
    if (!hasFcose()) {
      separateIsolatedNodes(state.cy, clampedSpread(dom.spreadInput));
    }
    if (fitAfterLayout) {
      fitOrCentre(runtime);
    } else if (preservedViewport) {
      applyViewport(state.cy, preservedViewport);
      rememberMeaningfulViewport(runtime);
    } else {
      rememberMeaningfulViewport(runtime);
    }
    applyGraphVisualState(runtime);
    updateHomeButton(runtime);
    state.activeLayout = null;
  };

  const layout = state.cy.layout(layoutOptionsForSpread(clampedSpread(dom.spreadInput)));
  state.activeLayout = layout;
  if (typeof layout.one === "function") {
    layout.one("layoutstop", finalizeLayout);
  }
  layout.run();
  if (typeof layout.one !== "function") {
    finalizeLayout();
  }
};
