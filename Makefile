BINARY=datawatch
VERSION=$(shell grep 'var Version' cmd/datawatch/main.go | head -1 | sed 's/.*"\(.*\)"/\1/')
BUILD_DIR=./bin
LDFLAGS=-X main.Version=$(VERSION) -X github.com/dmz006/datawatch/internal/server.Version=$(VERSION)

.PHONY: validate-task validate-feature pre-tag check-test-isolation build clean clean-test-tmp install lint check-gofmt check-security-ignore-writes check-tmux check-test-daemons check-no-load-patterns check-dependabot-security-only check-leftover-daemons check-go-pins check-internal-refs check-sarif-upload check-leaks check-generated-reports-leaks check-outgoing outgoing-check check-no-config-copies config-audit check-plans-links leak-patterns-init check-no-identity-wipe codeql-local test fmt cross release release-snapshot channel-build check-absolute-symlinks \
        container container-load container-tarball container-clean container-upgrade \
        container-agent-base container-parent-full _container-build \
        registry-up registry-down sync-docs help check-toolchain \
        security-registry-gen security-registry-check \
        test-tmp-guard test-cross-build help \
        test-e2e-docker test-e2e-pwa test-e2e-pwa-load test-e2e-mobile-fit test-e2e-shared-nav test-e2e-all test-e2e-clean

# Sync docs/ into internal/server/web/docs/ so the embedded web FS
# carries the markdown files the in-PWA viewer renders. Run before
# every `build`, `cross`, and container build.
#
# BL175: honors docs/_embed_skip.txt — paths listed there (one per
# line, # for comments) are excluded from the embed. Empty manifest
# is fine; default behaviour is "embed every .md".
sync-docs:
	@SKIP=$$(grep -vE '^\s*(#|$$)' docs/_embed_skip.txt 2>/dev/null | awk '{printf "--exclude=%s ", $$0}'); \
	rsync -a --delete --include='*/' --include='*.md' --include='*.png' --include='*.svg' --include='*.jpg' --include='*.gif' --exclude='*' $$SKIP docs/ internal/server/web/docs/

# Build-host toolchain freshness check (development tool, part of the local
# pre-tag run; not a CI target, and `build` does not depend on it). Exits 0 when
# everything is current or a source is unreachable, 1 when Go or a tool is behind.
check-toolchain:
	bash scripts/check-toolchain.sh

# List the main targets. Development convenience only.
help:
	@printf '%s\n' \
	  'Main targets:' \
	  '  build            build the datawatch binary' \
	  '  test             run the Go test suite' \
	  '  lint             run the repository lint checks' \
	  '  fmt              format the Go sources' \
	  '  sync-docs        copy docs/ into the embedded web docs' \
	  '  check-toolchain  build host toolchain freshness check; part of the local pre-tag run' \
	  '  clean            remove build output'

# BL398/GH#197 (2026-10-08) — security-acceptance registry, shared
# format with datawatch-app. Edit security/accepted-risks.yml, then:
security-registry-check:
	python3 scripts/check_accepted_risks.py

security-registry-gen: security-registry-check
	python3 scripts/gen_trivyignore.py

# ── F10: container build pipeline ─────────────────────────────────────────
# Variables read from .env.build (gitignored) so the IP/registry never lives
# in committed source. .env.build.example documents what to set.
ifneq (,$(wildcard ./.env.build))
    include .env.build
    export
endif

# Defaults if .env.build is absent (safe for `make container-load` dev loop).
REGISTRY        ?= localhost:5000/datawatch
PLATFORMS       ?= linux/amd64,linux/arm64
PUSH            ?= false
CONTAINER_TAG   ?= v$(VERSION)

# Image taxonomy (S1.9 — per-agent + per-language):
#   agent-base    — minimal foundation (datawatch + tmux + git + gh + rtk)
#                   ~250-300MB; no node, no python, no agents, no langs
#   agent-{claude,opencode,gemini,aider}
#                   — one LLM agent per image, FROM agent-base
#   lang-{go,node,python,rust,kotlin}
#                   — one language toolchain per image, FROM agent-base
#   parent-full   — control-plane (agent-base + signal-cli + JRE)
#
# Composition: deploy ONE agent-* container + ONE lang-* container in
# the same Pod, sharing /workspace. K8s driver (sprint 4) builds the
# Pod manifest from a Project Profile's {agent, language} tuple.
#
# Override to a subset for fast iteration:
#   AGENT_TYPES="claude" LANG_TYPES="go" make container
AGENT_TYPES ?= claude opencode gemini aider
LANG_TYPES  ?= go node python rust kotlin ruby
# tools-* images pair with an agent-* for non-coding work
# (ops/infra, data, docs, etc). See docs/composition-examples.md.
TOOL_TYPES  ?= ops

