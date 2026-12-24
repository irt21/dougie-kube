# dougie-kube

Self host apps and services in your local Kubernetes cluster with a management UI.

Browse a catalog, click install, and customise apps in a built-in YAML editor. [Flux](https://fluxcd.io) does the deploying: the catalog in this repo defines each app, your changes are stored in your own cluster, and Flux merges the two.

> **Anyone who can log in effectively controls the whole cluster.** The webapp creates Flux objects, which Flux applies as cluster admin. Don't expose it to the internet, and use HTTPS if you put it behind an ingress.

## Install

You need a Kubernetes cluster, `kubectl` and `helm`.

```sh
helm install flux-operator oci://ghcr.io/controlplaneio-fluxcd/charts/flux-operator \
  --namespace flux-system --create-namespace --wait
kubectl apply -f https://raw.githubusercontent.com/irt21/dougie-kube/main/deploy/flux-instance.yaml
kubectl -n flux-system wait kustomization/dougie-kube --for=condition=Ready --timeout=5m
```

Then get the admin password and open the webapp at <http://localhost:8080>:

```sh
kubectl -n dougie-kube get secret dougie-kube-admin -o jsonpath='{.data.initialPassword}' | base64 -d; echo
kubectl -n dougie-kube port-forward service/dougie-kube 8080:80
```

<details>
<summary>Already running Flux?</summary>

You need Flux 2.7 or later. Skip the operator and apply this instead:

```yaml
apiVersion: source.toolkit.fluxcd.io/v1
kind: GitRepository
metadata:
  name: dougie-kube
  namespace: flux-system
spec:
  interval: 5m
  url: https://github.com/irt21/dougie-kube.git
  ref:
    branch: main
---
apiVersion: kustomize.toolkit.fluxcd.io/v1
kind: Kustomization
metadata:
  name: dougie-kube
  namespace: flux-system
spec:
  interval: 10m
  path: ./deploy/prod
  prune: true
  sourceRef:
    kind: GitRepository
    name: dougie-kube
```

</details>

<details>
<summary>Ingress example</summary>

```yaml
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: dougie-kube
  namespace: dougie-kube
spec:
  rules:
    - host: apps.home.example
      http:
        paths:
          - path: /
            pathType: Prefix
            backend:
              service:
                name: dougie-kube
                port:
                  name: http
```

</details>

### Change the password

This logs out every session within a few seconds. `htpasswd` ships with macOS and with `apache2-utils` on Debian and Ubuntu.

```sh
HASH=$(htpasswd -nB admin | cut -d: -f2)   # asks for the new password
kubectl -n dougie-kube patch secret dougie-kube-admin --type merge \
  -p "{\"stringData\":{\"passwordHash\":\"$HASH\",\"initialPassword\":\"\"}}"
```

### Update the webapp

The catalog updates itself. To move the webapp to the newest image:

```sh
kubectl -n dougie-kube delete pod -l app.kubernetes.io/name=dougie-kube
```

## Good to know

- **Apps update themselves** to new chart releases within the same major version, and whenever the catalog changes.
- **Uninstalling keeps** the app's namespace, your settings and its volumes. "Delete data" removes them for good.
- **Your settings live only in the cluster.** For app `<id>` they are the ConfigMap `<id>-values` and the Secret `<id>-values-secret` in namespace `<id>`. Include them in your backups.

## Add an app to the catalog

See [catalog/README.md](catalog/README.md).

## Development

You need Docker, Go, Node, `kind`, `kubectl` and `helm`.

```sh
make dev-up      # kind cluster + Flux + webapp on http://localhost:8088; prints the password
make dev-reload  # rebuild and restart the webapp
make run         # backend and frontend locally, with hot reload, on http://localhost:5173
make test        # everything CI runs
make dev-down    # delete the cluster
```

`dev-up` uses its own cluster and kubeconfig, so your current `kubectl` context stays as it is. Flux follows your current branch **on GitHub**, so push changes to `catalog/` or `deploy/` to try them. Webapp changes only need `make dev-reload`.
