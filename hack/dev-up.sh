#!/usr/bin/env bash
# Create (or update) the local dev cluster. Safe to rerun.
source "$(dirname "$0")/lib.sh"

branch=$(git branch --show-current)
[ -n "$branch" ] || { echo "Check out a branch first: Flux needs a branch to follow." >&2; exit 1; }
remote_sha=$(git ls-remote origin "refs/heads/$branch" | cut -f1)
[ -n "$remote_sha" ] || { echo "Branch '$branch' is not on GitHub. Push it first: Flux syncs from there." >&2; exit 1; }
if [ "$remote_sha" != "$(git rev-parse HEAD)" ] || [ -n "$(git status --porcelain -- catalog deploy)" ]; then
  echo "WARNING: local changes are not on GitHub. The cluster will use catalog/ and deploy/ from ${remote_sha:0:7}." >&2
fi

echo "==> Building the webapp and preparing the cluster"
build_image & build=$!
if ! kind get clusters 2>/dev/null | grep -qx "$CLUSTER"; then
  kind create cluster --name "$CLUSTER" --config hack/kind.yaml --kubeconfig "$KUBECONFIG" --wait 60s
else
  kind export kubeconfig --name "$CLUSTER" --kubeconfig "$KUBECONFIG" >/dev/null 2>&1
fi
helm upgrade --install flux-operator oci://ghcr.io/controlplaneio-fluxcd/charts/flux-operator \
  --namespace flux-system --create-namespace --wait >/dev/null
wait "$build"
kind load docker-image dougie-kube:dev --name "$CLUSTER" >/dev/null 2>&1

echo "==> Pointing Flux at branch $branch"
sed -e "s#ref: refs/heads/main#ref: refs/heads/$branch#" -e "s#path: deploy/prod#path: deploy/dev#" \
  deploy/flux-instance.yaml | kubectl apply -f -
kubectl -n flux-system wait fluxinstance/flux --for=condition=Ready --timeout=5m
kubectl -n flux-system wait kustomization/dougie-kube --for=condition=Ready --timeout=3m
kubectl -n dougie-kube rollout status deployment/dougie-kube --timeout=2m

echo
echo "Webapp:   $URL"
password=$(kubectl -n dougie-kube get secret dougie-kube-admin -o jsonpath='{.data.initialPassword}' 2>/dev/null | base64 -d || true)
[ -z "$password" ] || echo "Password: $password"
echo "kubectl:  export KUBECONFIG=$KUBECONFIG"
