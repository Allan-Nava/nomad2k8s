package convert

import (
	"fmt"
	"sort"
	"strings"

	"github.com/Allan-Nava/nomad2k8s/internal/nomad"
	"github.com/Allan-Nava/nomad2k8s/internal/yaml"
)

// Volumes (NK-13). A CSI volume that belongs to one allocation — per_alloc, or a single-node
// access mode — is, in Kubernetes, a disk per pod: the group becomes a StatefulSet and the
// volume a volumeClaimTemplate. A CSI volume shared across allocations (multi-node) is one
// PersistentVolumeClaim, mounted by every pod. A host volume stays in the report: hostPath is a
// security decision, not a translation.
//
// Two things the job cannot say. The size lives in the Nomad volume's own spec, but a claim
// must have one: --volume-size sets it, otherwise 1Gi is written as a placeholder and reported
// (the one value the tool writes on its own, because the schema requires one). And the data in
// the Nomad volume is not moved: the report says so for every CSI volume.

type volKind int

const (
	volHost     volKind = iota // reported
	volTemplate                // a volumeClaimTemplate of a StatefulSet
	volClaim                   // a PersistentVolumeClaim of its own
)

type volPlan struct {
	kind volKind
	v    nomad.Volume
}

const placeholderSize = "1Gi"

// planVolumes decides how each of a group's volumes is written.
func (c *converter) planVolumes(g *nomad.TaskGroup) map[string]volPlan {
	plan := map[string]volPlan{}
	for name, v := range g.Volumes {
		switch {
		case v.Type != "csi":
			plan[name] = volPlan{volHost, v}
		case c.job.Type == "service" && (v.PerAlloc || strings.HasPrefix(v.AccessMode, "single-node") || v.AccessMode == ""):
			plan[name] = volPlan{volTemplate, v}
		default:
			plan[name] = volPlan{volClaim, v}
		}
	}
	return plan
}

func accessMode(v nomad.Volume) string {
	switch v.AccessMode {
	case "multi-node-reader-only":
		return "ReadOnlyMany"
	case "multi-node-single-writer", "multi-node-multi-writer":
		return "ReadWriteMany"
	}
	return "ReadWriteOnce" // single-node-writer, single-node-reader-only, unset
}

// claimSpec is the spec of a claim for a volume, with its size.
func (c *converter) claimSpec(where, name string, v nomad.Volume) *yaml.Map {
	size := c.opts.VolumeSizes[name]
	if size == "" {
		size = placeholderSize
		c.note(Approximated, where, fmt.Sprintf("volume %q: size %s is a placeholder", name, placeholderSize),
			fmt.Sprintf("the job does not hold the size (the Nomad volume %q does): pass --volume-size %s=<size>", v.Source, name))
	}
	spec := yaml.M("accessModes", yaml.L(accessMode(v)),
		"resources", yaml.M("requests", yaml.M("storage", size)))
	if v.AttachmentMode == "block-device" {
		spec.Set("volumeMode", "Block")
		c.note(Approximated, where, fmt.Sprintf("volume %q is a block device", name),
			"volumeMode: Block, attached with volumeDevices rather than volumeMounts: adjust the container")
	}
	return spec
}

// volumes writes the group's shared claims and returns the pod volumes that mount them; it
// reports host volumes and, for every CSI volume, that its data is not moved.
func (c *converter) volumes(g *nomad.TaskGroup, where, workload string) yaml.List {
	names := make([]string, 0, len(c.vols))
	for n := range c.vols {
		names = append(names, n)
	}
	sort.Strings(names)
	var out yaml.List
	for _, n := range names {
		p := c.vols[n]
		vw := fmt.Sprintf("%s, volume %q", where, n)
		if p.kind == volHost {
			c.note(NotTranslated, where, fmt.Sprintf("host volume %q (source %q)", n, p.v.Source),
				"a hostPath volume opens the node to the pod: a security decision, so it is not written for you; a PersistentVolume with a local or network driver is the usual answer")
			continue
		}
		c.note(NotTranslated, vw, fmt.Sprintf("the data in the Nomad CSI volume %q is not moved", p.v.Source),
			"copy it into the new claim (a restore from backup, or a pod that mounts both), or bind a PersistentVolume to the same disk")
		if p.kind != volClaim {
			continue
		}
		claim := dnsName(workload, n)
		c.objs = append(c.objs, yaml.M("apiVersion", "v1", "kind", "PersistentVolumeClaim",
			"metadata", c.metadata(claim, g), "spec", c.claimSpec(vw, n, p.v)))
		pvc := yaml.M("claimName", claim)
		if p.v.ReadOnly {
			pvc.Set("readOnly", true)
		}
		out = append(out, yaml.M("name", dnsName(n), "persistentVolumeClaim", pvc))
		if accessMode(p.v) == "ReadWriteOnce" && c.job.Type == "system" {
			c.note(Approximated, vw, "a single-node volume on a DaemonSet",
				"ReadWriteOnce attaches to one node: the DaemonSet's pods on the other nodes will not start")
		}
	}
	return out
}

// statefulSet writes a service group with per-pod volumes.
func (c *converter) statefulSet(g *nomad.TaskGroup, where, name string, count int, u *nomad.Update, tmpl *yaml.Map) {
	serviceName := name
	if len(g.Services) > 0 {
		serviceName = dnsName(g.Services[0].Name)
	}
	spec := yaml.M("serviceName", serviceName, "replicas", count,
		"selector", yaml.M("matchLabels", c.selector(g)))
	if u != nil {
		if s := nomad.Seconds(u.MinHealthyTime); s > 0 {
			spec.Set("minReadySeconds", s)
		}
		if u.Canary > 0 {
			c.note(NotTranslated, where, fmt.Sprintf("canary = %d", u.Canary),
				"a StatefulSet has no canary: rollingUpdate.partition updates the highest ordinals first and holds the rest")
		}
		if u.AutoRevert {
			c.note(NotTranslated, where, "auto_revert", "a StatefulSet does not roll back by itself: kubectl rollout undo")
		}
	}
	spec.Set("template", tmpl)
	names := make([]string, 0, len(c.vols))
	for n, p := range c.vols {
		if p.kind == volTemplate {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	var templates yaml.List
	for _, n := range names {
		templates = append(templates, yaml.M("metadata", yaml.M("name", dnsName(n)),
			"spec", c.claimSpec(fmt.Sprintf("%s, volume %q", where, n), n, c.vols[n].v)))
	}
	spec.Set("volumeClaimTemplates", templates)
	c.objs = append(c.objs, yaml.M("apiVersion", "apps/v1", "kind", "StatefulSet",
		"metadata", c.metadata(name, g), "spec", spec))
	c.hpa(g, where, name, "StatefulSet")
}
