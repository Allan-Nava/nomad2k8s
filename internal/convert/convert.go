// Package convert turns a Nomad job into Kubernetes manifests, and says what it could not
// translate.
//
// The report is the point. A conversion that silently drops a canary, a Vault template or a
// placement constraint produces manifests that apply cleanly and behave differently, which is
// worse than no conversion. So every field that has no Kubernetes equivalent, or only an
// approximate one, becomes a Note with where it was, what happened and what to do instead.
//
// The mapping, in short:
//
//	job type service         Deployment per group (+ a Service per Consul service)
//	job type system          DaemonSet per group
//	job type batch           Job per group, or CronJob when periodic
//	group count              replicas
//	task, docker or podman   container; prestart → init container; prestart sidecar →
//	                         native sidecar (init container with restartPolicy Always)
//	network ports            containerPort (to, or the reserved value), NOMAD_PORT_<label> env
//	service check            readinessProbe (a Consul check gates traffic); with
//	                         check_restart also a livenessProbe
//	resources                memory request/limit; CPU MHz as millicores, reported
//	update                   rolling update: max_parallel → maxSurge, min_healthy_time →
//	                         minReadySeconds, healthy_deadline → progressDeadlineSeconds
//	template, static         ConfigMap mounted where Nomad renders it (/local, /secrets)
//	template reading Vault   by --secret-store, an ExternalSecret (ESO): env templates through
//	(KV)                     envFrom, files mounted at the same path (NK-15)
//	update with canary       by --canary rollout, an Argo Rollout: canary/count as setWeight, a
//	                         pause (or min_healthy_time with auto_promote), auto_revert as
//	                         progressDeadlineAbort (NK-14)
//	csi volume, per alloc    StatefulSet with a volumeClaimTemplate per volume (NK-13)
//	or single-node access
//	csi volume, multi-node   a PersistentVolumeClaim, mounted by the Deployment
//	scaling (nomad-apm)      HorizontalPodAutoscaler: avg_cpu / avg_memory target-value →
//	                         Resource utilization, min/max, cooldown → scale-down window (NK-12)
//	spread, datacenters      topologySpreadConstraints, ScheduleAnyway: datacenter → zone,
//	                         hostname → kubernetes.io/hostname, node.class/meta.* → a label (NK-11)
//	constraint, equality     nodeSelector: kernel → kubernetes.io/os, cpu.arch →
//	                         kubernetes.io/arch, node.class and meta.* → a node label (NK-9)
package convert

import (
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/Allan-Nava/nomad2k8s/internal/nomad"
	"github.com/Allan-Nava/nomad2k8s/internal/yaml"
)

// Level says how much of a field made it into the manifests.
type Level string

const (
	// NotTranslated: nothing in the manifests does this; a person has to decide.
	NotTranslated Level = "not translated"
	// Approximated: something does, with an assumption or a difference worth knowing.
	Approximated Level = "approximated"
)

// Note is one field the conversion could not carry over as it was.
type Note struct {
	Level Level
	Where string // e.g. group "api", task "api"
	What  string
	Hint  string // what to do in Kubernetes
}

// Result is the manifests and the report.
type Result struct {
	Objects []*yaml.Map
	Notes   []Note
}

const managedBy = "nomad2k8s"

// Options are the choices a job cannot make for the cluster.
type Options struct {
	// IngressClass is the ingressClassName of the Ingresses written from Traefik tags; empty
	// leaves it unset (the cluster's default class), and the report says so.
	IngressClass string
	// Route is what Traefik router tags become: "ingress" (default) or "httproute".
	Route string
	// Gateway is the parent of the HTTPRoutes, "namespace/name" or "name".
	Gateway string
	// SecretStore is the ClusterSecretStore of the External Secrets Operator that Vault templates
	// read from; empty leaves them reported (NK-15).
	SecretStore string
	// Canary is what a canary update becomes: "" reports it, "rollout" writes an Argo Rollout.
	Canary string
	// VolumeSizes is the storage request of a CSI volume's claim, by the job's volume name: the
	// job does not hold it (the Nomad volume's own spec does).
	VolumeSizes map[string]string
}

type converter struct {
	opts  Options
	job   *nomad.Job
	notes []Note
	objs  []*yaml.Map
	// hostNet is set by a task whose docker config asks for the host network.
	hostNet bool
	// seen keeps a job-level note from repeating once per group.
	seen map[string]bool
	// vols is how the current group's volumes are written (NK-13).
	vols map[string]volPlan
	// secretVols are the pod volumes of the current group's ExternalSecret files (NK-15).
	secretVols yaml.List
}

