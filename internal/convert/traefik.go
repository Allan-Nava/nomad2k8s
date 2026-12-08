package convert

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/Allan-Nava/nomad2k8s/internal/nomad"
	"github.com/Allan-Nava/nomad2k8s/internal/yaml"
)

// Traefik's Consul-catalog tags (NK-10). A router is a set of tags
// traefik.http.routers.<name>.<field>=<value>; its rule says which requests reach the service.
// The rules that are a host and a path joined by && become an Ingress (or, by flag, a Gateway
// API HTTPRoute) on the Service; everything else is reported.

// router is one Traefik router of a service.
type router struct {
	name     string
	hosts    []string
	path     string // empty: every path
	exact    bool   // Path rather than PathPrefix
	tls      bool
	resolver string
	ok       bool // the rule translated
}

var (
	routerTag = regexp.MustCompile(`^traefik\.http\.routers\.([^.]+)\.(.+)$`)
	matcher   = regexp.MustCompile("^(Host|PathPrefix|Path)\\(\\s*(.*?)\\s*\\)$")
	quoted    = regexp.MustCompile("[`\"]([^`\"]*)[`\"]")
)

// traefik reads a service's tags: the routers, and the tags that are not Traefik's.
func (c *converter) traefik(where string, tags []string) ([]*router, []string) {
	var order []*router
	byName := map[string]*router{}
	var rest []string
	for _, tag := range tags {
		k, v, _ := strings.Cut(tag, "=")
		switch {
		case !strings.HasPrefix(k, "traefik."):
			rest = append(rest, tag)
			continue
		case k == "traefik.enable":
			continue
		case strings.HasPrefix(k, "traefik.http.services."):
			continue // the port is the Service's, already
		}
		m := routerTag.FindStringSubmatch(k)
		if m == nil {
			c.note(NotTranslated, where, "Traefik tag "+tag, "a Traefik option with no Ingress field: the controller's own CRDs or annotations")
			continue
		}
		r := byName[m[1]]
		if r == nil {
			r = &router{name: m[1]}
			byName[m[1]] = r
			order = append(order, r)
		}
		rw := fmt.Sprintf("%s, router %q", where, m[1])
		switch m[2] {
		case "rule":
			c.rule(rw, r, v)
		case "entrypoints":
			for _, ep := range strings.Split(v, ",") {
				switch strings.TrimSpace(ep) {
				case "web", "websecure", "http", "https":
				default:
					c.note(NotTranslated, rw, "entrypoint "+ep, "an Ingress listens on the controller's ports: a non-HTTP entrypoint is a Service of type LoadBalancer, or a Gateway listener")
				}
			}
		case "tls":
			r.tls = v == "true"
		case "tls.certresolver":
			r.resolver = v
		case "middlewares":
			c.note(NotTranslated, rw, "middlewares "+v,
				"Traefik Middleware resources referenced with the annotation traefik.ingress.kubernetes.io/router.middlewares, or the ingress controller's own equivalents")
		default:
			c.note(NotTranslated, rw, "Traefik tag "+tag, "")
		}
	}
	var routers []*router
	for _, r := range order {
		if r.ok {
			routers = append(routers, r)
		}
	}
	return routers, rest
}

// rule parses a Traefik rule: matchers Host, PathPrefix and Path joined by &&.
func (c *converter) rule(where string, r *router, rule string) {
	fail := func() {
		c.note(NotTranslated, where, "rule "+rule,
			"an Ingress matches a host and a path: `||`, `!` and the other matchers (HostRegexp, Headers, Method…) need the controller's own routing resources")
	}
	if strings.Contains(rule, "||") || strings.Contains(rule, "!") {
		fail()
		return
	}
	for _, part := range strings.Split(rule, "&&") {
		m := matcher.FindStringSubmatch(strings.TrimSpace(strings.Trim(strings.TrimSpace(part), "()")))
		if m == nil {
			m = matcher.FindStringSubmatch(strings.TrimSpace(part))
		}
		if m == nil {
			fail()
			return
		}
		var vals []string
		for _, q := range quoted.FindAllStringSubmatch(m[2], -1) {
			vals = append(vals, q[1])
		}
		if len(vals) == 0 {
			fail()
			return
		}
		switch m[1] {
		case "Host":
			r.hosts = append(r.hosts, vals...)
		case "PathPrefix", "Path":
			if len(vals) > 1 || r.path != "" {
				fail()
				return
			}
			r.path, r.exact = vals[0], m[1] == "Path"
		}
	}
	r.ok = true
}

