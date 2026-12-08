# nomad2k8s report: job `node-exporter`

1 objects written; **2 fields not translated**, 1 approximated.

| | Where | What | In Kubernetes |
|---|---|---|---|
| 🔴 not translated | group "exporter", task "node-exporter" | volume mount "proc" at /host/proc | see the group's volume |
| 🔴 not translated | group "exporter" | host volume "proc" (source "proc") | a hostPath volume opens the node to the pod: a security decision, so it is not written for you; a PersistentVolume with a local or network driver is the usual answer |
| 🟡 approximated | group "exporter", task "node-exporter" | cpu = 100 MHz as 100m | Nomad counts MHz, Kubernetes cores: this assumes 1000 MHz is one core. Nomad CPU is a share, not a cap, so no CPU limit is set |