func (c *converter) note(l Level, where, what, hint string) {
	key := string(l) + "\x00" + where + "\x00" + what
	if c.seen[key] {
		return
	}
	if c.seen == nil {
		c.seen = map[string]bool{}
	}
	c.seen[key] = true
	c.notes = append(c.notes, Note{l, where, what, hint})
}

// Convert converts a job.
func Convert(job *nomad.Job) Result { return ConvertWith(job, Options{}) }

// ConvertWith converts a job with the cluster's choices.
func ConvertWith(job *nomad.Job, opts Options) Result {
	c := &converter{job: job, opts: opts}
	c.jobNotes()
	for i := range job.TaskGroups {
		c.group(&job.TaskGroups[i])
	}
	// Not translated first: those are the ones that change behaviour.
	sort.SliceStable(c.notes, func(i, j int) bool {
		return c.notes[i].Level == NotTranslated && c.notes[j].Level != NotTranslated
	})
	return Result{Objects: c.objs, Notes: c.notes}
}

func (c *converter) jobNotes() {
	j := c.job
	where := fmt.Sprintf("job %q", j.Name)
	if len(j.Affinities) > 0 {
		c.note(NotTranslated, where, "affinities", "nodeAffinity with preferredDuringSchedulingIgnoredDuringExecution")
	}
	if j.Type == "sysbatch" {
		c.note(NotTranslated, where, "type sysbatch (a batch run on every node)",
			"no built-in kind: a DaemonSet whose pod exits is restarted; use a Job per node with nodeName, or a tool like a CronJob that fans out")
	}
}

var labelValue = regexp.MustCompile(`^([A-Za-z0-9]([-A-Za-z0-9_.]{0,61}[A-Za-z0-9])?)$`)

// placement turns a constraint into a nodeSelector entry when it is an equality on an attribute
// with a node label (NK-9), and reports it otherwise. The kernel and the CPU architecture are
// Kubernetes' own labels, so they translate exactly; a node class or a meta value becomes a label
// that someone has to put on the nodes, which the note says.
func (c *converter) placement(where string, k nomad.Constraint, sel *yaml.Map) {
	what := "constraint " + strings.TrimSpace(k.String())
	switch k.Operand {
	case "distinct_hosts":
		c.note(NotTranslated, where, what,
			"podAntiAffinity, requiredDuringSchedulingIgnoredDuringExecution, on topologyKey kubernetes.io/hostname")
		return
	case "distinct_property":
		c.note(NotTranslated, where, what, "topologySpreadConstraints on the node label that holds the property")
		return
	case "=", "==", "is":
	default:
		c.note(NotTranslated, where, what,
			"a nodeSelector only says equal: use nodeAffinity (In, NotIn, Exists, Gt, Lt) on a node label, or label the nodes that qualify")
		return
	}

	var key string
	exact := false
	switch {
	case k.LTarget == "${attr.kernel.name}":
		key, exact = "kubernetes.io/os", true
	case k.LTarget == "${attr.cpu.arch}":
		key, exact = "kubernetes.io/arch", true
	case k.LTarget == "${node.class}":
		key = "node-class"
	case strings.HasPrefix(k.LTarget, "${meta.") && strings.HasSuffix(k.LTarget, "}"):
		key = strings.TrimSuffix(strings.TrimPrefix(k.LTarget, "${meta."), "}")
	}
	if key == "" || !labelValue.MatchString(k.RTarget) || (!exact && !labelValue.MatchString(key)) {
		c.note(NotTranslated, where, what,
			"nodeSelector or nodeAffinity on a node label that carries the same fact; Nomad's node attributes have no labels of their own")
		return
	}
	if have, ok := sel.Get(key); ok {
		if have != k.RTarget {
			c.note(NotTranslated, where, fmt.Sprintf("%s: conflict, the pod already selects %s=%v", what, key, have),
				"two constraints want different values of the same label: no node satisfies both; keep one")
		}
		return
	}
	sel.Set(key, k.RTarget)
	if !exact {
		c.note(Approximated, where, fmt.Sprintf("%s as nodeSelector %s=%s", what, key, k.RTarget),
			fmt.Sprintf("label the nodes that qualify: kubectl label node <name> %s=%s", key, k.RTarget))
	}
}

