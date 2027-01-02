package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	cfg "github.com/tuxbuddy/kubuddy-sdk/go/internal/observerconfig"
)

const sampleScope = `{"clusterId":"cluster-1","clusterName":"example","apiServer":"https://example.org:6443","namespace":"web","targets":{"api":"app"},"resources":["deployments"]}`

func inputFile(t *testing.T, path, content string) string {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestOfflineRotationPreservesOtherCallers(t *testing.T) {
	root := t.TempDir()
	path := func(parts ...string) string { return filepath.Join(root, filepath.Join(parts...)) }
	scopeA := inputFile(t, path("a.json"), sampleScope)
	scopeB := inputFile(t, path("b.json"), strings.Replace(sampleScope, `"web"`, `"worker"`, 1))
	now := time.Unix(1800000000, 0)
	var logs bytes.Buffer
	exec := func(ok bool, args ...string) {
		t.Helper()
		err := run(args, &logs, now)
		if (err == nil) != ok {
			t.Fatalf("%s: unexpected result %v", args[0], err)
		}
	}
	exec(true, "issue", "-init", "-scope", scopeA, "-ttl", "1h", "-out", path("first"))
	first, err := readPolicy(path("first", "policy.json"))
	if err != nil || len(first) != 1 {
		t.Fatal("missing grant")
	}
	// Only the array format may be extended with a second grant.
	one, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	original := inputFile(t, path("original.json"), string(one))
	exec(true, "issue", "-policy", original, "-scope", scopeB, "-ttl", "2h", "-out", path("both"))
	exec(true, "issue", "-policy", path("both", "policy.json"), "-scope", scopeA, "-ttl", "3h", "-out", path("overlap"))
	exec(false, "issue", "-policy", path("both", "policy.json"), "-scope", scopeA, "-ttl", "3h", "-out", path("overlap"))
	saved, err := os.ReadFile(original)
	if err != nil || !bytes.Equal(one, saved) {
		t.Fatal("input policy changed")
	}
	both, err := os.ReadFile(path("overlap", "policy.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range []struct{ step, scope string }{{"first", scopeA}, {"both", scopeB}, {"overlap", scopeA}} {
		clientPath := path(entry.step, "client.json")
		c, err := cfg.ReadCredential(clientPath)
		if err != nil {
			t.Fatal(err)
		}
		exec(true, "verify", "-client", clientPath, "-policy", path("overlap", "policy.json"), "-scope", entry.scope)
		if strings.Contains(logs.String(), c.Token) || bytes.Contains(both, []byte(c.Token)) {
			t.Fatal("credential leaked")
		}
		for _, f := range []string{clientPath, path(entry.step, "policy.json"), path(entry.step)} {
			info, err := os.Stat(f)
			if err != nil || info.Mode().Perm()&0077 != 0 {
				t.Fatal("not private")
			}
		}
	}
	exec(false, "verify", "-client", path("first", "client.json"), "-scope", scopeB, "-policy", path("overlap", "policy.json"))
	exec(false, "revoke", "-client", path("first", "client.json"), "-policy", original, "-out", path("empty"))
	exec(true, "revoke", "-client", path("first", "client.json"), "-policy", path("overlap", "policy.json"), "-out", path("retired"))
	if _, err := os.Stat(path("retired", "client.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("revoking should emit no credential")
	}
	check := func(ok bool, step, scope string) {
		t.Helper()
		exec(ok, "verify", "-client", path(step, "client.json"), "-scope", scope, "-policy", path("retired", "policy.json"))
	}
	check(false, "first", scopeA)
	check(true, "both", scopeB)
	check(true, "overlap", scopeA)
	now = now.Add(2 * time.Hour)
	check(false, "both", scopeB)
	check(true, "overlap", scopeA)
}

func TestScopeResourcesRoundTrip(t *testing.T) {
	root := t.TempDir()
	path := func(parts ...string) string { return filepath.Join(root, filepath.Join(parts...)) }
	withResources := strings.Replace(sampleScope, `["deployments"]`,
		`["deployments","replicasets","pods","events","services"]`, 1)
	scopePath := inputFile(t, path("scope.json"), withResources)
	now := time.Unix(1800000000, 0)
	var logs bytes.Buffer
	if err := run([]string{"issue", "-init", "-scope", scopePath, "-ttl", "1h", "-out", path("out")}, &logs, now); err != nil {
		t.Fatal(err)
	}
	grants, err := readPolicy(path("out", "policy.json"))
	if err != nil || len(grants) != 1 {
		t.Fatal("missing grant", err)
	}
	if !slices.Equal(grants[0].Scope.Resources, []string{"deployments", "replicasets", "pods", "events", "services"}) {
		t.Fatalf("resources lost: %+v", grants[0].Scope.Resources)
	}
	clientPath := path("out", "client.json")
	if err = run([]string{"verify", "-client", clientPath, "-policy", path("out", "policy.json"), "-scope", scopePath}, &logs, now); err != nil {
		t.Fatal(err)
	}
	minimal := inputFile(t, path("minimal.json"), sampleScope)
	if err = run([]string{"verify", "-client", clientPath, "-policy", path("out", "policy.json"), "-scope", minimal}, &logs, now); err == nil {
		t.Fatal("scope without resources verified against a resource grant")
	}

	for name, raw := range map[string]string{
		"unknown":   strings.Replace(withResources, `"events"`, `"secrets"`, 1),
		"duplicate": strings.Replace(withResources, `"events"`, `"pods"`, 1),
		"wrongtype": strings.Replace(withResources, `["deployments","replicasets","pods","events","services"]`, `"pods"`, 1),
		"extra":     strings.Replace(withResources, `"resources"`, `"resource":["pods"],"resources"`, 1),
	} {
		bad := inputFile(t, path(name+".json"), raw)
		if err = run([]string{"issue", "-init", "-scope", bad, "-ttl", "1h", "-out", path(name)}, &logs, now); err == nil {
			t.Fatalf("%s scope accepted", name)
		}
	}

	// A deployment-only grant must not gain access to any child resources.
	if err = run([]string{"issue", "-init", "-scope", minimal, "-ttl", "1h", "-out", path("plain")}, &logs, now); err != nil {
		t.Fatal(err)
	}
	plain, err := readPolicy(path("plain", "policy.json"))
	if err != nil || !slices.Equal(plain[0].Scope.Resources, []string{"deployments"}) {
		t.Fatal("deployment-only scope gained resources", err)
	}
}

func TestPolicyRejectsAmbiguousInput(t *testing.T) {
	scopeFile := filepath.Join(t.TempDir(), "scope.json")
	for _, invalid := range []string{
		strings.Replace(sampleScope, `,"resources":["deployments"]`, "", 1),
		strings.Replace(sampleScope, `["deployments"]`, `["pods"]`, 1),
		`{}`, `null`, sampleScope + "{}", strings.Replace(sampleScope, "https://", "http://", 1),
		strings.Replace(sampleScope, "example.org", "account@example.org", 1),
		strings.Replace(sampleScope, "6443", "6443/path", 1), strings.Replace(sampleScope, "targets", "Targets", 1),
		strings.Replace(sampleScope, `"api":"app"`, `"api":"bad","api":"app"`, 1),
		strings.Replace(sampleScope, `"api":"app"`, `"*":"app"`, 1),
	} {
		if _, err := readRequest(inputFile(t, scopeFile, invalid)); !errors.Is(err, errScope) {
			t.Fatal("invalid scope accepted")
		}
	}
	req, err := readRequest(inputFile(t, scopeFile, sampleScope))
	if err != nil {
		t.Fatal(err)
	}
	_, g := issue(req, 1800000100)
	raw, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	entry := string(raw)
	valid := "[" + entry + "]"
	for _, bad := range []string{
		"[]", "[null]", "[{}]", "null", valid + "{}", entry, strings.Repeat(" ", maxPolicyBytes) + valid,
		"[" + entry + "," + entry + "]", strings.Replace(valid, g.Fingerprint, "bad", 1),
		strings.Replace(valid, "expires", "Expires", 1),
		strings.Replace(valid, `"scope":{`, `"scope":{"extra":"value",`, 1),
		strings.Replace(valid, `"api":"app"`, `"api":"app","api":"other"`, 1),
		strings.Replace(valid, `"expires":`, `"expires":123,"expires":`, 1),
	} {
		if _, err := parsePolicy([]byte(bad)); !errors.Is(err, errPolicy) {
			t.Fatal("bad policy accepted")
		}
	}
	grants := make([]grant, maxGrants+1)
	for i := range grants {
		grants[i] = g
		grants[i].Fingerprint = fmt.Sprintf("%064x", i+1)
	}
	tooMany, err := json.Marshal(grants)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = parsePolicy(tooMany); !errors.Is(err, errPolicy) {
		t.Fatal("accepted 33 grants")
	}
	for _, args := range [][]string{
		{}, {"unknown"}, {"issue", "-scope", scopeFile, "-ttl", "1h", "-out", "example"},
		{"issue", "-init", "-policy", "existing", "-scope", scopeFile, "-ttl", "1h", "-out", "example"},
		{"issue", "-init", "-scope", scopeFile, "-ttl", "-1h", "-out", "example"},
		{"verify", "-client", "missing"}, {"revoke", "-init"},
	} {
		var logs bytes.Buffer
		if err := run(args, &logs, time.Now()); !errors.Is(err, errUsage) || logs.Len() != 0 {
			t.Fatal("unsafe command accepted")
		}
	}
}

func TestScopeConfigMapsRoundTrip(t *testing.T) {
	root := t.TempDir()
	path := func(parts ...string) string { return filepath.Join(root, filepath.Join(parts...)) }
	withConfigMaps := `{"clusterId":"cluster-1","clusterName":"example","apiServer":"https://example.org:6443","namespace":"web","targets":{"api":"app"},"configMaps":["nexus-dev-preview"],"resources":["deployments","configmaps"]}`
	scopePath := inputFile(t, path("scope.json"), withConfigMaps)
	now := time.Unix(1800000000, 0)
	var logs bytes.Buffer
	if err := run([]string{"issue", "-init", "-scope", scopePath, "-ttl", "1h", "-out", path("out")}, &logs, now); err != nil {
		t.Fatal(err)
	}
	grants, err := readPolicy(path("out", "policy.json"))
	if err != nil || len(grants) != 1 || !slices.Equal(grants[0].Scope.ConfigMaps, []string{"nexus-dev-preview"}) ||
		!slices.Equal(grants[0].Scope.Resources, []string{"deployments", "configmaps"}) {
		t.Fatal("configMaps whitelist lost", err)
	}
	clientPath := path("out", "client.json")
	if err = run([]string{"verify", "-client", clientPath, "-policy", path("out", "policy.json"), "-scope", scopePath}, &logs, now); err != nil {
		t.Fatal(err)
	}
	deploymentOnly := inputFile(t, path("deploy.json"), sampleScope)
	if err = run([]string{"verify", "-client", clientPath, "-policy", path("out", "policy.json"), "-scope", deploymentOnly}, &logs, now); err == nil {
		t.Fatal("scope without configMaps verified against a configmaps grant")
	}

	for name, raw := range map[string]string{
		"grant without names": strings.Replace(withConfigMaps, `,"configMaps":["nexus-dev-preview"]`, "", 1),
		"names without grant": strings.Replace(withConfigMaps, `,"configmaps"`, "", 1),
		"invalid name":        strings.Replace(withConfigMaps, `"nexus-dev-preview"`, `"Bad_Name"`, 1),
		"duplicate name":      strings.Replace(withConfigMaps, `"nexus-dev-preview"`, `"nexus-dev-preview","nexus-dev-preview"`, 1),
		"wrong key case":      strings.Replace(withConfigMaps, `"configMaps"`, `"configmaps"`, 1),
	} {
		bad := inputFile(t, path(name+".json"), raw)
		if _, err = readRequest(bad); !errors.Is(err, errScope) {
			t.Fatalf("%s scope accepted", name)
		}
	}
}
