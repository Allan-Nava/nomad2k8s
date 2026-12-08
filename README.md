<p align="center"><img src="docs/assets/logo.svg" alt="nomad2k8s logo" width="128" height="128"></p>

# nomad2k8s

**Turn a Nomad job into Kubernetes manifests, and say what did not translate.**
Site: <https://allan-nava.github.io/nomad2k8s/> · Write-up:
[Nomad to Kubernetes: what maps and what doesn't](https://allan-nava.github.io/blog/2026/12/08/nomad-to-kubernetes-what-maps.html)

Moving from Nomad to Kubernetes is mostly mechanical — a group is a pod, a task is a container,
a Consul service is a Service — and partly not: a canary, a Vault template or a placement
constraint has no equivalent that can be written for you, and a manifest that applies cleanly
without it behaves differently. nomad2k8s does the mechanical part and puts the rest in a
report, each field with where it was and what to do instead.

One static Go binary, zero dependencies.

```console
$ nomad job run -output web.nomad.hcl > web.json
$ nomad2k8s web.json > web.yaml
5 objects written; 8 fields not translated, 7 approximated

[not translated] group "api": canary = 1
  → a Deployment has no canary: nomad2k8s --canary rollout writes a Rollout for Argo Rollouts instead; Flagger is the other way

[not translated] group "api", task "api": template "secrets/db.env" is rendered by consul-template
  → a Vault read: nomad2k8s --secret-store <ClusterSecretStore> writes an ExternalSecret for the External Secrets Operator, mounted at the same path
…
```

The full output for four example jobs is in [testdata/golden](testdata/golden): manifests and
reports for a [web service](testdata/golden/web.report.md), a
[periodic batch job](testdata/golden/report.report.md), a
[system job](testdata/golden/agent.report.md) and a
[Postgres with a volume per instance](testdata/golden/postgres.report.md).

## Install

Four ways, the same binary. Each [release](https://github.com/Allan-Nava/nomad2k8s/releases)
publishes all of them from one tag.

### Homebrew (macOS, Linux)

```bash
brew install --cask allan-nava/tap/nomad2k8s
nomad2k8s --version
```

The binary is not notarised by Apple; the cask removes the quarantine attribute when it
installs, so it runs at once. Homebrew's `install-steps` need a recent Homebrew: run
`brew update` first if the install complains about the cask.

### A binary from the release

Download the archive for your system from the
[releases page](https://github.com/Allan-Nava/nomad2k8s/releases) — `linux`, `darwin` or
`windows`, `amd64` or `arm64` — and put `nomad2k8s` on your `PATH`:

```bash
VERSION=0.3.0   # the release you want, without the v
curl -sSLO "https://github.com/Allan-Nava/nomad2k8s/releases/download/v${VERSION}/nomad2k8s_${VERSION}_linux_amd64.tar.gz"
curl -sSLO "https://github.com/Allan-Nava/nomad2k8s/releases/download/v${VERSION}/checksums.txt"
sha256sum --ignore-missing -c checksums.txt
tar xzf "nomad2k8s_${VERSION}_linux_amd64.tar.gz" nomad2k8s && sudo mv nomad2k8s /usr/local/bin/
```

Every release also carries an SBOM per archive and a [cosign](https://docs.sigstore.dev/)
signature of `checksums.txt` (`checksums.txt.sigstore.json`, the bundle cosign 3 writes), made
without a key through GitHub's OIDC. To check that the checksums are the ones this repository's
release workflow produced (cosign 2.4 or later), then the archive against them:

```bash
cosign verify-blob checksums.txt \
  --bundle checksums.txt.sigstore.json \
  --certificate-identity-regexp '^https://github.com/Allan-Nava/nomad2k8s/\.github/workflows/release\.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

### Docker

A multi-arch image (`linux/amd64`, `linux/arm64`) on GHCR: the static binary on
`distroless/static:nonroot`, so no shell and not root. Image tags carry no `v`: `0.3.0`, not
`v0.3.0`; `latest` is the newest release. Pin a version in anything automated.

```bash
# The job on stdin, the manifests on stdout, the report on stderr: no volume needed.
docker run --rm -i ghcr.io/allan-nava/nomad2k8s:latest - < job.json > k8s.yaml

# Straight from the HCL, with the Nomad CLI on your machine.
nomad job run -output job.nomad.hcl | docker run --rm -i ghcr.io/allan-nava/nomad2k8s:latest - > k8s.yaml

# Files in and out through a mount. The image runs as UID 65532: pass your own user, or the
# files it writes under -o are not yours.
docker run --rm -v "$PWD:/work" -w /work --user "$(id -u):$(id -g)" \
  ghcr.io/allan-nava/nomad2k8s:latest -o k8s/ job.json
```

The image is signed with cosign too:

```bash
cosign verify ghcr.io/allan-nava/nomad2k8s:0.3.0 \
  --certificate-identity-regexp '^https://github.com/Allan-Nava/nomad2k8s/' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

### With Go, or from source

```bash
go install github.com/Allan-Nava/nomad2k8s/cmd/nomad2k8s@latest   # Go 1.25 or later
docker build -t nomad2k8s .                                        # the image, from a checkout
```

`go install` stamps no version: `nomad2k8s --version` says `dev`. The released binaries and
images say their version.

## Use

The input is the job as JSON, the form the Nomad API uses — Nomad turns HCL into it, and it is
the only parser that knows every version of its own syntax:

```bash
nomad job run -output job.nomad.hcl > job.json   # from the HCL file, without submitting it
nomad job inspect web > job.json                 # from a running cluster

nomad2k8s job.json                        # manifests on stdout, report on stderr
nomad2k8s -o k8s/ job.json                # one file per object
nomad2k8s --report markdown job.json 2> report.md
nomad2k8s --strict job.json               # exit 3 if anything was not translated

nomad2k8s nomad/ other.json               # several jobs: files and the *.json of directories
nomad2k8s --report markdown -o k8s/ nomad/ 2> report.md   # one summary, a section per job, k8s/<job>/
NOMAD_ADDR=https://nomad:4646 NOMAD_TOKEN=… nomad2k8s --from-nomad -o k8s/   # every job of a cluster

nomad2k8s --volume-size data=20Gi --volume-size backups=200Gi job.json   # the size of CSI claims
nomad2k8s --canary rollout job.json                             # a canary job as an Argo Rollout
nomad2k8s --secret-store vault job.json                         # Vault templates as ExternalSecrets
nomad2k8s --ingress-class traefik job.json                      # Traefik routers as Ingresses of that class
nomad2k8s --route httproute --gateway infra/public job.json     # …or as Gateway API HTTPRoutes
```

With several jobs the report starts with a summary (each job, its source, how many objects,
how many fields not translated or approximated), then a section per job; `-o` writes each job
into its own directory. `--from-nomad` reads every job of a cluster through its HTTP API, in
every namespace, skipping the instances of periodic and parameterized jobs; the token is read
from `NOMAD_TOKEN` only — a flag would land in shell history and CI logs — and needs
`read-job` on the namespaces.

Exit status: 0 converted, 1 a job could not be read or written (the others are still
converted), 2 usage error, 3 with `--strict` when the report has untranslated fields.

## In CI

Convert the jobs of a repository on every change, keep the manifests and the report as
artifacts, and, with `--strict`, fail when a job uses something that does not translate.

**GitLab CI** runs `script` in a shell, and the image has none (it is distroless), so the job
takes the binary from the release on a small image:

```yaml
nomad2k8s:
  image: alpine:3.22
  variables:
    NOMAD2K8S_VERSION: "0.3.0"
  before_script:
    - wget -qO- "https://github.com/Allan-Nava/nomad2k8s/releases/download/v${NOMAD2K8S_VERSION}/nomad2k8s_${NOMAD2K8S_VERSION}_linux_amd64.tar.gz" | tar xz -C /usr/local/bin nomad2k8s
  script:
    - nomad2k8s -o k8s/ --report markdown nomad/ 2> report.md
  artifacts:
    paths: [k8s/, report.md]
    expose_as: nomad2k8s report
```

**GitHub Actions**

```yaml
- name: Convert the Nomad jobs
  run: |
    docker run --rm -v "$PWD:/work" -w /work --user "$(id -u):$(id -g)" \
      ghcr.io/allan-nava/nomad2k8s:0.3.0 -o k8s/ --report markdown nomad/ 2>> "$GITHUB_STEP_SUMMARY"
```

The markdown report — a summary table, then a section per job — lands in the job summary. Add `--strict` to fail the job (exit 3) when
anything was not translated.

## What becomes what

| Nomad | Kubernetes | Notes |
|---|---|---|
| job `type = "service"` | a Deployment per group | |
| job `type = "system"` | a DaemonSet per group | |
| job `type = "batch"`, `periodic` | a Job, or a CronJob | `prohibit_overlap` → `concurrencyPolicy: Forbid`, `time_zone` → `timeZone` |
| group `count` | `replicas` | `parallelism`/`completions` for a Job |
| task, `docker` or `podman` driver | a container | `entrypoint`/`command` → `command`, `args` → `args` |
| task with `lifecycle { hook = "prestart" }` | an init container | with `sidecar = true`, a native sidecar (`restartPolicy: Always`, Kubernetes 1.29+) |
| network port with `to` (or a static port) | `containerPort`, and `NOMAD_PORT_<label>` in env | a dynamic port without `to` has no number: reported |
| `env`, with `${NOMAD_PORT_x}` | env, with the port number | other `${…}` runtime variables: reported |
| `service` | a Service on the named port | Connect and non-Traefik tags: reported |
| Traefik router tags (`traefik.http.routers.<r>.rule=Host(…) && PathPrefix(…)`) | an Ingress (or an HTTPRoute with `--route httproute`) on the Service | `tls=true` → `spec.tls` with a Secret to provide; middlewares, `\|\|` and other matchers: reported |
| service `check` | `readinessProbe` | a Consul check gates traffic; with `check_restart`, also a `livenessProbe` |
| `resources { memory, memory_max }` | memory request and limit | |
| `resources { cpu }` (MHz) | CPU request in millicores | assumes 1000 MHz = 1 core; no CPU limit (Nomad CPU is a share): reported |
| `update { max_parallel, min_healthy_time, healthy_deadline }` | `maxSurge` (with `maxUnavailable: 0`), `minReadySeconds`, `progressDeadlineSeconds` | `canary`, `auto_revert`: reported, unless `--canary rollout` |
| `update { canary, auto_promote, auto_revert }` with `--canary rollout` | an Argo Rollout: `setWeight` = canary / count, then a pause (indefinite, or `min_healthy_time` with `auto_promote`); `auto_revert` → `progressDeadlineAbort` | needs the Argo Rollouts controller: reported; an HPA then scales the Rollout |
| `template` with static content | a ConfigMap mounted at the same path (`/local`, `/secrets`) | `change_mode` restart does not happen on a ConfigMap change: reported |
| `template` reading Vault KV (`{{ with secret "…" }}`) with `--secret-store NAME` | an ExternalSecret (External Secrets Operator) on the ClusterSecretStore NAME; `env = true` through `envFrom`, a file mounted at the same path | KV v2 path rewrite and the store's auth replacing the task's `vault` token: approximated |
| `template` with dynamic secrets (`…/creds/…`), Consul reads or other logic; `vault` without `--secret-store` | — | reported: ESO's VaultDynamicSecret generator, a Service DNS name, a ConfigMap |
| `constraint` on `${attr.kernel.name}`, `${attr.cpu.arch}` (equality) | `nodeSelector` on `kubernetes.io/os`, `kubernetes.io/arch` | exact |
| `constraint` on `${node.class}`, `${meta.<key>}` (equality) | `nodeSelector` on `node-class`, `<key>` | the label must be put on the nodes: reported with the `kubectl label` |
| `spread` on `${node.datacenter}`, a hostname, `${node.class}`, `${meta.<key>}`; several `datacenters` | `topologySpreadConstraints` (`maxSkew: 1`, `ScheduleAnyway`) on `topology.kubernetes.io/zone`, `kubernetes.io/hostname`, or the node label | datacenters as zones and target percentages: reported (approximated); a system job gets none |
| other `constraint`s, `affinity` | — | reported, with nodeAffinity / podAntiAffinity (`distinct_hosts`) |
| `scaling` with nomad-apm `avg_cpu` / `avg_memory` checks (`target-value`) | a HorizontalPodAutoscaler (`autoscaling/v2`): `min`/`max`, CPU or memory utilization, `cooldown` → scale-down window | other sources (Prometheus, Datadog…): reported, with KEDA or prometheus-adapter; disabled or on batch/system: reported |
| CSI `volume`, `per_alloc` or `single-node-*`, in a service job | a StatefulSet with a `volumeClaimTemplate` per volume (a disk per pod) | the size: `--volume-size`, or a `1Gi` placeholder, reported; the data in the Nomad volume is not moved: reported |
| CSI `volume`, `multi-node-*` | a PersistentVolumeClaim (`ReadWriteMany` / `ReadOnlyMany`) mounted by the pods | same size and data notes; `block-device` → `volumeMode: Block`, approximated |
| `volume_mount` of a CSI volume | `volumeMounts` on the container | |
| host `volume`, `artifact` | — | reported: hostPath is a security decision, not a translation |

Every object carries `app.kubernetes.io/name` (the job), `app.kubernetes.io/component` (the
group) and `app.kubernetes.io/managed-by: nomad2k8s`. Job `meta` becomes `nomad.meta/<key>`
annotations.

## What it is not

A migration tool. It writes a starting point and a list of decisions; the manifests are meant to
be read, edited and committed, not applied blind. Planned work, including writing the common
fixes instead of only reporting them, is in [BACKLOG.md](BACKLOG.md)
([roadmap](ROADMAP.md)).

## Development

```bash
go test ./...                              # unit tests and the golden files
go test ./cmd/nomad2k8s -update            # rewrite the golden files after a deliberate change
```

A change to the output is a change to what someone applies to a cluster: the golden diff is the
review, in the same commit.

CI also runs `goreleaser check`, builds the `Dockerfile` and checks that the image converts the
example jobs exactly as the golden files say, and validates the golden manifests with
kubeconform.

### Releasing

1. Move the `## [Unreleased]` entries of `CHANGELOG.md` under `## [X.Y.Z] - YYYY-MM-DD`, and mark
   the finished backlog items `ver=X.Y.Z`; commit.
2. Tag and push: `git tag -a vX.Y.Z -m "nomad2k8s X.Y.Z" && git push origin vX.Y.Z`.
3. `release.yml` runs the tests, then GoReleaser: the archives, `checksums.txt` and its cosign
   signature, an SBOM per archive, the image `ghcr.io/allan-nava/nomad2k8s:X.Y.Z` (and
   `latest`), signed, and the Homebrew cask. Then it pulls the published image and checks it
   converts the example jobs exactly as the golden files say.
4. `brew.yml` installs the cask on arm64 and Intel macOS and checks it runs.

The cask needs the `HOMEBREW_TAP_TOKEN` secret (a token that can write to
`Allan-Nava/homebrew-tap`); without it the release skips the cask and publishes the rest.

## License

MIT
