# Embedded NERV Web Console Staging Directory

This directory holds a placeholder `README.md` in version control so `go build ./cmd/nerv-web` and `go test ./...` work without requiring a JDK or Gradle.

When `make install` or `make build-embedded` runs, compiled GWT assets from `clients/web/ui/build/console` are staged here before `go build`, baking the full web console into the single `nerv-web` binary.
