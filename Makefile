.PHONY: dev-up dev-reload dev-down
dev-up: ## Create or update the local kind cluster, Flux and the webapp
	./hack/dev-up.sh
dev-reload: ## Rebuild the webapp and restart it in the dev cluster
	./hack/dev-reload.sh
dev-down: ## Delete the dev cluster
	kind delete cluster --name dougie-dev --kubeconfig .dev/kubeconfig
