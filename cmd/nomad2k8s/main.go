// Command nomad2k8s turns a Nomad job into Kubernetes manifests, and reports what it could not
// translate.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Allan-Nava/nomad2k8s/internal/convert"
	"github.com/Allan-Nava/nomad2k8s/internal/nomad"
	"github.com/Allan-Nava/nomad2k8s/internal/yaml"
)

var version = "dev"

// stdin is replaceable in tests.
var stdin io.Reader = os.Stdin

const usage = `nomad2k8s — turn a Nomad job into Kubernetes manifests, and say what did not translate.

Usage:
  nomad2k8s [flags] <job.json | ->

The input is the job as JSON, the form the Nomad API uses:
  nomad job run -output job.nomad.hcl > job.json     # from the HCL file, without submitting it
  nomad job inspect <job-id> > job.json              # from a running cluster

Flags:
  -o DIR           write one file per object into DIR (default: all manifests to stdout)
  --report FORMAT  the report on stderr: text (default) or markdown
  --strict         exit 3 when something was not translated (the manifests are still written)

Updates:
  --canary rollout       a job with canary updates becomes an Argo Rollout instead of a
                         Deployment (needs Argo Rollouts in the cluster); default: reported

Secrets (Vault):
  --secret-store NAME    Vault KV templates become ExternalSecrets for the External Secrets
                         Operator, reading from the ClusterSecretStore NAME; default: reported

Volumes (CSI):
  --volume-size NAME=SIZE  the storage request of the claim for the job's volume NAME, e.g.
                           data=20Gi; repeatable. The job does not hold the size (the Nomad
                           volume does): without it, 1Gi is written as a placeholder and reported

Routing (Traefik router tags on a service):
  --ingress-class NAME   ingressClassName of the Ingresses (default: unset, the cluster's default)
  --route KIND           ingress (default) or httproute (Gateway API)
  --gateway NS/NAME      the parent Gateway of the HTTPRoutes
  --version        print the version

The manifests are a starting point, not a migration: read the report. A canary, a Vault
template or a placement constraint has no Kubernetes equivalent that can be written for you,
and a manifest that applies cleanly without it behaves differently.

Exit status: 0 converted, 1 the job could not be read or written, 2 usage error,
3 with --strict when the report has untranslated fields.
`

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("nomad2k8s", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	outDir := fs.String("o", "", "")
	report := fs.String("report", "text", "")
	strict := fs.Bool("strict", false, "")
	ingressClass := fs.String("ingress-class", "", "")
	route := fs.String("route", "ingress", "")
	gateway := fs.String("gateway", "", "")
	canary := fs.String("canary", "", "")
	secretStore := fs.String("secret-store", "", "")
	sizes := sizeFlag{}
	fs.Var(sizes, "volume-size", "")
	showVersion := fs.Bool("version", false, "")
	help := fs.Bool("help", false, "")
	fs.BoolVar(help, "h", false, "")
	if err := fs.Parse(args); err != nil {
		fmt.Fprintf(stderr, "%v\n\n%s", err, usage)
		return 2
	}
	if *help {
		fmt.Fprint(stdout, usage)
		return 0
	}
	if *showVersion {
		fmt.Fprintln(stdout, "nomad2k8s", version)
		return 0
	}
	if fs.NArg() != 1 {
		fmt.Fprintf(stderr, "nomad2k8s takes one job file (or - for stdin), got %d\n\n%s", fs.NArg(), usage)
		return 2
	}
	if *canary != "" && *canary != "rollout" {
		fmt.Fprintf(stderr, "--canary must be rollout, got %q\n", *canary)
		return 2
	}
	if *route != "ingress" && *route != "httproute" {
		fmt.Fprintf(stderr, "--route must be ingress or httproute, got %q\n", *route)
		return 2
	}
	if *report != "text" && *report != "markdown" {
		fmt.Fprintf(stderr, "--report must be text or markdown, got %q\n", *report)
		return 2
	}

	in := stdin
	if name := fs.Arg(0); name != "-" {
		f, err := os.Open(name)
		if err != nil {
			fmt.Fprintf(stderr, "nomad2k8s: %v\n", err)
			return 1
		}
		defer f.Close()
		in = f
	}
	job, err := nomad.Parse(in)
	if err != nil {
		fmt.Fprintf(stderr, "nomad2k8s: %v\n", err)
		return 1
	}
	res := convert.ConvertWith(job, convert.Options{IngressClass: *ingressClass, Route: *route, Gateway: *gateway,
		VolumeSizes: sizes, Canary: *canary, SecretStore: *secretStore})

	if *outDir == "" {
		fmt.Fprint(stdout, yaml.EmitAll(res.Objects))
	} else if err := writeFiles(*outDir, res.Objects); err != nil {
		fmt.Fprintf(stderr, "nomad2k8s: %v\n", err)
		return 1
	}

	if *report == "markdown" {
		fmt.Fprint(stderr, markdown(job, res))
	} else {
		fmt.Fprint(stderr, text(res))
	}
	if *strict {
		for _, n := range res.Notes {
			if n.Level == convert.NotTranslated {
				return 3
			}
		}
	}
	return 0
}

// sizeFlag collects --volume-size NAME=SIZE.
type sizeFlag map[string]string

func (s sizeFlag) String() string { return "" }

func (s sizeFlag) Set(v string) error {
	name, size, ok := strings.Cut(v, "=")
	if !ok || name == "" || size == "" {
		return fmt.Errorf("--volume-size wants NAME=SIZE, like data=20Gi; got %q", v)
	}
	s[name] = size
	return nil
}

func writeFiles(dir string, objs []*yaml.Map) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, o := range objs {
		kind, _ := o.Get("kind")
		md, _ := o.Get("metadata")
		name, _ := md.(*yaml.Map).Get("name")
		file := filepath.Join(dir, fmt.Sprintf("%s-%s.yaml", strings.ToLower(kind.(string)), name))
		if err := os.WriteFile(file, []byte(yaml.Emit(o)), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func text(res convert.Result) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d objects written; %d fields not translated, %d approximated\n",
		len(res.Objects), count(res, convert.NotTranslated), count(res, convert.Approximated))
	for _, n := range res.Notes {
		fmt.Fprintf(&b, "\n[%s] %s: %s\n", n.Level, n.Where, n.What)
		if n.Hint != "" {
			fmt.Fprintf(&b, "  → %s\n", n.Hint)
		}
	}
	return b.String()
}

func markdown(job *nomad.Job, res convert.Result) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# nomad2k8s report: job `%s`\n\n", job.Name)
	fmt.Fprintf(&b, "%d objects written; **%d fields not translated**, %d approximated.\n\n",
		len(res.Objects), count(res, convert.NotTranslated), count(res, convert.Approximated))
	if len(res.Notes) == 0 {
		b.WriteString("Everything in the job has a direct equivalent.\n")
		return b.String()
	}
	b.WriteString("| | Where | What | In Kubernetes |\n|---|---|---|---|\n")
	for _, n := range res.Notes {
		mark := "🔴 not translated"
		if n.Level == convert.Approximated {
			mark = "🟡 approximated"
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s |\n", mark, cell(n.Where), cell(n.What), cell(n.Hint))
	}
	return b.String()
}

func cell(s string) string { return strings.ReplaceAll(s, "|", `\|`) }

func count(res convert.Result, l convert.Level) int {
	n := 0
	for _, x := range res.Notes {
		if x.Level == l {
			n++
		}
	}
	return n
}
