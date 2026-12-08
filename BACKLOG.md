# Backlog — nomad2k8s

Single source of truth for planned work. Items keep a stable `NK-n` id; ROADMAP.md is generated
from this file (`npx backlogsync roadmap`) and never edited by hand.

```
## v0.2.0 — Title <!-- ms: phase=next -->

- [ ] **NK-99 — Short name**: what it is, why, what it touches. <!-- nk: prio=high size=M labels=convert -->
```

## v0.1.0 — A job in, manifests and a report out <!-- ms: phase=shipped -->

The smallest converter that is honest: the common shape of a Nomad job becomes manifests, and
everything else is in the report with what to do about it.

- [x] **NK-1 — Read the job as JSON**: the form `nomad job run -output` and `nomad job inspect`
  print, wrapped or bare; HCL is refused with the command that turns it into JSON, because Nomad
  is the parser that knows its own syntax. No dependencies. <!-- nk: prio=high size=S labels=cli ver=0.2.0 -->
- [x] **NK-2 — Job types to workloads**: service → Deployment per group, system → DaemonSet,
  batch → Job, periodic batch → CronJob (schedule, time zone, prohibit_overlap as Forbid);
  sysbatch reported. Count as replicas (parallelism for a Job). <!-- nk: prio=high size=M labels=convert ver=0.2.0 -->
- [x] **NK-3 — Tasks to containers**: docker and podman tasks become containers (image,
  entrypoint or command, args, env); prestart tasks init containers, prestart sidecars native
  sidecars; other drivers, poststart/poststop and unknown docker options reported. <!-- nk: prio=high size=M labels=convert ver=0.2.0 -->
- [x] **NK-4 — Ports, services and checks**: `to` (or the reserved value) as containerPort and
  NOMAD_PORT_<label> in env; a Consul service as a Service on the named port; the first check as
  the readiness probe (a Consul check gates traffic), with check_restart also a liveness probe.
  A dynamic port without `to`, tags, Connect reported. <!-- nk: prio=high size=M labels=convert ver=0.2.0 -->
- [x] **NK-5 — Resources and updates**: memory request and limit (memory_max), CPU MHz as
  millicores with the assumption reported and no CPU limit (Nomad CPU is a share); max_parallel,
  min_healthy_time and healthy_deadline as the rolling update; canary and auto_revert reported
  with Argo Rollouts. <!-- nk: prio=high size=S labels=convert ver=0.2.0 -->
- [x] **NK-6 — Templates and the rest of the report**: a static template as a ConfigMap mounted
  where Nomad renders it (/local, /secrets), static env templates as env; consul-template reads
  (Vault, Consul), vault, constraints, datacenters, volumes, artifacts, scaling reported with the
  Kubernetes way. <!-- nk: prio=high size=M labels=report ver=0.2.0 -->
- [x] **NK-7 — CLI**: stdout or one file per object (`-o`), the report as text or markdown on
  stderr, `--strict` exits 3 when something was not translated; golden files for three jobs, and
  the YAML writer in-tree. <!-- nk: prio=high size=S labels=cli ver=0.2.0 -->
- [x] **NK-8 — Validated against Kubernetes**: CI runs kubeconform over the golden manifests
  (strict, the cluster's schemas), so a manifest that a cluster would refuse fails the build.
  Done: the first run on GitHub found the five golden resources valid against Kubernetes 1.33.
  <!-- nk: prio=high size=S labels=ci ver=0.2.0 -->

## v0.2.0 — Write the common fixes, not only report them <!-- ms: phase=shipped -->

Turn the most frequent "not translated" into manifests, each still marked in the report.

- [x] **NK-9 — Constraints on well-known attributes**: `${attr.kernel.name}`,
  `${attr.cpu.arch}`, `${node.class}`/`${meta.*}` become nodeSelector on kubernetes.io/os,
  kubernetes.io/arch, or a label to put on the nodes (said in the report). Done: equality
  constraints (`=`, `==`, `is`) of the job, the group and its tasks all select the pod's nodes;
  os and arch exactly, a node class or meta value as `node-class`/`<key>` with an approximated
  note giving the `kubectl label` to run; two constraints wanting different values of one label
  reported as a conflict; other operands reported, `distinct_hosts` with podAntiAffinity.
  <!-- nk: prio=med size=S labels=convert ver=0.2.0 -->
- [x] **NK-10 — Ingress from routing tags**: Traefik's `traefik.http.routers.*.rule=Host(…)`
  tags become an Ingress (or a Gateway API HTTPRoute, by flag) for the service. Done: rules of
  `Host`, `PathPrefix` and `Path` joined by `&&` become rules (one per host, Prefix or Exact) on
  the Service's named port; `tls=true` a `spec.tls` with the Secret to provide (reported, with
  cert-manager); `--ingress-class`, or a note that the default class serves it; with `--route
  httproute --gateway ns/name`, one HTTPRoute per host set. `traefik.enable`, the standard
  entrypoints and the services' port are consumed; middlewares, `||`, `!`, other matchers and
  unknown Traefik tags reported. The HTTPRoute is tested, not yet kubeconform-validated (it is a
  CRD). <!-- nk: prio=med size=M labels=convert,cli ver=0.2.0 -->
