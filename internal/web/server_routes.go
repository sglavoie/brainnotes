package web

import (
	"io/fs"
	"net/http"
	"time"

	"github.com/sglavoie/brainnotes/internal/agent"
	"github.com/sglavoie/brainnotes/internal/brief"
	"github.com/sglavoie/brainnotes/internal/watch"
)

func (srv *Server) routes(staticRoot fs.FS) http.Handler {
	mux := http.NewServeMux()
	staticHandler := http.StripPrefix("/static/", http.FileServer(http.FS(staticRoot)))
	mux.Handle("/static/", noCacheStatic(staticHandler))
	mux.HandleFunc(noteRoutePrefix, srv.handleNote)
	mux.HandleFunc("/api/note/peek", srv.handleNotePeek)
	mux.HandleFunc("/broken", srv.handleBroken)
	mux.HandleFunc("/api/facets", srv.handleFacets)
	mux.HandleFunc("/api/ready", srv.handleReady)
	mux.HandleFunc(queryValidateAPIRoutePath, srv.handleQueryValidate)
	mux.HandleFunc(queryCompletionsAPIRoutePath, srv.handleQueryCompletions)
	mux.HandleFunc(searchAPIRoutePath, srv.handleSearch)
	mux.HandleFunc(searchSuggestAPIRoutePath, srv.handleSearchSuggest)
	mux.HandleFunc(openAPIRoutePath, srv.handleOpen)
	mux.HandleFunc(configOpenAPIRoutePath, srv.handleConfigOpen)
	mux.HandleFunc(briefViewAPIRoutePath, srv.handleBriefView)
	mux.HandleFunc(briefItemAPIRoutePath, srv.handleBriefItem)
	mux.HandleFunc(relatedAPIRoutePath, srv.handleRelated)
	mux.HandleFunc(relatedItemAPIRoutePath, srv.handleRelatedItem)
	mux.HandleFunc(noteInsightAPIRoutePath, srv.handleNoteInsight)
	srv.registerNoteMutationRoutes(mux)
	srv.registerSourceRoutes(mux)
	srv.registerThreadRoutes(mux)
	srv.registerAttachmentRoutes(mux)
	mux.HandleFunc("/api/graph.json", srv.handleGraphJSON)
	mux.HandleFunc("/api/cockpit", srv.handleCockpitQueue)
	mux.HandleFunc("/api/cockpit/item", srv.handleCockpitItem)
	mux.HandleFunc("/api/daily-review/context", srv.handleDailyReviewContext)
	mux.HandleFunc(dailyReviewAgentAPIRoutePath, srv.handleDailyReviewAgent)
	mux.HandleFunc("/api/fixes/preview", srv.handleFixesPreview)
	mux.HandleFunc("/api/fixes/apply", srv.handleFixesApply)
	mux.HandleFunc(propertiesAPIRoutePath, srv.handleProperties)
	mux.HandleFunc(propertiesDetailAPIRoutePath, srv.handlePropertyDetail)
	mux.HandleFunc(propertyValueAPIRoutePath, srv.handlePropertyValue)
	mux.HandleFunc(propertyPreviewAPIRoutePath, srv.handlePropertiesPreview)
	mux.HandleFunc(propertyApplyAPIRoutePath, srv.handlePropertiesApply)
	srv.registerTriageRoutes(mux)
	mux.HandleFunc(propertySchemaPreviewAPIRoutePath, srv.handlePropertySchemaPreview)
	mux.HandleFunc(propertySchemaApplyAPIRoutePath, srv.handlePropertySchemaApply)
	srv.registerViewRoutes(mux)
	srv.registerSettingsRoutes(mux)
	srv.registerTemplateRoutes(mux)
	srv.registerSynthesisRoutes(mux)
	srv.registerSyncRoutes(mux)
	srv.registerHistoryRoutes(mux)
	srv.registerPageRoutes(mux)
	mux.HandleFunc(configStatusRoutePath, srv.handleConfigStatus)
	mux.HandleFunc(mediaRoutePrefix, srv.handleMedia)
	mux.HandleFunc("/", srv.handleIndex)
	mux.HandleFunc(briefRoutePath, srv.handleBrief)

	return srv.requestGuard(srv.withFreshConfig(mux))
}

