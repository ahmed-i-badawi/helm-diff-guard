# helm-diff-guard

Guardrail CLI and GitHub Action that compares two rendered Kubernetes YAML or JSON manifest files and blocks dangerous production diffs before `helm upgrade` or `kubectl apply`.

```text
$ helm-diff-guard --before prod-before.yaml --after prod-after.yaml
[ERROR] DeletedPVC (PersistentVolumeClaim/payments/ledger-wal): PersistentVolumeClaim present in baseline is missing in candidate (data loss risk)
[ERROR] LoweredReplicas (Deployment/payments/checkout-api): Deployment replicas lowered from 4 to 1
[ERROR] ChangedSelector (Deployment/payments/checkout-api): Deployment spec.selector changed (immutable field; upgrade will fail or orphan pods)
[ERROR] DroppedResourceLimits (Deployment/payments/checkout-api): container "api" dropped resources.limits keys: memory

Summary: 4 dangerous diff(s) detected (12 baseline, 11 candidate resources)
```

## Checks

- `DeletedPVC`: Flags any `PersistentVolumeClaim` present in the baseline manifest that is missing from the candidate manifest.
- `LoweredReplicas`: Flags `Deployment` objects whose `spec.replicas` decreased (including removing `spec.replicas` when baseline was greater than 1).
- `DroppedResourceLimits`: Flags workload containers or initContainers (`Deployment`, `StatefulSet`, `DaemonSet`, `ReplicaSet`, `Job`, `CronJob`, `Pod`) that remove `resources.limits` or drop previously set limit keys such as `cpu` or `memory`.
- `ChangedSelector`: Flags changes to `Deployment` `spec.selector` (`matchLabels` or `matchExpressions`), which is immutable after creation.

## Install

With Go 1.24+:

```sh
go install github.com/ahmed-i-badawi/helm-diff-guard/cmd/helm-diff-guard@latest
```

From a local checkout using `make`:

```sh
make build
sudo install -m 0755 helm-diff-guard /usr/local/bin/helm-diff-guard
```

## Usage

Render baseline and candidate charts, then compare them:

```sh
helm template payments ./chart -f values-prod.yaml > before.yaml
helm template payments ./chart -f values-prod.yaml --set image.tag=v2.1.0 > after.yaml
helm-diff-guard --before before.yaml --after after.yaml
helm-diff-guard --before before.yaml --after after.yaml --ignore-kind ConfigMap,Secret
```

### Flags

| Flag | Default | Description |
| --- | --- | --- |
| `--before` | `""` | Path to baseline rendered YAML or JSON manifest (or 1st positional argument) |
| `--after` | `""` | Path to candidate rendered YAML or JSON manifest (or 2nd positional argument) |
| `--format` | `text` | Output format: `text`, `json`, or `github` |
| `--fail-on-issues` | `true` | Exit 1 when any dangerous diff is detected |
| `--ignore-kind` | `""` | Comma-separated Kubernetes kinds to skip during diff checks |
| `--version` | `false` | Print version and exit |

## GitHub Action

Use `helm-diff-guard` directly in pull request workflows with `format: github` annotations:

```yaml
- name: Render Helm manifests
  run: |
    helm template app ./deploy/chart -f prod.yaml > after.yaml

- name: Guard against risky diffs
  uses: ahmed-i-badawi/helm-diff-guard@main
  with:
    before: ./manifests/prod-baseline.yaml
    after: ./after.yaml
    format: github
```

## Limitations

- Uses a pure Go standard library YAML subset parser; YAML anchors/aliases and custom tags are not expanded. Convert complex YAML files with `yq` or JSON if needed.
- Matches resources by `(kind, metadata.namespace, metadata.name)`. Renamed resources appear as deletions rather than moves.

## License

MIT. See [LICENSE](LICENSE).