var invalid = regexp.MustCompile(`[^a-z0-9-]+`)

// dnsName makes a valid Kubernetes object name (RFC 1123 label, 63 characters).
func dnsName(parts ...string) string {
	var kept []string
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	s := invalid.ReplaceAllString(strings.ToLower(strings.Join(kept, "-")), "-")
	s = strings.Trim(s, "-")
	if len(s) > 63 {
		s = strings.TrimRight(s[:63], "-")
	}
	return s
}

func (c *converter) labels(g *nomad.TaskGroup) *yaml.Map {
	return yaml.M(
		"app.kubernetes.io/name", dnsName(c.job.Name),
		"app.kubernetes.io/component", dnsName(g.Name),
		"app.kubernetes.io/managed-by", managedBy,
	)
}

func (c *converter) selector(g *nomad.TaskGroup) *yaml.Map {
	return yaml.M(
		"app.kubernetes.io/name", dnsName(c.job.Name),
		"app.kubernetes.io/component", dnsName(g.Name),
	)
}

func (c *converter) metadata(name string, g *nomad.TaskGroup) *yaml.Map {
	md := yaml.M("name", name)
	if c.job.Namespace != "" && c.job.Namespace != "default" {
		md.Set("namespace", dnsName(c.job.Namespace))
	}
	md.Set("labels", c.labels(g))
	if len(c.job.Meta) > 0 {
		ann := yaml.M()
		keys := make([]string, 0, len(c.job.Meta))
		for k := range c.job.Meta {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			ann.Set("nomad.meta/"+k, c.job.Meta[k])
		}
		md.Set("annotations", ann)
	}
	return md
}

// port is a group port as the pod sees it.
type port struct {
	label  string
	number int // 0: dynamic without `to`, no fixed number
}

