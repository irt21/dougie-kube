# Catalog

Each directory in `apps/` is one app. The directory name is the app's id, and also the name of its namespace, HelmRelease and Flux Kustomization.

| File | Contents |
|---|---|
| `app.yaml` | What the webapp shows: name, description, category, icon, links. Not applied to the cluster |
| `kustomization.yaml` | Lists the three files below |
| `namespace.yaml` | The app's namespace |
| `defaults.yaml` | ConfigMap `<id>-values-default` with sensible homelab defaults |
| `helmrelease.yaml` | The chart's HelmRepository and the HelmRelease |

## Add an app

1. Copy `apps/podinfo` to `apps/<id>` and replace `podinfo` throughout.
2. Set the chart, its repository and the version range. For plain HTTP(S) chart repositories, remove `type: oci`.
3. Put defaults in `defaults.yaml`. Users see them next to their own settings, so keep them short and comment anything they will probably change.
4. Run `make test-catalog test-go`.

## Rules

The tests enforce the first three:

- **No inline `spec.values`** in the HelmRelease. They would override the user's settings.
- **Versions stay within one major**, like `>=4.0.0 <5.0.0`, or within one minor for 0.x charts. A new major is a catalog change, so that somebody reviews it.
- **Volumes survive an uninstall.** The namespace has the `prune: disabled` annotation, and any volume the chart creates directly needs `helm.sh/resource-policy: keep`. Volumes from a StatefulSet are kept anyway.
- **No passwords in the defaults.** They are public. Add a comment that points people to "Secret values" instead.