- [x] **NK-11 — Spread and datacenters**: `spread` on `${node.datacenter}` and a multi-dc job
  become topologySpreadConstraints on topology.kubernetes.io/zone. Done: the job's and the
  group's spreads on the datacenter, a hostname, `${node.class}` or `${meta.<key>}` become
  constraints with `maxSkew: 1` and `ScheduleAnyway` (Nomad's spread is a preference) on the
  zone, `kubernetes.io/hostname` or the node label; several datacenters add the zone spread;
  datacenters as zones, labels to put on nodes and target percentages are approximated notes;
  other attributes are reported; a system job gets none. <!-- nk: prio=low size=S labels=convert ver=0.2.0 -->
- [x] **NK-12 — Scaling to an HPA**: a group's scaling block with CPU or memory targets as a
  HorizontalPodAutoscaler; other policies reported. Done: nomad-apm checks on average (or max,
  approximated) CPU or memory with a target-value strategy become `autoscaling/v2` Resource
  metrics at the same utilization, since the request is Nomad's allocation; min/max carried,
  `cooldown` as a scale-down stabilization window (approximated). The policy is read in both
  JSON shapes HCL blocks take. Other sources are reported with KEDA or prometheus-adapter; a
  disabled block, a block with no usable check, or scaling on a batch or system job writes no
  HPA and says so. <!-- nk: prio=low size=S labels=convert ver=0.2.0 -->
- [x] **NK-13 — CSI volumes to claims**: a csi group volume as a PersistentVolumeClaim and its
  volumeMount; a service with one becomes a StatefulSet. Done: a per_alloc or single-node CSI
  volume of a service group makes it a StatefulSet (serviceName the group's Service) with a
  volumeClaimTemplate per volume; a multi-node one is a PersistentVolumeClaim mounted by the pods
  (access modes mapped, block-device as volumeMode Block, approximated); task volume_mounts are
  container volumeMounts; host volumes stay reported. The size comes from `--volume-size
  NAME=SIZE`, else a reported 1Gi placeholder; every CSI volume reports that its data is not
  moved. A canary on a StatefulSet points at rollingUpdate.partition; an HPA scales the
  StatefulSet. New example job: Postgres. <!-- nk: prio=med size=M labels=convert,cli ver=0.2.0 -->

- [x] **NK-18 — Releases, an image and a cask**: a tag publishes everything at once —
  binaries for linux, darwin and windows on amd64 and arm64, `checksums.txt` signed with cosign
  (keyless), an SBOM per archive, a multi-arch distroless image on GHCR (signed), and a Homebrew
  cask (skipped, not failed, without the tap token). The published image is run on the example
  jobs and diffed against the golden files; CI builds the source `Dockerfile` and does the same,
  and runs `goreleaser check`; `brew.yml` installs the cask on macOS runners. Documented: four
  ways to install, cosign verification, the image's stdin/mount/user use, GitLab CI and GitHub
  Actions examples, the release steps. <!-- nk: prio=high size=M labels=ci,docs ver=0.2.0 -->

## v0.3.0 — For a real migration <!-- ms: phase=shipped -->

- [x] **NK-14 — Canary as an Argo Rollout**: by flag, a Rollout with a canary strategy instead of
  a Deployment when the job has `canary`. Done: `--canary rollout`; the steps are setWeight
  canary/count (the share of pods, which is how Nomad's canaries take traffic too) and a pause,
  indefinite for a manual promotion or `min_healthy_time` with `auto_promote`; max_parallel as
  maxSurge, `auto_revert` as progressDeadlineAbort; the HPA targets the Rollout. Reported as
  approximated: Argo Rollouts must be installed. Without the flag the report names it. Tested,
  not kubeconform-validated (a CRD). <!-- nk: prio=med size=M labels=convert,cli ver=0.3.0 -->
- [x] **NK-15 — Vault templates as ExternalSecrets**: a `{{ with secret "path" }}` template as an
  ExternalSecret, mounted at the same path. Done with `--secret-store NAME` (a ClusterSecretStore):
  each `.Data.<key>` (KV v1) or `.Data.data.<key>` (KV v2) read is an entry of `spec.data`, the
  template's text becomes `target.template` in ESO's syntax; `env = true` templates load through
  `envFrom`, files are mounted at the path Nomad wrote them to. Approximated: the KV v2 path
  rewrite (`secret/data/x` → `x`), the store's auth in place of the task's `vault` token, ESO's
  hourly refresh. Dynamic secrets (`…/creds/…`) and templates with other logic stay reported.
  Tested, not kubeconform-validated (a CRD). <!-- nk: prio=med size=M labels=convert,cli ver=0.3.0 -->
- [x] **NK-16 — Many jobs at once**: a directory of jobs, or all jobs from a Nomad address
  (`nomad job inspect` for each), with one report. Done: several files and directories (their
  `*.json`, in name order); `--from-nomad` (NOMAD_ADDR) or `--nomad-addr` reads every job of a
  cluster through `/v1/jobs?namespace=*` and `/v1/job/<id>`, skipping periodic and parameterized
  children, with the token from NOMAD_TOKEN only; one report — a summary table, then a section
  per job — and `-o DIR/<job>/`. A job that cannot be read is named and the others still convert
  (exit 1). One file keeps the original output, byte for byte. <!-- nk: prio=low size=M labels=cli ver=0.3.0 -->
- [x] **NK-17 — Write-up**: "Nomad to Kubernetes: what maps and what doesn't", on
  allan-nava.github.io, from the mapping and the report. Done:
  <https://allan-nava.github.io/blog/2026/12/08/nomad-to-kubernetes-what-maps.html>, linked from the README and the site. <!-- nk: prio=med size=S labels=docs ver=main -->
