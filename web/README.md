# Web (story 004)

Static site: plain HTML, CSS and ES modules. No build step.

Run with mock data: `cd web && python3 -m http.server 8080`, then open `http://localhost:8080/?mock=1`.
Without `?mock=1` the client calls `/api/v1/posts` (see docs/api/openapi.yaml).

Map: self-hosted, see docs/map.md (run `make vendor tiles` once). Without tiles the map shows a "tiles not built" message.