func (c *converter) group(g *nomad.TaskGroup) {
	where := fmt.Sprintf("group %q", g.Name)
	name := dnsName(c.job.Name, g.Name)
	if dnsName(c.job.Name) == dnsName(g.Name) {
		name = dnsName(c.job.Name)
	}

	// Placement: the job's constraints, the group's, and its tasks' all constrain the pod.
	sel := yaml.M()
	for _, k := range c.job.Constraints {
		c.placement(fmt.Sprintf("job %q", c.job.Name), k, sel)
	}
	for _, k := range g.Constraints {
		c.placement(where, k, sel)
	}
	for _, t := range g.Tasks {
		for _, k := range t.Constraints {
			c.placement(fmt.Sprintf("%s, task %q", where, t.Name), k, sel)
		}
	}

	// Ports.
	ports := map[string]port{}
	var order []string
	hostNetwork := false
	for _, n := range g.Networks {
		if n.Mode == "host" {
			hostNetwork = true
		}
		for _, p := range n.ReservedPorts {
			num := p.To
			if num <= 0 {
				num = p.Value
			}
			ports[p.Label] = port{p.Label, num}
			order = append(order, p.Label)
		}
		for _, p := range n.DynamicPorts {
			ports[p.Label] = port{p.Label, max(p.To, 0)}
			order = append(order, p.Label)
			if p.To <= 0 {
				c.note(NotTranslated, where, fmt.Sprintf("dynamic port %q has no `to`: no fixed number inside the task", p.Label),
					fmt.Sprintf("give it `to = <port>` in the job, or pick the containerPort by hand; the task reads NOMAD_PORT_%s", p.Label))
			}
		}
	}

	c.hostNet = false
	c.vols = c.planVolumes(g)
	stateful := false
	for _, v := range c.vols {
		stateful = stateful || v.kind == volTemplate
	}
	pod := c.podSpec(g, where, name, ports, order)
	if pod == nil {
		return
	}
	if sel.Len() > 0 {
		pod.Set("nodeSelector", sel)
	}
	if spread := c.spreads(g, where); len(spread) > 0 {
		pod.Set("topologySpreadConstraints", spread)
	}
	if hostNetwork || c.hostNet {
		pod.Set("hostNetwork", true)
	}
	tmpl := yaml.M("metadata", yaml.M("labels", c.labels(g)), "spec", pod)

	count := 1
	if g.Count != nil {
		count = *g.Count
	}
	if g.Scaling != nil && c.job.Type != "service" {
		c.note(NotTranslated, where, "scaling on a "+c.job.Type+" job",
			"a HorizontalPodAutoscaler scales a Deployment or a StatefulSet; a batch or system workload has nothing to scale")
	}
	update := g.Update
	if update == nil {
		update = c.job.Update
	}

	switch {
	case c.job.Type == "service" && stateful:
		c.statefulSet(g, where, name, count, update, tmpl)
	case c.job.Type == "service" && c.opts.Canary == "rollout" && update != nil && update.Canary > 0:
		c.rollout(g, where, name, count, update, tmpl)
	case c.job.Type == "service":
		spec := yaml.M("replicas", count, "selector", yaml.M("matchLabels", c.selector(g)))
		c.deploymentStrategy(where, spec, update)
		spec.Set("template", tmpl)
		c.objs = append(c.objs, yaml.M("apiVersion", "apps/v1", "kind", "Deployment",
			"metadata", c.metadata(name, g), "spec", spec))
		c.hpa(g, where, name, "Deployment")
	case c.job.Type == "system":
		spec := yaml.M("selector", yaml.M("matchLabels", c.selector(g)))
		if update != nil && update.MaxParallel != nil && *update.MaxParallel > 0 {
			spec.Set("updateStrategy", yaml.M("type", "RollingUpdate",
				"rollingUpdate", yaml.M("maxUnavailable", *update.MaxParallel)))
		}
		spec.Set("template", tmpl)
		c.objs = append(c.objs, yaml.M("apiVersion", "apps/v1", "kind", "DaemonSet",
			"metadata", c.metadata(name, g), "spec", spec))
	case c.job.Type == "batch":
		pod.Set("restartPolicy", "Never")
		jobSpec := yaml.M("template", tmpl)
		if count > 1 {
			jobSpec.Set("parallelism", count)
			jobSpec.Set("completions", count)
		}
		if p := c.job.Periodic; p != nil && (p.Enabled == nil || *p.Enabled) {
			spec := yaml.M("schedule", p.Spec)
			if p.TimeZone != "" {
				spec.Set("timeZone", p.TimeZone)
			}
			if p.ProhibitOverlap {
				spec.Set("concurrencyPolicy", "Forbid")
			}
			spec.Set("jobTemplate", yaml.M("spec", jobSpec))
			c.objs = append(c.objs, yaml.M("apiVersion", "batch/v1", "kind", "CronJob",
				"metadata", c.metadata(name, g), "spec", spec))
		} else {
			c.objs = append(c.objs, yaml.M("apiVersion", "batch/v1", "kind", "Job",
				"metadata", c.metadata(name, g), "spec", jobSpec))
		}
	default:
		return
	}

	// Services: group level and task level alike are a Service selecting the pod.
	var svcs []nomad.Service
	svcs = append(svcs, g.Services...)
	for _, t := range g.Tasks {
		svcs = append(svcs, t.Services...)
	}
	for _, s := range svcs {
		c.service(g, where, s, ports)
	}
}

func (c *converter) deploymentStrategy(where string, spec *yaml.Map, u *nomad.Update) {
	if u == nil {
		return
	}
	if u.MaxParallel != nil && *u.MaxParallel > 0 {
		spec.Set("strategy", yaml.M("type", "RollingUpdate",
			"rollingUpdate", yaml.M("maxSurge", *u.MaxParallel, "maxUnavailable", 0)))
	}
	if s := nomad.Seconds(u.MinHealthyTime); s > 0 {
		spec.Set("minReadySeconds", s)
	}
	if s := nomad.Seconds(u.HealthyDeadline); s > 0 {
		spec.Set("progressDeadlineSeconds", s)
	}
	if u.Canary > 0 {
		c.note(NotTranslated, where, fmt.Sprintf("canary = %d", u.Canary),
			"a Deployment has no canary: nomad2k8s --canary rollout writes a Rollout for Argo Rollouts instead; Flagger is the other way")
	}
	if u.AutoRevert {
		c.note(NotTranslated, where, "auto_revert",
			"a Deployment stops at progressDeadlineSeconds but does not roll back by itself: with --canary rollout, the Rollout aborts at the deadline; otherwise kubectl rollout undo")
	}
}

