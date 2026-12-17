APP_NAME := sciectl
PKG_MAIN := ./src/cmd/sciectl
BIN_DIR := bin
DIST_DIR := dist
RAW_DIR := $(DIST_DIR)/raw
STAGE_DIR := $(DIST_DIR)/stage

VERSION ?= $(shell git describe --tags --exact-match 2>/dev/null || echo "$$(git describe --tags --abbrev=0 2>/dev/null || echo v0.0.0)-dev")
BUILD_DATE ?= $(shell date +%Y.%m.%d)
MAN_DATE := $(subst .,-,$(BUILD_DATE))
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
LDFLAGS := -s -w -X main.Version=$(VERSION) -X main.BuildDate=$(BUILD_DATE) -X main.Commit=$(COMMIT)

PLATFORMS := linux/amd64 linux/arm64 darwin/arm64 darwin/amd64

.PHONY: all build test race cover vet check cross-build verify-static bundle verify-bundle clean help

all: build

build: ## 현재 플랫폼용 정적 바이너리 빌드 (CGO_ENABLED=0)
	@mkdir -p $(BIN_DIR)
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/$(APP_NAME) $(PKG_MAIN)

test: ## 단위 테스트 실행
	go test ./...

race: ## 데이터 레이스 검출 포함 전체 테스트 실행
	go test -race -count=1 ./...

cover: ## 테스트 커버리지 측정
	go test -race -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out

vet: ## 정적 분석 실행
	go vet ./...

check: vet race ## 품질 게이트 실행 (vet + race)

cross-build: ## 4개 표준 타겟(linux/darwin x amd64/arm64) 정적 크로스 빌드
	@rm -rf $(RAW_DIR)
	@mkdir -p $(RAW_DIR)
	@for platform in $(PLATFORMS); do \
		os="$${platform%/*}"; \
		arch="$${platform#*/}"; \
		out="$(RAW_DIR)/$(APP_NAME)-$${os}-$${arch}"; \
		echo "Building $${out} ..."; \
		CGO_ENABLED=0 GOOS="$${os}" GOARCH="$${arch}" \
			go build -trimpath -ldflags "$(LDFLAGS)" -o "$${out}" $(PKG_MAIN) || exit 1; \
		chmod 0755 "$${out}"; \
	done

verify-static: ## Linux 바이너리의 정적 링크 여부 검증
	@targets=""; \
	[ -f "$(BIN_DIR)/$(APP_NAME)" ] && targets="$$targets $(BIN_DIR)/$(APP_NAME)"; \
	for f in $(RAW_DIR)/$(APP_NAME)-linux-*; do [ -f "$$f" ] && targets="$$targets $$f"; done; \
	if [ -z "$$targets" ]; then \
		echo "검증할 Linux 바이너리가 없습니다. 먼저 'make build' 또는 'make cross-build'를 실행하세요." >&2; \
		exit 1; \
	fi; \
	for bin in $$targets; do \
		out="$$(LC_ALL=C ldd "$$bin" 2>&1 || true)"; \
		echo "$$bin: $$out"; \
		echo "$$out" | grep -qiE "not a dynamic executable|statically linked" || { echo "FAIL: $$bin is dynamically linked" >&2; exit 1; }; \
	done

