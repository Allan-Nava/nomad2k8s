# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project adheres to
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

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
  exits 3. Zero dependencies.