// registerViewRoutes groups the saved-view list, its previewed writes and the
// watch routes that keep personal review state beside it.
func (srv *Server) registerViewRoutes(mux *http.ServeMux) {
	mux.HandleFunc(viewsAPIRoutePath, srv.handleViews)
	mux.HandleFunc(viewsPreviewAPIRoutePath, srv.handleViewsPreview)
	mux.HandleFunc(viewsApplyAPIRoutePath, srv.handleViewsApply)
	mux.HandleFunc(viewsWatchesAPIRoutePath, srv.handleViewWatches)
	mux.HandleFunc(viewsWatchAPIRoutePath, srv.handleViewWatch)
}

// registerTriageRoutes groups the triage APIs /triage drives: filing a note
// under a hub, and splitting inbox captures. All are refused on a read-only
// replica by its route allowlist.
func (srv *Server) registerTriageRoutes(mux *http.ServeMux) {
	mux.HandleFunc(filingSuggestAPIRoutePath, srv.handleFilingSuggestions)
	mux.HandleFunc(filingPreviewAPIRoutePath, srv.handleFilingPreview)
	mux.HandleFunc(filingApplyAPIRoutePath, srv.handleFilingApply)
	mux.HandleFunc(inboxEntriesAPIRoutePath, srv.handleInboxEntries)
	mux.HandleFunc(inboxPreviewAPIRoutePath, srv.handleInboxPreview)
	mux.HandleFunc(inboxApplyAPIRoutePath, srv.handleInboxApply)
}

// registerPageRoutes groups the routes that render a page, for the reason
// registerNoteMutationRoutes and registerSynthesisRoutes group theirs: routes is
// a flat list at the funlen ceiling, so a session adding a surface has to give
// statements back. The grouping is by kind — these all answer with HTML a person
// looks at — which is why /synthesize moved here from beside its APIs and why
// "/" and /static/ did not: the catch-all has to stay last in its own function
// for the reader to see that it is last.
func (srv *Server) registerPageRoutes(mux *http.ServeMux) {
	mux.HandleFunc(synthesizeRoutePath, srv.handleSynthesizePage)
	mux.HandleFunc(editorRoutePath, srv.handleEditorPage)
	mux.HandleFunc(newNoteRoutePath, srv.handleNewNotePage)
	mux.HandleFunc(propertiesRoutePath, srv.handlePropertiesPage)
	mux.HandleFunc(propertiesRoutePrefix, srv.handlePropertyPage)
	mux.HandleFunc(pinnedRoutePath, srv.handlePinnedPage)
	mux.HandleFunc(triageRoutePath, srv.handleTriagePage)
	mux.HandleFunc(settingsRoutePath, srv.handleSettingsPage)
	mux.HandleFunc(libraryRoutePath, srv.handleLibrary)
	mux.HandleFunc(healthRoutePath, srv.handleHealth)
	mux.HandleFunc("/graph", srv.handleGraph)
}

func (srv *Server) configureRuntime(opts Options) error {
	srv.synthesisContexts.startSweeper(synthesisSweepInterval)
	srv.synthesisPreviews.startSweeper(synthesisSweepInterval)
	if srv.csrfToken == "" {
		token, err := generateCSRFToken()
		srv.csrfToken = token
		if err != nil {
			return err
		}
	}
	if srv.startEditor == nil {
		srv.startEditor = startEditorProcess
	}
	if srv.openBrowser == nil {
		srv.openBrowser = openBrowserDefault
	}
	srv.briefNow = opts.BriefNow
	if srv.briefNow == nil {
		srv.briefNow = time.Now
	}
	srv.briefState = opts.BriefState
	if srv.briefState == nil {
		srv.briefState = brief.NewFileStateStore(srv.vault.Root, brief.WithClock(srv.briefNow), brief.WithStateRoot(opts.StateDir))
	}
	srv.watches = watch.NewStore(srv.vault.Root, watch.WithClock(srv.briefNow), watch.WithStateRoot(opts.StateDir))
	if srv.runAgent == nil {
		srv.runAgent = agent.Run
	}

	return nil
}
