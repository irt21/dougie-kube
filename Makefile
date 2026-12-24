.PHONY: help dev-up dev-reload dev-down run test test-go test-web test-catalog

# Keep the Flux versions in step with go.mod.
HELM_CONTROLLER := v1.7.3
KUSTOMIZE_CONTROLLER := v1.10.3
SOURCE_CONTROLLER := v1.10.3
CRDS := .dev/crds/helm-controller-$(HELM_CONTROLLER).yaml .dev/crds/kustomize-controller-$(KUSTOMIZE_CONTROLLER).yaml .dev/crds/source-controller-$(SOURCE_CONTROLLER).yaml

help: ## Show this help
	@grep -E '^[a-z-]+:.*##' $(MAKEFILE_LIST) | awk -F ':.*## ' '{printf "%-14s %s\n", $$1, $$2}'

dev-up: ## Create or update the local kind cluster, Flux and the webapp
	./hack/dev-up.sh
dev-reload: ## Rebuild the webapp and restart it in the dev cluster
	./hack/dev-reload.sh
dev-down: ## Delete the dev cluster
	kind delete cluster --name dougie-dev --kubeconfig .dev/kubeconfig
run: web/node_modules ## Run backend and frontend locally against the dev cluster
	./hack/dev-run.sh

test: ## Run all tests in parallel
	@$(MAKE) -j3 test-go test-web test-catalog
test-go: $(CRDS) ## Backend tests, against a real Kubernetes API server
	go vet ./...
	KUBEBUILDER_ASSETS="$$(go run sigs.k8s.io/controller-runtime/tools/setup-envtest@release-0.25 use -p path --bin-dir $(CURDIR)/.dev/envtest)" go test ./...
test-web: web/node_modules ## Frontend type check and tests
	cd web && npm run typecheck && npm test
test-catalog: ## Render every catalog app
	go run ./hack/checkcatalog

.dev/crds/%.yaml:
	@mkdir -p .dev/crds
	@name=$*; version=$${name##*-}; name=$${name%-*}; rm -f .dev/crds/$$name*.yaml; \
	curl -fsSL "https://github.com/fluxcd/$$name/releases/download/$$version/$$name.crds.yaml" -o "$@.tmp" && mv "$@.tmp" "$@"
web/node_modules: web/package-lock.json
	cd web && npm ci --no-audit --no-fund && touch node_modules