bundle: cross-build verify-static ## 4개 플랫폼 통합 번들(.tar.gz), install-sciectl.sh 및 SHA256SUMS 생성
	@rm -rf $(STAGE_DIR) $(DIST_DIR)/$(APP_NAME)-*.tar.gz $(DIST_DIR)/install-sciectl.sh $(DIST_DIR)/SHA256SUMS
	@for platform in $(PLATFORMS); do \
		os="$${platform%/*}"; \
		arch="$${platform#*/}"; \
		pstage="$(STAGE_DIR)/$${os}-$${arch}"; \
		archive="$(DIST_DIR)/$(APP_NAME)-$${os}-$${arch}.tar.gz"; \
		mkdir -p "$${pstage}/man/man1" "$${pstage}/man/man5"; \
		install -m 0755 "$(RAW_DIR)/$(APP_NAME)-$${os}-$${arch}" "$${pstage}/$(APP_NAME)"; \
		sed "s|^# @version : .*|# @version : $(VERSION)|" "install/sciectl.completion" > "$${pstage}/sciectl.completion"; \
		chmod 0644 "$${pstage}/sciectl.completion"; \
		sed '1s|^\(\.TH SCIECTL 1 \)".*" "sciectl .*" \(.*\)|\1"$(MAN_DATE)" "sciectl $(VERSION)" \2|' "man/man1/sciectl.1" > "$${pstage}/man/man1/sciectl.1"; \
		chmod 0644 "$${pstage}/man/man1/sciectl.1"; \
		sed '1s|^\(\.TH SCIECTL-CATALOG 5 \)".*" "sciectl .*" \(.*\)|\1"$(MAN_DATE)" "sciectl $(VERSION)" \2|' "man/man5/sciectl-catalog.5" > "$${pstage}/man/man5/sciectl-catalog.5"; \
		chmod 0644 "$${pstage}/man/man5/sciectl-catalog.5"; \
		echo "Packaging $${archive} ..."; \
		tar -czf "$${archive}" -C "$${pstage}" .; \
	done
	@sed 's|^readonly RELEASE_VERSION=".*"|readonly RELEASE_VERSION="$(VERSION)"|' "scripts/install-sciectl.sh" > "$(DIST_DIR)/install-sciectl.sh"
	@chmod 0755 "$(DIST_DIR)/install-sciectl.sh"
	@rm -rf $(RAW_DIR) $(STAGE_DIR)
	@(cd $(DIST_DIR) && (sha256sum $(APP_NAME)-*.tar.gz install-sciectl.sh > SHA256SUMS 2>/dev/null || shasum -a 256 $(APP_NAME)-*.tar.gz install-sciectl.sh > SHA256SUMS))
	@cat $(DIST_DIR)/SHA256SUMS

verify-bundle: ## 생성된 번들(.tar.gz) 내부 구조·Release 버전 일치 및 SHA256SUMS 검증
	@for platform in $(PLATFORMS); do \
		os="$${platform%/*}"; \
		arch="$${platform#*/}"; \
		archive="$(DIST_DIR)/$(APP_NAME)-$${os}-$${arch}.tar.gz"; \
		test -f "$${archive}" || { echo "MISSING: $${archive}" >&2; exit 1; }; \
		list="$$(tar -tzf "$${archive}")"; \
		for req in "./sciectl" "./sciectl.completion" "./man/man1/sciectl.1" "./man/man5/sciectl-catalog.5"; do \
			printf '%s\n' "$${list}" | grep -qx "$${req}" || { echo "FAIL: $${archive} missing $${req}" >&2; exit 1; }; \
		done; \
		tar -xOzf "$${archive}" ./sciectl.completion | grep -qx "# @version : $(VERSION)" || { echo "FAIL: $${archive} sciectl.completion version mismatch (want $(VERSION))" >&2; exit 1; }; \
		tar -xOzf "$${archive}" ./man/man1/sciectl.1 | head -n 1 | grep -q '"sciectl $(VERSION)"' || { echo "FAIL: $${archive} sciectl.1 version mismatch (want $(VERSION))" >&2; exit 1; }; \
		tar -xOzf "$${archive}" ./man/man5/sciectl-catalog.5 | head -n 1 | grep -q '"sciectl $(VERSION)"' || { echo "FAIL: $${archive} sciectl-catalog.5 version mismatch (want $(VERSION))" >&2; exit 1; }; \
		echo "Verified bundle structure & version ($(VERSION)): $${archive}"; \
	done
	@grep -qx 'readonly RELEASE_VERSION="$(VERSION)"' "$(DIST_DIR)/install-sciectl.sh" || { echo "FAIL: install-sciectl.sh version mismatch (want $(VERSION))" >&2; exit 1; }
	@(cd $(DIST_DIR) && (sha256sum -c SHA256SUMS 2>/dev/null || shasum -a 256 -c SHA256SUMS))

clean: ## 빌드 산출물 및 커버리지 파일 정리
	rm -rf $(BIN_DIR) $(DIST_DIR) coverage.out

help: ## 사용 가능한 Makefile 타겟 출력
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z0-9_-]+:.*## / {printf "  %-16s %s\n", $$1, $$2}' $(MAKEFILE_LIST)