# Container engine — auto-detect docker vs podman so option 3 (rootless
# podman / no root group membership) works with the same Makefile.
# Override with: make container ENGINE=podman
ENGINE ?= $(shell if command -v docker >/dev/null 2>&1; then echo docker; \
                  elif command -v podman >/dev/null 2>&1; then echo podman; \
                  else echo docker; fi)
BUILD = $(ENGINE) buildx build

# All agent variants depend on agent-base; the Dockerfiles read REGISTRY +
# BASE_TAG via build-args so we can stack them on whatever's already in
# the registry without a hard-coded registry.example.com.
COMMON_BUILDARGS = --build-arg VERSION=$(VERSION) \
                   --build-arg REGISTRY=$(REGISTRY) \
                   --build-arg BASE_TAG=$(CONTAINER_TAG)

# Path-resolution helper: each variant's Dockerfile lives under
# docker/dockerfiles/Dockerfile.<variant>. Build context stays at repo root.
DOCKERFILE = docker/dockerfiles/Dockerfile.$(1)

# ── Top-level: build everything ────────────────────────────────────────
# Builds the dependency chain in order. agent-base must be in the
# registry (or local daemon) before any agent-*/lang-* can FROM it.
container: container-agent-base \
           $(addprefix container-agent-,$(AGENT_TYPES)) \
           $(addprefix container-lang-,$(LANG_TYPES)) \
           $(addprefix container-tools-,$(TOOL_TYPES)) \
           container-parent-full
	@echo "→ all variants built and (if PUSH=true) pushed at $(CONTAINER_TAG)"

# Single-arch dev build of agent-base only → loads to local docker.
# Useful for iterating on agent-base without paying multi-arch + push cost.
container-load:
	@$(MAKE) container-agent-base PUSH=false PLATFORMS=linux/$$(go env GOARCH)

# Per-variant targets — all reach a single underlying recipe.
container-agent-base:
	@$(MAKE) _container-build VARIANT=agent-base

container-agent-%:
	@$(MAKE) _container-build VARIANT=agent-$*

container-lang-%:
	@$(MAKE) _container-build VARIANT=lang-$*

container-tools-%:
	@$(MAKE) _container-build VARIANT=tools-$*

container-parent-full:
	@$(MAKE) _container-build VARIANT=parent-full

# ── Internal recipe: build one variant ─────────────────────────────────
_container-build:
	@if [ -z "$(VARIANT)" ]; then echo "VARIANT must be set"; exit 1; fi
	@echo "→ building $(VARIANT)  $(REGISTRY)/$(VARIANT):$(CONTAINER_TAG)"
	@if [ "$(PUSH)" = "true" ]; then \
	    PUSH_ARG="--push"; \
	    PLATFORMS_USE="$(PLATFORMS)"; \
	    CACHE_ARGS="--cache-from type=registry,ref=$(REGISTRY)/$(VARIANT):buildcache --cache-to type=registry,ref=$(REGISTRY)/$(VARIANT):buildcache,mode=max"; \
	else \
	    PUSH_ARG="--load"; \
	    PLATFORMS_USE="linux/$$(go env GOARCH)"; \
	    CACHE_ARGS=""; \
	    if [ "$(PLATFORMS)" != "$$PLATFORMS_USE" ]; then \
	        echo "[info] PUSH=false: forcing single-arch ($$PLATFORMS_USE), no registry cache"; \
	    fi; \
	fi; \
	$(BUILD) \
	    --file docker/dockerfiles/Dockerfile.$(VARIANT) \
	    --platform $$PLATFORMS_USE \
	    $(COMMON_BUILDARGS) \
	    --tag $(REGISTRY)/$(VARIANT):$(CONTAINER_TAG) \
	    --tag $(REGISTRY)/$(VARIANT):latest \
	    $$CACHE_ARGS \
	    $$PUSH_ARG \
	    .