func (c *converter) service(g *nomad.TaskGroup, where string, s nomad.Service, ports map[string]port) {
	name := dnsName(s.Name)
	w := fmt.Sprintf("%s, service %q", where, s.Name)
	routers, rest := c.traefik(w, s.Tags)
	if len(rest) > 0 {
		c.note(NotTranslated, w, "tags "+strings.Join(rest, ", "),
			"routing tags of another router (Fabio) become an Ingress or an HTTPRoute; other tags are labels or annotations")
	}
	if len(s.Connect) > 0 && string(s.Connect) != "null" {
		c.note(NotTranslated, w, "Consul Connect (service mesh)",
			"a service mesh in the cluster (Istio, Linkerd, or Consul on Kubernetes) and its sidecar injection")
	}
	p, ok := ports[s.PortLabel]
	if s.PortLabel == "" || !ok || p.number == 0 {
		if s.PortLabel != "" {
			c.note(NotTranslated, w, fmt.Sprintf("service on port %q without a fixed number: no Service written", s.PortLabel),
				"fix the port number, then a Service selecting the pod")
		}
		return
	}
	c.objs = append(c.objs, yaml.M("apiVersion", "v1", "kind", "Service",
		"metadata", c.metadata(name, g),
		"spec", yaml.M(
			"selector", c.selector(g),
			"ports", yaml.L(yaml.M("name", dnsName(p.label), "port", p.number, "targetPort", dnsName(p.label))),
		)))
	if len(routers) > 0 {
		if c.opts.Route == "httproute" {
			c.httpRoutes(g, w, name, p, routers)
		} else {
			c.ingress(g, w, name, p, routers)
		}
	}
}

// podSpec builds the pod from the group's tasks; nil when no task can be a container.
func (c *converter) podSpec(g *nomad.TaskGroup, where, name string, ports map[string]port, order []string) *yaml.Map {
	var main, inits yaml.List
	var configMaps yaml.List
	c.secretVols = nil
	for i := range g.Tasks {
		t := &g.Tasks[i]
		tw := fmt.Sprintf("%s, task %q", where, t.Name)
		ctr, cm := c.container(g, t, tw, name, ports, order)
		if ctr == nil {
			continue
		}
		if cm != nil {
			c.objs = append(c.objs, cm)
			md, _ := cm.Get("metadata")
			n, _ := md.(*yaml.Map).Get("name")
			configMaps = append(configMaps, yaml.M("name", dnsName(t.Name)+"-templates",
				"configMap", yaml.M("name", n)))
		}
		switch {
		case t.Lifecycle != nil && t.Lifecycle.Hook == "prestart" && t.Lifecycle.Sidecar:
			ctr.Set("restartPolicy", "Always") // a native sidecar (Kubernetes 1.29+)
			inits = append(inits, ctr)
		case t.Lifecycle != nil && t.Lifecycle.Hook == "prestart":
			inits = append(inits, ctr)
		case t.Lifecycle != nil:
			c.note(NotTranslated, tw, "lifecycle hook "+t.Lifecycle.Hook,
				"poststart: a postStart handler or a sidecar; poststop: a preStop handler or a Job after the workload")
			main = append(main, ctr)
		default:
			main = append(main, ctr)
		}
	}
	if len(main) == 0 {
		c.note(NotTranslated, where, "no task could become the main container: no workload written", "")
		return nil
	}
	pod := yaml.M()
	if len(inits) > 0 {
		pod.Set("initContainers", inits)
	}
	pod.Set("containers", main)
	podVolumes := configMaps
	podVolumes = append(podVolumes, c.secretVols...)
	podVolumes = append(podVolumes, c.volumes(g, where, name)...)
	if len(podVolumes) > 0 {
		pod.Set("volumes", podVolumes)
	}
	if len(g.RestartPolicy) > 0 && string(g.RestartPolicy) != "null" && c.job.Type != "batch" {
		c.note(Approximated, where, "restart policy",
			"a pod's containers restart with exponential back-off (CrashLoopBackOff); attempts and interval have no equivalent")
	}
	return pod
}

var nomadVar = regexp.MustCompile(`\$\{([^}]+)\}`)

