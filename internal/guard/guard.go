// Package guard compares rendered Kubernetes manifests and flags risky production diffs.
package guard

import (
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"sort"
	"strings"
)

// Rule identifies a specific diff guardrail check.
type Rule string

const (
	RuleDeletedPVC            Rule = "DeletedPVC"
	RuleLoweredReplicas       Rule = "LoweredReplicas"
	RuleDroppedResourceLimits Rule = "DroppedResourceLimits"
	RuleChangedSelector       Rule = "ChangedSelector"
)

// Severity describes how severe a finding is.
type Severity string

const (
	SeverityError   Severity = "error"
	SeverityWarning Severity = "warning"
)

// Finding describes a single risky change between baseline and candidate manifests.
type Finding struct {
	Rule      Rule     `json:"rule"`
	Severity  Severity `json:"severity"`
	Kind      string   `json:"kind"`
	Namespace string   `json:"namespace,omitempty"`
	Name      string   `json:"name"`
	Container string   `json:"container,omitempty"`
	Message   string   `json:"message"`
}

// Report aggregates all findings and summary counts.
type Report struct {
	BeforeResources int       `json:"before_resources"`
	AfterResources  int       `json:"after_resources"`
	Findings        []Finding `json:"findings"`
}

type resourceKey struct {
	Kind      string
	Namespace string
	Name      string
}

func (k resourceKey) String() string {
	if k.Namespace == "" {
		return k.Kind + "/" + k.Name
	}
	return fmt.Sprintf("%s/%s/%s", k.Kind, k.Namespace, k.Name)
}

// Options configures manifest comparison behavior.
type Options struct {
	IgnoreKinds []string
}

// Compare inspects before and after manifest sets and returns a Report of dangerous diffs.
func Compare(before, after []map[string]any) Report {
	return CompareWithOptions(before, after, Options{})
}