# Air-gapped distribution: tarball the agent-base + a chosen language variant.
# Override LANGS at the command line to pick what to ship: make container-tarball LANGS="go kotlin".
container-tarball: LANGS ?= go
container-tarball:
	@mkdir -p dist
	@for arch in amd64 arm64; do \
	    for variant in agent-base $(addprefix agent-,$(LANGS)) parent-full; do \
	        echo "→ tarball datawatch-$$variant-linux-$$arch-$(CONTAINER_TAG)"; \
	        $(BUILD) \
	            --file docker/dockerfiles/Dockerfile.$$variant \
	            --platform linux/$$arch \
	            $(COMMON_BUILDARGS) \
	            --tag datawatch:$$variant-$(CONTAINER_TAG)-linux-$$arch \
	            --output type=docker,dest=- . \
	        | xz -T0 > dist/datawatch-$$variant-linux-$$arch-$(CONTAINER_TAG).tar.xz; \
	    done; \
	done

container-clean:
	$(ENGINE) buildx prune -af

# ── Upgrade: bump pinned tool versions to upstream latest ─────────────
# Reads latest versions from upstream APIs and rewrites the ARG defaults
# in every Dockerfile under docker/dockerfiles/. Print-only by default;
# set APPLY=1 to actually rewrite.
container-upgrade:
	@scripts/container-upgrade.sh $(if $(APPLY),--apply,)

# BL195 — public container distribution (GHCR). Mirrors the
# .github/workflows/containers.yaml pipeline so operators can run it
# locally if needed. Requires `gh auth token` (or `docker login ghcr.io`).
GHCR_OWNER ?= dmz006
GHCR_REPO  ?= datawatch
containers-push:
	@: $${VERSION:?VERSION required, e.g. make containers-push VERSION=4.8.22}
	@for img in parent-full agent-base agent-claude agent-opencode agent-aider agent-gemini validator stats-cluster; do \
		echo "==> building + pushing $$img:$(VERSION)"; \
		docker buildx build --platform linux/amd64,linux/arm64 \
			-f docker/dockerfiles/Dockerfile.$$img \
			--build-arg VERSION=$(VERSION) \
			-t ghcr.io/$(GHCR_OWNER)/$(GHCR_REPO)-$$img:$(VERSION) \
			-t ghcr.io/$(GHCR_OWNER)/$(GHCR_REPO)-$$img:latest \
			--push . || exit 1; \
	done

# BL195 — air-gap install path: save stats-cluster as a tarball.
# Operators install via `docker load -i datawatch-stats-cluster-*.tar.gz`
# without needing GHCR access.
containers-tarball:
	@: $${VERSION:?VERSION required, e.g. make containers-tarball VERSION=4.8.22}
	docker pull ghcr.io/$(GHCR_OWNER)/$(GHCR_REPO)-stats-cluster:$(VERSION)
	docker save ghcr.io/$(GHCR_OWNER)/$(GHCR_REPO)-stats-cluster:$(VERSION) \
		| gzip > $(BUILD_DIR)/datawatch-stats-cluster-$(VERSION)-linux-amd64.tar.gz
	@echo "==> $(BUILD_DIR)/datawatch-stats-cluster-$(VERSION)-linux-amd64.tar.gz"

# Local registry fallback for when harbor is unreachable / for air-gap dev.
# Plain HTTP, internal-only. Configure docker daemon to allow:
#   /etc/docker/daemon.json  →  { "insecure-registries": ["198.51.100.10:5000"] }
# For containerd/k8s nodes, see docs/container-build.md.
registry-up:
	docker run -d --restart=always -p 5000:5000 --name datawatch-registry registry:2 \
	    || docker start datawatch-registry

registry-down:
	-docker stop datawatch-registry
	-docker rm datawatch-registry

# BL274 (v6.16.0) — build-time docs-index. Walks the mirrored docs
# corpus at internal/server/web/docs/ and writes a deterministic BM25
# index to internal/server/web/assets/docs-bm25-index.json so the
# binary can serve docs_search on Day 0 with no embedder dependency.
docs-index: sync-docs
	@mkdir -p internal/docsindex/assets
	@[ -f internal/docsindex/assets/docs-bm25-index.json ] || echo '{}' > internal/docsindex/assets/docs-bm25-index.json
	go run ./cmd/docs-index-gen -src internal/server/web/docs -out internal/docsindex/assets/docs-bm25-index.json

build: sync-docs docs-index
	go build -ldflags="$(LDFLAGS)" -o $(BUILD_DIR)/$(BINARY) ./cmd/datawatch/