// container turns a task into a container, and its static templates into a ConfigMap.
func (c *converter) container(g *nomad.TaskGroup, t *nomad.Task, where, workload string, ports map[string]port, order []string) (*yaml.Map, *yaml.Map) {
	if t.Driver != "docker" && t.Driver != "podman" {
		c.note(NotTranslated, where, fmt.Sprintf("driver %q: not a container image", t.Driver),
			"build an image for it (exec, raw_exec and java run a binary on the node), then add it as a container")
		return nil, nil
	}
	image, _ := t.Config["image"].(string)
	ctr := yaml.M("name", dnsName(t.Name), "image", image)

	// Command and args: docker's entrypoint (list) or command (string) is the container command.
	if ep := stringList(t.Config["entrypoint"]); len(ep) > 0 {
		ctr.Set("command", ep)
	} else if cmd, ok := t.Config["command"].(string); ok && cmd != "" {
		ctr.Set("command", yaml.L(cmd))
	}
	if args := stringList(t.Config["args"]); len(args) > 0 {
		ctr.Set("args", args)
	}

	// Ports: the ones the docker config names, else, for the first main task, all of them.
	taskPorts := stringList(t.Config["ports"])
	var labels []string
	for _, l := range taskPorts {
		labels = append(labels, l.(string))
	}
	if len(labels) == 0 && t.Lifecycle == nil && isFirstMain(g, t) {
		labels = order
	}
	var cports yaml.List
	env := yaml.L()
	var envFrom yaml.List
	for _, l := range labels {
		p, ok := ports[l]
		if !ok || p.number == 0 {
			continue
		}
		cports = append(cports, yaml.M("name", dnsName(l), "containerPort", p.number))
		env = append(env, yaml.M("name", "NOMAD_PORT_"+l, "value", fmt.Sprint(p.number)))
	}
	if len(cports) > 0 {
		ctr.Set("ports", cports)
	}

	// Env, in a stable order; Nomad interpolation has no value here except known ports.
	keys := make([]string, 0, len(t.Env))
	for k := range t.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := t.Env[k]
		unknown := ""
		v = nomadVar.ReplaceAllStringFunc(v, func(m string) string {
			ref := strings.TrimSuffix(strings.TrimPrefix(m, "${"), "}")
			if l, ok := strings.CutPrefix(ref, "NOMAD_PORT_"); ok {
				if p, ok := ports[l]; ok && p.number > 0 {
					return fmt.Sprint(p.number)
				}
			}
			unknown = ref
			return m
		})
		if unknown != "" {
			c.note(NotTranslated, where, fmt.Sprintf("env %s = %q uses ${%s}", k, t.Env[k], unknown),
				"Nomad runtime variables have no value in Kubernetes: a Service DNS name for an upstream, the downward API for node and pod fields")
			continue
		}
		env = append(env, yaml.M("name", k, "value", v))
	}

	// Templates.
	cmData := yaml.M()
	var mounts yaml.List
	for _, tp := range t.Templates {
		dest := tp.DestPath
		switch {
		case tp.SourcePath != "" && tp.EmbeddedTmpl == "":
			c.note(NotTranslated, where, fmt.Sprintf("template from file %q to %q", tp.SourcePath, dest),
				"put the file's content in a ConfigMap")
		case strings.Contains(tp.EmbeddedTmpl, "{{"):
			if strings.Contains(tp.EmbeddedTmpl, "secret ") && c.opts.SecretStore != "" {
				if es, ok := c.externalSecret(g, where, workload, t.Name, tp); ok {
					if es.env {
						envFrom = append(envFrom, yaml.M("secretRef", yaml.M("name", es.name)))
					} else {
						vol := dnsName(es.name)
						c.secretVols = append(c.secretVols, yaml.M("name", vol, "secret", yaml.M("secretName", es.name)))
						mounts = append(mounts, yaml.M("name", vol,
							"mountPath", "/"+strings.TrimPrefix(path.Clean(dest), "/"), "subPath", es.file, "readOnly", true))
					}
					break
				}
			}
			hint := "render it at deploy time (Helm, Kustomize) or in an init container"
			switch {
			case strings.Contains(tp.EmbeddedTmpl, "secret ") && c.opts.SecretStore == "":
				hint = "a Vault read: nomad2k8s --secret-store <ClusterSecretStore> writes an ExternalSecret for the External Secrets Operator, mounted at the same path"
			case strings.Contains(tp.EmbeddedTmpl, "secret "):
				hint = "a Vault read nomad2k8s cannot turn into an ExternalSecret: a dynamic secret (…/creds/…) needs ESO's VaultDynamicSecret generator; other template logic needs rewriting by hand"
			case strings.Contains(tp.EmbeddedTmpl, "service ") || strings.Contains(tp.EmbeddedTmpl, "key "):
				hint = "a Consul read: a Service DNS name for services, a ConfigMap for keys"
			}
			c.note(NotTranslated, where, fmt.Sprintf("template %q is rendered by consul-template", dest), hint)
		case tp.Envvars:
			for _, line := range strings.Split(tp.EmbeddedTmpl, "\n") {
				if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok && k != "" && !strings.HasPrefix(k, "#") {
					env = append(env, yaml.M("name", k, "value", v))
				}
			}
		default:
			key := path.Base(dest)
			cmData.Set(key, tp.EmbeddedTmpl)
			mounts = append(mounts, yaml.M("name", dnsName(t.Name)+"-templates",
				"mountPath", "/"+strings.TrimPrefix(path.Clean(dest), "/"), "subPath", key))
			if tp.ChangeMode == "restart" || tp.ChangeMode == "signal" {
				c.note(Approximated, where, fmt.Sprintf("template %q change_mode %s", dest, tp.ChangeMode),
					"a changed ConfigMap does not restart the pod: roll it (kubectl rollout restart), or use a reloader")
			}
		}
	}
	if len(env) > 0 {
		ctr.Set("env", env)
	}
	if len(envFrom) > 0 {
		ctr.Set("envFrom", envFrom)
	}

	if len(t.Vault) > 0 && string(t.Vault) != "null" {
		if c.opts.SecretStore != "" {
			c.note(Approximated, where, "vault stanza: the task's Vault token is replaced by the ClusterSecretStore "+c.opts.SecretStore,
				"the store authenticates to Vault (Kubernetes auth) with its own policy: give it the task's policies")
		} else {
			c.note(NotTranslated, where, "vault stanza (a Vault token in the task)",
				"External Secrets Operator (nomad2k8s --secret-store) or the Vault Agent Injector, with Kubernetes auth in Vault")
		}
	}
	if len(t.Artifacts) > 0 {
		c.note(NotTranslated, where, "artifact downloads", "bake them into the image, or fetch them in an init container")
	}
	for _, vm := range t.VolumeMounts {
		if p, ok := c.vols[vm.Volume]; ok && p.kind != volHost {
			m := yaml.M("name", dnsName(vm.Volume), "mountPath", vm.Destination)
			if vm.ReadOnly || p.v.ReadOnly {
				m.Set("readOnly", true)
			}
			mounts = append(mounts, m)
			continue
		}
		c.note(NotTranslated, where, fmt.Sprintf("volume mount %q at %s", vm.Volume, vm.Destination), "see the group's volume")
	}
	if v, ok := t.Config["network_mode"].(string); ok && v == "host" {
		c.hostNet = true // the pod's hostNetwork: in Kubernetes it is per pod, not per container
	}
	if priv, _ := t.Config["privileged"].(bool); priv {
		ctr.Set("securityContext", yaml.M("privileged", true))
		c.note(Approximated, where, "privileged container", "kept as securityContext.privileged; Pod Security admission may refuse it")
	}
	for _, k := range sortedKeys(t.Config) {
		switch k {
		case "image", "args", "command", "entrypoint", "ports", "network_mode", "privileged":
		default:
			c.note(NotTranslated, where, fmt.Sprintf("docker option %q", k), dockerHint(k))
		}
	}

	if r := t.Resources; r != nil {
		req, lim := yaml.M(), yaml.M()
		switch {
		case r.Cores > 0:
			req.Set("cpu", fmt.Sprint(r.Cores))
		case r.CPU > 0:
			req.Set("cpu", millicores(r.CPU))
			c.note(Approximated, where, fmt.Sprintf("cpu = %d MHz as %s", r.CPU, millicores(r.CPU)),
				"Nomad counts MHz, Kubernetes cores: this assumes 1000 MHz is one core. Nomad CPU is a share, not a cap, so no CPU limit is set")
		}
		if r.MemoryMB > 0 {
			req.Set("memory", fmt.Sprintf("%dMi", r.MemoryMB))
			maxMB := r.MemoryMB
			if r.MemoryMaxMB > r.MemoryMB {
				maxMB = r.MemoryMaxMB
			}
			lim.Set("memory", fmt.Sprintf("%dMi", maxMB))
		}
		res := yaml.M()
		if req.Len() > 0 {
			res.Set("requests", req)
		}
		if lim.Len() > 0 {
			res.Set("limits", lim)
		}
		if res.Len() > 0 {
			ctr.Set("resources", res)
		}
	}

	// Probes from the group's service checks, on the container that exposes the port.
	c.probes(g, t, where, ctr, labels)

	if len(mounts) > 0 {
		ctr.Set("volumeMounts", mounts)
	}
	var cm *yaml.Map
	if cmData.Len() > 0 {
		cm = yaml.M("apiVersion", "v1", "kind", "ConfigMap",
			"metadata", c.metadata(dnsName(workload, t.Name, "templates"), g),
			"data", cmData)
	}
	return ctr, cm
}

