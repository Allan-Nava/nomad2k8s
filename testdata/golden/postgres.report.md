# nomad2k8s report: job `postgres`

3 objects written; **2 fields not translated**, 3 approximated.

| | Where | What | In Kubernetes |
|---|---|---|---|
| 🔴 not translated | group "db", volume "backups" | the data in the Nomad CSI volume "pg-backups" is not moved | copy it into the new claim (a restore from backup, or a pod that mounts both), or bind a PersistentVolume to the same disk |
| 🔴 not translated | group "db", volume "data" | the data in the Nomad CSI volume "pg-data" is not moved | copy it into the new claim (a restore from backup, or a pod that mounts both), or bind a PersistentVolume to the same disk |
| 🟡 approximated | group "db", task "postgres" | cpu = 2000 MHz as 2 | Nomad counts MHz, Kubernetes cores: this assumes 1000 MHz is one core. Nomad CPU is a share, not a cap, so no CPU limit is set |
| 🟡 approximated | group "db", volume "backups" | volume "backups": size 1Gi is a placeholder | the job does not hold the size (the Nomad volume "pg-backups" does): pass --volume-size backups=<size> |
| 🟡 approximated | group "db", volume "data" | volume "data": size 1Gi is a placeholder | the job does not hold the size (the Nomad volume "pg-data" does): pass --volume-size data=<size> |