install: sync-docs docs-index
	go build -ldflags="$(LDFLAGS)" -o $(HOME)/.local/bin/$(BINARY) ./cmd/datawatch/
	@# The new file has no eBPF capabilities. Re-apply them with sudo -n when the
	@# passwordless rule exists, otherwise print the one command to run.
	-@$(HOME)/.local/bin/$(BINARY) setup ebpf --reapply
	@if [ -e "$(HOME)/go/bin/$(BINARY)" ]; then \
		echo ">>> v7.x binary found at $(HOME)/go/bin/$(BINARY) — updating to point to new install (issue #81)"; \
		ln -sf "$(HOME)/.local/bin/$(BINARY)" "$(HOME)/go/bin/$(BINARY)"; \
	fi

clean:
	rm -rf $(BUILD_DIR)

# Remove stale throwaway test scratch directories (dw-test-*, dw-leak-*,
# svchelper-*, datawatch-*-task-*, ...) older than an hour from the
# program temp directory. Never follows symlinks, never touches tmux,
# never kills processes. Runs with TMUX/TMUX_TMPDIR unset as a
# belt-and-braces guarantee.
clean-test-tmp:
	env -u TMUX -u TMUX_TMPDIR bash scripts/clean-test-tmp.sh

check-tmux:
	bash scripts/check-no-unscoped-tmux.sh

# Static audit: no script or test may start a datawatch daemon without
# ending it (and the sessions it started), by its recorded PID only, on every
# exit path; no kill-by-name pattern. See the Test daemon cleanup rules in
# docs/testing.md and scripts/test-daemon-lib.sh.
check-test-daemons:
	bash scripts/check-test-daemon-cleanup.sh

# Live test daemons (started with `start --foreground --config <path>` whose
# path is under /tmp, in $TMPDIR, or in a datawatch-<hex> run folder). The
# snapshot file is named by LEFTOVER_BASELINE; its default is a file that
# does not exist, so an empty baseline is used and every live test daemon is
# reported. Pass a run's baseline (its run folder's
# leftover-daemon-baseline) to report only daemons started after the run.
LEFTOVER_BASELINE ?= .leftover-daemon-baseline.empty
check-leftover-daemons:
	bash scripts/check-no-leftover-test-daemons.sh check "$(LEFTOVER_BASELINE)"

# No CPU-burner / stress patterns in test files or helpers.
check-no-load-patterns:
	bash scripts/check-no-load-patterns.sh
	bash scripts/check-no-load-patterns_test.sh

check-service-scope:
	bash scripts/check-no-production-service-control.sh

check-go-pins:
	bash scripts/check-go-toolchain-pins.sh

check-trivy-version:
	bash scripts/check-trivy-version-single.sh
	bash scripts/tests/check-trivy-version-single_test.sh

# Tracked symlinks must carry relative targets: an absolute target pins the
# tree to one host. The checker reports the path and the class of problem and
# never echoes the offending target.
check-absolute-symlinks:
	bash scripts/check-no-absolute-symlink-targets.sh
	bash scripts/tests/check-no-absolute-symlink-targets_test.sh

check-internal-refs:
	bash scripts/check-no-internal-refs.sh

check-sarif-upload:
	python3 scripts/check-sarif-upload-nonblocking.py

# Whole-tree local-environment leak check: private/internal addresses,
# absolute home-directory paths, non-allowed emails and the operator's own
# .leak-patterns.local fixed strings. The report is path:line: class lines
# only — matched text is never printed. Absent .leak-patterns.local is not
# an error (that class is skipped with a stderr notice).
check-leaks:
	bash scripts/check-no-local-leaks.sh .
	bash scripts/check-generated-reports-leaks.sh

# This repository's check of what is about to leave the machine. datawatch runs
# it from the base commit before every push it makes, over the manifest of
# exactly what the push would send: the four leak classes over added lines,
# commit and tag messages, new file names and ref names, every author,
# committer and tagger address on the allowed list, and .leak-patterns.local
# required.
check-outgoing:
	@bash scripts/check-outgoing.sh

# The same checks by hand, for a push you are about to make (nothing is sent):
#   make outgoing-check [REF=HEAD] [DEST=refs/heads/<branch>] [REMOTE=origin]
outgoing-check:
	@go run ./scripts/outgoing-check -ref "$(or $(REF),HEAD)" -dest "$(DEST)" -remote "$(or $(REMOTE),origin)"

# Generated reports leak check: every tracked and untracked report file
# under docs/plans/reports is copied to a throwaway directory and scanned
# with the same check-no-local-leaks machinery, LEAK_CHECK_LOCAL pointing
# at this repository's .leak-patterns.local (that class is skipped with a
# stderr notice when the file is absent). The report is path:line: class
# only — matched text is never printed.
check-generated-reports-leaks:
	bash scripts/check-generated-reports-leaks.sh

