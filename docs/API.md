# API documentation

The REST API (`/api/*`) is documented with an OpenAPI 3.0 specification:

- **Spec**: `GET /api/openapi.yaml` — canonical copy lives at
  `pkg/apidocs/openapi.yaml` (embedded in the binary, so the container always
  serves the version that was built).
- **Interactive UI**: `https://biomuzak.mangrovia.io/api/docs` (Swagger UI
  against the served spec; loads swagger-ui from a CDN).
- **Anti-rot gate**: `TestEveryAPIRouteIsInOpenAPISpec` (pkg/router) fails the
  build if any registered `/api` route is missing from the spec, or the spec
  declares a path that no router registers. The tidal pairing routes exist in
  two mutually exclusive auth flows, so the test compares against the union of
  both routers.

The Subsonic-compatible surface (`/rest/*`) follows the OpenSubsonic
specification; deviations from it are noted in `docs/CHANGELOG.md` and in the
spec's description (JSON via `f=json`, either-credential auth, `?token=` for
media elements).
