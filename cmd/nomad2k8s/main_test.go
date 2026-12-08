package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite the golden files")

// The golden files are the review: a change to the output is a change to what someone applies
// to a cluster, so it is regenerated with -update and read as a diff in the same commit.
func TestGolden(t *testing.T) {
	inputs, _ := filepath.Glob("../../testdata/*.json")
	if len(inputs) == 0 {
		t.Fatal("no fixtures")
	}
	for _, in := range inputs {
		base := strings.TrimSuffix(filepath.Base(in), ".json")
		var out, errb bytes.Buffer
		if code := run([]string{"--report", "markdown", in}, &out, &errb); code != 0 {
			t.Fatalf("%s: exit %d: %s", base, code, errb.String())
		}
		for suffix, got := range map[string][]byte{".yaml": out.Bytes(), ".report.md": errb.Bytes()} {
			golden := filepath.Join("../../testdata/golden", base+suffix)
			if *update {
				_ = os.MkdirAll(filepath.Dir(golden), 0o755)
				if err := os.WriteFile(golden, got, 0o644); err != nil {
					t.Fatal(err)
				}
				continue
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatalf("%v (run go test ./cmd/nomad2k8s -update)", err)
			}
			if !bytes.Equal(got, want) {
				t.Errorf("%s differs from %s (run with -update and read the diff)", base+suffix, golden)
			}
		}
	}
}

func TestStrictFailsWhenSomethingWasNotTranslated(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"--strict", "../../testdata/web.json"}, &out, &errb); code != 3 {
		t.Fatalf("exit %d, want 3: the web job has untranslated fields", code)
	}
	if out.Len() == 0 {
		t.Error("the manifests are still written: --strict changes the exit code, not the output")
	}
}

