package convert

import (
	"fmt"
	"strings"

	"github.com/Allan-Nava/nomad2k8s/internal/nomad"
	"github.com/Allan-Nava/nomad2k8s/internal/yaml"
)

// Spreads (NK-11). Nomad's spread is a scheduling preference over the values of a node
// attribute; Kubernetes' topologySpreadConstraints keep pods even over the values of a node
// label. So each spread on an attribute that has a label becomes one constraint with
// whenUnsatisfiable: ScheduleAnyway (a preference, like Nomad's) and maxSkew 1. Nomad's target
// percentages have no equivalent: topology spread is even, and the report says so.
//
// A job over several datacenters is, in a cluster, a workload over several zones: it gets the
// zone spread too, approximated. A system job (a DaemonSet) runs on every node and gets none.

// spreadKey is the node label for a spread attribute, and whether that label is Kubernetes'
// own (exact) or one someone has to put on the nodes.
func spreadKey(attr string) (key string, exact bool) {
	switch attr {
	case "${node.datacenter}":
		return "topology.kubernetes.io/zone", false // a datacenter is not a zone: approximated
	case "${attr.unique.hostname}", "${node.unique.name}", "${node.unique.id}":
		return "kubernetes.io/hostname", true
	case "${node.class}":
		return "node-class", false
	}
	if strings.HasPrefix(attr, "${meta.") && strings.HasSuffix(attr, "}") {
		k := strings.TrimSuffix(strings.TrimPrefix(attr, "${meta."), "}")
		if labelValue.MatchString(k) {
			return k, false
		}
	}
	return "", false
}

func (c *converter) spreads(g *nomad.TaskGroup, where string) yaml.List {
	if c.job.Type == "system" {
		if dcs := c.realDatacenters(); len(dcs) > 0 {
			c.note(Approximated, fmt.Sprintf("job %q", c.job.Name), "datacenters "+strings.Join(dcs, ", "),
				"a DaemonSet runs on every node of the cluster: restrict it with a nodeSelector if the cluster holds more than these data centres")
		}
		return nil
	}
	var out yaml.List
	seen := map[string]bool{}
	add := func(key string) {
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, yaml.M(
			"maxSkew", 1,
			"topologyKey", key,
			"whenUnsatisfiable", "ScheduleAnyway",
			"labelSelector", yaml.M("matchLabels", c.selector(g)),
		))
	}
	type origin struct {
		where string
		s     nomad.Spread
	}
	var all []origin
	for _, s := range c.job.Spreads {
		all = append(all, origin{fmt.Sprintf("job %q", c.job.Name), s})
	}
	for _, s := range g.Spreads {
		all = append(all, origin{where, s})
	}
	for _, o := range all {
		what := "spread on " + o.s.Attribute
		key, exact := spreadKey(o.s.Attribute)
		if key == "" {
			c.note(NotTranslated, o.where, what,
				"no node label carries this attribute: label the nodes with it, then a topologySpreadConstraint on that label")
			continue
		}
		add(key)
		switch {
		case o.s.Attribute == "${node.datacenter}":
			c.note(Approximated, o.where, what+" as topology.kubernetes.io/zone",
				"assumes one cluster across zones that stand for the data centres; with a cluster per data centre, deploy to each instead")
		case !exact:
			c.note(Approximated, o.where, fmt.Sprintf("%s as the node label %s", what, key),
				fmt.Sprintf("label the nodes: kubectl label node <name> %s=<value>", key))
		}
		if len(o.s.SpreadTarget) > 0 {
			var targets []string
			for _, t := range o.s.SpreadTarget {
				targets = append(targets, fmt.Sprintf("%s=%d%%", t.Value, t.Percent))
			}
			c.note(Approximated, o.where, fmt.Sprintf("%s targets %s", what, strings.Join(targets, ", ")),
				"topology spread keeps pods even (maxSkew); uneven shares need a Deployment per zone with its own replicas")
		}
	}

	dcs := c.realDatacenters()
	switch {
	case len(dcs) > 1:
		if !seen["topology.kubernetes.io/zone"] {
			add("topology.kubernetes.io/zone")
		}
		c.note(Approximated, fmt.Sprintf("job %q", c.job.Name), "datacenters "+strings.Join(dcs, ", ")+" as an even spread across zones",
			"assumes one cluster across zones that stand for the data centres; with a cluster per data centre, deploy to each instead")
	case len(dcs) == 1:
		c.note(Approximated, fmt.Sprintf("job %q", c.job.Name), "datacenter "+dcs[0],
			"the cluster is the data centre: nothing to write")
	}
	return out
}

// realDatacenters is the job's datacenters, without the "*" wildcard.
func (c *converter) realDatacenters() []string {
	var out []string
	for _, d := range c.job.Datacenters {
		if d != "*" && d != "" {
			out = append(out, d)
		}
	}
	return out
}