# Fails when a changed file looks like a copy of operator configuration or
# credentials (backups, .env files, config copies, key files). Compares the
# branch with the remote main; untracked files count too.
check-plans-links:
	bash scripts/check-plans-links.sh --quiet

# gofmt audit of cmd/ and internal/: reports unformatted files (excluding
# 'Code generated' headers and testdata/ vendor paths), exits 1 on offenders.
check-gofmt:
	bash scripts/check-gofmt.sh

check-no-config-copies:
	bash scripts/check-no-config-copies.sh origin/main

# Configuration audit (build tooling, not run by CI): lists every config key and
# checks it against config-reference.yaml, the Settings rows, GET and PUT
# /api/config, and the forwarders behind configure, config set and MCP config_set.
# Exits non-zero for a gap with no entry in scripts/config-audit-exemptions.txt.
# The program is built into bin/ (bounded by its own timeout), then run with a
# 2 GB address-space cap and a 60 s timeout; it reads only the files it names
# and normally uses about 40 MB. Pass flags with CONFIG_AUDIT_ARGS, for example
#   make config-audit CONFIG_AUDIT_ARGS="-no-exemptions -gap-table /tmp/gaps.md"
config-audit:
	@mkdir -p bin
	@timeout 120 go build -o bin/config-audit ./scripts/config-audit
	@ulimit -v 2097152; timeout 60 bin/config-audit -root . -stats $(CONFIG_AUDIT_ARGS)

# Seed .leak-patterns.local: created from the template when absent (an
# existing file is never overwritten), then names of every federation peer,
# compute node, observer peer and pool host the local daemon knows are
# appended — one per line after a '# seeded peer names' comment, deduped
# against existing lines case-insensitively. Only counts are printed.
# When the daemon is unreachable nothing is seeded and the target exits 0.
leak-patterns-init:
	bash scripts/seed-leak-patterns.sh

check-no-identity-wipe:
	bash scripts/check-no-identity-wipe.sh

check-security-ignore-writes:
	bash scripts/check-no-direct-ignore-writes.sh

# Dependabot config must describe security updates only.
check-dependabot-security-only:
	bash scripts/check-dependabot-security-only.sh
	bash scripts/check-dependabot-security-only_test.sh

lint: check-tmux check-test-daemons check-no-load-patterns check-dependabot-security-only check-service-scope check-go-pins check-absolute-symlinks check-internal-refs check-sarif-upload check-no-identity-wipe check-security-ignore-writes check-leaks check-no-config-copies check-plans-links check-gofmt
	golangci-lint run ./...

# Check one change with CI's rules; fails only on findings the change adds
# (docs/howto/codeql-local-scan.md, "Check one change before review"). BASE=<rev> picks
# the base (default: main); CHECKS=a,b runs a subset.
validate-task:
	python3 -I scripts/validate_change.py task --base "$(BASE)" --checks "$(CHECKS)"

# validate-task plus one CodeQL run for the languages the change touches.
validate-feature:
	python3 -I scripts/validate_change.py feature --base "$(BASE)" --checks "$(CHECKS)"

# Local, non-uploading CodeQL run compared with GitHub's alerts. Long running
# (minutes, several GB of databases): not part of lint, build or test.
codeql-local:
	bash scripts/codeql-local.sh --compare

test-plans-registry-archive:
	bash tests/test-plans-registry-archive.sh

test-plans-tidy-daily:
	bash tests/test-plans-tidy-daily.sh

