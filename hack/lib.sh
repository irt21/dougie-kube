# Shared settings for the dev scripts. Everything targets the dougie-dev kind
# cluster through its own kubeconfig, so your normal kubectl context is untouched.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
CLUSTER=dougie-dev
export KUBECONFIG="$PWD/.dev/kubeconfig"
URL=http://dougie-kube.localhost:8000 # through Traefik
mkdir -p .dev

build_image() {
  docker build -q -t dougie-kube:dev . >/dev/null
}