func (c *converter) ingress(g *nomad.TaskGroup, where, name string, p port, routers []*router) {
	type hostRule struct {
		host  string
		paths yaml.List
	}
	var rules []*hostRule
	byHost := map[string]*hostRule{}
	var tlsHosts []string
	seenTLS := map[string]bool{}
	resolvers := map[string]bool{}
	for _, r := range routers {
		hosts := r.hosts
		if len(hosts) == 0 {
			hosts = []string{""}
		}
		path, pathType := r.path, "Prefix"
		if path == "" {
			path = "/"
		} else if r.exact {
			pathType = "Exact"
		}
		for _, h := range hosts {
			hr := byHost[h]
			if hr == nil {
				hr = &hostRule{host: h}
				byHost[h] = hr
				rules = append(rules, hr)
			}
			hr.paths = append(hr.paths, yaml.M("path", path, "pathType", pathType,
				"backend", yaml.M("service", yaml.M("name", name, "port", yaml.M("name", dnsName(p.label))))))
			if r.tls && h != "" && !seenTLS[h] {
				seenTLS[h] = true
				tlsHosts = append(tlsHosts, h)
			}
		}
		if r.resolver != "" {
			resolvers[r.resolver] = true
		}
	}
	spec := yaml.M()
	if c.opts.IngressClass != "" {
		spec.Set("ingressClassName", c.opts.IngressClass)
	} else {
		c.note(Approximated, where, "ingressClassName not set: the cluster's default IngressClass serves it",
			"pass --ingress-class with the class of your controller (kubectl get ingressclass)")
	}
	if len(tlsHosts) > 0 {
		secret := name + "-tls"
		tl := yaml.L()
		for _, h := range tlsHosts {
			tl = append(tl, h)
		}
		spec.Set("tls", yaml.L(yaml.M("hosts", tl, "secretName", secret)))
		from := ""
		if len(resolvers) > 0 {
			from = " (Traefik issued it with a certresolver)"
		}
		c.note(Approximated, where, fmt.Sprintf("tls for %s needs the certificate in the Secret %s%s",
			strings.Join(tlsHosts, ", "), secret, from),
			"cert-manager with an Issuer creates it: annotate the Ingress with cert-manager.io/cluster-issuer, or create the Secret by hand")
	}
	rl := yaml.L()
	for _, hr := range rules {
		rule := yaml.M()
		if hr.host != "" {
			rule.Set("host", hr.host)
		}
		rule.Set("http", yaml.M("paths", hr.paths))
		rl = append(rl, rule)
	}
	spec.Set("rules", rl)
	c.objs = append(c.objs, yaml.M("apiVersion", "networking.k8s.io/v1", "kind", "Ingress",
		"metadata", c.metadata(name, g), "spec", spec))
}

// httpRoutes writes one HTTPRoute per set of hosts: in an HTTPRoute the hostnames apply to every
// rule, so routers for different hosts cannot share one.
func (c *converter) httpRoutes(g *nomad.TaskGroup, where, name string, p port, routers []*router) {
	var parent *yaml.Map
	if c.opts.Gateway != "" {
		ns, gw, found := strings.Cut(c.opts.Gateway, "/")
		if !found {
			ns, gw = "", ns
		}
		parent = yaml.M("name", gw)
		if ns != "" {
			parent.Set("namespace", ns)
		}
	} else {
		c.note(Approximated, where, "HTTPRoute without a parent Gateway", "pass --gateway namespace/name with the Gateway that should serve it")
	}
	type group struct {
		key   string
		hosts []string
		rules yaml.List
	}
	var groups []*group
	byKey := map[string]*group{}
	tls := false
	for _, r := range routers {
		key := strings.Join(r.hosts, ",")
		gr := byKey[key]
		if gr == nil {
			gr = &group{key: key, hosts: r.hosts}
			byKey[key] = gr
			groups = append(groups, gr)
		}
		rule := yaml.M()
		if r.path != "" {
			typ := "PathPrefix"
			if r.exact {
				typ = "Exact"
			}
			rule.Set("matches", yaml.L(yaml.M("path", yaml.M("type", typ, "value", r.path))))
		}
		rule.Set("backendRefs", yaml.L(yaml.M("name", name, "port", p.number)))
		gr.rules = append(gr.rules, rule)
		tls = tls || r.tls
	}
	if tls {
		c.note(Approximated, where, "tls on an HTTPRoute", "TLS terminates at the Gateway's HTTPS listener, with its certificateRefs: not on the route")
	}
	for i, gr := range groups {
		n := name
		if i > 0 {
			n = dnsName(name, fmt.Sprint(i+1))
		}
		spec := yaml.M()
		if parent != nil {
			spec.Set("parentRefs", yaml.L(parent))
		}
		if len(gr.hosts) > 0 {
			hl := yaml.L()
			for _, h := range gr.hosts {
				hl = append(hl, h)
			}
			spec.Set("hostnames", hl)
		}
		spec.Set("rules", gr.rules)
		c.objs = append(c.objs, yaml.M("apiVersion", "gateway.networking.k8s.io/v1", "kind", "HTTPRoute",
			"metadata", c.metadata(n, g), "spec", spec))
	}
}
