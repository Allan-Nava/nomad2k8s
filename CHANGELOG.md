# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project adheres to
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- **A Nomad job in, Kubernetes manifests and a report out** (NK-1 to NK-7). The job's JSON form
  (`nomad job run -output`, `nomad job inspect`) becomes Deployments, DaemonSets, Jobs and
  CronJobs per group, containers with init containers and native sidecars, Services with
  readiness (and liveness) probes from the checks, memory and CPU requests, the rolling update,
  and ConfigMaps for static templates. Everything without an equivalent — canary, auto_revert,
  Vault and Consul templates, constraints, datacenters, volumes, tags — is in the report with
  what to do in Kubernetes. Text or markdown report, one file per object with `-o`, `--strict`
  exits 3. Zero dependencies.
