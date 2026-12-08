package convert

import (
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/Allan-Nava/nomad2k8s/internal/nomad"
	"github.com/Allan-Nava/nomad2k8s/internal/yaml"
)

func load(t *testing.T, name string) Result {
	t.Helper()
	f, err := os.Open("../../testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	job, err := nomad.Parse(f)
	if err != nil {
		t.Fatal(err)
	}
	return Convert(job)
}

// get walks a dotted path: "spec.template.spec.containers.0.image".
func get(t *testing.T, m *yaml.Map, path string) any {
	t.Helper()
	var cur any = m
	for _, part := range strings.Split(path, ".") {
		switch c := cur.(type) {
		case *yaml.Map:
			v, ok := c.Get(part)
			if !ok {
				t.Fatalf("%s: no %q", path, part)
			}
			cur = v
		case yaml.List:
			i, err := strconv.Atoi(part)
			if err != nil || i >= len(c) {
				t.Fatalf("%s: bad index %q (len %d)", path, part, len(c))
			}
			cur = c[i]
		default:
			t.Fatalf("%s: %q is under a scalar", path, part)
		}
	}
	return cur
}

func has(m *yaml.Map, path string) bool {
	var cur any = m
	for _, part := range strings.Split(path, ".") {
		switch c := cur.(type) {
		case *yaml.Map:
			v, ok := c.Get(part)
			if !ok {
				return false
			}
			cur = v
		case yaml.List:
			i, err := strconv.Atoi(part)
			if err != nil || i >= len(c) {
				return false
			}
			cur = c[i]
		default:
			return false
		}
	}
	return true
}

func find(t *testing.T, r Result, kind, name string) *yaml.Map {
	t.Helper()
	for _, o := range r.Objects {
		k, _ := o.Get("kind")
		md, _ := o.Get("metadata")
		n, _ := md.(*yaml.Map).Get("name")
		if k == kind && n == name {
			return o
		}
	}
	t.Fatalf("no %s %s among %d objects", kind, name, len(r.Objects))
	return nil
}

func noteAbout(r Result, level Level, words ...string) bool {
	for _, n := range r.Notes {
		if n.Level != level {
			continue
		}
		text := strings.ToLower(n.Where + " " + n.What + " " + n.Hint)
		all := true
		for _, w := range words {
			if !strings.Contains(text, strings.ToLower(w)) {
				all = false
			}
		}
		if all {
			return true
		}
	}
	return false
}

func TestServiceJobBecomesADeploymentAndAService(t *testing.T) {
	r := load(t, "web.json")
	d := find(t, r, "Deployment", "web-api")

	if get(t, d, "metadata.namespace") != "shop" {
		t.Error("the job's namespace is the manifests' namespace")
	}
	if get(t, d, "spec.replicas") != 3 {
		t.Error("group count is replicas")
	}
	sel := get(t, d, "spec.selector.matchLabels").(*yaml.Map)
	tmplLabels := get(t, d, "spec.template.metadata.labels").(*yaml.Map)
	for _, k := range sel.Keys() {
		a, _ := sel.Get(k)
		b, _ := tmplLabels.Get(k)
		if a != b {
			t.Errorf("selector label %s=%v not on the pod template (%v)", k, a, b)
		}
	}

	c := "spec.template.spec.containers.0."
	if get(t, d, c+"name") != "api" || get(t, d, c+"image") != "registry.example/shop/api:1.4.2" {
		t.Error("the main task is the first container")
	}
	if args := get(t, d, c+"args").(yaml.List); len(args) != 3 || args[2] != ":8080" {
		t.Errorf("args %v", args)
	}
	// The dynamic port with `to` is the container port; the one without is a guess, and said so.
	if get(t, d, c+"ports.0.name") != "http" || get(t, d, c+"ports.0.containerPort") != 8080 {
		t.Error("port http is containerPort 8080")
	}
	if !noteAbout(r, NotTranslated, "metrics", "port") {
		t.Error("a dynamic port without `to` has no fixed number: it must be reported")
	}

	// Memory: MemoryMB is the request, MemoryMaxMB the limit. CPU MHz is a conversion, reported.
	if get(t, d, c+"resources.requests.memory") != "256Mi" || get(t, d, c+"resources.limits.memory") != "512Mi" {
		t.Error("memory requests 256Mi, limits 512Mi")
	}
	if get(t, d, c+"resources.requests.cpu") != "500m" {
		t.Errorf("cpu request %v", get(t, d, c+"resources.requests.cpu"))
	}
	if !noteAbout(r, Approximated, "cpu", "mhz") {
		t.Error("CPU in MHz to millicores is an assumption: it must be reported")
	}

	// A Consul check gates traffic, which is readiness, not liveness.
	if get(t, d, c+"readinessProbe.httpGet.path") != "/health" || get(t, d, c+"readinessProbe.httpGet.port") != "http" {
		t.Error("the http check is the readiness probe on the named port")
	}
	if get(t, d, c+"readinessProbe.periodSeconds") != 10 || get(t, d, c+"readinessProbe.timeoutSeconds") != 2 {
		t.Error("interval and timeout carried over in seconds")
	}
	if has(d, c+"livenessProbe") {
		t.Error("no check_restart, no liveness probe")
	}

	// Env: plain values carried; a Nomad runtime variable reported.
	envs := get(t, d, c+"env").(yaml.List)
	found := false
	for _, e := range envs {
		if n, _ := e.(*yaml.Map).Get("name"); n == "LOG_LEVEL" {
			found = true
		}
	}
	if !found {
		t.Error("LOG_LEVEL is in env")
	}
	// The task read its port from NOMAD_PORT_http; with the port fixed, it keeps working.
	portEnv := false
	for _, e := range envs {
		m := e.(*yaml.Map)
		if n, _ := m.Get("name"); n == "NOMAD_PORT_http" {
			v, _ := m.Get("value")
			portEnv = v == "8080"
		}
	}
	if !portEnv {
		t.Error("NOMAD_PORT_http=8080 in env, as Nomad would have set it")
	}
	if !noteAbout(r, NotTranslated, "NOMAD_UPSTREAM_ADDR_db") {
		t.Error("a Nomad runtime variable has no Kubernetes value: report it")
	}

	// Lifecycle: prestart becomes an init container; a prestart sidecar a native sidecar.
	if get(t, d, "spec.template.spec.initContainers.0.name") != "migrate" {
		t.Error("the prestart task is an init container")
	}
	// promtail uses the exec driver: no image, so it is not translated at all.
	if !noteAbout(r, NotTranslated, "promtail", "exec") {
		t.Error("a non-docker task is reported, not invented")
	}

	// Update stanza.
	if get(t, d, "spec.strategy.rollingUpdate.maxSurge") != 1 || get(t, d, "spec.strategy.rollingUpdate.maxUnavailable") != 0 {
		t.Error("max_parallel 1 is maxSurge 1, maxUnavailable 0")
	}
	if get(t, d, "spec.minReadySeconds") != 10 || get(t, d, "spec.progressDeadlineSeconds") != 300 {
		t.Error("min_healthy_time and healthy_deadline in seconds")
	}
	if !noteAbout(r, NotTranslated, "canary", "argo rollouts") {
		t.Error("canary has no Deployment equivalent: report it with the way to get it")
	}
	if !noteAbout(r, NotTranslated, "auto_revert") {
		t.Error("auto_revert has no Deployment equivalent: report it")
	}

	// Templates: a static one becomes a ConfigMap mounted where Nomad wrote it; a Vault one is reported.
	cm := find(t, r, "ConfigMap", "web-api-api-templates")
	data := get(t, cm, "data").(*yaml.Map)
	if v, _ := data.Get("app.conf"); v != "level = info\nformat = json\n" {
		t.Error("the static template's content is in the ConfigMap")
	}
	if !noteAbout(r, NotTranslated, "secrets/db.env", "external secrets") {
		t.Error("a template that reads Vault is reported, with the Kubernetes way")
	}
	if !noteAbout(r, NotTranslated, "vault") {
		t.Error("the vault stanza is reported")
	}

	// Constraints and datacenters: scheduling, reported.
	// NK-9: a constraint on the kernel is the well-known os label, exactly: no note.
	if !has(d, "spec.template.spec.nodeSelector") {
		t.Fatal("no nodeSelector")
	}
	if os, _ := get(t, d, "spec.template.spec.nodeSelector").(*yaml.Map).Get("kubernetes.io/os"); os != "linux" {
		t.Error("${attr.kernel.name} = linux is nodeSelector kubernetes.io/os: linux")
	}
	if noteAbout(r, NotTranslated, "constraint", "kernel.name") {
		t.Error("a translated constraint is not reported as untranslated")
	}
	// NK-11: two datacenters become an even spread across zones, approximated.
	tsc := get(t, d, "spec.template.spec.topologySpreadConstraints.0").(*yaml.Map)
	if k, _ := tsc.Get("topologyKey"); k != "topology.kubernetes.io/zone" {
		t.Errorf("datacenters dc1, dc2 spread on zones, got %v", k)
	}
	if !noteAbout(r, Approximated, "datacenters", "zone") {
		t.Error("datacenters as zones is an assumption: reported")
	}

	svc := find(t, r, "Service", "web-api")
	if get(t, svc, "spec.ports.0.port") != 8080 || get(t, svc, "spec.ports.0.targetPort") != "http" {
		t.Error("the Consul service is a Service on the named port")
	}
	// NK-10: the Traefik router is an Ingress; its middleware is reported.
	ing := find(t, r, "Ingress", "web-api")
	if get(t, ing, "spec.rules.0.host") != "shop.example.com" || get(t, ing, "spec.rules.0.http.paths.0.path") != "/api" {
		t.Error("the router's host and path are the Ingress rule")
	}
	if !noteAbout(r, NotTranslated, "middlewares", "ratelimit@file") {
		t.Error("the middleware is reported")
	}
}

func TestPeriodicBatchBecomesACronJob(t *testing.T) {
	r := load(t, "report.json")
	cj := find(t, r, "CronJob", "report-nightly")
	if get(t, cj, "spec.schedule") != "0 3 * * *" || get(t, cj, "spec.timeZone") != "Europe/Rome" {
		t.Error("schedule and time zone")
	}
	if get(t, cj, "spec.concurrencyPolicy") != "Forbid" {
		t.Error("prohibit_overlap is concurrencyPolicy Forbid")
	}
	c := "spec.jobTemplate.spec.template.spec."
	if get(t, cj, c+"restartPolicy") != "Never" {
		t.Error("a job's pod does not restart in place")
	}
	if cmd := get(t, cj, c+"containers.0.command").(yaml.List); cmd[0] != "/report" {
		t.Errorf("docker command is the container command: %v", cmd)
	}
	if get(t, cj, c+"containers.0.resources.requests.cpu") != "1" {
		t.Errorf("1000 MHz is 1 core: %v", get(t, cj, c+"containers.0.resources.requests.cpu"))
	}
}

func TestSystemJobBecomesADaemonSet(t *testing.T) {
	r := load(t, "agent.json")
	ds := find(t, r, "DaemonSet", "node-exporter-exporter")
	if get(t, ds, "spec.template.spec.hostNetwork") != true {
		t.Error("network_mode host is hostNetwork")
	}
	if get(t, ds, "spec.template.spec.containers.0.ports.0.containerPort") != 9100 {
		t.Error("a reserved port keeps its number")
	}
	if !noteAbout(r, NotTranslated, "volume", "proc") {
		t.Error("a host volume is reported: hostPath is a security decision, not a translation")
	}
	if has(ds, "spec.replicas") {
		t.Error("a DaemonSet has no replicas")
	}
}

func TestEveryObjectHasTheToolsLabels(t *testing.T) {
	for _, f := range []string{"web.json", "report.json", "agent.json"} {
		for _, o := range load(t, f).Objects {
			labels := get(t, o, "metadata.labels").(*yaml.Map)
			if v, _ := labels.Get("app.kubernetes.io/managed-by"); v != "nomad2k8s" {
				t.Errorf("%s: managed-by label missing", f)
			}
		}
	}
}

func convertJSON(t *testing.T, js string) Result {
	t.Helper()
	job, err := nomad.Parse(strings.NewReader(js))
	if err != nil {
		t.Fatal(err)
	}
	return Convert(job)
}

// NK-9: constraints on well-known attributes become a nodeSelector; the rest stays in the report.
func TestConstraintsBecomeANodeSelector(t *testing.T) {
	r := convertJSON(t, `{"ID": "batchy", "Constraints": [{"LTarget": "${attr.kernel.name}", "RTarget": "linux", "Operand": "="}],
	  "TaskGroups": [{"Name": "g",
	    "Constraints": [
	      {"LTarget": "${attr.cpu.arch}", "RTarget": "arm64", "Operand": "=="},
	      {"LTarget": "${node.class}", "RTarget": "gpu", "Operand": "="},
	      {"LTarget": "${meta.rack}", "RTarget": "r1", "Operand": "is"},
	      {"LTarget": "${attr.os.version}", "RTarget": ">= 22.04", "Operand": "version"},
	      {"Operand": "distinct_hosts", "RTarget": "true"}
	    ],
	    "Tasks": [{"Name": "t", "Driver": "docker", "Config": {"image": "app:1"},
	      "Constraints": [{"LTarget": "${node.unique.name}", "RTarget": "^web-", "Operand": "regexp"}]}]}]}`)
	d := find(t, r, "Deployment", "batchy-g")
	sel := get(t, d, "spec.template.spec.nodeSelector").(*yaml.Map)
	want := map[string]string{
		"kubernetes.io/os":   "linux",
		"kubernetes.io/arch": "arm64",
		"node-class":         "gpu",
		"rack":               "r1",
	}
	for k, v := range want {
		if got, _ := sel.Get(k); got != v {
			t.Errorf("nodeSelector %s = %v, want %s", k, got, v)
		}
	}
	if sel.Len() != len(want) {
		t.Errorf("nodeSelector has %v, want only %v", sel.Keys(), want)
	}
	// os and arch are Kubernetes' own labels: exact. A node class or meta value needs the label
	// on the nodes, which nothing does for you: approximated, saying which label.
	if noteAbout(r, Approximated, "kernel.name") || noteAbout(r, Approximated, "cpu.arch") {
		t.Error("os and arch translate exactly: no note")
	}
	if !noteAbout(r, Approximated, "node.class", "node-class=gpu") {
		t.Error("node.class: label the nodes node-class=gpu")
	}
	if !noteAbout(r, Approximated, "meta.rack", "rack=r1") {
		t.Error("meta.rack: label the nodes rack=r1")
	}
	// What a nodeSelector cannot say stays in the report.
	for _, w := range []string{"os.version", "distinct_hosts", "node.unique.name"} {
		if !noteAbout(r, NotTranslated, w) {
			t.Errorf("%s: no equality on a node label, must be reported", w)
		}
	}
	if !noteAbout(r, NotTranslated, "distinct_hosts", "podAntiAffinity") {
		t.Error("distinct_hosts has a precise hint: podAntiAffinity on the hostname")
	}
}

// Two constraints that want the same label with different values cannot both hold.
func TestConflictingConstraintsAreReported(t *testing.T) {
	r := convertJSON(t, `{"ID": "x", "Constraints": [{"LTarget": "${attr.cpu.arch}", "RTarget": "amd64", "Operand": "="}],
	  "TaskGroups": [{"Name": "g", "Constraints": [{"LTarget": "${attr.cpu.arch}", "RTarget": "arm64", "Operand": "="}],
	    "Tasks": [{"Name": "t", "Driver": "docker", "Config": {"image": "app:1"}}]}]}`)
	d := find(t, r, "Deployment", "x-g")
	if !has(d, "spec.template.spec.nodeSelector") {
		t.Fatal("no nodeSelector")
	}
	if arch, _ := get(t, d, "spec.template.spec.nodeSelector").(*yaml.Map).Get("kubernetes.io/arch"); arch != "amd64" {
		t.Error("the first constraint (the job's) is kept")
	}
	if !noteAbout(r, NotTranslated, "conflict", "arm64") {
		t.Error("the conflicting one is reported")
	}
}

// A job whose service carries Traefik's router tags, as Consul catalog routing writes them.
const routed = `{"ID": "shop", "TaskGroups": [{"Name": "web", "Count": 2,
  "Networks": [{"DynamicPorts": [{"Label": "http", "To": 8080}]}],
  "Services": [{"Name": "shop-web", "PortLabel": "http", "Tags": [
    "traefik.enable=true",
    "traefik.http.routers.shop.rule=Host(` + "`shop.example.com`" + `) && PathPrefix(` + "`/api`" + `)",
    "traefik.http.routers.shop.entrypoints=websecure",
    "traefik.http.routers.shop.tls=true",
    "traefik.http.routers.shop.tls.certresolver=le",
    "traefik.http.routers.shop.middlewares=auth@file",
    "traefik.http.routers.health.rule=Host(` + "`shop.example.com`" + `) && Path(` + "`/healthz`" + `)",
    "traefik.http.routers.admin.rule=Host(` + "`admin.example.com`" + `) || HostRegexp(` + "`{x:.+}.example.com`" + `)",
    "traefik.http.services.shop.loadbalancer.server.port=8080",
    "version=1.4"
  ]}],
  "Tasks": [{"Name": "web", "Driver": "docker", "Config": {"image": "shop:1", "ports": ["http"]}}]}]}`

func convertWith(t *testing.T, js string, o Options) Result {
	t.Helper()
	job, err := nomad.Parse(strings.NewReader(js))
	if err != nil {
		t.Fatal(err)
	}
	return ConvertWith(job, o)
}

// NK-10: Traefik router tags become an Ingress for the service.
func TestTraefikRoutersBecomeAnIngress(t *testing.T) {
	r := convertWith(t, routed, Options{IngressClass: "traefik"})
	ing := find(t, r, "Ingress", "shop-web")
	if get(t, ing, "apiVersion") != "networking.k8s.io/v1" || get(t, ing, "spec.ingressClassName") != "traefik" {
		t.Error("networking.k8s.io/v1, with the class given")
	}
	// One rule per host; shop.example.com has two paths, from two routers.
	if get(t, ing, "spec.rules.0.host") != "shop.example.com" {
		t.Error("first host")
	}
	p := "spec.rules.0.http.paths."
	if get(t, ing, p+"0.path") != "/api" || get(t, ing, p+"0.pathType") != "Prefix" {
		t.Error("PathPrefix is a Prefix path")
	}
	if get(t, ing, p+"1.path") != "/healthz" || get(t, ing, p+"1.pathType") != "Exact" {
		t.Error("Path is an Exact path")
	}
	if get(t, ing, p+"0.backend.service.name") != "shop-web" || get(t, ing, p+"0.backend.service.port.name") != "http" {
		t.Error("the backend is the Service on the named port")
	}
	if has(ing, "spec.rules.1") {
		t.Error("the admin router has an `||`: not translated, so no rule for admin.example.com")
	}
	// TLS: the hosts of the tls routers, a Secret to provide.
	if get(t, ing, "spec.tls.0.hosts.0") != "shop.example.com" || get(t, ing, "spec.tls.0.secretName") != "shop-web-tls" {
		t.Error("tls for shop.example.com in shop-web-tls")
	}
	if !noteAbout(r, Approximated, "tls", "shop-web-tls", "cert-manager") {
		t.Error("the certificate is not translated: say which Secret and how to get it")
	}
	if !noteAbout(r, NotTranslated, "middlewares", "auth@file") {
		t.Error("middlewares are reported")
	}
	if !noteAbout(r, NotTranslated, "admin", "||") {
		t.Error("a rule with `||` or a regexp matcher is reported")
	}
	// Consumed tags are not reported again; the rest are.
	if noteAbout(r, NotTranslated, "traefik.enable") || noteAbout(r, NotTranslated, "entrypoints=websecure") {
		t.Error("enable and the standard entrypoints are consumed, not reported")
	}
	if !noteAbout(r, NotTranslated, "version=1.4") {
		t.Error("a tag that is not Traefik's is still reported")
	}
}

func TestIngressWithoutAClassSaysSo(t *testing.T) {
	r := convertWith(t, routed, Options{})
	ing := find(t, r, "Ingress", "shop-web")
	if has(ing, "spec.ingressClassName") {
		t.Error("no class given: none invented")
	}
	if !noteAbout(r, Approximated, "ingressClassName", "--ingress-class") {
		t.Error("the missing class is reported with the flag that sets it")
	}
}

// By flag, a Gateway API HTTPRoute instead of an Ingress.
func TestTraefikRoutersBecomeAnHTTPRoute(t *testing.T) {
	r := convertWith(t, routed, Options{Route: "httproute", Gateway: "infra/public"})
	rt := find(t, r, "HTTPRoute", "shop-web")
	if get(t, rt, "apiVersion") != "gateway.networking.k8s.io/v1" {
		t.Error("gateway.networking.k8s.io/v1")
	}
	if get(t, rt, "spec.parentRefs.0.name") != "public" || get(t, rt, "spec.parentRefs.0.namespace") != "infra" {
		t.Error("the parent gateway")
	}
	if get(t, rt, "spec.hostnames.0") != "shop.example.com" {
		t.Error("hostnames")
	}
	if get(t, rt, "spec.rules.0.matches.0.path.type") != "PathPrefix" || get(t, rt, "spec.rules.0.matches.0.path.value") != "/api" {
		t.Error("the prefix match")
	}
	if get(t, rt, "spec.rules.0.backendRefs.0.name") != "shop-web" || get(t, rt, "spec.rules.0.backendRefs.0.port") != 8080 {
		t.Error("backendRefs take a port number")
	}
	for _, o := range r.Objects {
		if k, _ := o.Get("kind"); k == "Ingress" {
			t.Error("no Ingress when HTTPRoute is asked")
		}
	}
}

// NK-11: spread blocks become topologySpreadConstraints.
func TestSpreadsBecomeTopologySpreadConstraints(t *testing.T) {
	r := convertJSON(t, `{"ID": "s", "Datacenters": ["dc1"],
	  "Spreads": [{"Attribute": "${node.datacenter}", "Weight": 100,
	               "SpreadTarget": [{"Value": "dc1", "Percent": 70}, {"Value": "dc2", "Percent": 30}]}],
	  "TaskGroups": [{"Name": "g", "Count": 4,
	    "Spreads": [{"Attribute": "${attr.unique.hostname}"}, {"Attribute": "${meta.rack}"}, {"Attribute": "${attr.cpu.numcores}"}],
	    "Tasks": [{"Name": "t", "Driver": "docker", "Config": {"image": "app:1"}}]}]}`)
	d := find(t, r, "Deployment", "s-g")
	tscs := get(t, d, "spec.template.spec.topologySpreadConstraints").(yaml.List)
	keys := []string{}
	for _, x := range tscs {
		m := x.(*yaml.Map)
		k, _ := m.Get("topologyKey")
		keys = append(keys, k.(string))
		if w, _ := m.Get("whenUnsatisfiable"); w != "ScheduleAnyway" {
			t.Errorf("%v: Nomad's spread is a preference: ScheduleAnyway", k)
		}
		if s, _ := m.Get("maxSkew"); s != 1 {
			t.Errorf("%v: maxSkew 1", k)
		}
		sel, _ := m.Get("labelSelector")
		ml, _ := sel.(*yaml.Map).Get("matchLabels")
		if c, _ := ml.(*yaml.Map).Get("app.kubernetes.io/component"); c != "g" {
			t.Errorf("%v: the selector picks the group's own pods", k)
		}
	}
	want := []string{"topology.kubernetes.io/zone", "kubernetes.io/hostname", "rack"}
	if strings.Join(keys, ",") != strings.Join(want, ",") {
		t.Errorf("topology keys %v, want %v", keys, want)
	}
	if !noteAbout(r, Approximated, "spread", "70") {
		t.Error("target percentages have no equivalent: reported")
	}
	if !noteAbout(r, Approximated, "meta.rack", "rack") {
		t.Error("a meta spread needs the label on the nodes: reported")
	}
	if !noteAbout(r, NotTranslated, "cpu.numcores") {
		t.Error("an attribute with no node label is reported")
	}
	// One datacenter is the cluster itself: no spread of its own, and said so once.
	if noteAbout(r, NotTranslated, "datacenters") {
		t.Error("a single datacenter is not untranslated")
	}
}

func TestSystemJobsGetNoSpread(t *testing.T) {
	r := convertJSON(t, `{"ID": "agent", "Type": "system", "Datacenters": ["dc1", "dc2"],
	  "TaskGroups": [{"Name": "g", "Tasks": [{"Name": "t", "Driver": "docker", "Config": {"image": "a:1"}}]}]}`)
	ds := find(t, r, "DaemonSet", "agent-g")
	if has(ds, "spec.template.spec.topologySpreadConstraints") {
		t.Error("a DaemonSet runs on every node: no spread")
	}
}

// NK-12: a group's scaling block becomes a HorizontalPodAutoscaler.
func TestScalingBecomesAnHPA(t *testing.T) {
	// The policy as HCL blocks decode to JSON: lists of single-key maps.
	r := convertJSON(t, `{"ID": "api", "TaskGroups": [{"Name": "web", "Count": 3,
	  "Scaling": {"Enabled": true, "Min": 2, "Max": 10, "Policy": {
	    "cooldown": "2m",
	    "check": [
	      {"cpu": [{"source": "nomad-apm", "query": "avg_cpu", "strategy": [{"target-value": [{"target": 70}]}]}]},
	      {"mem": [{"source": "nomad-apm", "query": "avg_memory", "strategy": [{"target-value": [{"target": 80}]}]}]},
	      {"rps": [{"source": "prometheus", "query": "sum(rate(http_requests_total[1m]))", "strategy": [{"target-value": [{"target": 100}]}]}]}
	    ]}},
	  "Tasks": [{"Name": "t", "Driver": "docker", "Config": {"image": "app:1"}, "Resources": {"CPU": 500, "MemoryMB": 256}}]}]}`)
	hpa := find(t, r, "HorizontalPodAutoscaler", "api-web")
	if get(t, hpa, "apiVersion") != "autoscaling/v2" {
		t.Error("autoscaling/v2")
	}
	if get(t, hpa, "spec.scaleTargetRef.kind") != "Deployment" || get(t, hpa, "spec.scaleTargetRef.name") != "api-web" {
		t.Error("it scales the group's Deployment")
	}
	if get(t, hpa, "spec.minReplicas") != 2 || get(t, hpa, "spec.maxReplicas") != 10 {
		t.Error("min and max")
	}
	m := "spec.metrics."
	if get(t, hpa, m+"0.resource.name") != "cpu" || get(t, hpa, m+"0.resource.target.averageUtilization") != 70 {
		t.Error("avg_cpu at 70% is cpu utilization 70")
	}
	if get(t, hpa, m+"1.resource.name") != "memory" || get(t, hpa, m+"1.resource.target.averageUtilization") != 80 {
		t.Error("avg_memory at 80% is memory utilization 80")
	}
	if has(hpa, m+"2") {
		t.Error("the prometheus check is not a resource metric")
	}
	if get(t, hpa, "spec.behavior.scaleDown.stabilizationWindowSeconds") != 120 {
		t.Error("cooldown 2m as a 120 s scale-down window")
	}
	if !noteAbout(r, Approximated, "cooldown") {
		t.Error("cooldown is approximated")
	}
	if !noteAbout(r, NotTranslated, "rps", "prometheus", "KEDA") {
		t.Error("a prometheus check is reported, with KEDA or prometheus-adapter")
	}
	if noteAbout(r, NotTranslated, "scaling policy") {
		t.Error("a translated scaling block is not reported as a whole")
	}
}

// The same policy as nested maps, the other shape the JSON can take.
func TestScalingPolicyAsMaps(t *testing.T) {
	r := convertJSON(t, `{"ID": "api", "TaskGroups": [{"Name": "web",
	  "Scaling": {"Min": 1, "Max": 4, "Policy": {"check": {"cpu": {"source": "nomad-apm", "query": "avg_cpu-allocated",
	    "strategy": {"target-value": {"target": 65}}}}}},
	  "Tasks": [{"Name": "t", "Driver": "docker", "Config": {"image": "app:1"}}]}]}`)
	hpa := find(t, r, "HorizontalPodAutoscaler", "api-web")
	if get(t, hpa, "spec.metrics.0.resource.target.averageUtilization") != 65 {
		t.Error("avg_cpu-allocated at 65 is cpu utilization 65")
	}
}

func TestScalingThatCannotBeAnHPA(t *testing.T) {
	disabled := convertJSON(t, `{"ID": "a", "TaskGroups": [{"Name": "g", "Scaling": {"Enabled": false, "Min": 1, "Max": 3},
	  "Tasks": [{"Name": "t", "Driver": "docker", "Config": {"image": "app:1"}}]}]}`)
	for _, o := range disabled.Objects {
		if k, _ := o.Get("kind"); k == "HorizontalPodAutoscaler" {
			t.Error("a disabled scaling block writes no HPA")
		}
	}
	if !noteAbout(disabled, Approximated, "disabled") {
		t.Error("a disabled block is said, not dropped")
	}
	// No check the HPA understands: min and max alone would make an HPA that never scales.
	none := convertJSON(t, `{"ID": "a", "TaskGroups": [{"Name": "g", "Scaling": {"Min": 1, "Max": 3,
	  "Policy": {"check": [{"q": [{"source": "datadog", "query": "x"}]}]}},
	  "Tasks": [{"Name": "t", "Driver": "docker", "Config": {"image": "app:1"}}]}]}`)
	for _, o := range none.Objects {
		if k, _ := o.Get("kind"); k == "HorizontalPodAutoscaler" {
			t.Error("no resource metric: no HPA")
		}
	}
	if !noteAbout(none, NotTranslated, "datadog") {
		t.Error("the check is reported")
	}
	batch := convertJSON(t, `{"ID": "b", "Type": "batch", "TaskGroups": [{"Name": "g", "Scaling": {"Min": 1, "Max": 3},
	  "Tasks": [{"Name": "t", "Driver": "docker", "Config": {"image": "app:1"}}]}]}`)
	if !noteAbout(batch, NotTranslated, "scaling", "batch") {
		t.Error("scaling a batch job has no HPA equivalent: reported")
	}
}

// NK-13: a per-allocation CSI volume makes the group a StatefulSet with a claim per replica; a
// shared one is a single PersistentVolumeClaim.
func TestCSIVolumes(t *testing.T) {
	r := load(t, "postgres.json")
	for _, o := range r.Objects {
		if k, _ := o.Get("kind"); k == "Deployment" {
			t.Fatal("a group with its own disk per instance is not a Deployment")
		}
	}
	ss := find(t, r, "StatefulSet", "postgres-db")
	if get(t, ss, "spec.replicas") != 3 || get(t, ss, "spec.serviceName") != "postgres" {
		t.Error("replicas, and serviceName the group's Service")
	}
	vct := "spec.volumeClaimTemplates.0."
	if get(t, ss, vct+"metadata.name") != "data" {
		t.Error("the per-alloc volume is the claim template")
	}
	if get(t, ss, vct+"spec.accessModes.0") != "ReadWriteOnce" {
		t.Error("single-node-writer is ReadWriteOnce")
	}
	if get(t, ss, vct+"spec.resources.requests.storage") != "1Gi" {
		t.Error("without --volume-size, the placeholder")
	}
	if !noteAbout(r, Approximated, "data", "--volume-size") {
		t.Error("the placeholder size is reported with the flag that sets it")
	}
	if !noteAbout(r, NotTranslated, "pg-data", "not moved") {
		t.Error("the data in the Nomad volume is not moved: say so")
	}

	// The shared volume: one claim, mounted through the pod's volumes.
	pvc := find(t, r, "PersistentVolumeClaim", "postgres-db-backups")
	if get(t, pvc, "spec.accessModes.0") != "ReadWriteMany" {
		t.Error("multi-node-multi-writer is ReadWriteMany")
	}
	vols := get(t, ss, "spec.template.spec.volumes").(yaml.List)
	found := false
	for _, v := range vols {
		if n, _ := v.(*yaml.Map).Get("name"); n == "backups" {
			pc, _ := v.(*yaml.Map).Get("persistentVolumeClaim")
			cn, _ := pc.(*yaml.Map).Get("claimName")
			found = cn == "postgres-db-backups"
		}
	}
	if !found {
		t.Error("the pod mounts the shared claim by name")
	}

	// Both mounts on the container.
	mounts := get(t, ss, "spec.template.spec.containers.0.volumeMounts").(yaml.List)
	paths := map[string]string{}
	for _, m := range mounts {
		n, _ := m.(*yaml.Map).Get("name")
		p, _ := m.(*yaml.Map).Get("mountPath")
		paths[n.(string)] = p.(string)
	}
	if paths["data"] != "/var/lib/postgresql/data" || paths["backups"] != "/backups" {
		t.Errorf("mounts %v", paths)
	}
	if noteAbout(r, NotTranslated, "volume mount") {
		t.Error("a CSI volume mount is translated, not reported")
	}
}

func TestVolumeSizeFlag(t *testing.T) {
	f, _ := os.ReadFile("../../testdata/postgres.json")
	r := convertWith(t, string(f), Options{VolumeSizes: map[string]string{"data": "50Gi", "backups": "200Gi"}})
	ss := find(t, r, "StatefulSet", "postgres-db")
	if get(t, ss, "spec.volumeClaimTemplates.0.spec.resources.requests.storage") != "50Gi" {
		t.Error("--volume-size data=50Gi")
	}
	if get(t, find(t, r, "PersistentVolumeClaim", "postgres-db-backups"), "spec.resources.requests.storage") != "200Gi" {
		t.Error("--volume-size backups=200Gi")
	}
	if noteAbout(r, Approximated, "--volume-size") {
		t.Error("with a size given, no placeholder note")
	}
}

// A StatefulSet is what an HPA then scales, and a host volume stays reported.
func TestStatefulSetScalingAndHostVolumes(t *testing.T) {
	r := convertJSON(t, `{"ID": "kv", "TaskGroups": [{"Name": "g", "Count": 2,
	  "Volumes": {"d": {"Type": "csi", "Source": "kv-d", "AccessMode": "single-node-writer"}, "h": {"Type": "host", "Source": "logs"}},
	  "Scaling": {"Min": 2, "Max": 5, "Policy": {"check": {"c": {"source": "nomad-apm", "query": "avg_cpu", "strategy": {"target-value": {"target": 60}}}}}},
	  "Tasks": [{"Name": "t", "Driver": "docker", "Config": {"image": "kv:1"},
	    "VolumeMounts": [{"Volume": "d", "Destination": "/data"}, {"Volume": "h", "Destination": "/logs"}]}]}]}`)
	find(t, r, "StatefulSet", "kv-g")
	if get(t, find(t, r, "HorizontalPodAutoscaler", "kv-g"), "spec.scaleTargetRef.kind") != "StatefulSet" {
		t.Error("the HPA scales the StatefulSet")
	}
	if !noteAbout(r, NotTranslated, "host volume", "logs") {
		t.Error("a host volume is still reported")
	}
	if !noteAbout(r, NotTranslated, "volume mount", "/logs") {
		t.Error("its mount too")
	}
}

// NK-14: with Canary "rollout", a canary deployment is an Argo Rollout.
func TestCanaryAsArgoRollout(t *testing.T) {
	js := `{"ID": "api", "Update": {"MaxParallel": 2, "Canary": 1, "MinHealthyTime": 30000000000, "HealthyDeadline": 600000000000, "AutoRevert": true},
	  "TaskGroups": [{"Name": "web", "Count": 4,
	    "Scaling": {"Min": 4, "Max": 8, "Policy": {"check": {"c": {"source": "nomad-apm", "query": "avg_cpu", "strategy": {"target-value": {"target": 70}}}}}},
	    "Tasks": [{"Name": "t", "Driver": "docker", "Config": {"image": "app:2"}}]}]}`
	r := convertWith(t, js, Options{Canary: "rollout"})
	for _, o := range r.Objects {
		if k, _ := o.Get("kind"); k == "Deployment" {
			t.Fatal("a Rollout replaces the Deployment")
		}
	}
	ro := find(t, r, "Rollout", "api-web")
	if get(t, ro, "apiVersion") != "argoproj.io/v1alpha1" || get(t, ro, "spec.replicas") != 4 {
		t.Error("argoproj.io/v1alpha1 Rollout, replicas as the count")
	}
	c := "spec.strategy.canary."
	// 1 canary of 4: a quarter of the pods first, then a pause for the promotion.
	if get(t, ro, c+"steps.0.setWeight") != 25 {
		t.Errorf("setWeight %v, want 25", get(t, ro, c+"steps.0.setWeight"))
	}
	if p := get(t, ro, c+"steps.1.pause").(*yaml.Map); p.Len() != 0 {
		t.Error("without auto_promote, an indefinite pause: promotion is a person's call, as in Nomad")
	}
	if get(t, ro, c+"maxSurge") != 2 || get(t, ro, c+"maxUnavailable") != 0 {
		t.Error("max_parallel as maxSurge, no pod down")
	}
	if get(t, ro, "spec.minReadySeconds") != 30 || get(t, ro, "spec.progressDeadlineSeconds") != 600 {
		t.Error("min_healthy_time and healthy_deadline")
	}
	if get(t, ro, "spec.progressDeadlineAbort") != true {
		t.Error("auto_revert: abort when the deadline passes")
	}
	if noteAbout(r, NotTranslated, "canary") || noteAbout(r, NotTranslated, "auto_revert") {
		t.Error("with a Rollout, canary and auto_revert are translated")
	}
	if !noteAbout(r, Approximated, "Argo Rollouts", "controller") {
		t.Error("the Rollout needs Argo Rollouts installed: said")
	}
	if get(t, find(t, r, "HorizontalPodAutoscaler", "api-web"), "spec.scaleTargetRef.kind") != "Rollout" {
		t.Error("the HPA scales the Rollout")
	}
	if get(t, find(t, r, "HorizontalPodAutoscaler", "api-web"), "spec.scaleTargetRef.apiVersion") != "argoproj.io/v1alpha1" {
		t.Error("and names its API group")
	}
}

func TestAutoPromoteSkipsThePause(t *testing.T) {
	r := convertWith(t, `{"ID": "api", "Update": {"Canary": 2, "AutoPromote": true, "MinHealthyTime": 20000000000},
	  "TaskGroups": [{"Name": "web", "Count": 3, "Tasks": [{"Name": "t", "Driver": "docker", "Config": {"image": "app:2"}}]}]}`,
		Options{Canary: "rollout"})
	ro := find(t, r, "Rollout", "api-web")
	if get(t, ro, "spec.strategy.canary.steps.0.setWeight") != 67 {
		t.Error("2 of 3, rounded")
	}
	if get(t, ro, "spec.strategy.canary.steps.1.pause.duration") != "20s" {
		t.Error("auto_promote: a pause as long as min_healthy_time, then on")
	}
}

func TestWithoutTheFlagACanaryStaysReported(t *testing.T) {
	r := convertJSON(t, `{"ID": "api", "Update": {"Canary": 1},
	  "TaskGroups": [{"Name": "web", "Count": 2, "Tasks": [{"Name": "t", "Driver": "docker", "Config": {"image": "a:1"}}]}]}`)
	find(t, r, "Deployment", "api-web")
	if !noteAbout(r, NotTranslated, "canary", "--canary rollout") {
		t.Error("the report names the flag that writes a Rollout")
	}
}

// NK-15: Vault templates become ExternalSecrets for the External Secrets Operator.
const vaulted = `{"ID": "api", "TaskGroups": [{"Name": "web", "Tasks": [{"Name": "app", "Driver": "docker", "Config": {"image": "app:1"},
  "Vault": {"Policies": ["app"]},
  "Templates": [
    {"EmbeddedTmpl": "{{ with secret \"secret/data/shop/api\" }}DB_USER={{ .Data.data.user }}\nDB_PASSWORD={{ .Data.data.password }}{{ end }}\n", "DestPath": "secrets/db.env", "Envvars": true},
    {"EmbeddedTmpl": "{{ with secret \"kv/shop/tls\" }}{{ .Data.cert }}{{ end }}", "DestPath": "secrets/tls.crt"},
    {"EmbeddedTmpl": "{{ with secret \"database/creds/app\" }}{{ .Data.password }}{{ end }}", "DestPath": "secrets/dyn"},
    {"EmbeddedTmpl": "{{ range service \"db\" }}{{ .Address }}{{ end }}", "DestPath": "local/db.addr"}
  ]}]}]}`

func TestVaultTemplatesBecomeExternalSecrets(t *testing.T) {
	r := convertWith(t, vaulted, Options{SecretStore: "vault"})

	env := find(t, r, "ExternalSecret", "api-web-app-db-env")
	if get(t, env, "apiVersion") != "external-secrets.io/v1" {
		t.Error("external-secrets.io/v1")
	}
	if get(t, env, "spec.secretStoreRef.name") != "vault" || get(t, env, "spec.secretStoreRef.kind") != "ClusterSecretStore" {
		t.Error("the store given")
	}
	if get(t, env, "spec.target.name") != "api-web-app-db-env" {
		t.Error("the Secret it creates")
	}
	data := get(t, env, "spec.target.template.data").(*yaml.Map)
	if v, _ := data.Get("DB_USER"); v != "{{ .user }}" {
		t.Errorf("DB_USER = %v", v)
	}
	if v, _ := data.Get("DB_PASSWORD"); v != "{{ .password }}" {
		t.Errorf("DB_PASSWORD = %v", v)
	}
	// KV v2: secret/data/shop/api is key shop/api in a store on the secret mount.
	if get(t, env, "spec.data.0.remoteRef.key") != "shop/api" || get(t, env, "spec.data.0.remoteRef.property") != "user" {
		t.Error("the first value: shop/api, property user")
	}
	if get(t, env, "spec.data.0.secretKey") != "user" {
		t.Error("secretKey is what the template names")
	}
	if !noteAbout(r, Approximated, "secret/data/shop/api", "shop/api") {
		t.Error("the KV v2 path rewrite is an assumption about the store: reported")
	}

	// The env template is loaded as env; the file template mounted where Nomad wrote it.
	d := find(t, r, "Deployment", "api-web")
	if get(t, d, "spec.template.spec.containers.0.envFrom.0.secretRef.name") != "api-web-app-db-env" {
		t.Error("env = true: envFrom the Secret")
	}
	tls := find(t, r, "ExternalSecret", "api-web-app-tls-crt")
	tdata := get(t, tls, "spec.target.template.data").(*yaml.Map)
	if v, _ := tdata.Get("tls.crt"); v != "{{ .cert }}" {
		t.Errorf("tls.crt = %v", v)
	}
	if get(t, tls, "spec.data.0.remoteRef.key") != "kv/shop/tls" {
		t.Error("KV v1: the path as written")
	}
	mounted := false
	for _, m := range get(t, d, "spec.template.spec.containers.0.volumeMounts").(yaml.List) {
		if p, _ := m.(*yaml.Map).Get("mountPath"); p == "/secrets/tls.crt" {
			mounted = true
		}
	}
	if !mounted {
		t.Error("the file at /secrets/tls.crt")
	}
	vols := get(t, d, "spec.template.spec.volumes").(yaml.List)
	secretVol := false
	for _, v := range vols {
		if s, ok := v.(*yaml.Map).Get("secret"); ok {
			n, _ := s.(*yaml.Map).Get("secretName")
			secretVol = n == "api-web-app-tls-crt"
		}
	}
	if !secretVol {
		t.Error("the pod mounts the Secret")
	}

	// What an ExternalSecret cannot be stays reported.
	if !noteAbout(r, NotTranslated, "secrets/dyn", "VaultDynamicSecret") {
		t.Error("a dynamic secret needs ESO's generator: reported")
	}
	if !noteAbout(r, NotTranslated, "local/db.addr") {
		t.Error("a Consul template is still reported")
	}
	if !noteAbout(r, Approximated, "vault", "ClusterSecretStore") {
		t.Error("the task's Vault token is replaced by the store's own auth: said")
	}
	if noteAbout(r, NotTranslated, "secrets/db.env") || noteAbout(r, NotTranslated, "vault stanza") {
		t.Error("translated templates and the vault stanza are not reported as untranslated")
	}
}

func TestWithoutAStoreVaultTemplatesStayReported(t *testing.T) {
	r := convertJSON(t, vaulted)
	for _, o := range r.Objects {
		if k, _ := o.Get("kind"); k == "ExternalSecret" {
			t.Fatal("no store given: no ExternalSecret")
		}
	}
	if !noteAbout(r, NotTranslated, "secrets/db.env", "--secret-store") {
		t.Error("the report names the flag")
	}
}
