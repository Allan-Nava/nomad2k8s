// Command nomad2k8s turns a Nomad job into Kubernetes manifests, and reports what it could not
// translate.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Allan-Nava/nomad2k8s/internal/convert"
	"github.com/Allan-Nava/nomad2k8s/internal/nomad"
	"github.com/Allan-Nava/nomad2k8s/internal/yaml"
)

var version = "dev"

// stdin is replaceable in tests.
var stdin io.Reader = os.Stdin

const usage = `nomad2k8s — turn a Nomad job into Kubernetes manifests, and say what did not translate.

Usage:
  nomad2k8s [flags] <job.json | ->              one job
  nomad2k8s [flags] <job.json | dir>...         several jobs: files, and the *.json of directories
  nomad2k8s [flags] --from-nomad                every job of a cluster (NOMAD_ADDR, NOMAD_TOKEN)

The input is the job as JSON, the form the Nomad API uses:
  nomad job run -output job.nomad.hcl > job.json     # from the HCL file, without submitting it
  nomad job inspect <job-id> > job.json              # from a running cluster

Flags:
  -o DIR           write one file per object into DIR (default: all manifests to stdout);
                   with several jobs, into DIR/<job>/
  --report FORMAT  the report on stderr: text (default) or markdown; with several jobs, a
                   summary first, then a section per job
  --report FORMAT  the report on stderr: text (default) or markdown
  --strict         exit 3 when something was not translated (the manifests are still written)

A cluster:
  --from-nomad           read every job of the cluster at NOMAD_ADDR, in every namespace,
                         through the HTTP API (children of periodic jobs skipped)
  --nomad-addr URL       the same, with the address given here
  The token is read from NOMAD_TOKEN only: never a flag, which would land in shell history
  and CI logs. It needs read access to the jobs (namespace:read-job).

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

Exit status: 0 converted, 1 a job could not be read or written (the others are still
converted), 2 usage error,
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
	nomadAddr := fs.String("nomad-addr", "", "")
	fromNomad := fs.Bool("from-nomad", false, "")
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

	// The jobs: one file or stdin (the original form), several files and directories, or a
	// Nomad cluster (NK-16).
	var jobs []loaded
	single := false
	switch {
	case *nomadAddr != "" || *fromNomad:
		if fs.NArg() > 0 {
			fmt.Fprintf(stderr, "read jobs from a cluster or from files, not both\n\n%s", usage)
			return 2
		}
		addr := *nomadAddr
		if addr == "" {
			addr = os.Getenv("NOMAD_ADDR")
		}
		if addr == "" {
			fmt.Fprintf(stderr, "--from-nomad needs NOMAD_ADDR (or --nomad-addr)\n")
			return 2
		}
		var err error
		if jobs, err = fromCluster(addr, os.Getenv("NOMAD_TOKEN")); err != nil {
			fmt.Fprintf(stderr, "nomad2k8s: %v\n", err)
			return 1
		}
	case fs.NArg() == 0:
		fmt.Fprintf(stderr, "nomad2k8s needs a job file, a directory, - for stdin, or --from-nomad\n\n%s", usage)
		return 2
	case fs.NArg() == 1 && fs.Arg(0) == "-":
		single = true
		jobs = []loaded{load("stdin", stdin)}
	default:
		var err error
		if jobs, single, err = fromPaths(fs.Args()); err != nil {
			fmt.Fprintf(stderr, "nomad2k8s: %v\n", err)
			return 2
		}
	}
	if single && jobs[0].err != nil {
		fmt.Fprintf(stderr, "nomad2k8s: %v\n", jobs[0].err)
		return 1
	}

	opts := convert.Options{IngressClass: *ingressClass, Route: *route, Gateway: *gateway,
		VolumeSizes: sizes, Canary: *canary, SecretStore: *secretStore}
	var docs []*yaml.Map
	failed, untranslated := false, false
	for i := range jobs {
		j := &jobs[i]
		if j.err != nil {
			failed = true
			continue
		}
		j.res = convert.ConvertWith(j.job, opts)
		docs = append(docs, j.res.Objects...)
		if count(j.res, convert.NotTranslated) > 0 {
			untranslated = true
		}
		if *outDir != "" {
			dir := *outDir
			if !single {
				dir = filepath.Join(*outDir, dirName(j.job.Name))
			}
			if err := writeFiles(dir, j.res.Objects); err != nil {
				fmt.Fprintf(stderr, "nomad2k8s: %v\n", err)
				return 1
			}
		}
	}
	if *outDir == "" {
		fmt.Fprint(stdout, yaml.EmitAll(docs))
	}

	switch {
	case single && *report == "markdown":
		fmt.Fprint(stderr, markdown(jobs[0].job, jobs[0].res))
	case single:
		fmt.Fprint(stderr, text(jobs[0].res))
	case *report == "markdown":
		fmt.Fprint(stderr, markdownMany(jobs))
	default:
		fmt.Fprint(stderr, textMany(jobs))
	}
	switch {
	case failed:
		return 1
	case *strict && untranslated:
		return 3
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

// textMany is the report of several jobs: a summary line, then each job's report.
func textMany(jobs []loaded) string {
	var b strings.Builder
	objs, nt, ap := totals(jobs)
	fmt.Fprintf(&b, "%d jobs: %d objects written; %d fields not translated, %d approximated\n", len(jobs), objs, nt, ap)
	for _, j := range jobs {
		if j.err != nil {
			fmt.Fprintf(&b, "\n== %s: not converted: %v\n", j.source, j.err)
			continue
		}
		fmt.Fprintf(&b, "\n== job %q (%s)\n", j.job.Name, j.source)
		b.WriteString(text(j.res))
	}
	return b.String()
}

// markdownMany is one document: a summary table, then a section per job.
func markdownMany(jobs []loaded) string {
	var b strings.Builder
	objs, nt, ap := totals(jobs)
	fmt.Fprintf(&b, "# nomad2k8s report: %d jobs\n\n%d objects written; **%d fields not translated**, %d approximated.\n\n",
		len(jobs), objs, nt, ap)
	b.WriteString("| Job | Source | Objects | Not translated | Approximated |\n|---|---|---|---|---|\n")
	for _, j := range jobs {
		if j.err != nil {
			fmt.Fprintf(&b, "| — | %s | not converted: %s | | |\n", cell(j.source), cell(j.err.Error()))
			continue
		}
		fmt.Fprintf(&b, "| `%s` | %s | %d | %d | %d |\n", j.job.Name, cell(j.source), len(j.res.Objects),
			count(j.res, convert.NotTranslated), count(j.res, convert.Approximated))
	}
	for _, j := range jobs {
		if j.err != nil {
			continue
		}
		body := markdown(j.job, j.res)
		body = body[strings.Index(body, "\n\n")+2:] // the job's own title becomes the section
		fmt.Fprintf(&b, "\n## `%s`\n\n%s", j.job.Name, body)
	}
	return b.String()
}

func totals(jobs []loaded) (objs, nt, ap int) {
	for _, j := range jobs {
		if j.err == nil {
			objs += len(j.res.Objects)
			nt += count(j.res, convert.NotTranslated)
			ap += count(j.res, convert.Approximated)
		}
	}
	return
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

// loaded is one job read from a source, with its conversion.
type loaded struct {
	source string
	job    *nomad.Job
	err    error
	res    convert.Result
}

func load(source string, r io.Reader) loaded {
	job, err := nomad.Parse(r)
	if err != nil {
		return loaded{source: source, err: err}
	}
	return loaded{source: source, job: job}
}

// fromPaths reads files and directories (their *.json, in name order). single is true for
// exactly one file, the original form whose output does not change.
func fromPaths(paths []string) ([]loaded, bool, error) {
	var files []string
	dirs := false
	for _, p := range paths {
		if p == "-" {
			return nil, false, fmt.Errorf("- (stdin) reads one job: it cannot be mixed with files")
		}
		info, err := os.Stat(p)
		if err != nil {
			files = append(files, p) // reported per job, so the others still convert
			continue
		}
		if !info.IsDir() {
			files = append(files, p)
			continue
		}
		dirs = true
		matches, _ := filepath.Glob(filepath.Join(p, "*.json"))
		sort.Strings(matches)
		files = append(files, matches...)
	}
	if len(files) == 0 {
		return nil, false, fmt.Errorf("no *.json job in %s", strings.Join(paths, ", "))
	}
	var out []loaded
	for _, f := range files {
		fh, err := os.Open(f)
		if err != nil {
			out = append(out, loaded{source: f, err: err})
			continue
		}
		out = append(out, load(f, fh))
		fh.Close()
	}
	return out, len(paths) == 1 && !dirs, nil
}

// fromCluster reads every job of a Nomad cluster through its HTTP API, in every namespace. The
// token comes only from NOMAD_TOKEN, never from a flag: a flag lands in shell history and CI
// logs. Children of periodic and parameterized jobs (ParentID set) are instances, not jobs.
func fromCluster(addr, token string) ([]loaded, error) {
	client := &http.Client{Timeout: 30 * time.Second}
	get := func(p string, q url.Values) ([]byte, error) {
		u := strings.TrimRight(addr, "/") + p
		if len(q) > 0 {
			u += "?" + q.Encode()
		}
		req, err := http.NewRequest(http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		if token != "" {
			req.Header.Set("X-Nomad-Token", token)
		}
		res, err := client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("GET %s: %w", p, err)
		}
		defer res.Body.Close()
		body, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
		if err != nil {
			return nil, err
		}
		if res.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("GET %s: HTTP %d: %s", p, res.StatusCode, strings.TrimSpace(string(body)))
		}
		return body, nil
	}
	list, err := get("/v1/jobs", url.Values{"namespace": {"*"}})
	if err != nil {
		return nil, err
	}
	var stubs []struct{ ID, Namespace, ParentID string }
	if err := json.Unmarshal(list, &stubs); err != nil {
		return nil, fmt.Errorf("reading the job list: %w", err)
	}
	var out []loaded
	for _, s := range stubs {
		if s.ParentID != "" {
			continue
		}
		src := s.Namespace + "/" + s.ID
		body, err := get("/v1/job/"+url.PathEscape(s.ID), url.Values{"namespace": {s.Namespace}})
		if err != nil {
			out = append(out, loaded{source: src, err: err})
			continue
		}
		out = append(out, load(src, bytes.NewReader(body)))
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no job in the cluster at %s", addr)
	}
	return out, nil
}

func dirName(job string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(job) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		} else {
			b.WriteRune('-')
		}
	}
	return b.String()
}
