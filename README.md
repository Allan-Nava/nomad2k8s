<p align="center"><img src="docs/assets/logo.svg" alt="nomad2k8s logo" width="128" height="128"></p>

# nomad2k8s

**Turn a Nomad job into Kubernetes manifests, and say what did not translate.**
Site: <https://allan-nava.github.io/nomad2k8s/>

Moving from Nomad to Kubernetes is mostly mechanical — a group is a pod, a task is a container,
a Consul service is a Service — and partly not: a canary, a Vault template or a placement
constraint has no equivalent that can be written for you, and a manifest that applies cleanly
without it behaves differently. nomad2k8s does the mechanical part and puts the rest in a
report, each field with where it was and what to do instead.

One static Go binary, zero dependencies.

```console
$ nomad job run -output web.nomad.hcl > web.json
$ nomad2k8s web.json > web.yaml
4 objects written; 9 fields not translated, 5 approximated

[not translated] group "api": canary = 1
  → a Deployment has no canary: Argo Rollouts (or Flagger) shifts traffic step by step and can promote or abort on metrics

[not translated] group "api", task "api": template "secrets/db.env" is rendered by consul-template
  → a Vault read: External Secrets Operator (or the Vault Agent Injector) creates the Secret, mounted at the same path
…
```

The full output for three example jobs is in [testdata/golden](testdata/golden): manifests and
reports for a [web service](testdata/golden/web.report.md), a
[periodic batch job](testdata/golden/report.report.md) and a
[system job](testdata/golden/agent.report.md).

## Install

```bash
go install github.com/Allan-Nava/nomad2k8s/cmd/nomad2k8s@latest
```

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

nomad2k8s --ingress-class traefik job.json                      # Traefik routers as Ingresses of that class
nomad2k8s --route httproute --gateway infra/public job.json     # …or as Gateway API HTTPRoutes
```

Exit status: 0 converted, 1 the job could not be read or written, 2 usage error, 3 with
`--strict` when the report has untranslated fields.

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
| `update { max_parallel, min_healthy_time, healthy_deadline }` | `maxSurge` (with `maxUnavailable: 0`), `minReadySeconds`, `progressDeadlineSeconds` | `canary`, `auto_revert`: reported |
| `template` with static content | a ConfigMap mounted at the same path (`/local`, `/secrets`) | `change_mode` restart does not happen on a ConfigMap change: reported |
| `template` reading Vault or Consul, `vault` | — | reported, with External Secrets / Vault Agent Injector |
| `constraint` on `${attr.kernel.name}`, `${attr.cpu.arch}` (equality) | `nodeSelector` on `kubernetes.io/os`, `kubernetes.io/arch` | exact |
| `constraint` on `${node.class}`, `${meta.<key>}` (equality) | `nodeSelector` on `node-class`, `<key>` | the label must be put on the nodes: reported with the `kubectl label` |
| other `constraint`s, `affinity`, `spread`, `datacenters` | — | reported, with nodeAffinity / podAntiAffinity (`distinct_hosts`) / topology spread |
| `volume`, `volume_mount`, `artifact`, `scaling` | — | reported: hostPath is a security decision, not a translation |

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

## License

MIT
