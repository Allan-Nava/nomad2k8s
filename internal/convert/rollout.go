package convert

import (
	"fmt"

	"github.com/Allan-Nava/nomad2k8s/internal/nomad"
	"github.com/Allan-Nava/nomad2k8s/internal/yaml"
)

// rollout writes a canary update as an Argo Rollout (NK-14), when asked with --canary rollout.
//
// Nomad's canary places `canary` new allocations next to the old ones, waits for them to be
// healthy, then waits for a promotion (by a person, or at once with auto_promote) before rolling
// the rest max_parallel at a time. Without a traffic router, a Rollout's weight is the share of
// pods running the new version, which is also how Nomad's canaries take traffic: so the steps
// are setWeight canary/count, then a pause — indefinite for a manual promotion, min_healthy_time
// with auto_promote. auto_revert becomes progressDeadlineAbort: the Rollout aborts, back to the
// stable version, when the new one is not healthy within healthy_deadline.
func (c *converter) rollout(g *nomad.TaskGroup, where, name string, count int, u *nomad.Update, tmpl *yaml.Map) {
	total := max(count, 1)
	weight := (u.Canary*100 + total/2) / total
	weight = min(max(weight, 1), 100)

	pause := yaml.M()
	if u.AutoPromote {
		if s := nomad.Seconds(u.MinHealthyTime); s > 0 {
			pause.Set("duration", fmt.Sprintf("%ds", s))
		}
	}
	canary := yaml.M()
	if u.MaxParallel != nil && *u.MaxParallel > 0 {
		canary.Set("maxSurge", *u.MaxParallel)
		canary.Set("maxUnavailable", 0)
	}
	canary.Set("steps", yaml.L(yaml.M("setWeight", weight), yaml.M("pause", pause)))

	spec := yaml.M("replicas", count, "selector", yaml.M("matchLabels", c.selector(g)))
	if s := nomad.Seconds(u.MinHealthyTime); s > 0 {
		spec.Set("minReadySeconds", s)
	}
	if s := nomad.Seconds(u.HealthyDeadline); s > 0 {
		spec.Set("progressDeadlineSeconds", s)
	}
	if u.AutoRevert {
		spec.Set("progressDeadlineAbort", true)
	}
	spec.Set("strategy", yaml.M("canary", canary))
	spec.Set("template", tmpl)

	c.objs = append(c.objs, yaml.M("apiVersion", "argoproj.io/v1alpha1", "kind", "Rollout",
		"metadata", c.metadata(name, g), "spec", spec))
	c.note(Approximated, where, fmt.Sprintf("canary = %d of %d as an Argo Rollout at setWeight %d", u.Canary, count, weight),
		"needs the Argo Rollouts controller in the cluster; without a traffic router the weight is the share of pods, as with Nomad's canaries. Promote with kubectl argo rollouts promote "+name)
	c.hpa(g, where, name, "Rollout")
}