func (c *converter) probes(g *nomad.TaskGroup, t *nomad.Task, where string, ctr *yaml.Map, labels []string) {
	own := map[string]bool{}
	for _, l := range labels {
		own[l] = true
	}
	var svcs []nomad.Service
	svcs = append(svcs, g.Services...)
	svcs = append(svcs, t.Services...)
	for _, s := range svcs {
		for _, ch := range s.Checks {
			portLabel := ch.PortLabel
			if portLabel == "" {
				portLabel = s.PortLabel
			}
			if ch.Type != "script" && !own[portLabel] {
				continue
			}
			if _, done := ctr.Get("readinessProbe"); done {
				c.note(Approximated, where, fmt.Sprintf("check %q of service %q", ch.Name, s.Name),
					"a container has one readiness probe: the first check is used")
				continue
			}
			probe := yaml.M()
			switch ch.Type {
			case "http":
				p := ch.Path
				if p == "" {
					p = "/"
				}
				get := yaml.M("path", p, "port", dnsName(portLabel))
				if strings.EqualFold(ch.Protocol, "https") {
					get.Set("scheme", "HTTPS")
				}
				probe.Set("httpGet", get)
			case "tcp":
				probe.Set("tcpSocket", yaml.M("port", dnsName(portLabel)))
			case "grpc":
				probe.Set("grpc", yaml.M("port", 0)) // filled below with the number
				c.note(Approximated, where, "grpc check", "a grpc probe needs the port number and the standard health service")
			case "script":
				cmd := yaml.L(ch.Command)
				for _, a := range ch.Args {
					cmd = append(cmd, a)
				}
				probe.Set("exec", yaml.M("command", cmd))
			default:
				c.note(NotTranslated, where, fmt.Sprintf("check type %q", ch.Type), "")
				continue
			}
			if s := nomad.Seconds(ch.Interval); s > 0 {
				probe.Set("periodSeconds", s)
			}
			if s := nomad.Seconds(ch.Timeout); s > 0 {
				probe.Set("timeoutSeconds", s)
			}
			ctr.Set("readinessProbe", probe)
			if ch.CheckRestart != nil && ch.CheckRestart.Limit > 0 {
				live := yaml.M()
				for _, k := range probe.Keys() {
					v, _ := probe.Get(k)
					live.Set(k, v)
				}
				live.Set("failureThreshold", ch.CheckRestart.Limit)
				if s := nomad.Seconds(ch.CheckRestart.Grace); s > 0 {
					live.Set("initialDelaySeconds", s)
				}
				ctr.Set("livenessProbe", live)
			}
		}
	}
}

