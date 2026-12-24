#!/usr/bin/env bash
# Rebuild the webapp image and restart it in the dev cluster.
source "$(dirname "$0")/lib.sh"
build_image
kind load docker-image dougie-kube:dev --name "$CLUSTER" >/dev/null 2>&1
kubectl -n dougie-kube delete pod -l app.kubernetes.io/name=dougie-kube
kubectl -n dougie-kube rollout status deployment/dougie-kube --timeout=2m
