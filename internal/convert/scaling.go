package convert

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Allan-Nava/nomad2k8s/internal/nomad"
	"github.com/Allan-Nava/nomad2k8s/internal/yaml"
)

// Scaling (NK-12). A group's scaling block is read by the Nomad Autoscaler; its checks name a
// source plugin, a query and a strategy. The ones Kubernetes' own HorizontalPodAutoscaler can do
// are nomad-apm checks on average CPU or memory with a target-value strategy: the HPA's resource
// utilization is a percentage of the request, and the request nomad2k8s writes is Nomad's own
// allocation, so the target keeps its number. Every other check (Prometheus, Datadog…) needs an
// external or custom metric, so it is reported with KEDA or prometheus-adapter.

// block is one HCL block decoded to JSON: its label and its body.
type block struct {
	name string
	body map[string]any
}

// blocks reads the HCL-in-JSON shapes: {"name": {…}} maps, [{"name": [{…}]}] lists, or mixes.
func blocks(v any) []block {
	var out []block
	switch x := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys) // a map has no order of its own
		for _, k := range keys {
			if b := first(x[k]); b != nil {
				out = append(out, block{k, b})
			}
		}
	case []any:
		for _, e := range x {
			out = append(out, blocks(e)...)
		}
	}
	return out
}

// first is the body of a block that may be wrapped in a list.
func first(v any) map[string]any {
	switch x := v.(type) {
	case map[string]any:
		return x
	case []any:
		for _, e := range x {
			if m, ok := e.(map[string]any); ok {
				return m
			}
		}
	}
	return nil
}

// scalar is a value that may be wrapped in a list.
func scalarValue(v any) any {
	if l, ok := v.([]any); ok && len(l) > 0 {
		return l[0]
	}
	return v
}

func (c *converter) hpa(g *nomad.TaskGroup, where, name, kind string) {
	s := g.Scaling
	if s == nil {
		return
	}
	if s.Enabled != nil && !*s.Enabled {
		c.note(Approximated, where, fmt.Sprintf("scaling disabled (min %d, max %d): no HorizontalPodAutoscaler written", s.Min, s.Max),
			"the Deployment keeps its replicas; write an HPA when the policy is turned on")
		return
	}

	var metrics yaml.List
	for _, chk := range blocks(s.Policy["check"]) {
		cw := fmt.Sprintf("%s, scaling check %q", where, chk.name)
		source, _ := scalarValue(chk.body["source"]).(string)
		query, _ := scalarValue(chk.body["query"]).(string)
		target, hasTarget := 0.0, false
		for _, st := range blocks(chk.body["strategy"]) {
			if st.name == "target-value" {
				if t, ok := scalarValue(st.body["target"]).(float64); ok {
					target, hasTarget = t, true
				}
			}
		}
		resource := ""
		q := strings.ToLower(query)
		switch {
		case source != "nomad-apm":
		case strings.HasPrefix(q, "avg_cpu"), strings.HasPrefix(q, "max_cpu"):
			resource = "cpu"
		case strings.HasPrefix(q, "avg_memory"), strings.HasPrefix(q, "max_memory"):
			resource = "memory"
		}
		if resource == "" || !hasTarget {
			c.note(NotTranslated, cw, fmt.Sprintf("source %q, query %q", source, query),
				"an HPA scales on CPU and memory by itself; other metrics need KEDA (a scaler per source, Prometheus included) or prometheus-adapter with an External or Pods metric")
			continue
		}
		if strings.HasPrefix(q, "max_") {
			c.note(Approximated, cw, "query "+query+" (the busiest allocation)",
				"an HPA averages over the pods: the maximum has no Resource metric")
		}
		metrics = append(metrics, yaml.M("type", "Resource", "resource", yaml.M(
			"name", resource,
			"target", yaml.M("type", "Utilization", "averageUtilization", int(target+0.5)),
		)))
	}
	if len(metrics) == 0 {
		c.note(NotTranslated, where, "scaling block without a CPU or memory check: no HorizontalPodAutoscaler written",
			"an HPA with no metric never scales; see the checks above")
		return
	}

	apiVersion := "apps/v1"
	if kind == "Rollout" {
		apiVersion = "argoproj.io/v1alpha1"
	}
	spec := yaml.M("scaleTargetRef", yaml.M("apiVersion", apiVersion, "kind", kind, "name", name))
	if s.Min > 0 {
		spec.Set("minReplicas", s.Min)
	}
	max := s.Max
	if max < s.Min {
		max = s.Min
	}
	spec.Set("maxReplicas", max)
	spec.Set("metrics", metrics)
	if cd, ok := scalarValue(s.Policy["cooldown"]).(string); ok && cd != "" {
		if d, err := time.ParseDuration(cd); err == nil && d > 0 {
			spec.Set("behavior", yaml.M("scaleDown", yaml.M("stabilizationWindowSeconds", int(d.Seconds()))))
			c.note(Approximated, where, "scaling cooldown "+cd+" as a scale-down stabilization window",
				"Nomad waits after any action; the HPA's window only holds back scaling down")
		}
	}
	c.objs = append(c.objs, yaml.M("apiVersion", "autoscaling/v2", "kind", "HorizontalPodAutoscaler",
		"metadata", c.metadata(name, g), "spec", spec))
}
