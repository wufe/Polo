//go:build !windows

package blackbox

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wufe/polo/internal/polotest"
)

// fakeKubectl records its arguments; `get deployments` prints $FAKE_DEPLOYMENTS and
// `port-forward` runs the test application on the local port, as if forwarded
const fakeKubectl = `#!/bin/sh
echo "kubectl $*" >> "$FAKE_LOG"
case "$*" in
  *"create namespace"*) printf 'apiVersion: v1\nkind: Namespace\n' ;;
  *"apply --filename -"*) cat > /dev/null; echo "namespace configured" ;;
  *"get deployments"*) cat "$FAKE_DEPLOYMENTS" ;;
  *"port-forward"*)
    port=$(echo "$*" | sed -n 's/.* \([0-9][0-9]*\):[0-9][0-9]*$/\1/p')
    exec "$TESTAPP" -port "$port" -label forwarded -ppid "$TEST_PID" ;;
esac
`

const fakeHelm = `#!/bin/sh
echo "helm $*" >> "$FAKE_LOG"
`

const availableDeployments = `{"items": [{"metadata": {"name": "web", "generation": 2},
  "spec": {"replicas": 1},
  "status": {"observedGeneration": 2, "replicas": 1, "updatedReplicas": 1, "availableReplicas": 1}}]}`

// runtime: kubernetes, with helm and kubectl faked: what Polo asks the cluster, in order
func TestKubernetesRuntimeInstallsAReleasePerSession(t *testing.T) {
	t.Parallel()
	fixedSince(t, "the kubernetes runtime is new in v2")
	_, testapp := polotest.Binaries(t)
	tools := t.TempDir()
	for name, script := range map[string]string{"kubectl": fakeKubectl, "helm": fakeHelm} {
		if err := os.WriteFile(filepath.Join(tools, name), []byte(script), 0755); err != nil {
			t.Fatal(err)
		}
	}
	calls := filepath.Join(tools, "calls.log")
	deployments := filepath.Join(tools, "deployments.json")
	os.WriteFile(deployments, []byte(availableDeployments), 0644)

	repo := polotest.NewRepository(t, map[string]string{"chart/Chart.yaml": "name: app\nversion: 0.1.0\n"})
	polo := polotest.StartWithEnv(t, []string{
		"POLO_KUBECTL=" + filepath.Join(tools, "kubectl"),
		"POLO_HELM=" + filepath.Join(tools, "helm"),
		"FAKE_LOG=" + calls,
		"FAKE_DEPLOYMENTS=" + deployments,
		"TESTAPP=" + testapp,
		fmt.Sprintf("TEST_PID=%d", os.Getpid()),
	}, func(port int, home string) string {
		return polotest.GlobalConfiguration(port, home) + fmt.Sprintf(`applications:
  - name: app
    remote: %s
    is_default: true
    runtime: kubernetes
    kubernetes:
      context: preview
      labels:
        team: web
      helm:
        chart: ./chart
        set:
          image.tag: "{{commit}}"
          host: "{{dns_name}}.preview.test"
      ready:
        deployments: [web]
      expose:
        service: web
        port: 80
        mode: port-forward
    healthcheck:
      url: /health
      retry_interval: 0.5
      max_retries: 30
`, repo.Path)
	})
	e := &env{t: t, polo: polo, repo: repo, testapp: testapp}
	e.waitForApp("app")
	session := e.createSession("main", "app")
	uuid := session["uuid"].(string)
	e.waitForStatus(uuid, "started")
	alias := e.sessionByCheckout("main")["alias"].(string)
	dns := strings.ReplaceAll(alias, "_", "-")
	ns := "polo-" + dns
	commit := e.repo.Head("main")

	// Through the forwarded port
	client := e.polo.Client()
	e.polo.Do(client, http.MethodPost, "/_polo_/api/session/"+uuid+"/track", nil)
	if r := e.polo.Do(client, http.MethodGet, "/page", nil); !strings.Contains(string(r.Body), "forwarded") {
		t.Fatalf("proxied page: %d %s", r.StatusCode, r.Body)
	}

	read := func() string {
		data, _ := os.ReadFile(calls)
		return string(data)
	}
	expected := []string{
		"kubectl --context preview create namespace " + ns + " --dry-run=client --output yaml",
		"kubectl --context preview label namespace " + ns + " --overwrite app.kubernetes.io/managed-by=polo polo.dev/application=app polo.dev/commit=" + commit + " polo.dev/session=" + uuid + " team=web",
		"helm --kube-context preview upgrade --install app ./chart --namespace " + ns + " --set host=" + dns + ".preview.test --set image.tag=" + commit,
		"kubectl --context preview port-forward --namespace " + ns + " --address 127.0.0.1 service/web ",
		"kubectl --context preview get deployments --namespace " + ns + " --output json",
	}
	assertInOrder(t, read(), expected)
	// The other end of the pipe creating the namespace (the two run together)
	if !strings.Contains(read(), "kubectl --context preview apply --filename -") {
		t.Fatalf("the namespace was not applied:\n%s", read())
	}

	// Deleting the session removes the release and the namespace, and stops the forward
	if r := e.polo.Do(nil, http.MethodDelete, "/_polo_/api/session/"+uuid, nil); r.StatusCode != http.StatusOK {
		t.Fatalf("DELETE: %d %s", r.StatusCode, r.Body)
	}
	polotest.Eventually(t, 15*time.Second, "the release to be removed", func() bool {
		return strings.Contains(read(), "kubectl --context preview delete namespace "+ns+" --ignore-not-found --wait=false")
	})
	assertInOrder(t, read(), []string{
		"helm --kube-context preview uninstall app --namespace " + ns + " --ignore-not-found",
		"kubectl --context preview delete namespace " + ns + " --ignore-not-found --wait=false",
	})
	port := int(session["port"].(float64))
	polotest.Eventually(t, 10*time.Second, "the port-forward to stop", func() bool {
		conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 200*time.Millisecond)
		if err == nil {
			conn.Close()
			return false
		}
		return true
	})
}

// assertInOrder checks that log contains the lines starting with expected, in that order
func assertInOrder(t *testing.T, log string, expected []string) {
	t.Helper()
	rest := log
	for _, line := range expected {
		i := strings.Index(rest, line)
		if i < 0 {
			t.Fatalf("missing, or out of order: %q\nin:\n%s", line, log)
		}
		rest = rest[i+len(line):]
	}
}
