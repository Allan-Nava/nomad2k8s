# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project adheres to
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.3.0] - 2026-12-08

For a real migration: the three things a team moving a fleet of jobs needs next. A canary
becomes an Argo Rollout instead of a report line, Vault templates become ExternalSecrets that
render the same files, and a whole directory of jobs — or every job of a running cluster —
converts in one run with one report. The install examples and the CI recipes now convert a
directory in a single call.

### Added

- **Many jobs at once, or a whole cluster** (NK-16). Several files and directories convert in
  one run, with one report — a summary table, then a section per job — and `-o DIR/<job>/`.
  `--from-nomad` reads every job of the cluster at `NOMAD_ADDR` through its HTTP API, in every
  namespace, with the token from `NOMAD_TOKEN` only. A job that cannot be read is named and the
  others still convert.

- **Vault templates as ExternalSecrets** (NK-15). With `--secret-store NAME`, a template that
  reads Vault KV becomes an ExternalSecret for the External Secrets Operator on that
  ClusterSecretStore: the values it reads are `spec.data`, its text is `target.template`, an env
  template loads through `envFrom` and a file is mounted where Nomad wrote it. Dynamic secrets and
  other template logic stay in the report.

- **A canary as an Argo Rollout** (NK-14). With `--canary rollout`, a job with canary updates is
  an Argo Rollout instead of a Deployment: a `setWeight` step at the canaries' share of the
  count, then a pause (indefinite for a manual promotion, `min_healthy_time` with
  `auto_promote`), `max_parallel` as `maxSurge`, `auto_revert` as `progressDeadlineAbort`; an
  HPA scales the Rollout.

## [0.2.0] - 2026-12-08

The first published release. A Nomad job in its JSON form becomes Kubernetes manifests, and
every field with no equivalent is in a report that says what to do instead: the mechanical half
of a migration, done, and the other half written down. Beyond the core mapping, the common
fixes are written rather than only reported: constraints as a nodeSelector, spreads and
datacenters as topology spread constraints, Traefik routers as an Ingress or an HTTPRoute,
scaling as a HorizontalPodAutoscaler, and CSI volumes as claims, with a StatefulSet for a disk
per instance. Binaries, a signed multi-arch image and a Homebrew cask come from one tag; the
site is <https://allan-nava.github.io/nomad2k8s/>.

A v0.1.0 tag existed for a few hours and published nothing: its release workflow named an
action version that does not exist (`sigstore/cosign-installer@v4`). The tag was removed, CI now
resolves every action reference on each push, and everything listed for 0.1.0 ships here.

### Added

- **CSI volumes become claims, and a disk per instance a StatefulSet** (NK-13). A per_alloc or
  single-node CSI volume of a service group makes it a StatefulSet with a volumeClaimTemplate; a
  shared multi-node volume is a PersistentVolumeClaim mounted by every pod; volume mounts become
  volumeMounts. `--volume-size NAME=SIZE` sets the storage request, otherwise a 1Gi placeholder
  is reported; the report also says, for every CSI volume, that its data is not moved. A fourth
  example job, Postgres, shows it.

- **Scaling becomes a HorizontalPodAutoscaler** (NK-12). A group's scaling block with nomad-apm
  checks on CPU or memory and a target-value strategy is an `autoscaling/v2` HPA with the same
  utilization targets, `min` and `max`, and `cooldown` as a scale-down stabilization window.
  Checks on other sources are reported with KEDA or prometheus-adapter.

- **Spreads and datacenters become topology spread constraints** (NK-11). A `spread` on the
  datacenter, a hostname, a node class or a meta value is a `topologySpreadConstraint` with
  `maxSkew: 1` and `whenUnsatisfiable: ScheduleAnyway` on the zone, `kubernetes.io/hostname` or a
  node label, and a job over several datacenters spreads across zones. Datacenters read as zones
  and Nomad's target percentages are reported as approximations.

- **Releases: binaries, a Docker image and a Homebrew cask** (NK-18). From one tag: archives
  for linux, macOS and Windows on amd64 and arm64, signed checksums (cosign, keyless) and an
  SBOM per archive; `ghcr.io/allan-nava/nomad2k8s`, a multi-arch distroless image, signed; and
  `brew install --cask allan-nava/tap/nomad2k8s`. The README and the site document every way to
  install, how to verify the signatures, how to run the image (stdin, mounts, user), and how to
  use it in GitLab CI and GitHub Actions.

- **Traefik routers become an Ingress, or an HTTPRoute** (NK-10). A service's
  `traefik.http.routers.<r>.rule` of `Host`, `PathPrefix` and `Path` joined by `&&` is an Ingress
  rule on the Service's port, with `tls=true` as `spec.tls`; `--ingress-class` sets the class, and
  `--route httproute --gateway ns/name` writes Gateway API HTTPRoutes instead. Middlewares,
  `||` and other matchers are reported.

- **Constraints become a nodeSelector** (NK-9). An equality constraint on `${attr.kernel.name}`
  or `${attr.cpu.arch}` is `kubernetes.io/os` or `kubernetes.io/arch`, exactly; one on
  `${node.class}` or `${meta.<key>}` becomes a node label, reported with the `kubectl label` that
  makes it true. Conflicting constraints and other operators stay in the report, and
  `distinct_hosts` points at podAntiAffinity.

- **A Nomad job in, Kubernetes manifests and a report out** (NK-1 to NK-7). The job's JSON form
  (`nomad job run -output`, `nomad job inspect`) becomes Deployments, DaemonSets, Jobs and
  CronJobs per group, containers with init containers and native sidecars, Services with
  readiness (and liveness) probes from the checks, memory and CPU requests, the rolling update,
  and ConfigMaps for static templates. Everything without an equivalent — canary, auto_revert,
  Vault and Consul templates, constraints, datacenters, volumes, tags — is in the report with
  what to do in Kubernetes. Text or markdown report, one file per object with `-o`, `--strict`
  exits 3. Zero dependencies. The manifests of the example jobs are golden files, validated
  against the Kubernetes schemas with kubeconform in CI (NK-8).

- **A logo and a site**: <https://allan-nava.github.io/nomad2k8s/>, with the mapping table, the
  report, how to install and how to use it in CI.

[Unreleased]: https://github.com/Allan-Nava/nomad2k8s/compare/v0.3.0...HEAD
[0.3.0]: https://github.com/Allan-Nava/nomad2k8s/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/Allan-Nava/nomad2k8s/releases/tag/v0.2.0