func isFirstMain(g *nomad.TaskGroup, t *nomad.Task) bool {
	for i := range g.Tasks {
		if g.Tasks[i].Lifecycle == nil {
			return &g.Tasks[i] == t
		}
	}
	return false
}

func millicores(mhz int) string {
	if mhz%1000 == 0 {
		return fmt.Sprint(mhz / 1000)
	}
	return fmt.Sprintf("%dm", mhz)
}

func stringList(v any) yaml.List {
	switch x := v.(type) {
	case []any:
		out := yaml.List{}
		for _, e := range x {
			out = append(out, fmt.Sprint(e))
		}
		return out
	case string:
		if x != "" {
			return yaml.L(x)
		}
	}
	return nil
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func dockerHint(k string) string {
	switch k {
	case "volumes", "mount", "mounts":
		return "volumes and volumeMounts on the pod; host paths are a security decision"
	case "auth", "auth_soft_fail":
		return "imagePullSecrets with a registry credential Secret"
	case "labels":
		return "pod labels or annotations"
	case "cap_add", "cap_drop":
		return "securityContext.capabilities"
	case "logging":
		return "the cluster's log collector reads stdout"
	case "dns_servers", "dns_search_domains":
		return "dnsConfig on the pod"
	}
	return "check whether the pod spec has an equivalent"
}
