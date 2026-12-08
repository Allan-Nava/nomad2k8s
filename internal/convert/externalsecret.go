package convert

import (
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/Allan-Nava/nomad2k8s/internal/nomad"
	"github.com/Allan-Nava/nomad2k8s/internal/yaml"
)

// Vault templates as ExternalSecrets (NK-15), with --secret-store. A consul-template that reads
// Vault KV — {{ with secret "path" }}…{{ .Data.key }} (v1) or {{ .Data.data.key }} (v2)…{{ end }} —
// becomes an ExternalSecret for the External Secrets Operator: each value read is an entry of
// spec.data (remoteRef key and property), and the template's text becomes target.template in
// ESO's own syntax ({{ .key }}), so the Secret holds the same file Nomad rendered. An env
// template (env = true) is loaded with envFrom; a file is mounted at the path Nomad wrote it to.
//
// Not translated: dynamic secrets (a …/creds/… path: leases, which ESO handles with its
// VaultDynamicSecret generator, not with an ExternalSecret), and templates with any other logic.

var (
	withSecret = regexp.MustCompile(`(?s)\{\{-?\s*with\s+secret\s+"([^"]+)"\s*-?\}\}(.*?)\{\{-?\s*end\s*-?\}\}`)
	dataRef    = regexp.MustCompile(`\{\{-?\s*\.Data(\.data)?\.([A-Za-z0-9_]+)\s*-?\}\}`)
	esoRef     = regexp.MustCompile(`\{\{ \.[A-Za-z0-9_]+ \}\}`)
	envName    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

type esResult struct {
	name string // the ExternalSecret and the Secret it makes
	env  bool   // loaded with envFrom
	file string // the key holding the file, when mounted
}

type remote struct{ key, property string }

func (c *converter) externalSecret(g *nomad.TaskGroup, where, workload, task string, tp nomad.Template) (esResult, bool) {
	text := tp.EmbeddedTmpl
	var refs []remote
	keyOf := map[remote]string{}
	used := map[string]bool{}
	dynamic := false
	var v2Paths []string

	out := withSecret.ReplaceAllStringFunc(text, func(block string) string {
		m := withSecret.FindStringSubmatch(block)
		vaultPath, body := m[1], m[2]
		if strings.Contains(vaultPath, "/creds/") || strings.HasPrefix(vaultPath, "creds/") {
			dynamic = true
			return block
		}
		return dataRef.ReplaceAllStringFunc(body, func(ref string) string {
			r := dataRef.FindStringSubmatch(ref)
			key := vaultPath
			if r[1] != "" { // KV v2: <mount>/data/<path> is <path> in a store on <mount>
				if mount, rest, ok := strings.Cut(vaultPath, "/data/"); ok {
					key = rest
					v2Paths = append(v2Paths, vaultPath+" → "+rest+" (store on the "+mount+" mount)")
				}
			}
			rm := remote{key, r[2]}
			sk, ok := keyOf[rm]
			if !ok {
				sk = r[2]
				for n := 2; used[sk]; n++ {
					sk = fmt.Sprintf("%s_%d", r[2], n)
				}
				used[sk] = true
				keyOf[rm] = sk
				refs = append(refs, rm)
			}
			return "{{ ." + sk + " }}"
		})
	})
	if dynamic || len(refs) == 0 {
		return esResult{}, false
	}
	// Anything left that is not one of the references written above is template logic this does
	// not translate.
	if strings.Contains(esoRef.ReplaceAllString(out, ""), "{{") {
		return esResult{}, false
	}

	file := path.Base(tp.DestPath)
	name := dnsName(workload, task, strings.ReplaceAll(file, ".", "-"))
	tdata := yaml.M()
	if tp.Envvars {
		for _, line := range strings.Split(out, "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			k, v, ok := strings.Cut(line, "=")
			if !ok || !envName.MatchString(k) {
				return esResult{}, false
			}
			tdata.Set(k, v)
		}
	} else {
		tdata.Set(file, out)
	}

	data := yaml.L()
	for _, r := range refs {
		data = append(data, yaml.M("secretKey", keyOf[r], "remoteRef", yaml.M("key", r.key, "property", r.property)))
	}
	c.objs = append(c.objs, yaml.M("apiVersion", "external-secrets.io/v1", "kind", "ExternalSecret",
		"metadata", c.metadata(name, g),
		"spec", yaml.M(
			"secretStoreRef", yaml.M("name", c.opts.SecretStore, "kind", "ClusterSecretStore"),
			"refreshInterval", "1h",
			"target", yaml.M("name", name, "template", yaml.M("data", tdata)),
			"data", data,
		)))
	tw := fmt.Sprintf("%s, template %q", where, tp.DestPath)
	c.note(Approximated, tw, "as the ExternalSecret "+name,
		"needs the External Secrets Operator and the ClusterSecretStore "+c.opts.SecretStore+"; it refreshes hourly, and a changed Secret does not restart the pod (change_mode)")
	for _, p := range v2Paths {
		c.note(Approximated, tw, "Vault KV v2 path "+p,
			"ESO's Vault provider takes the path inside the store's mount: check the ClusterSecretStore's path and version v2")
	}
	return esResult{name: name, env: tp.Envvars, file: file}, true
}
