package guard

import (
	"bytes"
	"strings"
	"testing"

	"github.com/ahmed-i-badawi/helm-diff-guard/internal/yaml"
)

func TestCompareAllDangerousDiffs(t *testing.T) {
	beforeYAML := `
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: postgres-data
  namespace: prod
spec:
  accessModes: [ReadWriteOnce]
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: api
  namespace: prod
spec:
  replicas: 4
  selector:
    matchLabels:
      app: api
      track: stable
  template:
    spec:
      containers:
        - name: server
          image: ghcr.io/acme/api:1.0
          resources:
            limits:
              cpu: "1000m"
              memory: "1Gi"
        - name: sidecar
          image: ghcr.io/acme/proxy:1.0
          resources:
            limits:
              memory: "128Mi"
`
	afterYAML := `
apiVersion: apps/v1
kind: Deployment
metadata:
  name: api
  namespace: prod
spec:
  replicas: 2
  selector:
    matchLabels:
      app: api
      track: canary
  template:
    spec:
      containers:
        - name: server
          image: ghcr.io/acme/api:2.0
          resources:
            limits:
              cpu: "1000m"
        - name: sidecar
          image: ghcr.io/acme/proxy:2.0
          resources: {}
`

	beforeDocs, err := yaml.ParseManifests([]byte(beforeYAML))
	if err != nil {
		t.Fatalf("parse before: %v", err)
	}
	afterDocs, err := yaml.ParseManifests([]byte(afterYAML))
	if err != nil {
		t.Fatalf("parse after: %v", err)
	}

	report := Compare(beforeDocs, afterDocs)
	if len(report.Findings) != 5 {
		t.Fatalf("expected 5 findings, got %d: %+v", len(report.Findings), report.Findings)
	}

	rules := map[Rule]int{}
	for _, f := range report.Findings {
		rules[f.Rule]++
	}
	if rules[RuleDeletedPVC] != 1 {
		t.Errorf("expected 1 DeletedPVC finding, got %d", rules[RuleDeletedPVC])
	}
	if rules[RuleLoweredReplicas] != 1 {
		t.Errorf("expected 1 LoweredReplicas finding, got %d", rules[RuleLoweredReplicas])
	}
	if rules[RuleChangedSelector] != 1 {
		t.Errorf("expected 1 ChangedSelector finding, got %d", rules[RuleChangedSelector])
	}
	if rules[RuleDroppedResourceLimits] != 2 {
		t.Errorf("expected 2 DroppedResourceLimits findings, got %d", rules[RuleDroppedResourceLimits])
	}
}

func TestCompareSafeUpgrade(t *testing.T) {
	beforeYAML := `
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: postgres-data
  namespace: prod
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: api
  namespace: prod
spec:
  replicas: 2
  selector:
    matchLabels:
      app: api
  template:
    spec:
      containers:
        - name: server
          resources:
            limits:
              cpu: "500m"
              memory: "512Mi"
`
	afterYAML := `
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: postgres-data
  namespace: prod
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: api
  namespace: prod
spec:
  replicas: 3
  selector:
    matchLabels:
      app: api
  template:
    spec:
      containers:
        - name: server
          resources:
            limits:
              cpu: "1000m"
              memory: "1Gi"
              ephemeral-storage: "2Gi"
`
	b, _ := yaml.ParseManifests([]byte(beforeYAML))
	a, _ := yaml.ParseManifests([]byte(afterYAML))
	report := Compare(b, a)
	if len(report.Findings) != 0 {
		t.Fatalf("expected 0 findings for safe upgrade, got %+v", report.Findings)
	}
}

func TestCompareOmittedReplicas(t *testing.T) {
	beforeYAML := `
apiVersion: apps/v1
kind: Deployment
metadata:
  name: web
spec:
  replicas: 3
`
	afterYAML := `
apiVersion: apps/v1
kind: Deployment
metadata:
  name: web
spec: {}
`
	b, _ := yaml.ParseManifests([]byte(beforeYAML))
	a, _ := yaml.ParseManifests([]byte(afterYAML))
	report := Compare(b, a)
	if len(report.Findings) != 1 || report.Findings[0].Rule != RuleLoweredReplicas {
		t.Fatalf("expected LoweredReplicas when replicas dropped from 3 to omitted, got %+v", report.Findings)
	}
}

func TestWriteReportFormats(t *testing.T) {
	report := Report{
		BeforeResources: 2,
		AfterResources:  1,
		Findings: []Finding{
			{
				Rule:      RuleDeletedPVC,
				Severity:  SeverityError,
				Kind:      "PersistentVolumeClaim",
				Namespace: "prod",
				Name:      "wal",
				Message:   "deleted PVC",
			},
		},
	}

	var gh bytes.Buffer
	if err := WriteReport(&gh, report, "github"); err != nil {
		t.Fatalf("github format error: %v", err)
	}
	if !strings.Contains(gh.String(), "::error title=DeletedPVC::PersistentVolumeClaim/prod/wal: deleted PVC") {
		t.Fatalf("unexpected github output: %s", gh.String())
	}

	var txt bytes.Buffer
	if err := WriteReport(&txt, report, "text"); err != nil {
		t.Fatalf("text format error: %v", err)
	}
	if !strings.Contains(txt.String(), "DeletedPVC") {
		t.Fatalf("unexpected text output: %s", txt.String())
	}

	var js bytes.Buffer
	if err := WriteReport(&js, report, "json"); err != nil {
		t.Fatalf("json format error: %v", err)
	}
	if !strings.Contains(js.String(), `"rule": "DeletedPVC"`) {
		t.Fatalf("unexpected json output: %s", js.String())
	}
}

func TestCompareWithOptionsIgnoreKinds(t *testing.T) {
	beforeYAML := `
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: postgres-data
  namespace: prod
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: api
  namespace: prod
spec:
  replicas: 4
  selector:
    matchLabels:
      app: api
`
	afterYAML := `
apiVersion: apps/v1
kind: Deployment
metadata:
  name: api
  namespace: prod
spec:
  replicas: 2
  selector:
    matchLabels:
      app: api
`

	b, err := yaml.ParseManifests([]byte(beforeYAML))
	if err != nil {
		t.Fatal(err)
	}
	a, err := yaml.ParseManifests([]byte(afterYAML))
	if err != nil {
		t.Fatal(err)
	}

	report := CompareWithOptions(b, a, Options{IgnoreKinds: []string{" persistentvolumeclaim ", "ConfigMap"}})
	if len(report.Findings) != 1 || report.Findings[0].Rule != RuleLoweredReplicas {
		t.Fatalf("expected only LoweredReplicas when PVC is ignored, got %+v", report.Findings)
	}

	reportAllIgnored := CompareWithOptions(b, a, Options{IgnoreKinds: []string{"PersistentVolumeClaim", "Deployment"}})
	if len(reportAllIgnored.Findings) != 0 {
		t.Fatalf("expected 0 findings when all changed kinds are ignored, got %+v", reportAllIgnored.Findings)
	}
}