func TestOutputDirWritesOneFilePerObject(t *testing.T) {
	dir := t.TempDir()
	var out, errb bytes.Buffer
	if code := run([]string{"-o", dir, "../../testdata/web.json"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.yaml"))
	names := map[string]bool{}
	for _, f := range files {
		names[filepath.Base(f)] = true
	}
	for _, want := range []string{"deployment-web-api.yaml", "service-web-api.yaml", "configmap-web-api-api-templates.yaml"} {
		if !names[want] {
			t.Errorf("no %s in %v", want, names)
		}
	}
}

func TestStdinAndUsageErrors(t *testing.T) {
	var out, errb bytes.Buffer
	stdin = strings.NewReader(`{"ID": "x", "TaskGroups": [{"Name": "g", "Tasks": [{"Name": "t", "Driver": "docker", "Config": {"image": "nginx:1.27"}}]}]}`)
	if code := run([]string{"-"}, &out, &errb); code != 0 || !strings.Contains(out.String(), "image: nginx:1.27") {
		t.Fatalf("stdin: exit %d\n%s%s", code, out.String(), errb.String())
	}
	// Several files are valid since NK-16; - mixed with files is not.
	for _, args := range [][]string{{}, {"-", "a.json"}, {"--report", "xml", "a.json"}, {"--nope"}} {
		out.Reset()
		errb.Reset()
		if code := run(args, &out, &errb); code != 2 {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
	}
	if code := run([]string{"/no/such/job.json"}, &out, &errb); code != 1 {
		t.Errorf("a missing file: exit %d, want 1", code)
	}
}

// NK-10: the routing flags reach the conversion.
func TestRoutingFlags(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"--ingress-class", "traefik", "../../testdata/web.json"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	if !strings.Contains(out.String(), "ingressClassName: traefik") {
		t.Error("--ingress-class sets ingressClassName")
	}
	out.Reset()
	errb.Reset()
	if code := run([]string{"--route", "httproute", "--gateway", "infra/public", "../../testdata/web.json"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	if !strings.Contains(out.String(), "kind: HTTPRoute") || strings.Contains(out.String(), "kind: Ingress") {
		t.Error("--route httproute writes an HTTPRoute instead of an Ingress")
	}
	if code := run([]string{"--route", "nginx", "../../testdata/web.json"}, &out, &errb); code != 2 {
		t.Errorf("--route nginx: exit %d, want 2", code)
	}
}

// NK-13: --volume-size, repeatable, reaches the claims; a malformed one is a usage error.
func TestVolumeSizeFlag(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"--volume-size", "data=50Gi", "--volume-size", "backups=200Gi", "../../testdata/postgres.json"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	if !strings.Contains(out.String(), "storage: 50Gi") || !strings.Contains(out.String(), "storage: 200Gi") {
		t.Error("both sizes in the claims")
	}
	for _, bad := range []string{"data", "=5Gi", "data="} {
		if code := run([]string{"--volume-size", bad, "../../testdata/postgres.json"}, &out, &errb); code != 2 {
			t.Errorf("--volume-size %q: exit %d, want 2", bad, code)
		}
	}
}

// NK-14: --canary rollout writes a Rollout; anything else is a usage error.
func TestCanaryFlag(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"--canary", "rollout", "../../testdata/web.json"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	if !strings.Contains(out.String(), "kind: Rollout") || strings.Contains(out.String(), "kind: Deployment") {
		t.Error("the web job (canary = 1) is a Rollout")
	}
	if code := run([]string{"--canary", "flagger", "../../testdata/web.json"}, &out, &errb); code != 2 {
		t.Errorf("--canary flagger: exit %d, want 2", code)
	}
}

// NK-15: --secret-store writes ExternalSecrets for the web job's Vault template.
func TestSecretStoreFlag(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"--secret-store", "vault", "../../testdata/web.json"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	if !strings.Contains(errb.String(), "ClusterSecretStore vault") {
		t.Error("the report speaks of the store")
	}
}

// NK-16: many jobs at once.
func TestManyFilesOneReport(t *testing.T) {
	var out, errb bytes.Buffer
	code := run([]string{"../../testdata/web.json", "../../testdata/report.json"}, &out, &errb)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	for _, want := range []string{"name: web-api", "kind: CronJob"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("stdout lacks %q", want)
		}
	}
	rep := errb.String()
	if !strings.Contains(rep, "2 jobs") || !strings.Contains(rep, `== job "web"`) || !strings.Contains(rep, `== job "report"`) {
		t.Errorf("one report, a section per job:\n%s", rep)
	}
}

func TestADirectoryInMarkdown(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"--report", "markdown", "../../testdata"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	md := errb.String()
	if !strings.Contains(md, "# nomad2k8s report: 4 jobs") {
		t.Errorf("a summary heading:\n%.300s", md)
	}
	for _, job := range []string{"| `node-exporter` |", "| `postgres` |", "| `report` |", "| `web` |"} {
		if !strings.Contains(md, job) {
			t.Errorf("summary row %s missing", job)
		}
	}
	if !strings.Contains(md, "## `web`") {
		t.Error("a section per job")
	}
}

func TestOutputDirPerJob(t *testing.T) {
	dir := t.TempDir()
	var out, errb bytes.Buffer
	if code := run([]string{"-o", dir, "../../testdata/web.json", "../../testdata/postgres.json"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	for _, f := range []string{"web/deployment-web-api.yaml", "postgres/statefulset-postgres-db.yaml"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("no %s: %v", f, err)
		}
	}
}

func TestOneBadJobDoesNotStopTheOthers(t *testing.T) {
	bad := filepath.Join(t.TempDir(), "bad.json")
	_ = os.WriteFile(bad, []byte(`{"nope": true}`), 0o644)
	var out, errb bytes.Buffer
	code := run([]string{"../../testdata/web.json", bad}, &out, &errb)
	if code != 1 {
		t.Errorf("exit %d, want 1: a job could not be read", code)
	}
	if !strings.Contains(out.String(), "name: web-api") || !strings.Contains(errb.String(), "bad.json") {
		t.Error("the good job is converted, the bad one named")
	}
}

// A fake Nomad API: two jobs in two namespaces, and a periodic child that must be skipped.
func fakeNomad(t *testing.T) *httptest.Server {
	t.Helper()
	read := func(name string) []byte {
		b, err := os.ReadFile("../../testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		// The API returns the job bare; the fixtures may be wrapped.
		var w struct{ Job json.RawMessage }
		if json.Unmarshal(b, &w) == nil && len(w.Job) > 0 {
			return w.Job
		}
		return b
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Nomad-Token") != "s3cret" {
			http.Error(w, "Permission denied", http.StatusForbidden)
			return
		}
		switch r.URL.Path {
		case "/v1/jobs":
			if r.URL.Query().Get("namespace") != "*" {
				t.Errorf("jobs listed without namespace=*: %s", r.URL)
			}
			_, _ = w.Write([]byte(`[{"ID": "web", "Namespace": "shop"}, {"ID": "report", "Namespace": "default"},
			  {"ID": "report/periodic-1765000000", "Namespace": "default", "ParentID": "report"}]`))
		case "/v1/job/web":
			_, _ = w.Write(read("web.json"))
		case "/v1/job/report":
			_, _ = w.Write(read("report.json"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestFromANomadCluster(t *testing.T) {
	srv := fakeNomad(t)
	t.Setenv("NOMAD_TOKEN", "s3cret")
	var out, errb bytes.Buffer
	if code := run([]string{"--nomad-addr", srv.URL}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	if !strings.Contains(errb.String(), "2 jobs") || strings.Contains(errb.String(), "periodic-1765000000") {
		t.Errorf("the two jobs, not the periodic child:\n%s", errb.String())
	}
	if !strings.Contains(out.String(), "kind: CronJob") {
		t.Error("the report job converted")
	}
	// NOMAD_ADDR works as well as the flag.
	t.Setenv("NOMAD_ADDR", srv.URL)
	out.Reset()
	errb.Reset()
	if code := run([]string{"--from-nomad"}, &out, &errb); code != 0 || !strings.Contains(errb.String(), "2 jobs") {
		t.Errorf("--from-nomad with NOMAD_ADDR: exit %d", code)
	}
}

func TestNomadTokenIsNeverAFlagAndAFailureIsClear(t *testing.T) {
	srv := fakeNomad(t)
	t.Setenv("NOMAD_TOKEN", "wrong")
	var out, errb bytes.Buffer
	if code := run([]string{"--nomad-addr", srv.URL}, &out, &errb); code != 1 || !strings.Contains(errb.String(), "403") {
		t.Errorf("a refused token: exit %d, %q", code, errb.String())
	}
	if strings.Contains(errb.String(), "wrong") {
		t.Error("the token never appears in output")
	}
	if code := run([]string{"--nomad-token", "x", "--nomad-addr", srv.URL}, &out, &errb); code != 2 {
		t.Error("there is no token flag")
	}
	if code := run([]string{"--nomad-addr", srv.URL, "../../testdata/web.json"}, &out, &errb); code != 2 {
		t.Error("a cluster and files at once is a usage error")
	}
}