test:
	bash scripts/check-clean-tree.sh -- go test -timeout 20m ./...
	python3 -I -m unittest discover -s scripts/tests -p 'test_validate_change.py'
	bash tests/test-check-no-local-leaks.sh
	bash tests/test-seed-leak-patterns.sh
	bash tests/test-scrub-peer-names.sh
	bash tests/test-ci-package-listing.sh
	bash tests/test-no-pwa-when-spec-forbids.sh
	bash tests/test-codeql-trigger-listing.sh
	bash scripts/codeql-local-export_test.sh
	bash tests/test-release-ci-summary.sh
	bash tests/test-sarif-upload-nonblocking.sh
	bash tests/test-tidy-plans.sh
	bash tests/test-plans-registry-archive.sh
	bash tests/test-plans-tidy-daily.sh
	bash tests/test-pre-tag.sh
	bash tests/test-clean-tree.sh
	bash scripts/pre-tag-gosec_test.sh
	env -u TMUX -u TMUX_TMPDIR bash tests/test-restart-matrix-sandbox-config.sh
	env -u TMUX -u TMUX_TMPDIR bash tests/test-restart-matrix-node-stub.sh
	env -u TMUX -u TMUX_TMPDIR bash tests/integration/tmux_scoped_kill_regression.sh
	env -u TMUX -u TMUX_TMPDIR bash tests/integration/sandbox_helpers_scoped_regression.sh
	env -u TMUX -u TMUX_TMPDIR bash tests/integration/unsafe_tmux_call_check_negative.sh
	env -u TMUX -u TMUX_TMPDIR bash tests/integration/check_scripts_under_build_folder.sh
	bash tests/test-trivy-scan-image.sh
	python3 scripts/tests/test_dismissed_alerts_watch.py
	python3 scripts/tests/test_codeql_alert_gate.py
	bash tests/test-e2e-pwa-config.sh
	bash tests/test-smoke-binary-from-tree.sh

# Temp-dir leak guard (internal/session TestNoNewTmpLeakEntries) in full
# mode: DW_LEAK_GUARD_FULL=1 makes it run every package from `go list ./...`
# (except internal/session, which would run a copy of the guard) one at a
# time, attributing any temp-dir survivor to the package that left it.
# DW_RUN_TMP_GUARD=1 opts in; a plain `go test ./...` skips the test.
test-tmp-guard:
	DW_RUN_TMP_GUARD=1 DW_LEAK_GUARD_FULL=1 go test -count=1 -timeout 20h ./internal/session/ -run TestNoNewTmpLeakEntries

# Release-target cross-build check (tests/ci TestMainBuildsForReleaseTargets):
# DW_RUN_CROSS_BUILD=1 opts in to cross-compiling ./cmd/datawatch/ for
# windows/amd64, windows/arm64 and darwin/arm64. Skipped in the normal
# `go test ./...` run.
test-cross-build:
	DW_RUN_CROSS_BUILD=1 go test -count=1 -timeout 30m ./tests/ci/ -run TestMainBuildsForReleaseTargets

# Release gate: the whole test suite, failing when a test reads or writes outside
# its own temporary area and the repository. Needs Linux and bubblewrap (bwrap).
check-test-isolation:
	bash scripts/check-test-isolation.sh

# Local pre-tag checks: slow opt-in checks that a plain `go test ./...` skips.
# Run both before tagging a release.
help:
	@echo "Local pre-tag checks (a plain 'go test ./...' skips both):"
	@echo "  make test-tmp-guard    runs the temp-dir leak guard over every package"
	@echo "  make test-cross-build  cross-builds the daemon for windows and darwin"

fmt:
	gofmt -w .

# Run every pre-tag gate in CI order, stop at the first failure.
pre-tag:
	bash scripts/pre-tag.sh

# Rebuild the MCP channel TypeScript and copy the output into the Go embed path.
# Run this after editing channel/index.ts, then rebuild/install datawatch.
channel-build:
	cd channel && node_modules/.bin/tsc
	cp channel/dist/index.js internal/channel/embed/channel.js

cross: sync-docs docs-index
	mkdir -p $(BUILD_DIR)
	# -trimpath + -s -w strips debug info and absolute build paths;
	# typically 30-40% smaller binary at zero runtime cost.
	GOOS=linux   GOARCH=amd64 go build -trimpath -ldflags="-s -w $(LDFLAGS)" -o $(BUILD_DIR)/$(BINARY)-linux-amd64   ./cmd/datawatch/
	GOOS=linux   GOARCH=arm64 go build -trimpath -ldflags="-s -w $(LDFLAGS)" -o $(BUILD_DIR)/$(BINARY)-linux-arm64   ./cmd/datawatch/
	GOOS=darwin  GOARCH=amd64 go build -trimpath -ldflags="-s -w $(LDFLAGS)" -o $(BUILD_DIR)/$(BINARY)-darwin-amd64  ./cmd/datawatch/
	GOOS=darwin  GOARCH=arm64 go build -trimpath -ldflags="-s -w $(LDFLAGS)" -o $(BUILD_DIR)/$(BINARY)-darwin-arm64  ./cmd/datawatch/
	GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w $(LDFLAGS)" -o $(BUILD_DIR)/$(BINARY)-windows-amd64.exe ./cmd/datawatch/
	$(MAKE) cross-channel
	# Opt-in UPX pack — runs only if upx is on PATH. Linux + Windows
	# only (UPX has known issues with macOS Mach-O binaries on recent
	# OS versions). --best gives the largest reduction; --lzma is
	# slower but tighter. Skipping macOS keeps darwin builds notarized-
	# friendly. Failure to pack any single binary is non-fatal.
	@if command -v upx >/dev/null 2>&1; then \
		echo ">>> upx present — packing release binaries (linux + windows only)"; \
		upx --best --lzma $(BUILD_DIR)/$(BINARY)-linux-amd64       2>/dev/null || true; \
		upx --best --lzma $(BUILD_DIR)/$(BINARY)-linux-arm64       2>/dev/null || true; \
		upx --best --lzma $(BUILD_DIR)/$(BINARY)-windows-amd64.exe 2>/dev/null || true; \
	else \
		echo ">>> upx not on PATH — skipping pack step (install upx for ~50% smaller release binaries)"; \
	fi

