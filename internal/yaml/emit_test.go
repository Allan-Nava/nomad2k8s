package yaml

import "testing"

func TestEmitOrderedMapsListsAndScalars(t *testing.T) {
	doc := M(
		"apiVersion", "apps/v1",
		"kind", "Deployment",
		"metadata", M("name", "web", "labels", M("app", "web")),
		"spec", M(
			"replicas", 3,
			"paused", false,
			"containers", L(
				M("name", "app", "args", L("-listen", ":8080"), "env", L()),
			),
		),
	)
	want := `apiVersion: apps/v1
kind: Deployment
metadata:
  name: web
  labels:
    app: web
spec:
  replicas: 3
  paused: false
  containers:
    - name: app
      args:
        - -listen
        - ":8080"
      env: []
`
	if got := Emit(doc); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestStringsThatWouldChangeMeaningAreQuoted(t *testing.T) {
	for in, want := range map[string]string{
		"plain":           "plain",
		"":                `""`,
		"true":            `"true"`,
		"no":              `"no"`,
		"null":            `"null"`,
		"8080":            `"8080"`,
		"1.5":             `"1.5"`,
		"a: b":            `"a: b"`,
		"# not a comment": `"# not a comment"`,
		"-":               `"-"`,
		"*/5 * * * *":     `"*/5 * * * *"`,
		"{{ .x }}":        `"{{ .x }}"`,
		"tab\there":       `"tab\there"`,
		"100Mi":           "100Mi",
		"500m":            "500m",
	} {
		if got := scalar(in); got != want {
			t.Errorf("%q: got %s, want %s", in, got, want)
		}
	}
}

func TestMultilineStringsAreLiteralBlocks(t *testing.T) {
	got := Emit(M("data", M("app.conf", "a = 1\nb = 2\n")))
	want := "data:\n  app.conf: |\n    a = 1\n    b = 2\n"
	if got != want {
		t.Fatalf("got:\n%q\nwant:\n%q", got, want)
	}
}

func TestEmitAllSeparatesDocuments(t *testing.T) {
	got := EmitAll([]*Map{M("a", 1), M("b", 2)})
	if got != "a: 1\n---\nb: 2\n" {
		t.Fatalf("got %q", got)
	}
}
