import { initHistoryPanel } from "./history-panel";
import { initFolderSuggestions } from "./folder-suggestions";
// Loaded only by this workspace; shared reading does not initialize it.
import { initLibrarySearch } from "./library-search";
import { initLibrarySearchLink } from "./library-search-link";
import { initLibrarySort } from "./library-sort";
import { initOverviewSearchResults } from "./overview-search";
import { initFacets } from "./facets";
import { initQueryBar } from "./query-bar";
import { initLibraryRecent } from "./library-recent";
import { initSavedViewWatch } from "./saved-views-watch";

initLibrarySearch();
initLibraryRecent();
initLibrarySearchLink();
initLibrarySort();
initOverviewSearchResults();
initFacets();
initQueryBar();

if (document.documentElement.dataset.readOnly !== "true") initFolderSuggestions();

if (document.documentElement.dataset.readOnly !== "true") initHistoryPanel();

initSavedViewWatch();