# BL173 task 1 — generate the eBPF objects via bpf2go. Requires clang +
# kernel headers (linux-headers-$(uname -r) on Debian/Ubuntu). Without
# this step the netprobe loader degrades to noop with a clear message.
# Toolchain pin (must match .github/workflows/ebpf-gen-drift.yaml): bpf2go
# comes from github.com/cilium/ebpf v0.22.0 via go.mod; clang-18 and
# llvm-strip-18 are named in the //go:generate directives (not overridable
# here, so the same command gives the same bytes locally and in CI). The
# committed netprobe_*_bpfel.{go,o} were generated with exactly this pin.
ebpf-gen:
	@command -v clang-18 >/dev/null && clang-18 --version | head -1 | grep -q 'version 18\.' || { echo "ebpf-gen needs clang-18 and llvm-strip-18 (install clang-18 llvm-18)" >&2; exit 1; }
	cd internal/observer/ebpf && go generate ./...

# BL173 task 4 — build the Shape C cluster container image. Multi-arch
# via buildx; pushes to ghcr.io/dmz006/datawatch-stats-cluster:$(VERSION).
# REGISTRY can be overridden for local registry pushes.
REGISTRY ?= ghcr.io/dmz006
cluster-image:
	docker buildx build --platform linux/amd64,linux/arm64 \
	    -f docker/dockerfiles/Dockerfile.stats-cluster \
	    -t $(REGISTRY)/datawatch-stats-cluster:$(VERSION) \
	    -t $(REGISTRY)/datawatch-stats-cluster:latest \
	    --build-arg VERSION=$(VERSION) \
	    --push .

# BL172 (S11) — Shape B standalone observer daemon. Cross-build all
# platforms; ships as release artifacts so operators can drop the matching
# binary on Ollama / GPU / mobile-edge boxes.
cross-stats:
	mkdir -p $(BUILD_DIR)
	GOOS=linux   GOARCH=amd64 go build -trimpath -ldflags="-s -w -X main.Version=$(VERSION)" -o $(BUILD_DIR)/datawatch-stats-linux-amd64       ./cmd/datawatch-stats/
	GOOS=linux   GOARCH=arm64 go build -trimpath -ldflags="-s -w -X main.Version=$(VERSION)" -o $(BUILD_DIR)/datawatch-stats-linux-arm64       ./cmd/datawatch-stats/
	GOOS=darwin  GOARCH=amd64 go build -trimpath -ldflags="-s -w -X main.Version=$(VERSION)" -o $(BUILD_DIR)/datawatch-stats-darwin-amd64      ./cmd/datawatch-stats/
	GOOS=darwin  GOARCH=arm64 go build -trimpath -ldflags="-s -w -X main.Version=$(VERSION)" -o $(BUILD_DIR)/datawatch-stats-darwin-arm64      ./cmd/datawatch-stats/
	GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w -X main.Version=$(VERSION)" -o $(BUILD_DIR)/datawatch-stats-windows-amd64.exe ./cmd/datawatch-stats/

# BL174 — native Go MCP channel bridge. Cross-build for every platform
# the parent supports so operators can drop the matching binary next
# to `datawatch` and skip the Node.js dependency for channel mode.
cross-channel:
	mkdir -p $(BUILD_DIR)
	GOOS=linux   GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o $(BUILD_DIR)/datawatch-channel-linux-amd64       ./cmd/datawatch-channel/
	GOOS=linux   GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o $(BUILD_DIR)/datawatch-channel-linux-arm64       ./cmd/datawatch-channel/
	GOOS=darwin  GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o $(BUILD_DIR)/datawatch-channel-darwin-amd64      ./cmd/datawatch-channel/
	GOOS=darwin  GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o $(BUILD_DIR)/datawatch-channel-darwin-arm64      ./cmd/datawatch-channel/
	GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o $(BUILD_DIR)/datawatch-channel-windows-amd64.exe ./cmd/datawatch-channel/

