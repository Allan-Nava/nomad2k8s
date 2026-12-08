# nomad2k8s report: job `web`

5 objects written; **8 fields not translated**, 7 approximated.

| | Where | What | In Kubernetes |
|---|---|---|---|
| 🔴 not translated | group "api" | dynamic port "metrics" has no `to`: no fixed number inside the task | give it `to = <port>` in the job, or pick the containerPort by hand; the task reads NOMAD_PORT_metrics |
| 🔴 not translated | group "api", task "api" | env DB_ADDR = "${NOMAD_UPSTREAM_ADDR_db}" uses ${NOMAD_UPSTREAM_ADDR_db} | Nomad runtime variables have no value in Kubernetes: a Service DNS name for an upstream, the downward API for node and pod fields |
| 🔴 not translated | group "api", task "api" | template "secrets/db.env" is rendered by consul-template | a Vault read: nomad2k8s --secret-store <ClusterSecretStore> writes an ExternalSecret for the External Secrets Operator, mounted at the same path |
| 🔴 not translated | group "api", task "api" | vault stanza (a Vault token in the task) | External Secrets Operator (nomad2k8s --secret-store) or the Vault Agent Injector, with Kubernetes auth in Vault |
| 🔴 not translated | group "api", task "promtail" | driver "exec": not a container image | build an image for it (exec, raw_exec and java run a binary on the node), then add it as a container |
| 🔴 not translated | group "api" | canary = 1 | a Deployment has no canary: nomad2k8s --canary rollout writes a Rollout for Argo Rollouts instead; Flagger is the other way |
| 🔴 not translated | group "api" | auto_revert | a Deployment stops at progressDeadlineSeconds but does not roll back by itself: with --canary rollout, the Rollout aborts at the deadline; otherwise kubectl rollout undo |
| 🔴 not translated | group "api", service "web-api", router "shop" | middlewares ratelimit@file | Traefik Middleware resources referenced with the annotation traefik.ingress.kubernetes.io/router.middlewares, or the ingress controller's own equivalents |
| 🟡 approximated | group "api", task "migrate" | cpu = 100 MHz as 100m | Nomad counts MHz, Kubernetes cores: this assumes 1000 MHz is one core. Nomad CPU is a share, not a cap, so no CPU limit is set |
| 🟡 approximated | group "api", task "api" | template "local/app.conf" change_mode restart | a changed ConfigMap does not restart the pod: roll it (kubectl rollout restart), or use a reloader |
| 🟡 approximated | group "api", task "api" | cpu = 500 MHz as 500m | Nomad counts MHz, Kubernetes cores: this assumes 1000 MHz is one core. Nomad CPU is a share, not a cap, so no CPU limit is set |
| 🟡 approximated | job "web" | datacenters dc1, dc2 as an even spread across zones | assumes one cluster across zones that stand for the data centres; with a cluster per data centre, deploy to each instead |
| 🟡 approximated | group "api" | scaling cooldown 3m as a scale-down stabilization window | Nomad waits after any action; the HPA's window only holds back scaling down |
| 🟡 approximated | group "api", service "web-api" | ingressClassName not set: the cluster's default IngressClass serves it | pass --ingress-class with the class of your controller (kubectl get ingressclass) |
| 🟡 approximated | group "api", service "web-api" | tls for shop.example.com needs the certificate in the Secret web-api-tls | cert-manager with an Issuer creates it: annotate the Ingress with cert-manager.io/cluster-issuer, or create the Secret by hand |
