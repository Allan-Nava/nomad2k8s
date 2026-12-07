# nomad2k8s report: job `report`

1 objects written; **0 fields not translated**, 1 approximated.

| | Where | What | In Kubernetes |
|---|---|---|---|
| 🟡 approximated | group "nightly", task "report" | cpu = 1000 MHz as 1 | Nomad counts MHz, Kubernetes cores: this assumes 1000 MHz is one core. Nomad CPU is a share, not a cap, so no CPU limit is set |
