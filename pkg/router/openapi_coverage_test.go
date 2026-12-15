package router_test

import (
	"strings"
	"testing"

	"go-postgres-example/pkg/apidocs"
	"go-postgres-example/pkg/config"
	"go-postgres-example/pkg/handlers"
	"go-postgres-example/pkg/router"
	"go-postgres-example/pkg/subsonic"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"
	yaml "go.yaml.in/yaml/v3"
)

func testRouter(t *testing.T, authFlow string) chi.Router {
	t.Helper()
	db, _, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	cfg := &config.Config{JWTSecret: "coverage-secret", TidalAuthFlow: authFlow}

	return router.New(
		handlers.NewAuthHandler(db, cfg, nil),
		handlers.NewUploadHandler(db, cfg, nil),
		handlers.NewLibraryHandler(db, cfg, nil),
		handlers.NewPlaylistHandler(db, cfg, nil),
		handlers.NewSongHandler(db, cfg, nil),
		handlers.NewStreamHandler(db, cfg, nil),
		subsonic.NewHandler(db, cfg, nil),
		handlers.NewTidalHandler(db, cfg, nil),
		handlers.NewExportHandler(db, cfg, nil, 1),
		handlers.NewBackfillHandler(db, cfg, nil),
		handlers.NewGenreHandler(db),
		handlers.NewImportFolderHandler(db, cfg, nil, nil),
		handlers.NewArtworkHandler(db, nil),
		"",
	)
}

// normalize trims trailing slashes so chi patterns like "/api/playlists/"
// compare against clean spec paths like "/api/playlists".
func normalize(p string) string { return strings.TrimSuffix(p, "/") }

// TestEveryAPIRouteIsInOpenAPISpec keeps the published spec honest in both
// directions: every registered /api route must be documented, and every
// documented /api path must actually exist.
func TestEveryAPIRouteIsInOpenAPISpec(t *testing.T) {
	// The tidal pairing routes are mutually exclusive per auth flow; the
	// spec documents both modes, so compare against the union of routers.
	registered := testRouter(t, "device").Routes()
	redirectRoutes := testRouter(t, "redirect").Routes()

	var spec struct {
		Paths map[string]map[string]map[string]interface{} `yaml:"paths"`
	}
	require.NoError(t, yaml.Unmarshal(apidocs.SpecYAML(), &spec))

	routeSet := map[string]map[string]bool{}
	collectRoutes(registered, "", routeSet)
	collectRoutes(redirectRoutes, "", routeSet)
	for p, methods := range routeSet {
		specMethods, ok := spec.Paths[p]
		require.Truef(t, ok, "route %s %v missing from openapi spec", p, methods)
		for m := range methods {
			_, ok := specMethods[strings.ToLower(m)]
			require.Truef(t, ok, "%s %s missing from openapi spec", m, p)
		}
	}
	for p, methods := range spec.Paths {
		routes, ok := routeSet[p]
		require.Truef(t, ok, "spec path %s is not a registered route", p)
		for m := range methods {
			require.Truef(t, routes[strings.ToUpper(m)], "spec declares %s %s which is not registered", strings.ToUpper(m), p)
		}
	}
}

// collectRoutes walks chi's route tree joining mount prefixes: endpoints
// registered inside r.Route() sub-routers report patterns relative to the
// sub-router, and the mount node ("<prefix>/*") carries them in SubRoutes.
func collectRoutes(routes []chi.Route, prefix string, out map[string]map[string]bool) {
	for _, rt := range routes {
		full := normalize(prefix + rt.Pattern)
		var subs []chi.Route
		if rt.SubRoutes != nil {
			subs = rt.SubRoutes.Routes()
		}
		if strings.HasSuffix(rt.Pattern, "/*") {
			if len(subs) > 0 {
				collectRoutes(subs, strings.TrimSuffix(full, "/*"), out)
			}
			continue
		}
		if !strings.HasPrefix(full, "/api/") {
			if len(subs) > 0 {
				collectRoutes(subs, full, out)
			}
			continue
		}
		if out[full] == nil {
			out[full] = map[string]bool{}
		}
		for m := range rt.Handlers {
			if m == "*" {
				continue
			}
			out[full][m] = true
		}
		if len(subs) > 0 {
			collectRoutes(subs, full, out)
		}
	}
}
