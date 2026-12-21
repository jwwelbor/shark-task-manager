# CI/CD & Release Pipeline Diagram

> Part of the Shark Task Manager Brownfield Analysis
> Generated: 2026-12-20T17:54:00-06:00

Derived directly from `.github/workflows/ci.yml`, `.github/workflows/release.yml`, `.goreleaser.yml`, and `Makefile`.

```mermaid
flowchart LR
    subgraph CI["CI Workflow (.github/workflows/ci.yml — Push all branches / PR to main)"]
        TRIG_CI["Push / PR Trigger"] --> J_TEST["Job: test (ubuntu, 25m)<br/>go test -v -coverprofile<br/>Codecov upload<br/>make test-bench (-tags=benchcontracts)"]
        TRIG_CI --> J_BUILD["Job: build (matrix: ubuntu / macos / windows, 10m)<br/>scripts file-length boundary tests<br/>internal/fileops tests<br/>go build cmd/shark"]
        TRIG_CI --> J_LINT["Job: lint (ubuntu, fetch-depth: 0, 10m)<br/>1. golangci-lint (.golangci.yml)<br/>2. golangci-lint (.golangci-limits.yml --whole-files)<br/>3. benchcontracts standard lint<br/>4. benchcontracts limits lint"]
        J_TEST --> J_OK["Job: ci-success<br/>(Gate: all 3 jobs must succeed)"]
        J_BUILD --> J_OK
        J_LINT --> J_OK
    end

    subgraph REL["Release Workflow (.github/workflows/release.yml — Tag v*)"]
        TRIG_REL["Git Tag v*"] --> R_TEST["Job: test (ubuntu, 10m)<br/>go test -v -p=1 ./...<br/>go build cmd/shark"]
        R_TEST --> R_GORELEASE["Job: release (GoReleaser v2)<br/>Build linux/amd64 & arm64 (CGO=1),<br/>darwin/amd64 & arm64 (CGO=0),<br/>windows/amd64 (CGO=0)"]
        R_GORELEASE --> R_DIST["Publish Targets:<br/>1. Draft GitHub Release (.tar.gz/.zip + SHA256)<br/>2. Linux .deb & .rpm (nfpms)<br/>3. Homebrew Tap (jwwelbor/homebrew-shark)<br/>4. Scoop Bucket (jwwelbor/scoop-shark)"]
    end
```