// CompareWithOptions inspects before and after manifest sets using the provided Options.
func CompareWithOptions(before, after []map[string]any, opts Options) Report {
	beforeIdx := indexManifests(before)
	afterIdx := indexManifests(after)

	ignored := make(map[string]bool, len(opts.IgnoreKinds))
	for _, kind := range opts.IgnoreKinds {
		if k := strings.ToLower(strings.TrimSpace(kind)); k != "" {
			ignored[k] = true
		}
	}

	report := Report{
		BeforeResources: len(before),
		AfterResources:  len(after),
	}

	for key, bDoc := range beforeIdx {
		if ignored[strings.ToLower(key.Kind)] {
			continue
		}
		aDoc, exists := afterIdx[key]

		if key.Kind == "PersistentVolumeClaim" && !exists {
			report.Findings = append(report.Findings, Finding{
				Rule:      RuleDeletedPVC,
				Severity:  SeverityError,
				Kind:      key.Kind,
				Namespace: key.Namespace,
				Name:      key.Name,
				Message:   "PersistentVolumeClaim present in baseline is missing in candidate (data loss risk)",
			})
			continue
		}

		if !exists {
			continue
		}

		if key.Kind == "Deployment" {
			if f, ok := checkReplicas(key, bDoc, aDoc); ok {
				report.Findings = append(report.Findings, f)
			}
			if f, ok := checkSelector(key, bDoc, aDoc); ok {
				report.Findings = append(report.Findings, f)
			}
		}

		report.Findings = append(report.Findings, checkContainerLimits(key, bDoc, aDoc)...)
	}

	sort.Slice(report.Findings, func(i, j int) bool {
		a, b := report.Findings[i], report.Findings[j]
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.Namespace != b.Namespace {
			return a.Namespace < b.Namespace
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		if a.Rule != b.Rule {
			return a.Rule < b.Rule
		}
		return a.Container < b.Container
	})

	return report
}

func indexManifests(docs []map[string]any) map[resourceKey]map[string]any {
	idx := make(map[resourceKey]map[string]any, len(docs))
	for _, doc := range docs {
		kind := stringAt(doc, "kind")
		name := stringAt(doc, "metadata", "name")
		if kind == "" || name == "" {
			continue
		}
		ns := stringAt(doc, "metadata", "namespace")
		idx[resourceKey{Kind: kind, Namespace: ns, Name: name}] = doc
	}
	return idx
}

func checkReplicas(key resourceKey, before, after map[string]any) (Finding, bool) {
	bSpec := mapAt(before, "spec")
	aSpec := mapAt(after, "spec")
	if bSpec == nil {
		return Finding{}, false
	}

	bRep, bSet := int64At(bSpec, "replicas")
	if !bSet {
		return Finding{}, false
	}

	aRep, aSet := int64At(aSpec, "replicas")
	if aSet {
		if aRep < bRep {
			return Finding{
				Rule:      RuleLoweredReplicas,
				Severity:  SeverityError,
				Kind:      key.Kind,
				Namespace: key.Namespace,
				Name:      key.Name,
				Message:   fmt.Sprintf("Deployment replicas lowered from %d to %d", bRep, aRep),
			}, true
		}
		return Finding{}, false
	}

	// Kubernetes defaults omitted spec.replicas to 1.
	if bRep > 1 {
		return Finding{
			Rule:      RuleLoweredReplicas,
			Severity:  SeverityError,
			Kind:      key.Kind,
			Namespace: key.Namespace,
			Name:      key.Name,
			Message:   fmt.Sprintf("Deployment replicas lowered from %d to 1 (spec.replicas omitted in candidate)", bRep),
		}, true
	}
	return Finding{}, false
}

func checkSelector(key resourceKey, before, after map[string]any) (Finding, bool) {
	bSel := normalizeSelector(mapAt(before, "spec", "selector"))
	aSel := normalizeSelector(mapAt(after, "spec", "selector"))
	if reflect.DeepEqual(bSel, aSel) {
		return Finding{}, false
	}
	return Finding{
		Rule:      RuleChangedSelector,
		Severity:  SeverityError,
		Kind:      key.Kind,
		Namespace: key.Namespace,
		Name:      key.Name,
		Message:   "Deployment spec.selector changed (immutable field; upgrade will fail or orphan pods)",
	}, true
}

func normalizeSelector(sel map[string]any) map[string]any {
	if len(sel) == 0 {
		return nil
	}
	out := make(map[string]any)
	if ml := mapAt(sel, "matchLabels"); len(ml) > 0 {
		labels := make(map[string]string, len(ml))
		for k, v := range ml {
			labels[k] = fmt.Sprint(v)
		}
		out["matchLabels"] = labels
	}
	if me, ok := sel["matchExpressions"].([]any); ok && len(me) > 0 {
		exprs := make([]string, 0, len(me))
		for _, item := range me {
			b, _ := json.Marshal(item)
			exprs = append(exprs, string(b))
		}
		sort.Strings(exprs)
		out["matchExpressions"] = exprs
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func checkContainerLimits(key resourceKey, before, after map[string]any) []Finding {
	bContainers := extractContainers(key.Kind, before)
	aContainers := extractContainers(key.Kind, after)
	if len(bContainers) == 0 || len(aContainers) == 0 {
		return nil
	}

	var findings []Finding
	for cname, bLimits := range bContainers {
		if len(bLimits) == 0 {
			continue
		}
		aLimits, exists := aContainers[cname]
		if !exists {
			continue
		}
		if len(aLimits) == 0 {
			findings = append(findings, Finding{
				Rule:      RuleDroppedResourceLimits,
				Severity:  SeverityError,
				Kind:      key.Kind,
				Namespace: key.Namespace,
				Name:      key.Name,
				Container: cname,
				Message:   fmt.Sprintf("container %q dropped all resources.limits (had: %s)", cname, sortedKeys(bLimits)),
			})
			continue
		}

		var dropped []string
		for limitKey := range bLimits {
			if _, ok := aLimits[limitKey]; !ok {
				dropped = append(dropped, limitKey)
			}
		}
		if len(dropped) > 0 {
			sort.Strings(dropped)
			findings = append(findings, Finding{
				Rule:      RuleDroppedResourceLimits,
				Severity:  SeverityError,
				Kind:      key.Kind,
				Namespace: key.Namespace,
				Name:      key.Name,
				Container: cname,
				Message:   fmt.Sprintf("container %q dropped resources.limits keys: %s", cname, strings.Join(dropped, ", ")),
			})
		}
	}
	return findings
}

func extractContainers(kind string, doc map[string]any) map[string]map[string]any {
	var podSpec map[string]any
	switch kind {
	case "Pod":
		podSpec = mapAt(doc, "spec")
	case "CronJob":
		podSpec = mapAt(doc, "spec", "jobTemplate", "spec", "template", "spec")
	case "Deployment", "StatefulSet", "DaemonSet", "ReplicaSet", "Job":
		podSpec = mapAt(doc, "spec", "template", "spec")
	default:
		return nil
	}
	if podSpec == nil {
		return nil
	}

	out := make(map[string]map[string]any)
	for _, field := range []string{"containers", "initContainers"} {
		list, ok := podSpec[field].([]any)
		if !ok {
			continue
		}
		for _, item := range list {
			cm, ok := item.(map[string]any)
			if !ok {
				continue
			}
			name := stringAt(cm, "name")
			if name == "" {
				continue
			}
			limits := mapAt(cm, "resources", "limits")
			out[name] = limits
		}
	}
	return out
}

func sortedKeys(m map[string]any) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return strings.Join(keys, ", ")
}

func mapAt(m map[string]any, path ...string) map[string]any {
	cur := m
	for _, p := range path {
		if cur == nil {
			return nil
		}
		next, ok := cur[p].(map[string]any)
		if !ok {
			return nil
		}
		cur = next
	}
	return cur
}

func stringAt(m map[string]any, path ...string) string {
	if len(path) == 0 || m == nil {
		return ""
	}
	cur := m
	for i := 0; i < len(path)-1; i++ {
		next, ok := cur[path[i]].(map[string]any)
		if !ok {
			return ""
		}
		cur = next
	}
	s, _ := cur[path[len(path)-1]].(string)
	return s
}

func int64At(m map[string]any, key string) (int64, bool) {
	if m == nil {
		return 0, false
	}
	raw, ok := m[key]
	if !ok || raw == nil {
		return 0, false
	}
	switch v := raw.(type) {
	case int64:
		return v, true
	case int:
		return int64(v), true
	case float64:
		return int64(v), true
	default:
		return 0, false
	}
}

// WriteReport renders the report in text, json, or github annotation format.
func WriteReport(w io.Writer, report Report, format string) error {
	switch format {
	case "json":
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(report)
	case "github":
		for _, f := range report.Findings {
			target := resourceLabel(f)
			if _, err := fmt.Fprintf(w, "::%s title=%s::%s: %s\n", f.Severity, f.Rule, target, f.Message); err != nil {
				return err
			}
		}
		if len(report.Findings) == 0 {
			_, err := fmt.Fprintf(w, "helm-diff-guard: 0 dangerous diffs across %d -> %d manifests\n",
				report.BeforeResources, report.AfterResources)
			return err
		}
		return nil
	case "text", "":
		if len(report.Findings) == 0 {
			_, err := fmt.Fprintf(w, "OK: no dangerous diffs (%d baseline, %d candidate resources)\n",
				report.BeforeResources, report.AfterResources)
			return err
		}
		for _, f := range report.Findings {
			if _, err := fmt.Fprintf(w, "[%s] %s (%s): %s\n",
				strings.ToUpper(string(f.Severity)), f.Rule, resourceLabel(f), f.Message); err != nil {
				return err
			}
		}
		_, err := fmt.Fprintf(w, "\nSummary: %d dangerous diff(s) detected (%d baseline, %d candidate resources)\n",
			len(report.Findings), report.BeforeResources, report.AfterResources)
		return err
	default:
		return fmt.Errorf("unsupported format %q (expected text, json, or github)", format)
	}
}

func resourceLabel(f Finding) string {
	if f.Namespace == "" {
		return f.Kind + "/" + f.Name
	}
	return f.Kind + "/" + f.Namespace + "/" + f.Name
}
