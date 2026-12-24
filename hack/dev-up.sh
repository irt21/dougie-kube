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
# kind caps its network agent at 0.1 CPU. With network policies in use it can hit
# that cap, and then new connections in the whole cluster start to time out.
kubectl -n kube-system set resources daemonset/kindnet --limits=cpu=1,memory=200Mi >/dev/null
kubectl -n kube-system rollout status daemonset/kindnet --timeout=1m >/dev/null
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

password=$(kubectl -n dougie-kube get secret dougie-kube-admin -o jsonpath='{.data.initialPassword}' 2>/dev/null | base64 -d || true)

# Install Traefik the way a user would, through the webapp. Only on clusters that
# never had it, so that uninstalling or reconfiguring it sticks. The webapp itself
# is only exposed through Traefik, so this first contact needs a port-forward.
install_traefik() {
  local jar body forward=http://localhost:8089
  kubectl -n dougie-kube port-forward service/dougie-kube 8089:80 >/dev/null 2>&1 &
  trap "kill $! 2>/dev/null || true" EXIT
  jar=$(mktemp)
  body=$(python3 -c 'import json; print(json.dumps({"values": {"overrides": open("hack/traefik-values.yaml").read()}}))')
  # The webapp may still be loading the catalog, hence the retries.
  for _ in $(seq 20); do
    if printf '{"password":"%s"}' "$password" |
      curl -fsS -m 10 -c "$jar" -H 'Content-Type: application/json' -d @- "$forward/api/login" >/dev/null 2>&1 &&
      curl -fsS -m 90 -b "$jar" -H 'Content-Type: application/json' -d "$body" "$forward/api/apps/traefik" >/dev/null 2>&1; then
      rm -f "$jar"
      kubectl -n traefik wait helmrelease/traefik --for=condition=Ready --timeout=3m
      return
    fi
    sleep 4
  done
  rm -f "$jar"
  return 1
}
by_hand="kubectl -n dougie-kube port-forward service/dougie-kube 8089:80, then http://localhost:8089"
if ! docker port "$CLUSTER-control-plane" 30081 >/dev/null 2>&1; then
  echo "This cluster was created before Traefik was exposed. 'make dev-down dev-up' recreates it, but deletes all its apps and data." >&2
  webapp=$by_hand
elif ! kubectl get namespace traefik >/dev/null 2>&1 && [ -z "$password" ]; then
  echo "Traefik is missing, and the admin password was changed. Install it from the catalog with the overrides in hack/traefik-values.yaml." >&2
  webapp=$by_hand
elif ! kubectl get namespace traefik >/dev/null 2>&1 && ! { echo "==> Installing Traefik"; install_traefik; }; then
  echo "Traefik could not be installed. Check it in the webapp." >&2
  webapp=$by_hand
elif ! kubectl -n traefik get helmrelease traefik >/dev/null 2>&1; then
  echo "Traefik is uninstalled. Reinstall it in the webapp to use the usual address." >&2
  webapp=$by_hand
else
  webapp=$URL
fi

echo
echo "Webapp:   $webapp"
[ -z "$password" ] || echo "Password: $password"
echo "kubectl:  export KUBECONFIG=$KUBECONFIG"
