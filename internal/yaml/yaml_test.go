package yaml

import (
	"testing"
)

func TestParseMultiDocYAML(t *testing.T) {
	input := `
# Source: chart/templates/pvc.yaml
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: data-pvc
  namespace: prod
spec:
  accessModes:
    - ReadWriteOnce
  resources:
    requests:
      storage: 10Gi
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: web
  namespace: prod
spec:
  replicas: 3
  selector:
    matchLabels:
      app: web
      tier: frontend
  template:
    spec:
      containers:
        - name: api
          image: "ghcr.io/example/api:1.2.3"
          ports: [8080, 9090]
          resources:
            limits:
              cpu: "500m"
              memory: 512Mi
`
	docs, err := ParseManifests([]byte(input))
	if err != nil {
		t.Fatalf("ParseManifests error: %v", err)
	}
	if len(docs) != 2 {
		t.Fatalf("expected 2 docs, got %d", len(docs))
	}
	if docs[0]["kind"] != "PersistentVolumeClaim" {
		t.Fatalf("unexpected doc[0] kind: %v", docs[0]["kind"])
	}
	if docs[1]["kind"] != "Deployment" {
		t.Fatalf("unexpected doc[1] kind: %v", docs[1]["kind"])
	}
	spec := docs[1]["spec"].(map[string]any)
	if spec["replicas"] != int64(3) {
		t.Fatalf("expected replicas 3, got %v (%T)", spec["replicas"], spec["replicas"])
	}
}

func TestParseJSONListAndFlowYAML(t *testing.T) {
	jsonInput := `{
  "apiVersion": "v1",
  "kind": "List",
  "items": [
    {"apiVersion": "v1", "kind": "PersistentVolumeClaim", "metadata": {"name": "wal", "namespace": "db"}},
    {"apiVersion": "apps/v1", "kind": "Deployment", "metadata": {"name": "worker"}, "spec": {"replicas": 2}}
  ]
}`
	docs, err := ParseManifests([]byte(jsonInput))
	if err != nil {
		t.Fatalf("ParseManifests JSON error: %v", err)
	}
	if len(docs) != 2 {
		t.Fatalf("expected 2 docs, got %d", len(docs))
	}
	if docs[0]["kind"] != "PersistentVolumeClaim" || docs[1]["kind"] != "Deployment" {
		t.Fatalf("unexpected kinds: %v, %v", docs[0]["kind"], docs[1]["kind"])
	}

	flowYAML := `
apiVersion: apps/v1
kind: Deployment
metadata: {name: api, namespace: prod}
spec:
  selector:
    matchLabels: {app: api, env: prod}
    matchExpressions:
      - {key: tier, operator: In, values: [web, api]}
`
	fdocs, err := ParseManifests([]byte(flowYAML))
	if err != nil {
		t.Fatalf("ParseManifests flow YAML error: %v", err)
	}
	if len(fdocs) != 1 {
		t.Fatalf("expected 1 flow doc, got %d", len(fdocs))
	}
	meta := fdocs[0]["metadata"].(map[string]any)
	if meta["name"] != "api" || meta["namespace"] != "prod" {
		t.Fatalf("unexpected metadata: %v", meta)
	}
}

func TestParseBlockScalarAndComments(t *testing.T) {
	input := `
apiVersion: v1
kind: ConfigMap
metadata:
  name: cfg # inline comment
data:
  app.conf: |
    port=8080
    mode="prod # not comment"
---
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: cache
`
	docs, err := ParseManifests([]byte(input))
	if err != nil {
		t.Fatalf("ParseManifests error: %v", err)
	}
	if len(docs) != 2 {
		t.Fatalf("expected 2 docs, got %d", len(docs))
	}
	data := docs[0]["data"].(map[string]any)
	if data["app.conf"] == nil {
		t.Fatalf("expected block scalar content")
	}
}
