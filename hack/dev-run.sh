#!/usr/bin/env bash
# Run the backend and the Vite dev server locally, against the dev cluster.
source "$(dirname "$0")/lib.sh"
trap 'kill $(jobs -p) 2>/dev/null' EXIT
kubectl -n flux-system port-forward service/source-controller 9090:80 >/dev/null &
ARTIFACT_HOST=localhost:9090 LISTEN=127.0.0.1:8080 go run ./cmd/dougie &
(cd web && npm run dev) &
wait
