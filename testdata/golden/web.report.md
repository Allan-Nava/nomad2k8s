# nomad2k8s report: job `web`

4 objects written; **9 fields not translated**, 5 approximated.

| | Where | What | In Kubernetes |
|---|---|---|---|
| 🔴 not translated | job "web" | datacenters dc1, dc2 | a cluster usually spans one region: spread across zones with topologySpreadConstraints on topology.kubernetes.io/zone, or deploy to one cluster per data centre |
| 🔴 not translated | group "api" | dynamic port "metrics" has no `to`: no fixed number inside the task | give it `to = <port>` in the job, or pick the containerPort by hand; the task reads NOMAD_PORT_metrics |
| 🔴 not translated | group "api", task "api" | env DB_ADDR = "${NOMAD_UPSTREAM_ADDR_db}" uses ${NOMAD_UPSTREAM_ADDR_db} | Nomad runtime variables have no value in Kubernetes: a Service DNS name for an upstream, the downward API for node and pod fields |
| 🔴 not translated | group "api", task "api" | template "secrets/db.env" is rendered by consul-template | a Vault read: External Secrets Operator (or the Vault Agent Injector) creates the Secret, mounted at the same path |
| 🔴 not translated | group "api", task "api" | vault stanza (a Vault token in the task) | External Secrets Operator or the Vault Agent Injector, with Kubernetes auth in Vault |
| 🔴 not translated | group "api", task "promtail" | driver "exec": not a container image | build an image for it (exec, raw_exec and java run a binary on the node), then add it as a container |
| 🔴 not translated | group "api" | canary = 1 | a Deployment has no canary: Argo Rollouts (or Flagger) shifts traffic step by step and can promote or abort on metrics |
| 🔴 not translated | group "api" | auto_revert | a Deployment stops at progressDeadlineSeconds but does not roll back by itself: Argo Rollouts aborts automatically, or roll back with kubectl rollout undo |
| 🔴 not translated | group "api", service "web-api", router "shop" | middlewares ratelimit@file | Traefik Middleware resources referenced with the annotation traefik.ingress.kubernetes.io/router.middlewares, or the ingress controller's own equivalents |
| 🟡 approximated | group "api", task "migrate" | cpu = 100 MHz as 100m | Nomad counts MHz, Kubernetes cores: this assumes 1000 MHz is one core. Nomad CPU is a share, not a cap, so no CPU limit is set |
| 🟡 approximated | group "api", task "api" | template "local/app.conf" change_mode restart | a changed ConfigMap does not restart the pod: roll it (kubectl rollout restart), or use a reloader |
| 🟡 approximated | group "api", task "api" | cpu = 500 MHz as 500m | Nomad counts MHz, Kubernetes cores: this assumes 1000 MHz is one core. Nomad CPU is a share, not a cap, so no CPU limit is set |
| 🟡 approximated | group "api", service "web-api" | ingressClassName not set: the cluster's default IngressClass serves it | pass --ingress-class with the class of your controller (kubectl get ingressclass) |
| 🟡 approximated | group "api", service "web-api" | tls for shop.example.com needs the certificate in the Secret web-api-tls | cert-manager with an Issuer creates it: annotate the Ingress with cert-manager.io/cluster-issuer, or create the Secret by hand |
