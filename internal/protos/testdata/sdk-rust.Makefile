# sdk-rust developer tasks. Mirrors sdk-node / sdk-go / sdk-web / sdk-android / sdk-flutter proto vendoring:
# the crate carries its generated code (src/gen), so consumers just `cargo add pug-sdk` with no protoc,
# buf, or Buf Schema Registry involvement.

.PHONY: sync-protos tools protos check-codegen proto-latest build fmt lint test doc check ci

# `ci` must run `protos` before `check-codegen` diffs the generated tree, and `protos` rewrites files
# `build` reads. Keep everything serial even under `make -jN` so a parallel run can't race.
.NOTPARALLEL:

# BSR module + pinned commit that proto/ is vendored from. The pin makes `make sync-protos`
# reproducible and taking newer upstream protos a deliberate, reviewable change: builds and CI never
# touch BSR (proto/ + src/gen are committed). To bump: run `make proto-latest` for the newest commit,
# set PROTO_COMMIT below, then `make sync-protos && make protos` and review the diff.
PROTO_MODULE := buf.build/pugsh/pug
PROTO_COMMIT := b068da4ffcca4647a251a8a4cf95d903

# Codegen plugins. Generated code is tied to the minor versions of the runtime crates in Cargo.toml
# (buffa, connectrpc, protovalidate-buffa), so bump these together with them.
BUFFA_VERSION               := 0.9.2
CONNECT_RUST_VERSION        := 0.10.0
PROTOVALIDATE_BUFFA_VERSION := 0.13.2
TOOLS                       := $(CURDIR)/.tools

# Re-vendor proto/ from the pinned BSR commit. `buf export` is a read-only download; --path is an
# allowlist and buf pulls in transitive imports (buf/validate, google WKTs) automatically. Like
# sdk-node and sdk-go, this server SDK also vendors the shared/** services it reads from. Add a
# --path when the SDK starts consuming a new package.
sync-protos:
	@command -v buf >/dev/null || { echo "buf CLI required: https://buf.build/docs/installation"; exit 1; }
	rm -rf proto
	buf export $(PROTO_MODULE):$(PROTO_COMMIT) --output proto \
	  --path sdk \
	  --path common/events/v1 \
	  --path common/v1/property_value.proto \
	  --path shared/activity/v1 \
	  --path shared/insights/v1 \
	  --path shared/profiles/v1
	@echo "Synced SDK protos into proto/ at $(PROTO_COMMIT). Run 'make protos' to regenerate src/gen."

# Install the pinned protoc plugins into .tools/. cargo skips any already installed at its version.
tools:
	cargo install --locked --quiet --root $(TOOLS) \
	  protoc-gen-buffa@$(BUFFA_VERSION) \
	  protoc-gen-buffa-packaging@$(BUFFA_VERSION) \
	  connectrpc-codegen@$(CONNECT_RUST_VERSION) \
	  protoc-gen-protovalidate-buffa@$(PROTOVALIDATE_BUFFA_VERSION)

# Regenerate src/gen from the vendored proto/ mirror, then the well-known event catalog and the
# Event rules snapshot from a descriptor set of the same protos. Offline once the tools are installed.
protos: tools
	@command -v buf >/dev/null || { echo "buf CLI required: https://buf.build/docs/installation"; exit 1; }
	PATH="$(TOOLS)/bin:$$PATH" buf generate
	@mkdir -p target
	buf build --as-file-descriptor-set -o target/pug.binpb
	cargo xtask codegen target/pug.binpb

# CI gate: the committed generated tree must match a fresh generate. In `ci`, `protos` runs first
# (ordering guaranteed by .NOTPARALLEL), so this catches drift anywhere in it, new files included.
GENERATED := src/gen src/well_known/catalog.rs testdata
check-codegen:
	@drift="$$(git status --porcelain -- $(GENERATED))" || exit 1; \
	test -z "$$drift" \
	  || { git status --short -- $(GENERATED); echo "codegen drift: run 'make protos' and commit"; exit 1; }

# Print the newest commit on the module's main branch, to update PROTO_COMMIT above.
proto-latest:
	@buf registry module commit resolve $(PROTO_MODULE):main

build:
	cargo build --workspace --all-targets

fmt:
	cargo fmt --all

lint:
	cargo fmt --all -- --check
	cargo clippy --workspace --all-targets -- -D warnings

test:
	cargo test --workspace

doc:
	RUSTDOCFLAGS="-D warnings" cargo doc --no-deps --package pug-sdk

check: lint test build doc

# Strict CI target: regenerate protobufs from scratch, then run every check.
ci: protos check-codegen check
