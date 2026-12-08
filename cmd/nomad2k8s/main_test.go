package main

import (
	"bytes"
	"flag"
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
	for _, args := range [][]string{{}, {"a.json", "b.json"}, {"--report", "xml", "a.json"}, {"--nope"}} {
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