# v8.0 — E2E test targets.
# Local:   make test-e2e          (auto-starts isolated daemon, adaptive parallel)
# Docker:  make test-e2e-docker   (docker compose stack, routing tests)
# PWA:     make test-e2e-pwa      (Playwright via docker compose)
#          PWA_SUITE_DIR (default scripts/test-stories/pwa) selects the story suite;
# Mobile:  make test-e2e-mobile-fit (mobile-fit guard stories TS-817 + TS-818 via scripts/e2e-pwa.sh)
#          override on the command line, e.g. make test-e2e-pwa PWA_SUITE_DIR=path/to/suite
# Requires: docker, docker compose v2, bash
E2E_COMPOSE=docs/testing/docker-compose.test.yml
PWA_SUITE_DIR?=scripts/test-stories/pwa

# Local E2E: run-tests.sh starts its own isolated daemon, cleans up after.
test-e2e:
	bash scripts/run-tests.sh --feature=routing

test-e2e-routing:
	bash scripts/run-tests.sh --feature=routing

test-e2e-serial:
	bash scripts/run-tests.sh --feature=routing --serial

# Docker compose E2E: brings up the full stack, runs routing tests via run-tests.sh.
test-e2e-docker:
	docker compose -f $(E2E_COMPOSE) build
	docker compose -f $(E2E_COMPOSE) up datawatch datawatch-peer ollama mock-opencode -d
	@echo "Waiting for daemon healthy..."
	until docker compose -f $(E2E_COMPOSE) ps datawatch | grep -q healthy; do sleep 2; done
	TEST_PORT=18080 TEST_MCP_PORT=19090 DW_PEER_URL=http://localhost:28081 DW_PEER_TOKEN=peer-test-token \
	  bash scripts/run-tests.sh --feature=routing --no-daemon

# PWA schedules-flood story (TS-797) via its entry script scripts/test-stories/pwa/schedule-flood.mjs.
# Local route (no Docker): starts an isolated daemon on fresh 127.0.0.1 ports,
# runs `npm ci` in scripts/test-stories/pwa, then `node schedule-flood.mjs` with
# TEST_HTTP/TEST_TLS/TEST_TOKEN (and TEST_TRUSTED_TLS when set). Exits with the
# story's code: 0 pass · 1 fail · 2 skip. See docs/testing/README.md.
test-e2e-pwa:
	bash scripts/check-pwa-suite-path.sh $(PWA_SUITE_DIR)
	docker compose -f $(E2E_COMPOSE) up datawatch -d
	@echo "Waiting for daemon healthy..."
	until docker compose -f $(E2E_COMPOSE) ps datawatch | grep -q healthy; do sleep 2; done
	docker compose -f $(E2E_COMPOSE) run --rm playwright

# PWA slow-network load group (TS-802..TS-812) via run-all.mjs --group load.
test-e2e-pwa-load:
	bash scripts/e2e-pwa.sh load
# Mobile-fit guard stories (TS-817 observer regression guard + TS-818
# desktop/tablet baseline guard), one e2e-pwa invocation per story.
test-e2e-mobile-fit:
	bash scripts/e2e-pwa.sh TS-817
	bash scripts/e2e-pwa.sh TS-818

# PWA shared navigation phone-width scenario (scripts/test-stories/pwa/shared-nav-mobile-fit.mjs)
# via run-all.mjs --group shared-nav.
test-e2e-shared-nav:
	bash scripts/e2e-pwa.sh group:shared-nav

test-e2e-all: test-e2e-docker test-e2e-pwa

test-e2e-clean:
	docker compose -f $(E2E_COMPOSE) down -v --remove-orphans
	docker rm -f dw-e2e-ollama 2>/dev/null || true
	docker network rm datawatch-llm 2>/dev/null || true

# Create a tagged release with pre-built binaries via GoReleaser.
# Tag the commit first: git tag vX.Y.Z && git push origin vX.Y.Z
# Then run: make release
release:
	goreleaser release --clean

# Build release artifacts locally without publishing (for testing).
release-snapshot:
	goreleaser release --snapshot --clean
